package bootstrap

import (
	"deploycp/internal/feedback"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/csrf"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/gofiber/fiber/v2/middleware/requestid"
	"github.com/gofiber/fiber/v2/middleware/session"
	storage "github.com/gofiber/storage/sqlite3/v2"
	"github.com/valyala/fasthttp"
	"gorm.io/gorm"

	"deploycp/internal/config"
	"deploycp/internal/handlers"
	"deploycp/internal/jobs"
	"deploycp/internal/middleware"
	"deploycp/internal/platform"
	platformdarwin "deploycp/internal/platform/darwin"
	platformdryrun "deploycp/internal/platform/dryrun"
	platformlinux "deploycp/internal/platform/linux"
	"deploycp/internal/repositories"
	"deploycp/internal/services"
	"deploycp/internal/system"
	"deploycp/internal/utils"
	"deploycp/internal/views"
)

// Get checks the expiry on every read. The timer only removes dead rows.
// Keep idle connections through a sweep instead of reopening SQLite every 10s.
func newSessionStorage(path string) *storage.Storage {
	return storage.New(storage.Config{
		Database: sqliteDSN(path), Table: "fiber_sessions", MaxOpenConns: 3,
		GCInterval: 5 * time.Minute, ConnMaxLifetime: 15 * time.Minute,
		MaxIdleConns: 2,
	})
}

type Application struct {
	Dashboard    *services.DashboardService
	Certificates *services.SSLService
	Config       *config.Config
	DB           *gorm.DB
	Fiber        *fiber.App
	Repos        *repositories.Repositories
	Platform     platform.Adapter

	Sessions *middleware.SessionManager

	RuntimeService   *services.RuntimeService
	FirewallService  *services.FirewallService
	CronService      *services.CronService
	DatabaseService  *services.DatabaseService
	FTPService       *services.FTPService
	VarnishService   *services.VarnishService
	WebsiteService   *services.WebsiteService
	AppService       *services.AppService
	SettingsService  *services.SettingsService
	PreflightService *services.PreflightService
	ReconcileService *services.ReconcileService
	HostLifecycle    *services.HostLifecycleService
	UpdateService    *services.UpdateService
	PlatformOps      *services.PlatformOpsService
	PanelDomain      *services.PanelDomainService

	AuthHandler      *handlers.AuthHandler
	DashboardHandler *handlers.DashboardHandler
	WebsiteHandler   *handlers.WebsiteHandler
	AppHandler       *handlers.AppHandler
	ServiceHandler   *handlers.ServiceHandler
	SettingsHandler  *handlers.SettingsHandler
	UpdateHandler    *handlers.UpdateHandler
	ElfinderHandler  *handlers.ElfinderHandler
}

type panelRateLimiter struct {
	mu        sync.Mutex
	nextSweep time.Time
	buckets   map[string]panelRateBucket
}

type panelRateBucket struct {
	Count   int
	ResetAt time.Time
}

// Privileged maintenance commands never start the HTTP application.
// Local development may serve directly as a non-root user.
func validateServer(cfg *config.Config, goos string, uid int) error {
	if uid == 0 {
		return errors.New("refusing to start HTTP as root")
	}
	if cfg.App.Separated {
		if !cfg.Security.SiteRunAsOwner || cfg.App.PanelRunAs == "" || cfg.App.PanelRunAs == "root" {
			return errors.New("controller requires dedicated listener and site identities")
		}
		return nil
	}
	if goos == "linux" && cfg.Features.PlatformMode != "dryrun" || strings.EqualFold(cfg.App.Env, "production") {
		return errors.New("production requires the deploycp panel-controller and ingress units")
	}
	return nil
}

func BuildConfigured(cfg *config.Config, serve bool) (*Application, error) {
	return buildConfigured(cfg, serve, true)
}

// Maintenance commands never need HTTP routes or a second SQLite pool for
// browser sessions. In particular, they must not leave root-owned journals.
func BuildMaintenance(cfg *config.Config) (*Application, error) {
	return buildConfigured(cfg, false, false)
}

func buildConfigured(cfg *config.Config, serve, httpRoutes bool) (*Application, error) {
	if serve {
		if err := validateServer(cfg, runtime.GOOS, os.Geteuid()); err != nil {
			return nil, err
		}
	}

	db, err := NewDB(cfg)
	if err != nil {
		return nil, err
	}
	if err := SeedDefaults(db); err != nil {
		return nil, err
	}

	repos := repositories.New(db, cfg.Security.StorageKey())
	auditService := services.NewAuditService(repos.Audit, repos.Activity)
	runner := system.NewRunner(auditService)
	var platformAdapter platform.Adapter
	switch cfg.Features.PlatformMode {
	case "dryrun":
		platformAdapter = platformdryrun.New(cfg)
		fmt.Println("[bootstrap] platform mode: dryrun — all OS operations are simulated")
	default:
		if runtime.GOOS == "darwin" {
			platformAdapter = platformdarwin.New(cfg, runner)
		} else {
			platformAdapter = platformlinux.New(cfg, runner)
		}
	}

	authService := services.NewAuthService(cfg, repos.Users, repos.Sessions, auditService)
	if err := authService.EnsureBootstrapAdmin(); err != nil {
		return nil, err
	}

	runtimeService := services.NewRuntimeService(cfg, runner, auditService)
	firewallService := services.NewFirewallService(cfg, runner, auditService)
	cronService := services.NewCronService(cfg, runner, auditService)
	databaseService := services.NewDatabaseService(cfg, repos.Databases, repos.Redis, repos.Services, platformAdapter, auditService)
	ftpService := services.NewFTPService(cfg, repos.FTPUsers, repos.SiteUsers, repos.Settings, runner, auditService)
	varnishService := services.NewVarnishService(cfg, runner, auditService)
	sslService := services.NewSSLService(cfg, repos.SSL, repos.Settings, runner, auditService)
	packageService := services.NewSystemPackageService(cfg, runner)
	websiteService := services.NewWebsiteService(
		cfg,
		repos.Websites,
		repos.NginxSites,
		repos.GoApps,
		repos.Services,
		repos.SiteUsers,
		repos.FTPUsers,
		repos.Databases,
		repos.Redis,
		repos.SSL,
		repos.Varnish,
		repos.IPBlocks,
		repos.BotBlocks,
		repos.BasicAuths,
		repos.CloudflareConfigs,
		platformAdapter,
		auditService,
		sslService,
		runtimeService,
		cronService,
		databaseService,
		ftpService,
		varnishService,
		packageService,
	)
	appService := services.NewAppService(cfg, repos.GoApps, repos.Services, websiteService, platformAdapter, auditService, runtimeService)
	siteUserService := services.NewSiteUserService(cfg, repos.SiteUsers, platformAdapter, auditService)
	serviceService := services.NewServiceService(cfg, repos.Services, repos.Settings, platformAdapter, auditService, packageService)
	dashboardService := services.NewDashboardService(repos, serviceService)
	dashboardService.Firewall = firewallService
	dashboardService.WebsiteService = websiteService

	settingsService := services.NewSettingsService(cfg, repos.Settings, repos.UserPrefs, auditService)
	if cfg.App.Separated {
		name, _ := settingsService.Get("panel_custom_domain")
		cfg.App.InitPanelDomain(name)
	}
	if err := settingsService.ApplyConfiguredTimezone(); err != nil {
		_ = settingsService.ApplyTimezone("UTC")
	}
	panelDomainService := services.NewPanelDomainService(cfg, settingsService, repos.Websites, platformAdapter, runner, auditService)
	updateService := services.NewUpdateService(cfg, repos.Settings, auditService)
	if serve {
		if lock, e := system.LockOperations(cfg.Database.SQLitePath); e == nil {
			e = jobs.Recover(db)
			lock.Close()
			if e != nil {
				return nil, e
			}
		}
		settingsService.StartTimezoneSync()
		updateService.Start()
	}
	panelUserService := services.NewPanelUserService(repos.Users, repos.UserPlatformAccess, auditService)
	preflightService := services.NewPreflightService(cfg, repos, platformAdapter)
	reconcileService := services.NewReconcileService(repos, websiteService, appService, firewallService, cronService, ftpService, varnishService, databaseService)
	hostLifecycleService := services.NewHostLifecycleService(cfg, repos, platformAdapter, websiteService, appService, siteUserService, databaseService, firewallService, ftpService, sslService)
	platformOpsService := services.NewPlatformOpsService(cfg, repos, platformAdapter, websiteService, appService, auditService)
	if serve {
		if cfg.App.Separated {
			dashboardService.DockerMonitor = platformOpsService.MonitorDocker
		}
		dashboardService.StartCollector()
	}
	if !httpRoutes {
		return &Application{Config: cfg, DB: db, Repos: repos, Platform: platformAdapter,
			PreflightService: preflightService, ReconcileService: reconcileService,
			HostLifecycle: hostLifecycleService, PlatformOps: platformOpsService}, nil
	}
	portInfoService := services.NewPortInfoService(cfg, repos.GoApps, platformAdapter)

	engine := views.NewEngine(cfg, settingsService.Branding)

	store := session.New(session.Config{
		Storage:        newSessionStorage(cfg.Database.SQLitePath),
		KeyLookup:      "cookie:" + cfg.Security.SessionCookieName,
		CookiePath:     "/",
		CookieHTTPOnly: true,
		CookieSecure:   false,
		CookieSameSite: "Lax",
		Expiration:     time.Duration(cfg.Security.SessionHours) * time.Hour,
	})
	sessionManager := middleware.NewSessionManager(store)
	sessionManager.Registry = repos.Sessions
	sessionManager.LoginKey = cfg.Security.SessionSecret

	proxyHeader := ""
	if cfg.Security.CheckProxy {
		proxyHeader = "X-Real-IP"
	}
	app := fiber.New(fiber.Config{
		EnableTrustedProxyCheck: cfg.Security.CheckProxy,
		TrustedProxies:          cfg.Security.TrustedProxies,
		ProxyHeader:             proxyHeader,
		EnableIPValidation:      true,
		AppName:                 fmt.Sprintf("%s (%s)", cfg.App.Name, cfg.App.Env),
		Views:                   engine,
		ErrorHandler: func(c *fiber.Ctx, err error) error {
			code := fiber.StatusInternalServerError
			msg := ""
			var fe *fiber.Error
			if errors.As(err, &fe) {
				code = fe.Code
				if fe.Message != "" {
					msg = fe.Message
				}
			}
			notice := feedback.HTTP(code)
			if msg != "" && code < 500 && msg != http.StatusText(code) {
				if n := feedback.Public(errors.New(msg)); n.Code != "OPERATION_FAILED" {
					if n.Code == "CHECK_INPUT" {
						notice.Title = n.Title
					} else {
						notice = n
					}
				}
			}
			notice.Reference = middleware.Reference(c)
			msg = notice.Title
			writePanelLogLine(cfg, "app-error.log", fmt.Sprintf("%s %s %s %s %d %q ref=%q cause=%T\n", time.Now().In(utils.PanelLocation()).Format(time.RFC3339), c.IP(), c.Method(), panelLogRequest(c), code, http.StatusText(code), notice.Reference, err))
			acc := strings.ToLower(c.Get("Accept", ""))
			if strings.Contains(acc, "application/json") && !strings.Contains(acc, "text/html") {
				return c.Status(code).JSON(fiber.Map{"error": msg, "notice": notice})
			}
			return c.Status(code).Render("partials_error", fiber.Map{
				"Error": msg, "Notice": notice, "Accent": c.Locals("ui_accent"),
				"StatusCode":   code,
				"AssetVersion": handlers.AssetVersion(),
			})
		},
	})

	app.Use(recover.New())
	app.Use(func(c *fiber.Ctx) error { c.Request().Header.Del("X-Request-ID"); return c.Next() })
	app.Use(requestid.New())
	app.Use(panelTransport(cfg))
	app.Use(panelAccessLogger(cfg))
	app.Use(blockPanelProbeRequests)
	app.Use(func(c *fiber.Ctx) error {
		err := c.Next()
		enforceSecureCookies(c, cfg)
		return err
	})
	app.Use(func(c *fiber.Ctx) error {
		c.Set("X-Frame-Options", "DENY")
		c.Set("X-Content-Type-Options", "nosniff")
		c.Set("Referrer-Policy", "same-origin")
		c.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if strings.EqualFold(c.Protocol(), "https") {
			c.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		return c.Next()
	})
	app.Use(func(c *fiber.Ctx) error {
		c.Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
		c.Set("Pragma", "no-cache")
		c.Set("Expires", "0")
		return c.Next()
	})
	app.Static("/assets", "./frontend/assets", fiber.Static{ModifyResponse: handlers.CachePanelAsset})

	app.Use(middleware.InjectAuthUser(sessionManager, repos.Users, repos.UserPlatformAccess))
	app.Use(middleware.InjectTheme(sessionManager, repos.Settings, repos.UserPrefs))
	app.Use(func(c *fiber.Ctx) error {
		view := updateService.FooterView()
		c.Locals("app_version_display", view.DisplayVersion)
		c.Locals("app_version_is_dev", view.IsDev)
		return c.Next()
	})
	// Redirect all requests to /setup if no admin exists yet.
	app.Use(func(c *fiber.Ctx) error {
		path := c.Path()
		if strings.HasPrefix(path, "/setup") || strings.HasPrefix(path, "/assets/") {
			return c.Next()
		}
		if authService.NeedsSetup() {
			return c.Redirect("/setup")
		}
		return c.Next()
	})
	panelLimiter := &panelRateLimiter{}
	app.Use(func(c *fiber.Ctx) error {
		policy, err := repos.Settings.PanelPolicy()
		if err != nil {
			return fiber.NewError(503, "Panel access policy unavailable")
		}
		if policy["panel_robots_block_enabled"] != "false" {
			c.Set("X-Robots-Tag", "noindex, nofollow, noarchive")
		}
		if err := enforcePanelSecurity(c, policy, panelLimiter); err != nil {
			return err
		}
		if err := middleware.CheckPanelBasicAuth(c, policy); err != nil {
			return err
		}
		return c.Next()
	})
	app.Use("/login", middleware.SerializeLogin(cfg.Security.SessionCookieName))
	if cfg.Security.CSRFEnabled {
		sm := sessionManager
		app.Use(csrf.New(csrf.Config{
			Next: func(c *fiber.Ctx) bool {
				return isDatabaseUIProxyPath(c.Path())
			},
			KeyLookup:      "header:X-CSRF-Token",
			CookieName:     "deploycp_csrf",
			CookieSecure:   false,
			CookieHTTPOnly: true,
			Expiration:     12 * time.Hour,
			ContextKey:     "csrf",
			Extractor: func(c *fiber.Ctx) (string, error) {
				if token := c.Get("X-CSRF-Token"); token != "" {
					return token, nil
				}
				if token := c.FormValue("_csrf"); token != "" {
					return token, nil
				}
				return "", csrf.ErrTokenNotFound
			},
			ErrorHandler: func(c *fiber.Ctx, _ error) error {
				acc := strings.ToLower(c.Get("Accept", ""))
				if strings.Contains(acc, "application/json") && !strings.Contains(acc, "text/html") {
					n := feedback.Failure("SESSION_EXPIRED", "Your security token expired or is invalid.", "Reload this page and submit again.")
					return c.Status(fiber.StatusForbidden).JSON(middleware.ErrorResponse(c, n))
				}
				if (c.Path() == "/login" || c.Path() == "/login/verify") && c.Method() == fiber.MethodPost {
					sm.SetFlash(c, "Your session expired or the security check failed. Please sign in again.")
					return c.Redirect("/login")
				}
				sm.SetFlash(c, "Security token expired or invalid. Please try again.")
				if ref := c.Get("Referer"); ref != "" {
					if u, err := url.Parse(ref); err == nil && u.Hostname() == c.Hostname() {
						return c.Redirect(ref)
					}
				}
				return c.Redirect("/")
			},
		}))
	}

	instance := &Application{
		Dashboard:        dashboardService,
		Certificates:     sslService,
		Config:           cfg,
		DB:               db,
		Fiber:            app,
		Repos:            repos,
		Platform:         platformAdapter,
		Sessions:         sessionManager,
		RuntimeService:   runtimeService,
		FirewallService:  firewallService,
		CronService:      cronService,
		DatabaseService:  databaseService,
		FTPService:       ftpService,
		VarnishService:   varnishService,
		WebsiteService:   websiteService,
		AppService:       appService,
		SettingsService:  settingsService,
		PreflightService: preflightService,
		ReconcileService: reconcileService,
		HostLifecycle:    hostLifecycleService,
		UpdateService:    updateService,
		PlatformOps:      platformOpsService,
		PanelDomain:      panelDomainService,
		AuthHandler:      handlers.NewAuthHandler(cfg, sessionManager, authService, settingsService),
		DashboardHandler: handlers.NewDashboardHandler(cfg, sessionManager, dashboardService),
		WebsiteHandler:   handlers.NewWebsiteHandler(cfg, sessionManager, websiteService, repos.SiteUsers, siteUserService, databaseService, sslService, repos.Databases, repos.SSL, settingsService, repos.NginxSites, repos.CronJobs, repos.Varnish, repos.IPBlocks, repos.BotBlocks, repos.BasicAuths, repos.CloudflareConfigs, repos.FTPUsers, appService, cronService, ftpService, varnishService, platformAdapter, platformOpsService),
		AppHandler:       handlers.NewAppHandler(cfg, sessionManager, appService, websiteService, settingsService, siteUserService, repos.SiteUsers, databaseService, sslService, repos.Databases, repos.FTPUsers, ftpService, platformOpsService),
		ServiceHandler:   handlers.NewServiceHandler(cfg, sessionManager, serviceService),
		SettingsHandler:  handlers.NewSettingsHandler(cfg, sessionManager, settingsService, serviceService, panelUserService, repos.Audit, repos.Firewalls, repos.UserPlatformAccess, websiteService, appService, auditService, firewallService, runtimeService, ftpService, updateService, panelDomainService, portInfoService),
		UpdateHandler:    handlers.NewUpdateHandler(cfg, sessionManager, updateService),
		ElfinderHandler:  handlers.NewElfinderHandler(cfg, sessionManager, websiteService, platformAdapter, runner),
	}

	instance.registerRoutes()
	return instance, nil
}

func isDatabaseUIProxyPath(path string) bool {
	parts := strings.Split(strings.Trim(strings.TrimSpace(path), "/"), "/")
	if len(parts) < 6 {
		return false
	}
	if parts[0] != "websites" && parts[0] != "apps" {
		return false
	}
	return parts[2] == "manage" &&
		parts[3] == "database" &&
		(parts[5] == "adminer" || parts[5] == "postgres-adminer")
}

// Reject unsupported writes before handlers can partially change SQLite and
// then fail on a privileged filesystem operation. Never retry them as root.
func separatedOperations(c *fiber.Ctx) error {
	path := strings.TrimRight(strings.ToLower(c.Path()), "/")
	if strings.HasSuffix(path, "/elfinder") && (c.Method() == fiber.MethodGet || c.Method() == fiber.MethodPost) {
		return c.Next()
	}
	if c.Method() == fiber.MethodGet || c.Method() == fiber.MethodHead || isDatabaseUIProxyPath(path) {
		return c.Next()
	}
	if c.Method() == fiber.MethodPost && (path == "/settings/docker" || path == "/updates/install" || path == "/settings/general" || path == "/settings/runtime-versions/php/repository") {
		return c.Next()
	}
	parts := strings.Split(path, "/")
	if c.Method() == fiber.MethodPost && (len(parts) == 4 || len(parts) == 7) && parts[1] == "websites" && parts[3] == "docker" {
		return c.Next()
	}
	if c.Method() == fiber.MethodPost && len(parts) == 4 && (parts[1] == "websites" || parts[1] == "apps") && parts[3] == "delete" {
		return c.Next()
	}
	if c.Method() == fiber.MethodPost && len(parts) >= 3 && parts[1] == "apps" && (len(parts) == 3 && parts[2] != "" || len(parts) == 5 && parts[3] == "manage" && parts[4] == "runtime-settings") {
		return c.Next()
	}
	if c.Method() == fiber.MethodPost && len(parts) >= 3 && parts[1] == "websites" {
		if len(parts) == 3 && parts[2] != "" || len(parts) == 4 && parts[3] == "toggle" {
			return c.Next()
		}
		if len(parts) == 5 && parts[3] == "manage" {
			switch parts[4] {
			case "vhost", "varnish", "php-settings", "upload-limit", "platform-runtime", "delete-app":
				return c.Next()
			}
		}
	}
	if c.Method() == fiber.MethodPost && len(parts) >= 6 && parts[1] == "websites" && parts[3] == "manage" && parts[4] == "security" {
		switch parts[5] {
		case "ip-block", "bot-block":
			if len(parts) == 6 || len(parts) == 8 && parts[6] != "" && parts[7] == "delete" {
				return c.Next()
			}
		case "basic-auth", "cloudflare", "ip-access":
			if len(parts) == 6 {
				return c.Next()
			}
		}
	}
	if c.Method() == fiber.MethodPost && len(parts) == 5 && parts[1] == "settings" && parts[2] == "runtime-versions" && (parts[4] == "add" || parts[4] == "remove" || parts[4] == "default" && parts[3] != "python") {
		switch parts[3] {
		case "node", "python", "go", "php":
			return c.Next()
		}
	}
	if c.Method() == fiber.MethodPost && len(parts) >= 6 && (parts[1] == "websites" || parts[1] == "apps") && parts[3] == "manage" && parts[4] == "ssl" {
		if len(parts) == 6 && (parts[5] == "letsencrypt" || parts[5] == "import" || parts[5] == "self-signed") || len(parts) == 7 && parts[1] == "websites" && (parts[6] == "renew" || parts[6] == "delete") {
			return c.Next()
		}
	}
	if c.Method() == fiber.MethodPost && (path == "/platforms" || len(parts) == 5 && parts[1] == "websites" && parts[3] == "manage" && parts[4] == "create-app") {
		return c.Next()
	}
	if c.Method() == fiber.MethodPost && len(parts) >= 5 && (parts[1] == "websites" || parts[1] == "apps") && parts[3] == "manage" && parts[4] == "domain" && (len(parts) == 5 || len(parts) == 7 && parts[5] != "" && parts[6] == "delete") {
		return c.Next()
	}
	if c.Method() == fiber.MethodPost && len(parts) >= 5 && (parts[1] == "websites" || parts[1] == "apps") && parts[3] == "manage" && parts[4] == "site-user" {
		if len(parts) == 5 || len(parts) == 6 && parts[1] == "websites" && parts[5] == "password" || len(parts) == 7 && parts[5] != "" && (parts[6] == "delete" || parts[6] == "password" || parts[1] == "websites" && parts[6] == "forwarding") {
			return c.Next()
		}
	}
	if len(parts) == 6 && parts[1] == "platforms" && parts[3] == "manage" && parts[4] == "ops" && (parts[5] == "restore" || parts[5] == "repair" || parts[5] == "deploy" || parts[5] == "deploy-config" || parts[5] == "health" || parts[5] == "runtime-restart" || parts[5] == "backup") {
		return c.Next()
	}
	if len(parts) >= 3 && parts[1] == "settings" && parts[2] == "firewall" && (len(parts) <= 4 || (len(parts) == 5 && parts[4] == "delete")) {
		return c.Next()
	}
	if len(parts) >= 5 && (parts[1] == "websites" || parts[1] == "apps") && parts[3] == "manage" && (parts[4] == "database" || parts[4] == "redis" || parts[4] == "ftp-users") && (len(parts) == 5 || (len(parts) == 7 && (parts[6] == "delete" || parts[6] == "password"))) {
		return c.Next()
	}
	if len(parts) >= 5 && parts[1] == "websites" && parts[3] == "manage" && parts[4] == "cron-jobs" && (len(parts) == 5 || (len(parts) == 7 && parts[6] == "delete")) {
		return c.Next()
	}
	if len(parts) == 5 && parts[1] == "apps" && parts[3] == "actions" {
		return c.Next()
	}
	switch path {
	case "/profile", "/settings/branding", "/settings/accent", "/settings/users", "/settings/security", "/settings/security/database-access", "/settings/security/factor-policy", "/settings/services/expand", "/updates/check", "/services":
		return c.Next()
	}
	for _, prefix := range []string{"/profile/", "/services/", "/settings/users/"} {
		if strings.HasPrefix(path, prefix) {
			return c.Next()
		}
	}
	return fiber.NewError(fiber.StatusNotImplemented, "This operation is unavailable through the host worker")
}

// The matched route excludes query parameters and session identifiers.
// Keep the real path for unmatched requests, without the query string.
func panelLogRequest(c *fiber.Ctx) string {
	if route := c.Route(); route != nil && route.Path != "" && route.Path != "/" {
		return route.Path
	}
	return c.Path()
}

func panelAccessLogger(cfg *config.Config) fiber.Handler {
	return func(c *fiber.Ctx) error {
		start := time.Now()
		err := c.Next()
		status := c.Response().StatusCode()
		if err != nil && status < 400 {
			status = fiber.StatusInternalServerError
			var fe *fiber.Error
			if errors.As(err, &fe) {
				status = fe.Code
			}
		}
		duration := time.Since(start)
		// Body drains a stream before ingress can forward it. The final size of
		// an event stream is unknown when the handler returns.
		size := c.Response().Header.ContentLength()
		if !c.Response().IsBodyStream() {
			size = len(c.Response().Body())
		}
		reqID := c.GetRespHeader(fiber.HeaderXRequestID)
		if reqID == "" {
			reqID = "-"
		}
		line := fmt.Sprintf(
			"%s %s %s %q %d %d %s %q %q %s\n",
			start.In(utils.PanelLocation()).Format(time.RFC3339),
			c.IP(),
			reqID,
			c.Method()+" "+panelLogRequest(c)+" "+c.Protocol(),
			status,
			size,
			duration.Round(time.Millisecond),
			"-", // Referrers can include database queries and one-time tokens.
			c.Get(fiber.HeaderUserAgent),
			c.Get("X-Forwarded-For"),
		)
		writePanelLogLine(cfg, "app-access.log", line)
		return err
	}
}

func blockPanelProbeRequests(c *fiber.Ctx) error {
	if isPanelProbeRequest(c.Method(), c.OriginalURL(), string(c.Request().URI().QueryString())) {
		return c.Status(fiber.StatusNotFound).SendString("not found")
	}
	return c.Next()
}

func isPanelProbeRequest(method, originalURL, rawQuery string) bool {
	target := strings.ToLower(strings.TrimSpace(originalURL))
	query := strings.ToLower(strings.TrimSpace(rawQuery))
	if method == "" && target == "" && query == "" {
		return false
	}
	badFragments := []string{
		"/php-cgi", "/cgi-bin", "auto_prepend_file", "allow_url_include", "php://input",
		"/.env", "/.git", "/.svn", "/.hg", "/.ds_store", "/config.json", "/sftp.json",
		"/server-status", "/server-info", "/actuator", "/telescope", "/debug/default",
		"/xmlrpc.php", "/wp-", "/wordpress", "/vendor/phpunit", "/ecp/current/exporttool",
		"/console", "/login.action", "/v2/_catalog", "/trace.axd", "/info.php", "/@vite/env",
	}
	for _, fragment := range badFragments {
		if strings.Contains(target, fragment) || strings.Contains(query, fragment) {
			return true
		}
	}
	return false
}

func writePanelLogLine(cfg *config.Config, name, line string) {
	path := panelLogPath(cfg, name)
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	_, _ = file.WriteString(line)
}

func panelLogPath(cfg *config.Config, name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	if name == "." || name == "" {
		return ""
	}
	root := strings.TrimSpace(cfg.Paths.LogRoot)
	if cfg.App.Separated {
		root = filepath.Join(cfg.Paths.LogRoot, "controller")
	}
	if root == "" {
		root = filepath.Join(cfg.Paths.StorageRoot, "logs")
	}
	return filepath.Join(root, "panel", name)
}

func panelTransport(cfg *config.Config) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if cfg.Security.CheckProxy {
			// Only the configured proxy's canonical protocol and client address
			// are used. Managed nginx overwrites these two headers.
			for _, name := range []string{"X-Forwarded-Protocol", "X-Forwarded-Ssl", "X-Url-Scheme"} {
				c.Request().Header.Del(name)
			}
			if !c.IsProxyTrusted() || !strings.EqualFold(c.Get("X-Forwarded-Proto"), "https") {
				c.Request().Header.Del("X-Forwarded-Proto")
			}
			if !c.IsProxyTrusted() || net.ParseIP(c.Get("X-Real-IP")) == nil {
				c.Request().Header.Del("X-Real-IP")
			}
		}
		if cfg.Security.RequireHTTPS && !strings.EqualFold(c.Protocol(), "https") {
			if c.Method() == "GET" && c.Path() == "/robots.txt" && c.Context().RemoteIP().IsLoopback() {
				return c.SendString("User-agent: *\nDisallow: /\n")
			}
			return c.Status(fiber.StatusForbidden).SendString("HTTPS is required. Open the secure panel URL.")
		}
		return c.Next()
	}
}

func secureCookiesForRequest(cfg *config.Config, c *fiber.Ctx) bool {
	if cfg.Security.RequireHTTPS {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Security.SessionSecureCookies)) {
	case "true":
		return true
	case "false":
		return false
	default:
		return strings.EqualFold(c.Protocol(), "https")
	}
}

func enforceSecureCookies(c *fiber.Ctx, cfg *config.Config) {
	if !secureCookiesForRequest(cfg, c) {
		return
	}
	cookies := make([]string, 0, 2)
	c.Response().Header.VisitAllCookie(func(_, value []byte) {
		cookies = append(cookies, string(append([]byte(nil), value...)))
	})
	for _, cookie := range cookies {
		var parsed fasthttp.Cookie
		if err := parsed.Parse(cookie); err != nil {
			continue
		}
		parsed.SetSecure(true)
		c.Response().Header.SetCookie(&parsed)
	}
}

func panelRobotsBlocked(settings *services.SettingsService) bool {
	if settings == nil {
		return true
	}
	value, err := settings.Get("panel_robots_block_enabled")
	if err != nil {
		return true
	}
	value = strings.TrimSpace(value)
	return value == "" || strings.EqualFold(value, "true") || value == "1" || strings.EqualFold(value, "on")
}

func enforcePanelSecurity(c *fiber.Ctx, settings map[string]string, limiter *panelRateLimiter) error {
	clientIP := c.IP()
	allowlist := settings["panel_ip_allowlist"]
	denylist := settings["panel_ip_denylist"]
	if denylist != "" && panelIPMatchesList(clientIP, denylist) {
		return c.Status(fiber.StatusForbidden).SendString("Panel access denied from this IP.")
	}
	if allowlist != "" && !panelIPMatchesList(clientIP, allowlist) {
		return c.Status(fiber.StatusForbidden).SendString("Panel access is restricted from this IP.")
	}

	userAgent := strings.ToLower(strings.TrimSpace(c.Get("User-Agent")))
	for _, item := range strings.Split(settings["panel_user_agent_denylist"], "\n") {
		item = strings.ToLower(strings.TrimSpace(item))
		if item != "" && strings.Contains(userAgent, item) {
			return c.Status(fiber.StatusForbidden).SendString("Panel access denied for this user agent.")
		}
	}

	enabled, e := strconv.ParseBool(settings["panel_rate_limit_enabled"])
	limit, err := strconv.Atoi(settings["panel_rate_limit_per_min"])
	if e != nil || err != nil || limit < 1 {
		return fiber.NewError(503, "Invalid rate limit policy")
	}
	if limiter != nil && enabled && !strings.HasPrefix(c.Path(), "/assets/") {

		if !limiter.allow(clientIP, limit, time.Now()) {
			return middleware.RateLimited(c, "Too many panel requests. Please try again shortly.")
		}
	}
	return nil
}

func panelIPMatchesList(ip, list string) bool {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil {
		return false
	}
	for _, item := range strings.Split(list, "\n") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if candidate := net.ParseIP(item); candidate != nil {
			if candidate.Equal(parsed) {
				return true
			}
			continue
		}
		_, network, err := net.ParseCIDR(item)
		if err == nil && network.Contains(parsed) {
			return true
		}
	}
	return false
}

func (l *panelRateLimiter) allow(key string, limit int, now time.Time) bool {
	if l == nil {
		return true
	}
	if limit < 1 {
		limit = 300
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.buckets == nil {
		l.buckets = map[string]panelRateBucket{}
	}
	if !now.Before(l.nextSweep) {
		l.nextSweep = now.Add(time.Minute)
		for itemKey, bucket := range l.buckets {
			if now.After(bucket.ResetAt.Add(time.Minute)) {
				delete(l.buckets, itemKey)
			}
		}
	}
	bucket, ok := l.buckets[key]
	if !ok && len(l.buckets) >= 65536 {
		return false
	}
	if bucket.ResetAt.IsZero() || !now.Before(bucket.ResetAt) {
		bucket = panelRateBucket{ResetAt: now.Add(time.Minute)}
	}
	bucket.Count++
	l.buckets[key] = bucket
	return bucket.Count <= limit
}

func (a *Application) registerRoutes() {
	app := a.Fiber
	app.Get("/robots.txt", func(c *fiber.Ctx) error {
		c.Type("txt")
		if panelRobotsBlocked(a.SettingsService) {
			return c.SendString("User-agent: *\nDisallow: /\n")
		}
		return c.SendString("User-agent: *\nAllow: /\n")
	})

	app.Get("/setup", a.AuthHandler.SetupPage)
	app.Post("/setup", middleware.LoginRateLimit(10), guardHostChanges(a.Config.Database.SQLitePath), a.AuthHandler.SetupCreate)
	app.Get("/login", a.AuthHandler.LoginPage)
	app.Get("/login/captcha", a.AuthHandler.LoginCaptcha)
	app.Post("/login", middleware.LoginRateLimit(a.Config.Security.LoginRateLimitPerMin), middleware.AccountRateLimit(a.Config.Security.LoginRateLimitPerMin), a.AuthHandler.Login)
	app.Get("/login/verify", a.AuthHandler.PendingLogin, a.AuthHandler.LoginPage)
	app.Post("/login/verify", middleware.LoginRateLimit(a.Config.Security.LoginRateLimitPerMin), a.AuthHandler.PendingLogin, middleware.AccountRateLimit(a.Config.Security.LoginRateLimitPerMin), a.AuthHandler.VerifyLogin)
	app.Post("/logout", a.AuthHandler.Logout)
	app.Post("/theme", a.AuthHandler.ThemeSwitch)

	secured := app.Group("", middleware.AuthRequired(a.Sessions), a.AuthHandler.RequireFactor, middleware.PlatformAccess(a.Sessions, a.Repos.UserPlatformAccess), guardHostChanges(a.Config.Database.SQLitePath), a.jobScope)
	if a.Config.App.Separated {
		secured.Use(separatedOperations)
	}
	adminOnly := middleware.AdminOnly(a.Sessions)
	provisioningAllowed := middleware.ProvisioningAllowed(a.Sessions)
	secured.Get("/", a.DashboardHandler.Index)
	secured.Get("/settings/jobs", adminOnly, a.recentJobs)
	secured.Get("/settings/docker", adminOnly, a.WebsiteHandler.DockerView)
	secured.Post("/settings/docker", adminOnly, a.WebsiteHandler.DockerAction)
	secured.Get("/websites/:id/docker", a.WebsiteHandler.DockerView)
	secured.Post("/websites/:id/docker", a.WebsiteHandler.DockerAction)
	const dockerDB = "/websites/:id/docker/:engine/:service/:revision"
	dbGate := handlers.RequireDockerDatabase(a.SettingsService, a.Sessions)
	secured.Get(dockerDB, dbGate, a.WebsiteHandler.DockerDatabase)
	secured.Post(dockerDB, dbGate, a.WebsiteHandler.DockerDatabase)
	secured.Get("/dashboard/health", adminOnly, a.DashboardHandler.Health)
	secured.Get("/dashboard/platforms", a.DashboardHandler.Platforms)
	secured.Get("/dashboard/summary", a.DashboardHandler.Summary)
	secured.Get("/dashboard/live", a.DashboardHandler.Live)
	secured.Get("/dashboard/stream", a.DashboardHandler.Stream)
	secured.Get("/platforms/directory", a.AppHandler.Directory)
	secured.Get("/dashboard/history", a.DashboardHandler.History)
	secured.Get("/profile", a.AuthHandler.ProfilePage)
	secured.Post("/profile", a.AuthHandler.ProfileUpdate)
	secured.Get("/profile/database-approval", a.AuthHandler.DatabaseApproval)
	secured.Post("/profile/database-approval", middleware.LoginRateLimit(10), a.AuthHandler.DatabaseApproval)
	secured.Post("/profile/factor/:action", middleware.LoginRateLimit(10), a.AuthHandler.Factor)
	secured.Post("/profile/sessions/:session/revoke", a.AuthHandler.RevokeSession)
	secured.Get("/profile/password", a.AuthHandler.PasswordPage)
	secured.Post("/profile/password", middleware.LoginRateLimit(10), a.AuthHandler.PasswordUpdate)
	secured.Post("/profile/theme", a.AuthHandler.ThemeUpdate)

	secured.Post("/websites", provisioningAllowed, a.WebsiteHandler.Create)
	secured.Post("/websites/:id", a.WebsiteHandler.Update)
	secured.Post("/websites/:id/delete", a.WebsiteHandler.Delete)
	secured.Post("/websites/:id/toggle", a.WebsiteHandler.Toggle)
	secured.Post("/websites/:id/manage/database", a.WebsiteHandler.ManageCreateDatabase)
	secured.Post("/websites/:id/manage/database/:dbid/delete", a.WebsiteHandler.ManageDeleteDatabase)
	secured.Post("/websites/:id/manage/database/:dbid/password", a.WebsiteHandler.ManageUpdateDatabasePassword)
	secured.All("/websites/:id/manage/database/:dbid/adminer*", handlers.RequireDatabaseTool(a.SettingsService, a.Sessions, "mariadb"), a.WebsiteHandler.ManageAdminerDB)
	secured.All("/websites/:id/manage/database/:dbid/postgres-adminer*", handlers.RequireDatabaseTool(a.SettingsService, a.Sessions, "postgres"), a.WebsiteHandler.ManageOpenPostgresGUI)
	secured.Post("/websites/:id/manage/site-user", a.WebsiteHandler.ManageCreateSiteUser)
	secured.Post("/websites/:id/manage/site-user/password", a.WebsiteHandler.ManageResetSiteUserPassword)
	secured.Get("/websites/:id/manage/site-user/:uid/forwarding", adminOnly, a.WebsiteHandler.SSHForwarding)
	secured.Post("/websites/:id/manage/site-user/:uid/forwarding", adminOnly, a.WebsiteHandler.SSHForwarding)
	secured.Post("/websites/:id/manage/site-user/:uid/password", a.WebsiteHandler.ManageResetSiteUserPasswordByUID)
	secured.Post("/websites/:id/manage/site-user/:uid/delete", a.WebsiteHandler.ManageDeleteSiteUser)
	if a.Config.App.Separated {
		for _, prefix := range []string{"/websites", "/apps"} {
			secured.Post(prefix+"/:id/manage/domain", a.WebsiteHandler.ManageAlias)
			secured.Post(prefix+"/:id/manage/domain/:domainid/delete", a.WebsiteHandler.ManageAlias)
		}
	} else {
		secured.Post("/websites/:id/manage/domain", a.WebsiteHandler.ManageAddDomain)
	}
	secured.Post("/websites/:id/manage/ssl/letsencrypt", a.WebsiteHandler.ManageSSLLetsEncrypt)
	secured.Post("/websites/:id/manage/ssl/import", a.WebsiteHandler.ManageSSLImport)
	secured.Post("/websites/:id/manage/ssl/self-signed", a.WebsiteHandler.ManageSSLSelfSigned)
	secured.Post("/websites/:id/manage/ssl/:cid/renew", a.WebsiteHandler.ManageRenewSSL)
	secured.Post("/websites/:id/manage/ssl/:cid/delete", a.WebsiteHandler.ManageDeleteSSL)
	secured.Post("/websites/:id/manage/redis", a.WebsiteHandler.ManageCreateRedis)
	secured.Get("/websites/:id/manage/redis/:rid/info", handlers.RequireDatabaseTool(a.SettingsService, a.Sessions, "redis"), a.WebsiteHandler.ManageRedisInfo)
	secured.Post("/websites/:id/manage/redis/:rid/password", a.WebsiteHandler.ManageUpdateRedisPassword)
	secured.Post("/websites/:id/manage/redis/:rid/delete", a.WebsiteHandler.ManageDeleteRedis)
	secured.Post("/websites/:id/manage/vhost", adminOnly, a.WebsiteHandler.ManageSaveVhost)
	secured.Post("/websites/:id/manage/upload-limit", adminOnly, a.WebsiteHandler.ManageUpdateUploadLimit)
	secured.Post("/websites/:id/manage/cron-jobs", a.WebsiteHandler.ManageCreateCronJob)
	secured.Post("/websites/:id/manage/cron-jobs/:cid/delete", a.WebsiteHandler.ManageDeleteCronJob)
	secured.Post("/websites/:id/manage/varnish", a.WebsiteHandler.ManageUpdateVarnish)
	secured.Post("/websites/:id/manage/security/ip-access", a.WebsiteHandler.ManageIPAccess)
	secured.Post("/websites/:id/manage/security/ip-block", a.WebsiteHandler.ManageAddIPBlock)
	secured.Post("/websites/:id/manage/security/ip-block/:bid/delete", a.WebsiteHandler.ManageDeleteIPBlock)
	secured.Post("/websites/:id/manage/security/bot-block", a.WebsiteHandler.ManageAddBotBlock)
	secured.Post("/websites/:id/manage/security/bot-block/:bid/delete", a.WebsiteHandler.ManageDeleteBotBlock)
	secured.Post("/websites/:id/manage/security/basic-auth", a.WebsiteHandler.ManageUpdateBasicAuth)
	secured.Post("/websites/:id/manage/security/cloudflare", a.WebsiteHandler.ManageUpdateCloudflare)
	secured.Post("/websites/:id/manage/ftp-users", a.WebsiteHandler.ManageCreateFTPUser)
	secured.Post("/websites/:id/manage/ftp-users/:fid/password", a.WebsiteHandler.ManageResetFTPPassword)
	secured.Post("/websites/:id/manage/ftp-users/:fid/delete", a.WebsiteHandler.ManageDeleteFTPUser)
	secured.Post("/websites/:id/manage/php-settings", a.WebsiteHandler.ManageSavePhpSettings)
	secured.Post("/websites/:id/manage/platform-runtime", a.WebsiteHandler.ManageUpdatePlatformRuntime)
	secured.Post("/websites/:id/manage/create-app", a.WebsiteHandler.ManageCreateLinkedApp)
	secured.Post("/websites/:id/manage/delete-app", a.WebsiteHandler.ManageDeleteLinkedApp)
	secured.Get("/websites/:id/manage/log-files", a.WebsiteHandler.LogFiles)
	secured.Get("/websites/:id/manage/log-content", a.WebsiteHandler.LogContent)
	secured.Post("/platforms/:ref/manage/ops/health", a.WebsiteHandler.ManageOpsHealth)
	secured.Post("/platforms/:ref/manage/ops/deploy-config", adminOnly, a.WebsiteHandler.ManageOpsSaveDeployConfig)
	secured.Post("/platforms/:ref/manage/ops/deploy", adminOnly, a.WebsiteHandler.ManageOpsDeploy)
	secured.Post("/platforms/:ref/manage/ops/runtime-restart", adminOnly, a.WebsiteHandler.ManageOpsRuntimeRestart)
	secured.Post("/platforms/:ref/manage/ops/backup", adminOnly, a.WebsiteHandler.ManageOpsBackup)
	secured.Post("/platforms/:ref/manage/ops/restore", adminOnly, a.WebsiteHandler.ManageOpsRestore)
	secured.Post("/platforms/:ref/manage/ops/repair", adminOnly, a.WebsiteHandler.ManageOpsRepair)

	// elFinder File Manager connector
	secured.Get("/websites/:id/elfinder", a.ElfinderHandler.Connector)
	secured.Post("/websites/:id/elfinder", a.ElfinderHandler.Connector)

	secured.Get("/docker", a.AppHandler.DockerWorkspace)
	secured.Get("/platforms", a.AppHandler.SitesApps)
	secured.Get("/platforms/new", provisioningAllowed, a.AppHandler.SitesAppsNew)
	secured.Get("/platforms/:ref", func(c *fiber.Ctx) error {
		kind, id, err := utils.DecodePlatformRef(c.Params("ref"))
		if err != nil {
			return c.Status(404).SendString("platform not found")
		}
		switch kind {
		case utils.PlatformKindWebsite:
			return a.WebsiteHandler.ShowByID(c, id)
		case utils.PlatformKindApp:
			return a.AppHandler.ShowByID(c, id)
		default:
			return c.Status(404).SendString("platform not found")
		}
	})
	secured.Post("/platforms", provisioningAllowed, a.AppHandler.SitesAppsCreate)
	secured.Post("/apps", provisioningAllowed, a.AppHandler.Create)
	secured.Post("/apps/:id", a.AppHandler.Update)
	secured.Post("/apps/:id/delete", a.AppHandler.Delete)
	secured.Post("/apps/:id/actions/:action", a.AppHandler.Action)
	secured.Post("/apps/:id/manage/database", a.AppHandler.ManageCreateDatabase)
	secured.Post("/apps/:id/manage/database/:dbid/delete", a.AppHandler.ManageDeleteDatabase)
	secured.Post("/apps/:id/manage/database/:dbid/password", a.AppHandler.ManageUpdateDatabasePassword)
	secured.All("/apps/:id/manage/database/:dbid/adminer*", handlers.RequireDatabaseTool(a.SettingsService, a.Sessions, "mariadb"), a.AppHandler.ManageAdminerDB)
	secured.All("/apps/:id/manage/database/:dbid/postgres-adminer*", handlers.RequireDatabaseTool(a.SettingsService, a.Sessions, "postgres"), a.AppHandler.ManageOpenPostgresGUI)
	secured.Get("/apps/:id/manage/log-files", a.AppHandler.LogFiles)
	secured.Get("/apps/:id/manage/log-content", a.AppHandler.LogContent)
	secured.Post("/apps/:id/manage/redis", a.AppHandler.ManageCreateRedis)
	secured.Get("/apps/:id/manage/redis/:rid/info", handlers.RequireDatabaseTool(a.SettingsService, a.Sessions, "redis"), a.AppHandler.ManageRedisInfo)
	secured.Post("/apps/:id/manage/redis/:rid/password", a.AppHandler.ManageUpdateRedisPassword)
	secured.Post("/apps/:id/manage/redis/:rid/delete", a.AppHandler.ManageDeleteRedis)
	secured.Post("/apps/:id/manage/site-user", a.AppHandler.ManageCreateSiteUser)
	secured.Post("/apps/:id/manage/site-user/:uid/password", a.AppHandler.ManageResetSiteUserPassword)
	secured.Post("/apps/:id/manage/site-user/:uid/delete", a.AppHandler.ManageDeleteSiteUser)
	secured.Post("/apps/:id/manage/ftp-users", a.AppHandler.ManageCreateFTPUser)
	secured.Post("/apps/:id/manage/ftp-users/:fid/password", a.AppHandler.ManageResetFTPPassword)
	secured.Post("/apps/:id/manage/ftp-users/:fid/delete", a.AppHandler.ManageDeleteFTPUser)
	secured.Post("/apps/:id/manage/ssl/letsencrypt", a.AppHandler.ManageSSLLetsEncrypt)
	secured.Post("/apps/:id/manage/ssl/import", a.AppHandler.ManageSSLImport)
	secured.Post("/apps/:id/manage/ssl/self-signed", a.AppHandler.ManageSSLSelfSigned)
	secured.Post("/apps/:id/manage/runtime-settings", a.AppHandler.ManageUpdateRuntime)

	secured.Get("/services", adminOnly, func(c *fiber.Ctx) error { return c.Redirect("/settings?tab=services") })
	secured.Post("/services", adminOnly, a.ServiceHandler.Create)
	secured.Post("/services/:id", adminOnly, a.ServiceHandler.Update)
	secured.Post("/services/:id/delete", adminOnly, a.ServiceHandler.Delete)
	secured.Post("/services/:ref/actions/:action", adminOnly, a.ServiceHandler.Action)
	secured.Get("/services/:ref/logs", adminOnly, a.ServiceHandler.Logs)

	secured.Get("/settings", adminOnly, a.SettingsHandler.Index)
	secured.Post("/settings", adminOnly, a.SettingsHandler.Update)
	secured.Post("/settings/general", adminOnly, a.SettingsHandler.UpdateGeneral)
	secured.Post("/settings/branding", adminOnly, a.SettingsHandler.UpdateBranding)
	secured.Post("/settings/accent", adminOnly, a.SettingsHandler.UpdateAccent)
	secured.Post("/settings/services/expand", adminOnly, a.SettingsHandler.ExpandProfile)
	secured.Post("/settings/security/factor-policy", adminOnly, a.SettingsHandler.UpdateFactorPolicy)
	secured.Post("/settings/security/database-access", adminOnly, a.SettingsHandler.UpdateDatabaseAccess)
	secured.Post("/settings/security", adminOnly, a.SettingsHandler.UpdateSecurity)
	secured.Get("/settings/panel-logs/:name", adminOnly, a.SettingsHandler.PanelLog)
	secured.Post("/settings/users", adminOnly, a.SettingsHandler.UsersCreate)
	secured.Post("/settings/users/:id", adminOnly, a.SettingsHandler.UsersUpdate)
	secured.Post("/settings/users/:id/delete", adminOnly, a.SettingsHandler.UsersDelete)
	secured.Post("/settings/runtime-versions/:runtime/add", adminOnly, a.SettingsHandler.RuntimeVersionAdd)
	secured.Post("/settings/runtime-versions/:runtime/remove", adminOnly, a.SettingsHandler.RuntimeVersionRemove)
	secured.Post("/settings/runtime-versions/:runtime/default", adminOnly, a.SettingsHandler.RuntimeVersionDefault)
	secured.Post("/settings/runtime-versions/php/repository", adminOnly, a.SettingsHandler.RuntimePHPRepositoryRefresh)
	secured.Post("/settings/firewall", adminOnly, a.SettingsHandler.FirewallCreate)
	secured.Post("/settings/firewall/ssh-protection", adminOnly, a.SettingsHandler.SyncSSHProtection)
	secured.Post("/settings/firewall/:id", adminOnly, a.SettingsHandler.FirewallUpdate)
	secured.Post("/settings/firewall/:id/delete", adminOnly, a.SettingsHandler.FirewallDelete)
	secured.Get("/updates", adminOnly, a.UpdateHandler.Index)
	secured.Get("/updates/status", adminOnly, a.UpdateHandler.Status)
	secured.Post("/updates/check", adminOnly, a.UpdateHandler.Check)
	secured.Post("/updates/install", adminOnly, a.UpdateHandler.Install)

	secured.Get("/logs", adminOnly, func(c *fiber.Ctx) error { return c.Redirect("/settings?tab=events") })
}
