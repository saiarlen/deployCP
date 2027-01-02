package handlers

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"

	"deploycp/internal/config"
	"deploycp/internal/feedback"
	"deploycp/internal/hostops"
	"deploycp/internal/jobs"
	"deploycp/internal/middleware"
	"deploycp/internal/models"
	"deploycp/internal/platform"
	"deploycp/internal/repositories"
	"deploycp/internal/services"
	"deploycp/internal/utils"
	"deploycp/internal/validators"
	"deploycp/internal/webpolicy"
	"errors"
	"gorm.io/gorm"
)

var sshHost = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`)

func accountSSHCommands(ctx context.Context, separated bool, address string, users []models.SiteUser) map[string]string {
	commands := make(map[string]string, len(users))
	if len(users) > 0 {
		prefix := sshCommandPrefix(ctx, separated)
		for _, u := range users {
			if u.IsActive && u.SSHEnabled {
				commands[u.Username] = siteSSHCommand(prefix, u.Username, address)
			}
		}
	}
	return commands
}

func siteSSHCommand(prefix, username, address string) string {
	username = strings.TrimSpace(username)
	if prefix == "" || validators.ValidateUsername(username) != nil || (net.ParseIP(address) == nil && !sshHost.MatchString(address)) {
		return ""
	}
	return prefix + " " + username + "@" + address
}

// Use the same socket/master/config detection as the SSH protection check.
// Only a validated numeric port can enter a copyable command.
func sshCommandPrefix(ctx context.Context, separated bool) string {
	if !separated {
		return "ssh"
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ports, err := hostops.Call(ctx, hostops.Request{Operation: "ssh-ports", Firewall: &hostops.FirewallRule{}}, nil)
	if err != nil {
		return ""
	}
	return sshPrefixForPorts(ports)
}

func sshPrefixForPorts(ports string) string {
	first := ""
	standard := false
	for _, port := range strings.Split(ports, ",") {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 || strconv.FormatUint(n, 10) != port {
			return ""
		}
		if first == "" {
			first = port
		}
		standard = standard || n == 22
	}
	if standard {
		return "ssh"
	}
	return "ssh -p " + first
}

type WebsiteHandler struct {
	cronMu          sync.Mutex
	base            *BaseHandler
	service         *services.WebsiteService
	siteUsers       *repositories.SiteUserRepository
	siteUserService *services.SiteUserService
	databaseService *services.DatabaseService
	sslService      *services.SSLService
	databases       *repositories.DatabaseConnectionRepository
	sslRepo         *repositories.SSLCertificateRepository
	settings        *services.SettingsService
	nginxSites      *repositories.NginxSiteRepository
	cronJobs        *repositories.CronJobRepository
	varnish         *repositories.VarnishConfigRepository
	ipBlocks        *repositories.IPBlockRepository
	botBlocks       *repositories.BotBlockRepository
	basicAuths      *repositories.BasicAuthRepository
	cloudflareCfgs  *repositories.CloudflareConfigRepository
	ftpUsers        *repositories.FTPUserRepository
	appService      *services.AppService
	cronService     *services.CronService
	ftpService      *services.FTPService
	varnishService  *services.VarnishService
	platform        platform.Adapter
	ops             *services.PlatformOpsService
}

type websiteFormInput struct {
	Website      services.WebsiteInput
	SiteUsername string
	SitePassword string
}

func NewWebsiteHandler(
	cfg *config.Config,
	sessions *middleware.SessionManager,
	service *services.WebsiteService,
	siteUsers *repositories.SiteUserRepository,
	siteUserService *services.SiteUserService,
	databaseService *services.DatabaseService,
	sslService *services.SSLService,
	databases *repositories.DatabaseConnectionRepository,
	sslRepo *repositories.SSLCertificateRepository,
	settings *services.SettingsService,
	nginxSites *repositories.NginxSiteRepository,
	cronJobs *repositories.CronJobRepository,
	varnish *repositories.VarnishConfigRepository,
	ipBlocks *repositories.IPBlockRepository,
	botBlocks *repositories.BotBlockRepository,
	basicAuths *repositories.BasicAuthRepository,
	cloudflareCfgs *repositories.CloudflareConfigRepository,
	ftpUsers *repositories.FTPUserRepository,
	appService *services.AppService,
	cronService *services.CronService,
	ftpService *services.FTPService,
	varnishService *services.VarnishService,
	platformAdapter platform.Adapter,
	ops *services.PlatformOpsService,
) *WebsiteHandler {
	return &WebsiteHandler{
		base:            &BaseHandler{Config: cfg, Sessions: sessions},
		service:         service,
		siteUsers:       siteUsers,
		siteUserService: siteUserService,
		databaseService: databaseService,
		sslService:      sslService,
		databases:       databases,
		sslRepo:         sslRepo,
		settings:        settings,
		nginxSites:      nginxSites,
		cronJobs:        cronJobs,
		varnish:         varnish,
		ipBlocks:        ipBlocks,
		botBlocks:       botBlocks,
		basicAuths:      basicAuths,
		cloudflareCfgs:  cloudflareCfgs,
		ftpUsers:        ftpUsers,
		appService:      appService,
		cronService:     cronService,
		ftpService:      ftpService,
		varnishService:  varnishService,
		platform:        platformAdapter,
		ops:             ops,
	}
}

func (h *WebsiteHandler) Create(c *fiber.Ctx) error {
	form, err := h.payload(c, nil)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/platforms/new")
	}
	websiteInput := form.Website
	if authUserRole(c) != "admin" {
		websiteInput.CustomDirectives = ""
	}
	if err := h.validatePHPFPMSelection(&websiteInput); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/platforms/new")
	}
	createdSiteUserID, generatedPassword, err := h.ensureSiteUser(c.Context(), &websiteInput, form, currentUserID(c), c.IP())
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/platforms/new")
	}
	site, err := h.service.Create(c.Context(), websiteInput, currentUserID(c), c.IP())
	if err != nil {
		if createdSiteUserID != 0 {
			if cleanup := h.siteUserService.Delete(c.Context(), createdSiteUserID, currentUserID(c), c.IP()); cleanup != nil {
				err = accountCleanupFailure()
			}
		}
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/platforms/new")
	}
	if generatedPassword != "" {
		h.base.Sessions.Credential(c, "Platform created", generatedPassword)
	} else {
		h.base.Sessions.Success(c, "Platform created")
	}
	if err := h.createDatabaseFromScopedForm(c, site.Name, site.ID); err != nil {
		h.base.Sessions.Warning(c, "Platform created, but database setup failed. Open Databases to check the connection before retrying.")
	}
	return c.Redirect(platformURL("website", site.ID))
}

func (h *WebsiteHandler) Show(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	return h.ShowByID(c, id)
}

func (h *WebsiteHandler) ShowByID(c *fiber.Ctx, id uint) error {
	item, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "website not found")
	}
	dbItems, dbItemsErr := h.databases.ForWebsite(id)
	sslItems, sslItemsErr := h.sslRepo.List()

	// Vhost config content
	vhostContent := ""
	if h.base.Config.App.Separated {
		if data, err := os.ReadFile(fmt.Sprintf("/etc/nginx/sites-enabled/dcp-%d.conf", id)); err == nil {
			vhostContent = string(data)
		}
	} else if nginxCfg, err := h.nginxSites.FindByWebsite(id); err == nil && nginxCfg.ConfigPath != "" {
		if data, err := os.ReadFile(nginxCfg.ConfigPath); err == nil {
			vhostContent = string(data)
		}
	}

	cronJobs, cronJobsErr := h.cronJobs.ListByWebsite(id)
	varnishCfg, varnishCfgErr := h.varnish.FindByWebsite(id)
	ipBlocks, err := h.ipBlocks.ListByWebsite(id)
	if err != nil {
		return fiber.NewError(500, "Cannot load site IP rules")
	}
	access, err := repositories.SiteIPAccess(ipBlocks)
	if err != nil {
		return fiber.NewError(500, "Cannot read site IP rules")
	}
	clientIP := ""
	// A tunnel or an upstream proxy can report a shared address instead
	// of the visitor. Do not offer that address as a one-click exemption.
	if addr := net.ParseIP(c.IP()); addr != nil && addr.IsGlobalUnicast() && !panelIPMatchesList(addr.String(), strings.Join(webpolicy.CloudflareIPs(), "\n")) {
		clientIP = addr.String()
	}
	botBlocks, botBlocksErr := h.botBlocks.ListByWebsite(id)
	basicAuth, basicAuthErr := h.basicAuths.FindByWebsite(id)
	cloudflareCfg, cloudflareCfgErr := h.cloudflareCfgs.FindByWebsite(id)
	ftpUsers, ftpUsersErr := h.ftpUsers.ListByWebsite(id)

	// Collect all SSH users: primary (from Website.SiteUser) + additional (from SiteUser.WebsiteID)
	var sshUsers []models.SiteUser
	primarySSHUserID := uint(0)
	if item.SiteUser != nil {
		sshUsers = append(sshUsers, *item.SiteUser)
		primarySSHUserID = item.SiteUser.ID
	}
	additionalSSH, additionalSSHErr := h.siteUsers.ListByWebsite(id)
	for _, u := range additionalSSH {
		if u.ID != primarySSHUserID {
			sshUsers = append(sshUsers, u)
		}
	}

	phpVersions := h.phpVersions()
	goVersions := h.runtimeVersions("go")
	pythonVersions := h.runtimeVersions("python")
	nodeVersions := h.runtimeVersions("node")

	scopedDB := websiteDBItems(item, dbItems)
	redisItems, redisItemsErr := h.databaseService.RedisForWebsite(id)
	scopedRedis := websiteRedisItems(item, redisItems)

	phpCfg := services.ParsePhpSettings(item.PhpSettings)

	var linkedApp *models.GoApp
	var linkedAppStatus *services.AppStatus
	var runtimeErr error
	linkedRuntimeVersion := ""
	linkedAppWorkingDirectory := ""
	var linkedRuntimeHealth services.RuntimeInspection
	var phpRuntimeHealth services.RuntimeInspection
	if item.Type == "proxy" {
		linkedApp = websiteRuntimeApp(item)
		if linkedApp != nil {
			linkedAppWorkingDirectory = linkedRuntimeWorkingDirectoryDisplay(item, linkedApp.WorkingDirectory)
			linkedAppStatus, runtimeErr = h.appService.Status(c.Context(), linkedApp.ID)
			if linkedAppStatus != nil && linkedAppStatus.App != nil {
				linkedRuntimeVersion = envVarValue(linkedAppStatus.App.EnvVars, "RUNTIME_VERSION")
				if !h.base.Config.App.Separated {
					linkedRuntimeHealth = h.appService.RuntimeInspection(linkedAppStatus.App)
				}
			}
		}
	} else if item.Type == "php" {
		phpRuntimeHealth = h.service.RuntimeInspection(item)
	}
	primaryDomain := primaryWebsiteDomain(item.Domains)
	scopedSSL := websiteSSLItems(item, sslItems)
	serverAddress := displayServerAddress(h.base.Config, c.Hostname())
	sshCommand := ""
	sshCommands := accountSSHCommands(c.Context(), h.base.Config.App.Separated, serverAddress, sshUsers)
	if item.SiteUser != nil {
		sshCommand = sshCommands[item.SiteUser.Username]
	}
	runtimeSetupRuntime := lockedWebsiteRuntime(item)
	opsView := services.PlatformOpsView{}
	if h.ops != nil {
		opsView = h.ops.View(c.Context(), id)
	}

	cacheReady := false
	cacheStatus := "Service status unverified"
	if h.base.Config.App.Separated && h.platform != nil {
		ctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
		status, err := h.platform.Services().Status(ctx, "varnish")
		cancel()
		if err == nil {
			switch {
			case status.Active:
				cacheReady = true
				cacheStatus = "Service active"
			case status.LoadState == "not-found":
				cacheStatus = "Varnish is not installed"
			case status.ActiveState == "inactive" || status.ActiveState == "failed":
				cacheStatus = "Service stopped. You can disable the policy. Start Varnish to enable or purge."
			}
		}
	}
	var runtimeInfo *hostops.RuntimeInfo
	if h.base.Config.App.Separated && (linkedApp != nil || len(item.Domains) > 1) {
		runtimeInfo = h.service.ManagedRuntimeInfo(c.Context(), item)
		if linkedAppStatus != nil {
			linkedRuntimeHealth = h.appService.RuntimeInspection(linkedAppStatus.App, runtimeInfo)
		}
	}
	var failure, retry *time.Time
	var coverage []struct{ Domain, Status string }
	for _, cert := range scopedSSL {
		if cert.Domain == primaryDomain && cert.Status == "active" && cert.AutoRenew && cert.Issuer == "Let's Encrypt" {
			failure = h.sslRepo.LastRenewFailure(cert)
			if failure != nil {
				next := failure.Add(time.Hour)
				retry = &next
			}
		}
	}
	for _, d := range item.Domains {
		state := "No certificate"
		if runtimeInfo != nil || len(scopedSSL) > 0 {
			state = "Unverified"
			if runtimeInfo != nil {
				if !runtimeInfo.TLS {
					state = "No certificate"
				} else if slices.Contains(runtimeInfo.PendingTLS, d.Domain) {
					state = "Pending issuance"
				} else if slices.Contains(runtimeInfo.TLSNames, d.Domain) {
					state = "Covered"
				}
			}
		}
		coverage = append(coverage, struct{ Domain, Status string }{d.Domain, state})
	}
	var launchEntry, workSubdir string
	var variableNames []string
	if linkedApp != nil {
		workSubdir = rootPathSuffix(linkedAppWorkingDirectory)
		launchEntry = linkedApp.EntryPoint
		if linkedApp.Runtime == "go" || linkedApp.Runtime == "binary" {
			launchEntry = linkedApp.BinaryPath
		}
		launchEntry = strings.TrimPrefix(launchEntry, linkedAppWorkingDirectory+"/")
		if linkedAppStatus != nil && linkedAppStatus.App != nil {
			for _, v := range linkedAppStatus.App.EnvVars {
				if v.Key != "HOST" && v.Key != "PORT" && v.Key != "RUNTIME_VERSION" {
					variableNames = append(variableNames, v.Key)
				}
			}
			slices.Sort(variableNames)
		}
	}
	publicRoot, suffix := item.RootPath, rootPathSuffix(item.RootPath)
	cacheOn := h.base.Config.App.Separated && varnishCfg != nil && varnishCfg.Enabled
	// Surface known blockers from the loaded records. Retirement still checks
	// dependencies in its transaction and verifies the host before deletion.
	optionalFailed := func(e error) bool { return e != nil && !errors.Is(e, gorm.ErrRecordNotFound) }
	unavailable := map[string]bool{
		"databases": dbItemsErr != nil || redisItemsErr != nil, "ssl": sslItemsErr != nil, "ssh": ftpUsersErr != nil || additionalSSHErr != nil,
		"cron-jobs": cronJobsErr != nil, "varnish": optionalFailed(varnishCfgErr),
		"security": botBlocksErr != nil || optionalFailed(basicAuthErr) || optionalFailed(cloudflareCfgErr),
		"runtime":  runtimeErr != nil, "operations": opsView.Unavailable,
	}
	var blockers []struct{ Label, Tab string }
	ownerUnavailable := false
	if h.base.Config.App.Separated {
		suffix = item.PublicSubpath
		publicRoot = filepath.Join(item.RootPath, suffix)
		owner := item.SiteUser
		ownerUnavailable = owner == nil || !owner.IsActive || owner.UID == nil || owner.GID == nil
		block := func(when bool, label, tab string) {
			if when {
				blockers = append(blockers, struct{ Label, Tab string }{label, tab})
			}
		}
		for _, tab := range []string{"databases", "ssh", "cron-jobs", "varnish", "operations"} {
			block(unavailable[tab], "Reload unavailable "+tab+" data", tab)
		}
		block(ownerUnavailable, "Review site owner", "ssh")
		block(cacheOn, "Disable Varnish", "varnish")
		block(slices.ContainsFunc(dbItems, func(db models.DatabaseConnection) bool {
			return db.WebsiteID != nil && *db.WebsiteID == id
		}), "Remove databases", "databases")
		block(slices.ContainsFunc(redisItems, func(db models.RedisConnection) bool {
			return db.WebsiteID != nil && *db.WebsiteID == id
		}), "Remove Redis connections", "databases")
		block(len(cronJobs) > 0, "Remove cron jobs", "cron-jobs")
		block(len(ftpUsers) > 0, "Remove FTP users", "ftp")
		block(slices.ContainsFunc(sshUsers, func(u models.SiteUser) bool {
			return u.ID != primarySSHUserID
		}), "Remove extra SSH accounts", "ssh")
	}
	return h.base.Render(c, "platforms_show", fiber.Map{
		"Title":        item.Name,
		"PlatformKind": "website",
		"Unavailable":  unavailable, "LoadReference": middleware.Reference(c),
		"PrimaryDomain": primaryDomain,
		"DomainScheme":  domainSchemeFor(primaryDomain, scopedSSL),
		"ServerAddress": serverAddress,
		"SSHCommand":    sshCommand, "SSHCommands": sshCommands,
		"Item": item, "DockerRole": authUserRole(c),
		"PhpCfg":               phpCfg,
		"PHPLimits":            phpLimitFields(phpCfg),
		"PHPVersionAvailable":  slices.Contains(phpVersions, item.PHPVersion),
		"ManagedRuntimeInfo":   runtimeInfo,
		"RuntimeStopped":       h.base.Config.App.Separated && linkedApp != nil && (linkedAppStatus == nil || !linkedAppStatus.Service.Active),
		"LinkedApp":            linkedApp,
		"LinkedAppStatus":      linkedAppStatus,
		"LinkedRuntimeVersion": linkedRuntimeVersion,
		"LinkedAppWorkingDir":  linkedAppWorkingDirectory, "LaunchEntry": launchEntry, "WorkSubdir": workSubdir, "VariableNames": strings.Join(variableNames, ", "),
		"LinkedRuntimeHealth": linkedRuntimeHealth,
		"PHPRuntimeHealth":    phpRuntimeHealth,
		"GoVersions":          goVersions,
		"NodeVersions":        nodeVersions,
		"PythonVersions":      pythonVersions,
		"MariaDBItems":        filterDBByEngine(scopedDB, "mariadb"),
		"PostgresItems":       filterDBByEngine(scopedDB, "postgres"),
		"RedisItems":          scopedRedis,
		"SSLItems":            scopedSSL, "CertificateCoverage": coverage, "RenewFailed": failure, "RenewRetry": retry,
		"localDatabase": services.LocalDatabaseHost,
		"DBTools":       databaseToolVisibility(c, h.settings),
		"AdminerURL":    h.databaseService.AdminerURL(),
		"ProxySite":     item.UsesRuntimeProxy(),
		"ManagedVhost":  h.base.Config.App.Separated,
		"VhostContent":  vhostContent,
		"CronJobs":      cronJobs,
		"CacheStatus":   cacheStatus, "CacheReady": cacheReady,
		"CacheOn":              cacheOn,
		"OwnerUnavailable":     ownerUnavailable,
		"DeletionBlocks":       blockers,
		"CacheBlocked":         h.base.Config.App.Separated && (!cacheReady || !item.Enabled || len(ipBlocks)+len(botBlocks) > 0 || basicAuth != nil && basicAuth.Enabled),
		"VarnishCfg":           varnishCfg,
		"IPBlocks":             ipBlocks,
		"SiteIPMode":           access.Mode(),
		"SiteIPList":           strings.Join(access.IPs, "\n"),
		"SiteIPRevision":       access.Revision(),
		"SiteClientIP":         clientIP,
		"BotBlocks":            botBlocks,
		"BasicAuth":            basicAuth,
		"CloudflareConfig":     cloudflareCfg,
		"FTPUsers":             ftpUsers,
		"PHPVersions":          phpVersions,
		"DefaultHomeDir":       platformHomeFromRoot(item.RootPath),
		"FileManagerRoot":      platformHomeFromRoot(item.RootPath),
		"RootPathBase":         filepath.Join(platformHomeFromRoot(item.RootPath), "htdocs"),
		"RootPathSuffix":       suffix,
		"PublicRoot":           publicRoot,
		"SSHUsers":             sshUsers,
		"PrimarySSHUserID":     primarySSHUserID,
		"RuntimeSetupRuntime":  runtimeSetupRuntime,
		"PlatformVersions":     map[string][]string{"go": goVersions, "node": nodeVersions, "python": pythonVersions}[runtimeSetupRuntime],
		"RuntimeSetupLabel":    runtimeDisplayLabel(runtimeSetupRuntime),
		"PlatformVersionLabel": strings.TrimPrefix(item.ShellRuntimeVersion, runtimeSetupRuntime),
		"RuntimeSetupLocked":   runtimeSetupRuntime != "",
		"Ops":                  opsView,
		"AliasDomains":         item.Domains, "AliasBase": fmt.Sprintf("/websites/%d/manage/domain", id),
		"ManagedRestore": h.base.Config.App.Separated,
		"OpsActionBase":  platformURL("website", id) + "/manage/ops",
		"IsAdmin":        authUserRole(c) == "admin",
	})
}

func (h *WebsiteHandler) Update(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	current, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "website not found")
	}
	destination := platformURL("website", id)
	if submittedField(c, "maintenance_bypass_ips") || submittedField(c, "maintenance_message") {
		destination = platformURLWithTab("website", id, "security")
	}
	if h.base.Config.App.Separated {
		root := strings.TrimSpace(c.FormValue("root_path"))
		if root != "" && root != current.RootPath || current.ManagedDomain() == "" {
			h.base.Sessions.SetFlash(c, "Keep the managed document root and domain")
			return c.Redirect(destination)
		}
		for _, key := range []string{"domains", "application_domain", "primary_domain"} {
			domains := utils.SplitLinesComma(c.FormValue(key))
			if key == "domains" && len(domains) > 1 {
				expected := domainsFromWebsite(current.Domains)
				slices.Sort(expected)
				slices.Sort(domains)
				if slices.Equal(expected, domains) {
					continue
				}
			}
			if len(domains) > 1 || len(domains) == 1 && !strings.EqualFold(domains[0], current.ManagedDomain()) {
				h.base.Sessions.SetFlash(c, "Keep the managed domain")
				return c.Redirect(destination)
			}
		}
	}
	form, err := h.payload(c, current)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(destination)
	}
	if authUserRole(c) != "admin" {
		form.Website.CustomDirectives = current.CustomDirectives
	}
	if err := h.validatePHPFPMSelection(&form.Website); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(destination)
	}
	if err := h.service.Update(c.Context(), id, form.Website, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(destination)
	}
	h.base.Sessions.Success(c, "Platform updated")
	return c.Redirect(destination)
}

func (h *WebsiteHandler) Delete(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if h.base.Config.App.Separated {
		return h.base.deleteManaged(c, id, h.service, h.ops)
	}
	if err := h.service.Delete(c.Context(), id, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	}
	return c.Redirect("/platforms")
}

func (h *WebsiteHandler) Toggle(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	enabled := boolFromForm(c, "enabled")
	if err := h.service.ToggleEnabled(c.Context(), id, enabled, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else if enabled {
		h.base.Sessions.Success(c, "Maintenance mode disabled")
	} else {
		h.base.Sessions.Success(c, "Maintenance mode enabled")
	}
	return c.Redirect(platformURL("website", id))
}

func (h *WebsiteHandler) ManageOpsHealth(c *fiber.Ctx) error {
	kind, id, err := h.platformKindIDFromRef(c)
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if h.ops == nil {
		return fiber.ErrInternalServerError
	}
	check, err := h.ops.CheckHealth(c.Context(), id, currentUserID(c), c.IP())
	if err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, "Health check completed: "+check.Status)
	}
	return c.Redirect(platformURLWithTab(kind, id, "operations"))
}

func (h *WebsiteHandler) ManageOpsSaveDeployConfig(c *fiber.Ctx) error {
	kind, id, err := h.platformKindIDFromRef(c)
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if boolFromForm(c, "key_only") {
		err := h.ops.ChangeDeployKey(id, c.FormValue("deploy_key_action"), c.FormValue("deploy_key_private"), c.FormValue("replace_public"), currentUserID(c), c.IP())
		message := "Deploy key saved. Register the public key with your Git provider."
		if err != nil {
			h.base.Sessions.Failure(c, err)
		} else {
			h.base.Sessions.Success(c, message)
		}
		return c.Redirect(platformURLWithTab(kind, id, "git-deploy"))
	}
	in := services.PlatformDeployInput{
		RepoURL:            strings.TrimSpace(c.FormValue("repo_url")),
		Branch:             strings.TrimSpace(c.FormValue("branch")),
		WorkDir:            strings.TrimSpace(c.FormValue("work_dir")),
		DeployCommand:      c.FormValue("deploy_command"),
		BuildPreset:        strings.TrimSpace(c.FormValue("build_preset")),
		BuildSubdir:        strings.TrimSpace(c.FormValue("build_subdir")),
		DeployKeyPrivate:   c.FormValue("deploy_key_private"),
		GenerateDeployKey:  strings.TrimSpace(c.FormValue("deploy_key_action")) == "generate",
		RestartAfterDeploy: boolFromForm(c, "restart_after_deploy"),
	}
	deploy := strings.TrimSpace(c.FormValue("deploy_config_action")) == "save_deploy"
	async := deploy && prefersJob(c)
	if err := h.ops.SaveDeployConfig(c.Context(), id, in, currentUserID(c), c.IP()); err != nil {
		if async {
			return c.Status(fiber.StatusBadRequest).JSON(publicError(c, err))
		}
		h.base.Sessions.Failure(c, err)
	} else if async {
		// Read the saved config under the retained operations lock. Never pass
		// a Fiber form value or an SSH credential to the detached goroutine.
		return submitJob(c, "git.deploy", func(ctx context.Context, t backgroundTask) error {
			_, e := h.ops.Deploy(ctx, id, "", t.actor, t.ip)
			return e
		})
	} else if deploy {
		result, err := h.ops.Deploy(c.Context(), id, strings.TrimSpace(c.FormValue("branch")), currentUserID(c), c.IP())
		if err != nil {
			h.base.Sessions.SetFlash(c, "Deployment failed. Check the deployment log and verify the repository, branch and deploy key.")
		} else {
			h.base.Sessions.Success(c, "Deploy configuration saved and deployed: "+result.Status)
		}
	} else if in.GenerateDeployKey {
		h.base.Sessions.Success(c, "Deploy key generated. Copy the public key into GitHub Deploy keys.")
	} else {
		h.base.Sessions.Success(c, "Deploy configuration saved")
	}
	return c.Redirect(platformURLWithTab(kind, id, "git-deploy"))
}

func (h *WebsiteHandler) ManageOpsDeploy(c *fiber.Ctx) error {
	kind, id, err := h.platformKindIDFromRef(c)
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if prefersJob(c) {
		branch := strings.Clone(strings.TrimSpace(c.FormValue("branch")))
		return submitJob(c, "git.deploy", func(ctx context.Context, t backgroundTask) error {
			_, e := h.ops.Deploy(ctx, id, branch, t.actor, t.ip)
			return e
		})
	}
	result, err := h.ops.Deploy(c.Context(), id, strings.TrimSpace(c.FormValue("branch")), currentUserID(c), c.IP())
	if err != nil {
		h.base.Sessions.SetFlash(c, "Deployment failed. Check the deployment log and verify the repository, branch and deploy key.")
	} else {
		h.base.Sessions.Success(c, "Deploy completed: "+result.Status)
	}
	return c.Redirect(platformURLWithTab(kind, id, "git-deploy"))
}

func deployFlashOutput(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	out := make([]string, 0, 3)
	for i := len(lines) - 1; i >= 0 && len(out) < 3; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" || strings.HasPrefix(line, "$ git ") {
			continue
		}
		out = append(out, line)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	message := strings.Join(out, " ")
	if message == "" {
		message = strings.TrimSpace(output)
	}
	if len(message) > 500 {
		message = message[:500] + "..."
	}
	return message
}

func (h *WebsiteHandler) ManageOpsRuntimeRestart(c *fiber.Ctx) error {
	kind, id, err := h.platformKindIDFromRef(c)
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if err := h.ops.RestartRuntime(c.Context(), id, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, "Runtime restarted")
	}
	return c.Redirect(platformURLWithTab(kind, id, "git-deploy"))
}

func (h *WebsiteHandler) ManageOpsBackup(c *fiber.Ctx) error {
	kind, id, err := h.platformKindIDFromRef(c)
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	mode := "manual"
	switch c.FormValue("scope") {
	case "files":
		if !h.base.Config.App.Separated {
			return fiber.ErrBadRequest
		}
		mode = "files"
	case "", "all":
	default:
		return fiber.ErrBadRequest
	}
	if prefersJob(c) {
		return submitJob(c, "site.backup", func(ctx context.Context, t backgroundTask) error {
			jobs.Stage(ctx, "creating archive")
			_, e := h.ops.CreateBackup(ctx, id, mode, t.actor, t.ip)
			return e
		})
	}
	backup, err := h.ops.CreateBackup(c.Context(), id, mode, currentUserID(c), c.IP())
	if err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, fmt.Sprintf("Backup completed: %s", filepath.Base(backup.FilePath)))
	}
	return c.Redirect(platformURLWithTab(kind, id, "backups"))
}

func (h *WebsiteHandler) ManageOpsRestore(c *fiber.Ctx) error {
	kind, id, err := h.platformKindIDFromRef(c)
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	backupID, err := repositories.ParseID(c.FormValue("backup_id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	restore := h.ops.RestoreBackup
	scope := strings.Clone(c.FormValue("scope"))
	switch scope {
	case "data", "full":
		if !h.base.Config.App.Separated || c.FormValue("confirm_data") != "replace" {
			return fiber.NewError(400, "Confirm replacement of platform data before restoring")
		}
		restore = func(ctx context.Context, siteID, backupID uint, actor *uint, ip string) error {
			return h.ops.RestoreData(ctx, siteID, backupID, actor, ip, scope)
		}
	case "files":
		restore = h.ops.RestoreFiles
	case "":
	default:
		return fiber.NewError(400, "Unknown restore scope")
	}
	if prefersJob(c) {
		return submitJob(c, "site.restore", func(ctx context.Context, t backgroundTask) error {
			return restore(ctx, id, backupID, t.actor, t.ip)
		})
	}
	if err := restore(c.Context(), id, backupID, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		if scope == "data" {
			h.base.Sessions.Success(c, "Platform data restored. Files were left unchanged.")
		} else if scope == "full" {
			h.base.Sessions.Success(c, "Files and platform data restored. Verify the app before resuming writes.")
		} else if h.base.Config.App.Separated {
			h.base.Sessions.Success(c, "Files restored. Database and Redis data were left unchanged.")
		} else {
			h.base.Sessions.Success(c, "Backup restored and platform repaired")
		}
	}
	return c.Redirect(platformURLWithTab(kind, id, "backups"))
}

func (h *WebsiteHandler) ManageOpsRepair(c *fiber.Ctx) error {
	kind, id, err := h.platformKindIDFromRef(c)
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if err := h.ops.RepairPlatform(c.Context(), id, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, "Platform repair completed")
	}
	return c.Redirect(platformURLWithTab(kind, id, "repair"))
}

func (h *WebsiteHandler) platformKindIDFromRef(c *fiber.Ctx) (string, uint, error) {
	ref := strings.TrimSpace(c.Params("ref"))
	if ref != "" {
		kind, id, err := utils.DecodePlatformRef(ref)
		if err == nil && id > 0 {
			return kind, id, nil
		}
		if n, err := strconv.ParseUint(ref, 10, 64); err == nil && n > 0 {
			return "website", uint(n), nil
		}
		return "", 0, fmt.Errorf("invalid platform reference")
	}
	id, err := repositories.ParseID(c.Params("id"))
	return "website", id, err
}

func (h *WebsiteHandler) ManageCreateDatabase(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	site, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "website not found")
	}
	host, port, err := managedDatabaseTarget(strings.TrimSpace(c.FormValue("engine")))
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", id, "databases"))
	}
	in := services.DBConnectionInput{
		Label:       strings.TrimSpace(c.FormValue("label")),
		Engine:      strings.TrimSpace(c.FormValue("engine")),
		Host:        host,
		Port:        port,
		Database:    strings.TrimSpace(c.FormValue("database")),
		Username:    strings.TrimSpace(c.FormValue("username")),
		Password:    c.FormValue("password"),
		Environment: strings.TrimSpace(c.FormValue("environment")),
		WebsiteID:   &id,
	}
	if in.Label == "" {
		in.Label = site.Name + "-db"
	}
	if in.Environment == "" {
		in.Environment = "production"
	}
	if err := h.databaseService.CreateDatabase(in, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, "Database connection saved")
	}
	return c.Redirect(platformURLWithTab("website", id, "databases"))
}

func (h *WebsiteHandler) createDatabaseFromScopedForm(c *fiber.Ctx, fallbackLabel string, websiteID uint) error {
	database := strings.TrimSpace(c.FormValue("db_database"))
	if database == "" {
		return nil
	}
	wid := websiteID
	host, port, err := managedDatabaseTarget(strings.TrimSpace(c.FormValue("db_engine")))
	if err != nil {
		return err
	}
	in := services.DBConnectionInput{
		Label:       strings.TrimSpace(c.FormValue("db_label")),
		Engine:      strings.TrimSpace(c.FormValue("db_engine")),
		Host:        host,
		Port:        port,
		Database:    database,
		Username:    strings.TrimSpace(c.FormValue("db_username")),
		Password:    c.FormValue("db_password"),
		Environment: strings.TrimSpace(c.FormValue("db_environment")),
		WebsiteID:   &wid,
	}
	if in.Label == "" {
		in.Label = fallbackLabel + "-db"
	}
	if in.Engine == "" {
		in.Engine = "mariadb"
	}
	if in.Environment == "" {
		in.Environment = "production"
	}
	if strings.TrimSpace(in.Username) == "" || strings.TrimSpace(in.Password) == "" {
		return fmt.Errorf("db username and password are required when database name is set")
	}
	return h.databaseService.CreateDatabase(in, currentUserID(c), c.IP())
}

func accountCleanupFailure() feedback.Notice {
	return feedback.Failure("ACCOUNT_CLEANUP", "Platform creation failed and account cleanup was incomplete.", "Check the site account before reusing this username.")
}

func (h *WebsiteHandler) refreshed(c *fiber.Ctx, id uint, title string) {
	if err := h.service.RefreshConfig(c.Context(), id); err != nil {
		h.base.Sessions.Warning(c, title+". The site configuration could not refresh. Check the active configuration before retrying.")
		return
	}
	h.base.Sessions.Success(c, title)
}

func (h *WebsiteHandler) ManageCreateSiteUser(c *fiber.Ctx) error {
	if h.base.Config.App.Separated {
		return h.base.manageSSH(c, h.service, h.siteUserService, h.appService, "website", "ssh-create")
	}
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	site, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "website not found")
	}
	root := strings.TrimSpace(site.RootPath)
	if root == "" {
		root = strings.TrimSuffix(h.base.Config.Paths.DefaultSiteRoot, "/") + "/" + site.Name
	}
	platformHome := platformHomeFromRoot(root)
	item, generatedPassword, err := h.siteUserService.Create(c.Context(), services.SiteUserInput{
		Username:      strings.TrimSpace(c.FormValue("username")),
		HomeDirectory: platformHome,
		AllowedRoot:   platformHome,
		Password:      c.FormValue("password"),
		SSHEnabled:    true,
		WebsiteID:     &id,
	}, currentUserID(c), c.IP())
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", id, "ssh"))
	}
	_ = item
	refreshErr := h.service.RefreshConfig(c.Context(), id)
	if strings.TrimSpace(c.FormValue("password")) == "" {
		h.base.Sessions.Credential(c, "SSH user created", generatedPassword)
	} else {
		h.base.Sessions.Success(c, "SSH user created")
	}
	if refreshErr != nil {
		h.base.Sessions.Warning(c, "SSH user created. Check the active site configuration because refresh failed.")
	}
	return c.Redirect(platformURLWithTab("website", id, "ssh"))
}

func (h *WebsiteHandler) ManageResetSiteUserPassword(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	site, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "website not found")
	}
	if site.SiteUserID == nil {
		h.base.Sessions.SetFlash(c, "No site user to update")
		return c.Redirect(platformURLWithTab("website", id, "settings"))
	}
	password := c.FormValue("password")
	generated, err := h.siteUserService.ResetPassword(c.Context(), *site.SiteUserID, password, currentUserID(c), c.IP())
	if err != nil {
		h.base.Sessions.Failure(c, err)
	} else if strings.TrimSpace(password) == "" {
		h.base.Sessions.Credential(c, "Password reset", generated)
	} else {
		h.base.Sessions.Success(c, "Password updated")
	}
	return c.Redirect(platformURLWithTab("website", id, "settings"))
}

func (h *WebsiteHandler) ManageResetSiteUserPasswordByUID(c *fiber.Ctx) error {
	if h.base.Config.App.Separated {
		return h.base.manageSSH(c, h.service, h.siteUserService, h.appService, "website", "ssh-password")
	}
	id, _ := repositories.ParseID(c.Params("id"))
	uid, err := repositories.ParseID(c.Params("uid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	site, err := h.service.Find(id)
	if err != nil || id == 0 || uid == 0 {
		return fiber.ErrNotFound
	}
	if site.SiteUserID == nil || *site.SiteUserID != uid {
		account, err := h.siteUserService.Find(uid)
		if err != nil || account.WebsiteID == nil || *account.WebsiteID != id {
			return fiber.ErrNotFound
		}
	}
	password := c.FormValue("password")
	generated, err := h.siteUserService.ResetPassword(c.Context(), uid, password, currentUserID(c), c.IP())
	if err != nil {
		h.base.Sessions.Failure(c, err)
	} else if strings.TrimSpace(password) == "" {
		h.base.Sessions.Credential(c, "Password reset", generated)
	} else {
		h.base.Sessions.Success(c, "Password updated")
	}
	return c.Redirect(platformURLWithTab("website", id, "ssh"))
}

func (h *WebsiteHandler) ManageResetFTPPassword(c *fiber.Ctx) error {
	id, _ := repositories.ParseID(c.Params("id"))
	fid, err := repositories.ParseID(c.Params("fid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if h.base.Config.App.Separated {
		item, err := h.ftpUsers.Find(fid)
		if err != nil || item.WebsiteID != id {
			return fiber.NewError(404, "FTP user not found")
		}
	}

	password := c.FormValue("password")
	if h.ftpService != nil {
		generated, resetErr := h.ftpService.ResetPassword(c.Context(), fid, password, currentUserID(c), c.IP())
		if resetErr != nil {
			h.base.Sessions.Failure(c, resetErr)
		} else if strings.TrimSpace(password) == "" {
			h.base.Sessions.Credential(c, "FTP password reset", generated)
		} else {
			h.base.Sessions.Success(c, "FTP password updated")
		}
	} else {
		h.base.Sessions.SetFlash(c, "FTP service not available")
	}
	return c.Redirect(platformURLWithTab("website", id, "ftp"))
}

func (h *WebsiteHandler) ManageDeleteSiteUser(c *fiber.Ctx) error {
	if h.base.Config.App.Separated {
		return h.base.manageSSH(c, h.service, h.siteUserService, h.appService, "website", "ssh-delete")
	}
	id, _ := repositories.ParseID(c.Params("id"))
	uid, err := repositories.ParseID(c.Params("uid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	site, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "website not found")
	}
	if site.SiteUserID != nil && *site.SiteUserID == uid {
		h.base.Sessions.SetFlash(c, "Cannot delete the primary SSH user")
		return c.Redirect(platformURLWithTab("website", id, "ssh"))
	}
	if err := h.siteUserService.Delete(c.Context(), uid, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.refreshed(c, id, "SSH user deleted")
	}
	return c.Redirect(platformURLWithTab("website", id, "ssh"))
}

func (h *WebsiteHandler) ManageAlias(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil || id == 0 {
		return fiber.ErrBadRequest
	}
	kind := "website"
	if strings.HasPrefix(strings.ToLower(c.Path()), "/apps/") {
		kind = "app"
		if _, err = h.appService.FindByWebsiteID(id); err != nil {
			return fiber.ErrNotFound
		}
	}
	var removeID uint
	if raw := c.Params("domainid"); raw != "" {
		removeID, err = repositories.ParseID(raw)
		if err != nil || removeID == 0 {
			return fiber.ErrBadRequest
		}
	}
	msg := "Alias added. HTTPS requires a certificate covering the alias."
	if removeID != 0 {
		msg = "Alias removed"
	}
	if err = h.service.ChangeAlias(c.Context(), id, removeID, c.FormValue("domain"), currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, msg)
	}
	return c.Redirect(platformURLWithTab(kind, id, "ssl"))
}

func (h *WebsiteHandler) ManageAddDomain(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	site, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "website not found")
	}
	newDomain := strings.TrimSpace(strings.ToLower(c.FormValue("domain")))
	if newDomain == "" {
		h.base.Sessions.SetFlash(c, "domain is required")
		return c.Redirect(platformURLWithTab("website", id, "ssl"))
	}
	domains := domainsFromWebsite(site.Domains)
	domains = append(domains, newDomain)
	if err := h.service.Update(c.Context(), id, services.WebsiteInput{
		Name:                 site.Name,
		RootPath:             site.RootPath,
		Type:                 site.Type,
		ShellRuntime:         site.ShellRuntime,
		ShellRuntimeVersion:  site.ShellRuntimeVersion,
		PHPVersion:           site.PHPVersion,
		ProxyTarget:          site.ProxyTarget,
		Domains:              domains,
		CustomDirectives:     site.CustomDirectives,
		MaintenanceBypassIPs: site.MaintenanceBypassIPs,
		MaintenanceMessage:   site.MaintenanceMessage,
		SiteUserID:           site.SiteUserID,
		Enabled:              site.Enabled,
	}, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, "Domain added")
	}
	return c.Redirect(platformURLWithTab("website", id, "ssl"))
}

func (h *WebsiteHandler) ManageSSLLetsEncrypt(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if h.base.Config.App.Separated {
		return h.base.siteCertificate(c, h.service, h.sslService, "website", "tls-issue", id, 0)
	}
	site, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "website not found")
	}
	if len(site.Domains) == 0 {
		h.base.Sessions.SetFlash(c, "no domains configured — add a domain first")
		return c.Redirect(platformURLWithTab("website", id, "ssl"))
	}
	for _, d := range site.Domains {
		if err := h.sslService.CreateForWebsite(c.Context(), site, d.Domain, currentUserID(c), c.IP()); err != nil {
			h.base.Sessions.SetFlash(c, friendlySSLIssueMessage(d.Domain, err))
			return c.Redirect(platformURLWithTab("website", id, "ssl"))
		}
	}
	h.refreshed(c, id, "Let's Encrypt certificate requested for all domains")
	return c.Redirect(platformURLWithTab("website", id, "ssl"))
}

func friendlySSLIssueMessage(domain string, err error) string {
	raw := strings.TrimSpace(err.Error())
	base := "Let's Encrypt failed for " + domain + "."
	switch {
	case strings.Contains(raw, "Some challenges have failed"):
		return base + " Confirm DNS points to this server and port 80 is publicly reachable. Check /var/log/letsencrypt/letsencrypt.log for full details."
	case strings.Contains(strings.ToLower(raw), "timeout"):
		return base + " The ACME request timed out. Confirm the domain resolves here and the site is reachable on port 80."
	case strings.Contains(raw, "NXDOMAIN"), strings.Contains(raw, "DNS problem"):
		return base + " DNS is not resolving correctly yet. Wait for propagation, then retry."
	default:
		if raw == "" {
			return base
		}
		return base + " Check DNS, certificate limits and the ACME logs before retrying."
	}
}

func (h *WebsiteHandler) ManageSSLImport(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if h.base.Config.App.Separated {
		return h.base.siteCertificate(c, h.service, h.sslService, "website", "tls-import", id, 0)
	}
	site, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "website not found")
	}
	domain := strings.TrimSpace(c.FormValue("domain"))
	if domain == "" && len(site.Domains) > 0 {
		domain = site.Domains[0].Domain
	}
	if domain == "" {
		h.base.Sessions.SetFlash(c, "domain is required")
		return c.Redirect(platformURLWithTab("website", id, "ssl"))
	}
	privateKey := c.FormValue("private_key")
	certificate := c.FormValue("certificate")
	bundle := c.FormValue("certificate_chain")
	if err := h.sslService.CreateImport(domain, privateKey, certificate, bundle, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.refreshed(c, id, "Certificate imported for "+domain)
	}
	return c.Redirect(platformURLWithTab("website", id, "ssl"))
}

func (h *WebsiteHandler) ManageSSLSelfSigned(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if h.base.Config.App.Separated {
		return h.base.siteCertificate(c, h.service, h.sslService, "website", "tls-self", id, 0)
	}
	site, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "website not found")
	}
	domain := ""
	if len(site.Domains) > 0 {
		domain = site.Domains[0].Domain
	}
	if domain == "" {
		domain = site.Name
	}
	if err := h.sslService.CreateSelfSigned(domain, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.refreshed(c, id, "Self-signed certificate created for "+domain)
	}
	return c.Redirect(platformURLWithTab("website", id, "ssl"))
}

// ── Redis ──

func (h *WebsiteHandler) ManageCreateRedis(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	site, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "website not found")
	}
	port, db, err := redisNumbers(c)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", id, "databases"))
	}
	in := services.RedisInput{
		Label:       strings.TrimSpace(c.FormValue("label")),
		Host:        strings.TrimSpace(c.FormValue("host")),
		Port:        port,
		Password:    c.FormValue("password"),
		DB:          db,
		Environment: strings.TrimSpace(c.FormValue("environment")),
		WebsiteID:   &id,
	}
	if in.Label == "" {
		in.Label = site.Name + "-redis"
	}
	if in.Host == "" {
		in.Host = "127.0.0.1"
	}
	if in.Environment == "" {
		in.Environment = "production"
	}
	if err := h.databaseService.CreateRedis(in, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, "Redis connection saved")
	}
	return c.Redirect(platformURLWithTab("website", id, "databases"))
}

func (h *WebsiteHandler) ManageDeleteDatabase(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	dbid, err := repositories.ParseID(c.Params("dbid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	site, item, err := h.websiteDatabaseItem(id, dbid)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", id, "databases"))
	}
	confirmation := string(c.Request().PostArgs().Peek("confirm_database"))
	if err := h.databaseService.DeleteDatabase(item.ID, confirmation, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", site.ID, "databases"))
	}
	if services.LocalDatabaseHost(item.Host) {
		h.base.Sessions.Success(c, "Database and database user deleted")
	} else {
		h.base.Sessions.Success(c, "Saved database connection removed")
	}
	return c.Redirect(platformURLWithTab("website", site.ID, "databases"))
}

func (h *WebsiteHandler) ManageUpdateDatabasePassword(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	dbid, err := repositories.ParseID(c.Params("dbid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	site, connection, err := h.websiteDatabaseItem(id, dbid)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", id, "databases"))
	}
	password := c.FormValue("password")
	if err := h.databaseService.UpdateDatabasePassword(dbid, password, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		message := "Database password updated"
		if !services.LocalDatabaseHost(connection.Host) {
			message = "Saved connection password updated. The external database is unchanged."
		}
		h.base.Sessions.Success(c, message)
	}
	return c.Redirect(platformURLWithTab("website", site.ID, "databases"))
}

func (h *WebsiteHandler) ManageAdminerDB(c *fiber.Ctx) error {
	if strings.TrimSpace(c.Params("*")) == "" && !strings.HasSuffix(c.Path(), "/") {
		raw := c.OriginalURL()
		if idx := strings.Index(raw, "?"); idx >= 0 {
			raw = raw[:idx] + "/" + raw[idx:]
		} else {
			raw += "/"
		}
		return c.Redirect(raw, fiber.StatusTemporaryRedirect)
	}
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	dbid, err := repositories.ParseID(c.Params("dbid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	_, item, err := h.websiteDatabaseItem(id, dbid)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", id, "databases"))
	}
	if !strings.EqualFold(strings.TrimSpace(item.Engine), "mariadb") {
		return fiber.ErrNotFound
	}
	defer trackDatabaseProxy(c, h.databaseService)()
	if err := h.databaseService.EnsureAdminerReady(); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", id, "databases"))
	}
	if c.Locals("database_auto_login") == true && shouldInjectAdminerLogin(c) {
		query, token, err := h.databaseService.AdminerProxyLogin(dbid)
		if err != nil {
			h.base.Sessions.Failure(c, err)
			return c.Redirect(platformURLWithTab("website", id, "databases"))
		}
		return proxyToolRequestWithHeaders(c, h.databaseService.AdminerURL(), query, http.Header{"X-Deploycp-Adminer-Token": {token}})
	}
	return proxyToolRequest(c, h.databaseService.AdminerURL(), nil)
}

func (h *WebsiteHandler) ManageOpenPostgresGUI(c *fiber.Ctx) error {
	if strings.TrimSpace(c.Params("*")) == "" && !strings.HasSuffix(c.Path(), "/") {
		raw := c.OriginalURL()
		if idx := strings.Index(raw, "?"); idx >= 0 {
			raw = raw[:idx] + "/" + raw[idx:]
		} else {
			raw += "/"
		}
		return c.Redirect(raw, fiber.StatusTemporaryRedirect)
	}
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	dbid, err := repositories.ParseID(c.Params("dbid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	_, item, err := h.websiteDatabaseItem(id, dbid)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", id, "databases"))
	}
	if !strings.EqualFold(strings.TrimSpace(item.Engine), "postgres") {
		return fiber.ErrNotFound
	}
	defer trackDatabaseProxy(c, h.databaseService)()
	if err := h.databaseService.EnsureAdminerReady(); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", id, "databases"))
	}
	if c.Locals("database_auto_login") == true && shouldInjectAdminerLogin(c) {
		query, token, err := h.databaseService.PostgresAdminerProxyLogin(item.ID)
		if err != nil {
			h.base.Sessions.Failure(c, err)
			return c.Redirect(platformURLWithTab("website", id, "databases"))
		}
		return proxyToolRequestWithHeaders(c, h.databaseService.AdminerURL(), query, http.Header{"X-Deploycp-Adminer-Token": {token}})
	}
	return proxyToolRequest(c, h.databaseService.AdminerURL(), nil)
}

func (h *WebsiteHandler) ManageRedisInfo(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	rid, err := repositories.ParseID(c.Params("rid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	_, item, err := h.websiteRedisItem(id, rid)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", id, "databases"))
	}
	info, err := h.databaseService.RedisInfo(item.ID)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", id, "databases"))
	}
	return h.base.Render(c, "redis_info", fiber.Map{
		"Title":   "Redis Diagnostics",
		"Info":    info,
		"BackURL": platformURLWithTab("website", id, "databases"),
	})
}

func (h *WebsiteHandler) ManageDeleteRedis(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	rid, err := repositories.ParseID(c.Params("rid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	site, item, err := h.websiteRedisItem(id, rid)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", id, "databases"))
	}
	if err := h.databaseService.DeleteRedis(item.ID, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", site.ID, "databases"))
	}
	if services.LocalDatabaseHost(item.Host) {
		h.base.Sessions.Success(c, "Redis instance removed")
	} else {
		h.base.Sessions.Success(c, "Saved Redis connection removed")
	}
	return c.Redirect(platformURLWithTab("website", site.ID, "databases"))
}

func (h *WebsiteHandler) ManageUpdateRedisPassword(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	rid, err := repositories.ParseID(c.Params("rid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	site, redis, err := h.websiteRedisItem(id, rid)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", id, "databases"))
	}
	password := c.FormValue("password")
	if err := h.databaseService.UpdateRedisPassword(rid, password, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		message := "Redis password updated"
		if !services.LocalDatabaseHost(redis.Host) {
			message = "Saved connection password updated. The external Redis server is unchanged."
		}
		h.base.Sessions.Success(c, message)
	}
	return c.Redirect(platformURLWithTab("website", site.ID, "databases"))
}

func (h *WebsiteHandler) ManageRenewSSL(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	cid, err := repositories.ParseID(c.Params("cid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if h.base.Config.App.Separated {
		return h.base.siteCertificate(c, h.service, h.sslService, "website", "tls-renew", id, cid)
	}
	_, cert, err := h.websiteCertificateItem(id, cid)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", id, "ssl"))
	}
	if err := h.sslService.Renew(cert.ID, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, "renewal hook executed")
	}
	return c.Redirect(platformURLWithTab("website", id, "ssl"))
}

func (h *WebsiteHandler) ManageDeleteSSL(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	cid, err := repositories.ParseID(c.Params("cid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if h.base.Config.App.Separated {
		return h.base.siteCertificate(c, h.service, h.sslService, "website", "tls-delete", id, cid)
	}
	_, cert, err := h.websiteCertificateItem(id, cid)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", id, "ssl"))
	}
	if err := h.sslService.Delete(cert.ID, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.refreshed(c, id, "Certificate deleted")
	}
	return c.Redirect(platformURLWithTab("website", id, "ssl"))
}

// ── Cron Jobs ──

// The separated scheduler publishes new files exclusively. Validate before
// replacing them and restore the prior schedule if either write fails.
func (h *WebsiteHandler) updateCron(c *fiber.Ctx, site *models.Website, old, job *models.CronJob) error {
	if h.cronService == nil {
		return h.cronJobs.UpdateForWebsite(job)
	}
	if h.base.Config.App.Separated && site.SiteUser == nil {
		return fmt.Errorf("cron requires a dedicated site account")
	}
	remove := func() error { return h.cronService.DeleteJob(c.Context(), site.ID, job.ID, currentUserID(c), c.IP()) }
	apply := func(j *models.CronJob) error {
		return h.cronService.UpsertWebsiteJob(c.Context(), site, site.SiteUser, j, currentUserID(c), c.IP())
	}
	if err := remove(); err != nil {
		return err
	}
	err := apply(job)
	if err == nil {
		if err = h.cronJobs.UpdateForWebsite(job); err == nil {
			return nil
		}
		if remove() != nil {
			return fmt.Errorf("schedule changed on the server but could not be saved. Check the server cron job before retrying")
		}
	}
	if apply(old) != nil {
		return feedback.Failure("CRON_ROLLBACK", "could not restore the previous cron job.", "Check the schedule on the server before retrying")
	}
	return err
}

func (h *WebsiteHandler) ManageCreateCronJob(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	schedule := strings.TrimSpace(c.FormValue("schedule"))
	// Browser textareas submit CRLF. Preserve multiline scripts as Unix text.
	command := strings.TrimSpace(strings.ReplaceAll(c.FormValue("command"), "\r\n", "\n"))
	if schedule == "" || command == "" {
		h.base.Sessions.SetFlash(c, "schedule and command are required")
		return c.Redirect(platformURLWithTab("website", id, "cron-jobs"))
	}
	site, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "website not found")
	}
	if !hostops.ValidCronSchedule(schedule) {
		h.base.Sessions.SetFlash(c, "Invalid cron schedule. Use five numeric fields in range or a preset such as @daily.")
		return c.Redirect(platformURLWithTab("website", id, "cron-jobs"))
	}
	if len(command) > 4096 || strings.ContainsRune(command, 0) {
		h.base.Sessions.SetFlash(c, "Use a command of at most 4096 bytes without null characters.")
		return c.Redirect(platformURLWithTab("website", id, "cron-jobs"))
	}
	h.cronMu.Lock()
	defer h.cronMu.Unlock()
	job := &models.CronJob{WebsiteID: id, Schedule: schedule, Command: command}
	if raw := c.FormValue("job_id"); raw != "" {
		cid, err := repositories.ParseID(raw)
		if err != nil || cid == 0 {
			return fiber.ErrNotFound
		}
		old, err := h.cronJobs.FindForWebsite(id, cid)
		if err != nil {
			return fiber.ErrNotFound
		}
		job.ID = cid
		if err = h.updateCron(c, site, old, job); err != nil {
			h.base.Sessions.Failure(c, err)
		} else {
			h.base.Sessions.Success(c, "Cron job updated")
		}
		return c.Redirect(platformURLWithTab("website", id, "cron-jobs"))
	}
	if err := h.cronJobs.Create(job); err != nil {
		h.base.Sessions.Failure(c, err)
	} else if h.cronService != nil {
		var siteUser *models.SiteUser
		if site.SiteUser != nil {
			siteUser = site.SiteUser
		}
		if err := h.cronService.UpsertWebsiteJob(c.Context(), site, siteUser, job, currentUserID(c), c.IP()); err != nil {
			if cleanup := h.cronJobs.Delete(job.ID); cleanup != nil {
				err = feedback.Failure("CRON_CLEANUP", "The job could not be applied and its saved record could not be removed.", "Review Cron Jobs and the server schedule before adding it again.")
			}
			h.base.Sessions.Failure(c, err)
			return c.Redirect(platformURLWithTab("website", id, "cron-jobs"))
		}
		h.base.Sessions.Success(c, "Cron job added")
	} else {
		h.base.Sessions.Success(c, "Cron job added")
	}
	return c.Redirect(platformURLWithTab("website", id, "cron-jobs"))
}

func (h *WebsiteHandler) ManageDeleteCronJob(c *fiber.Ctx) error {
	h.cronMu.Lock()
	defer h.cronMu.Unlock()
	id, _ := repositories.ParseID(c.Params("id"))
	cid, err := repositories.ParseID(c.Params("cid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if _, err := h.cronJobs.FindForWebsite(id, cid); err != nil || id == 0 || cid == 0 {
		return fiber.ErrNotFound
	}
	if h.cronService != nil {
		if err := h.cronService.DeleteJob(c.Context(), id, cid, currentUserID(c), c.IP()); err != nil {
			h.base.Sessions.Failure(c, err)
			return c.Redirect(platformURLWithTab("website", id, "cron-jobs"))
		}
	}
	if err := h.cronJobs.Delete(cid); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, "Cron job deleted")
	}
	return c.Redirect(platformURLWithTab("website", id, "cron-jobs"))
}

// ── Varnish ──

func (h *WebsiteHandler) ManageUpdateVarnish(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	enabled := boolFromForm(c, "enabled")
	lifetime, _ := strconv.Atoi(c.FormValue("cache_lifetime"))
	if enabled && (lifetime < 1 || lifetime > 31536000) {
		h.base.Sessions.SetFlash(c, "Enter a cache lifetime between 1 and 31536000 seconds.")
		return c.Redirect(platformURLWithTab("website", id, "varnish"))
	}
	if !enabled && lifetime == 0 {
		lifetime = 604800
	}
	item := &models.VarnishConfig{
		WebsiteID:      id,
		Enabled:        enabled,
		Server:         strings.TrimSpace(c.FormValue("server", "127.0.0.1:6081")),
		CacheLifetime:  lifetime,
		CacheTagPrefix: strings.TrimSpace(c.FormValue("cache_tag_prefix")),
		ExcludedParams: strings.TrimSpace(c.FormValue("excluded_params")),
		Excludes:       strings.TrimSpace(c.FormValue("excludes")),
	}
	site, findErr := h.service.Find(id)
	if findErr != nil {
		return fiber.NewError(404, "website not found")
	}
	if h.base.Config.App.Separated {
		if action := c.FormValue("cache_action"); action != "" {
			path := strings.TrimSpace(c.FormValue("purge_path"))
			if action == "purge-site" {
				path = "*"
			} else if action != "purge-path" || path == "*" {
				path = ""
			}
			msg := "Varnish purge accepted for this site and its aliases"
			if err := h.service.PurgeCache(c.Context(), site, path, currentUserID(c), c.IP()); err != nil {
				h.base.Sessions.Failure(c, err)
			} else {
				h.base.Sessions.Success(c, msg)
			}
			return c.Redirect(platformURLWithTab("website", id, "varnish"))
		}
		msg := "Varnish policy saved"
		if !item.Enabled {
			msg = "Varnish policy is off. Saved settings are unchanged."
		}
		if err := h.service.ManagedCache(c.Context(), site, item, currentUserID(c), c.IP()); err != nil {
			h.base.Sessions.Failure(c, err)
		} else {
			h.base.Sessions.Success(c, msg)
		}
		return c.Redirect(platformURLWithTab("website", id, "varnish"))
	}
	// A purge from a stale managed tab must never replace legacy settings.
	if c.FormValue("cache_action") != "" {
		return fiber.ErrBadRequest
	}
	if err := h.varnish.Upsert(item); err != nil {
		h.base.Sessions.Failure(c, err)
	} else if h.varnishService == nil || h.varnishService.ApplyWebsiteConfig(c.Context(), site, item, currentUserID(c), c.IP()) != nil {
		h.base.Sessions.Warning(c, "Settings saved, but Varnish could not apply them. Check the service and configuration before retrying.")
	} else if err := h.service.RefreshConfig(c.Context(), id); err != nil {
		h.base.Sessions.Warning(c, "Varnish settings saved, but the website configuration could not be refreshed. Check the active Nginx configuration.")
	} else {
		h.base.Sessions.Success(c, "Varnish config saved")
	}
	return c.Redirect(platformURLWithTab("website", id, "varnish"))
}

// ── Security: IP access ──
func (h *WebsiteHandler) ManageIPAccess(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	err = h.service.SetIPAccess(c.Context(), id, c.FormValue("mode"), c.FormValue("addresses"), c.FormValue("ip_revision"), currentUserID(c), c.IP())
	if err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		if c.FormValue("mode") == "allow" && !panelIPMatchesList(c.IP(), c.FormValue("addresses")) {
			h.base.Sessions.Warning(c, "Site IP access saved. Your current panel IP is outside this allowlist.")
		} else {
			h.base.Sessions.Success(c, "Site IP access saved")
		}
	}
	return c.Redirect(platformURLWithTab("website", id, "security"))
}

func (h *WebsiteHandler) ManageAddIPBlock(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	ip := strings.TrimSpace(c.FormValue("ip"))
	if ip == "" {
		h.base.Sessions.SetFlash(c, "IP address is required")
		return c.Redirect(platformURLWithTab("website", id, "security"))
	}
	if h.base.Config.App.Separated {
		if err := h.service.ManagedRule(c.Context(), id, 0, "web-ip-add", ip, nil, nil, currentUserID(c), c.IP()); err != nil {
			h.base.Sessions.Failure(c, err)
		} else {
			h.base.Sessions.Success(c, "Security settings saved")
		}
		return c.Redirect(platformURLWithTab("website", id, "security"))
	}
	if err := h.ipBlocks.Create(&models.IPBlock{WebsiteID: id, IP: ip}); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.refreshed(c, id, "IP blocked")
	}
	return c.Redirect(platformURLWithTab("website", id, "security"))
}

func (h *WebsiteHandler) ManageDeleteIPBlock(c *fiber.Ctx) error {
	id, _ := repositories.ParseID(c.Params("id"))
	bid, err := repositories.ParseID(c.Params("bid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if h.base.Config.App.Separated {
		if err := h.service.ManagedRule(c.Context(), id, bid, "web-ip-delete", "", nil, nil, currentUserID(c), c.IP()); err != nil {
			h.base.Sessions.Failure(c, err)
		} else {
			h.base.Sessions.Success(c, "Security settings saved")
		}
		return c.Redirect(platformURLWithTab("website", id, "security"))
	}
	if err := h.ipBlocks.Delete(bid); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.refreshed(c, id, "IP restriction removed")
	}
	return c.Redirect(platformURLWithTab("website", id, "security"))
}

// ── Security: Bot Blocks ──

func (h *WebsiteHandler) ManageAddBotBlock(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	name := strings.TrimSpace(c.FormValue("bot_name"))
	if name == "" {
		h.base.Sessions.SetFlash(c, "Bot name is required")
		return c.Redirect(platformURLWithTab("website", id, "security"))
	}
	if h.base.Config.App.Separated {
		if err := h.service.ManagedRule(c.Context(), id, 0, "web-bot-add", name, nil, nil, currentUserID(c), c.IP()); err != nil {
			h.base.Sessions.Failure(c, err)
		} else {
			h.base.Sessions.Success(c, "Security settings saved")
		}
		return c.Redirect(platformURLWithTab("website", id, "security"))
	}
	if err := h.botBlocks.Create(&models.BotBlock{WebsiteID: id, BotName: name}); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.refreshed(c, id, "Bot blocked")
	}
	return c.Redirect(platformURLWithTab("website", id, "security"))
}

func (h *WebsiteHandler) ManageDeleteBotBlock(c *fiber.Ctx) error {
	id, _ := repositories.ParseID(c.Params("id"))
	bid, err := repositories.ParseID(c.Params("bid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if h.base.Config.App.Separated {
		if err := h.service.ManagedRule(c.Context(), id, bid, "web-bot-delete", "", nil, nil, currentUserID(c), c.IP()); err != nil {
			h.base.Sessions.Failure(c, err)
		} else {
			h.base.Sessions.Success(c, "Security settings saved")
		}
		return c.Redirect(platformURLWithTab("website", id, "security"))
	}
	if err := h.botBlocks.Delete(bid); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.refreshed(c, id, "Bot restriction removed")
	}
	return c.Redirect(platformURLWithTab("website", id, "security"))
}

// ── Security: Basic Auth ──

func (h *WebsiteHandler) ManageUpdateBasicAuth(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	existing, lookupErr := h.basicAuths.FindByWebsite(id)
	if lookupErr != nil && !errors.Is(lookupErr, gorm.ErrRecordNotFound) {
		h.base.Sessions.Failure(c, feedback.Failure("BASIC_AUTH_READ", "Could not read the current Basic Auth settings.", "No changes were made. Refresh and try again."))
		return c.Redirect(platformURLWithTab("website", id, "security"))
	}
	item := &models.BasicAuth{
		WebsiteID:      id,
		Enabled:        boolFromForm(c, "enabled"),
		Username:       strings.TrimSpace(c.FormValue("username")),
		WhitelistedIPs: strings.TrimSpace(c.FormValue("whitelisted_ips")),
	}
	password := c.FormValue("password")
	if strings.TrimSpace(password) == "" && existing != nil {
		item.PasswordEnc = existing.PasswordEnc
	} else if strings.TrimSpace(password) != "" {
		enc, encErr := utils.EncryptString(h.base.Config.Security.StorageKey(), password)
		if encErr != nil {
			h.base.Sessions.Failure(c, encErr)
			return c.Redirect(platformURLWithTab("website", id, "security"))
		}
		item.PasswordEnc = enc
	} else if item.Enabled {
		h.base.Sessions.SetFlash(c, "basic auth password is required")
		return c.Redirect(platformURLWithTab("website", id, "security"))
	}
	if h.base.Config.App.Separated {
		if err := h.service.ManagedRule(c.Context(), id, 0, "web-auth", "", item, nil, currentUserID(c), c.IP()); err != nil {
			h.base.Sessions.Failure(c, err)
		} else {
			h.base.Sessions.Success(c, "Security settings saved")
		}
		return c.Redirect(platformURLWithTab("website", id, "security"))
	}
	if err := h.basicAuths.Upsert(item); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.refreshed(c, id, "Basic auth settings saved")
	}
	return c.Redirect(platformURLWithTab("website", id, "security"))
}

// ── Security: Cloudflare ──

func (h *WebsiteHandler) ManageUpdateCloudflare(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	item := &models.CloudflareConfig{
		WebsiteID: id,
		Enabled:   boolFromForm(c, "enabled"),
	}
	if h.base.Config.App.Separated {
		if err := h.service.ManagedRule(c.Context(), id, 0, "web-cloudflare", "", nil, item, currentUserID(c), c.IP()); err != nil {
			h.base.Sessions.Failure(c, err)
		} else {
			h.base.Sessions.Success(c, "Security settings saved")
		}
		return c.Redirect(platformURLWithTab("website", id, "security"))
	}
	if err := h.cloudflareCfgs.Upsert(item); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.refreshed(c, id, "Cloudflare settings saved")
	}
	return c.Redirect(platformURLWithTab("website", id, "security"))
}

// ── FTP Users ──

func (h *WebsiteHandler) ManageCreateFTPUser(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	site, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "website not found")
	}
	username := strings.TrimSpace(c.FormValue("username"))
	if username == "" {
		h.base.Sessions.SetFlash(c, "username is required")
		return c.Redirect(platformURLWithTab("website", id, "ftp"))
	}
	password := strings.TrimSpace(c.FormValue("password"))
	generated := password == ""
	if password == "" {
		password = utils.GeneratePassword()
	}
	homeDir := strings.TrimSpace(c.FormValue("home_dir"))
	if homeDir == "" {
		homeDir = platformHomeFromRoot(site.RootPath)
		if homeDir == "" {
			homeDir = strings.TrimSuffix(h.base.Config.Paths.DefaultSiteRoot, "/") + "/" + site.Name
		}
	}
	if h.base.Config.App.Separated {
		homeDir = platformHomeFromRoot(site.RootPath) + "/htdocs"
		if subdir := strings.TrimSpace(c.FormValue("ftp_subdir")); subdir != "" {
			homeDir += "/" + subdir
		}
	}
	item := &models.FTPUser{WebsiteID: id, Username: username, Password: password, HomeDir: homeDir}
	if h.ftpService != nil {
		if err := h.ftpService.Create(c.Context(), item, currentUserID(c), c.IP()); err != nil {
			h.base.Sessions.Failure(c, err)
			return c.Redirect(platformURLWithTab("website", id, "ftp"))
		}
	} else if err := h.ftpUsers.Create(item); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", id, "ftp"))
	}
	if generated {
		h.base.Sessions.Credential(c, "FTP user created", password)
	} else {
		h.base.Sessions.Success(c, "FTP user created")
	}
	if !h.base.Config.App.Separated {
		if err := h.service.RefreshConfig(c.Context(), id); err != nil {
			h.base.Sessions.Warning(c, "FTP user created. The site configuration could not be refreshed. Check the site before retrying.")
		}
	}
	return c.Redirect(platformURLWithTab("website", id, "ftp"))
}

func (h *WebsiteHandler) ManageDeleteFTPUser(c *fiber.Ctx) error {
	id, _ := repositories.ParseID(c.Params("id"))
	fid, err := repositories.ParseID(c.Params("fid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if h.base.Config.App.Separated {
		item, err := h.ftpUsers.Find(fid)
		if err != nil || item.WebsiteID != id {
			return fiber.NewError(404, "FTP user not found")
		}
	}

	if h.ftpService != nil {
		err = h.ftpService.DeleteByID(c.Context(), fid, currentUserID(c), c.IP())
	} else {
		err = h.ftpUsers.Delete(fid)
	}
	if err != nil {
		h.base.Sessions.Failure(c, err)
	} else if !h.base.Config.App.Separated {
		h.refreshed(c, id, "FTP user deleted")
	} else {
		h.base.Sessions.Success(c, "FTP user deleted")
	}
	return c.Redirect(platformURLWithTab("website", id, "ftp"))
}

func (h *WebsiteHandler) ManageUpdatePlatformRuntime(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	site, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "website not found")
	}
	runtimeName := lockedWebsiteRuntime(site)
	if runtimeName == "" {
		h.base.Sessions.SetFlash(c, "runtime type is not configured for this platform")
		return c.Redirect(platformURLWithTab("website", id, "runtime"))
	}
	version := strings.TrimSpace(c.FormValue("runtime_version"))
	if runtimeName != "binary" && version == "" {
		h.base.Sessions.SetFlash(c, "runtime version is required")
		return c.Redirect(platformURLWithTab("website", id, "runtime"))
	}
	linkedApp := websiteRuntimeApp(site)
	if h.appService != nil {
		if app, appErr := h.appService.FindByWebsiteID(site.ID); appErr == nil && app != nil {
			linkedApp = app
		}
	}
	if linkedApp != nil {
		if err := h.appService.UpdateRuntimeSettings(c.Context(), linkedApp.ID, linkedApp.ProcessManager, linkedApp.Workers, linkedApp.WorkerClass, linkedApp.MaxMemory, nil, linkedApp.Timeout, linkedApp.ExecMode, linkedApp.RestartPolicy, linkedApp.HealthPath, linkedApp.Port, version, "reconfigure", nil, currentUserID(c), c.IP()); err != nil {
			h.base.Sessions.Failure(c, err)
			return c.Redirect(platformURLWithTab("website", id, "runtime"))
		}
		h.base.Sessions.Success(c, "Platform runtime updated and linked service reconfigured")
		return c.Redirect(platformURLWithTab("website", id, "runtime"))
	}
	if err := h.service.UpdateShellRuntime(c.Context(), id, runtimeName, version, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, "Platform runtime updated")
	}
	return c.Redirect(platformURLWithTab("website", id, "runtime"))
}

// ── Vhost Save ──

func (h *WebsiteHandler) ManageSaveVhost(c *fiber.Ctx) error {
	if authUserRole(c) != "admin" {
		h.base.Sessions.SetFlash(c, "vhost editing is restricted to admin users")
		return c.Redirect("/platforms")
	}
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if h.base.Config.App.Separated {
		if submittedField(c, "vhost_action") {
			c.Set("Cache-Control", "no-store")
			view, err := h.service.VhostEditor(c.Context(), id, c.FormValue("vhost_action"), c.FormValue("draft"), c.FormValue("revision"), currentUserID(c), c.IP())
			if err != nil {
				return c.Status(422).JSON(publicError(c, err))
			}
			if c.FormValue("vhost_action") == "save" {
				h.base.Sessions.Success(c, "Nginx configuration saved and reloaded")
				return c.JSON(fiber.Map{"ok": true})
			}
			return c.JSON(view)
		}
		if !submittedField(c, "directives") {
			return fiber.ErrBadRequest
		}
		if err := h.service.UpdateVhost(c.Context(), id, c.FormValue("directives"), c.FormValue("revision"), currentUserID(c), c.IP()); err != nil {
			h.base.Sessions.Failure(c, err)
		} else {
			h.base.Sessions.Success(c, "Nginx configuration saved")
		}
		return c.Redirect(platformURLWithTab("website", id, "vhost"))
	}
	if !submittedField(c, "vhost_content") {
		return fiber.ErrBadRequest
	}
	content := c.FormValue("vhost_content")
	nginxCfg, err := h.nginxSites.FindByWebsite(id)
	if err != nil || nginxCfg.ConfigPath == "" {
		h.base.Sessions.SetFlash(c, "No nginx config found for this website")
		return c.Redirect(platformURLWithTab("website", id, "vhost"))
	}
	previous, err := os.ReadFile(nginxCfg.ConfigPath)
	if err != nil {
		h.base.Sessions.Warning(c, "Could not read the existing Nginx configuration. Check the file and permissions before retrying. No changes were made.")
		return c.Redirect(platformURLWithTab("website", id, "vhost"))
	}
	if err := utils.WriteFileAtomic(nginxCfg.ConfigPath, []byte(content), 0o644); err != nil {
		h.base.Sessions.Failure(c, feedback.Failure("NGINX_SAVE", "Could not save the Nginx configuration.", "Check file permissions and free disk space."))
	} else {
		if h.platform != nil && h.base.Config.Features.EnableNginxManage {
			if err := h.platform.Nginx().Validate(c.Context(), h.base.Config.Paths.NginxBinary); err != nil {
				if restoreErr := utils.WriteFileAtomic(nginxCfg.ConfigPath, previous, 0o644); restoreErr != nil {
					h.base.Sessions.Warning(c, "Nginx validation failed and the previous configuration could not be restored. Repair the configuration before reloading Nginx.")
					return c.Redirect(platformURLWithTab("website", id, "vhost"))
				}
				h.base.Sessions.Failure(c, feedback.Failure("NGINX_TEST", "Nginx rejected the configuration.", "The previous file was restored. Check the directives and Nginx logs."))
				return c.Redirect(platformURLWithTab("website", id, "vhost"))
			}
			if err := h.platform.Nginx().Reload(c.Context(), h.base.Config.Paths.NginxBinary); err != nil {
				h.base.Sessions.Warning(c, "Vhost saved, but nginx reload failed. Check the active configuration before retrying.")
				return c.Redirect(platformURLWithTab("website", id, "vhost"))
			}
		}
		if err := h.service.SyncClientMaxBodySizeFromNginxConfig(id, content, currentUserID(c), c.IP()); err != nil {
			h.base.Sessions.Warning(c, "Vhost saved, but the upload-limit setting could not be synchronized. Check the active configuration before retrying.")
			return c.Redirect(platformURLWithTab("website", id, "vhost"))
		}
		h.base.Sessions.Success(c, "Vhost config saved")
	}
	return c.Redirect(platformURLWithTab("website", id, "vhost"))
}

func (h *WebsiteHandler) ManageUpdateUploadLimit(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if err := h.service.UpdateClientMaxBodySize(c.Context(), id, c.FormValue("client_max_body_size"), c.FormValue("revision"), currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, "Upload limit updated and nginx reloaded")
	}
	return c.Redirect(platformURLWithTab("website", id, "vhost"))
}

func domainsFromWebsite(items []models.WebsiteDomain) []string {
	out := make([]string, 0, len(items))
	for _, d := range items {
		out = append(out, d.Domain)
	}
	return out
}

func websiteDBItems(item *models.Website, all []models.DatabaseConnection) []models.DatabaseConnection {
	if item == nil {
		return nil
	}
	out := make([]models.DatabaseConnection, 0, len(all))
	prefix := strings.ToLower(item.Name)
	for _, db := range all {
		if db.WebsiteID != nil {
			if *db.WebsiteID == item.ID {
				out = append(out, db)
			}
			continue
		}
		if db.GoAppID != nil {
			continue
		}
		label := strings.ToLower(db.Label)
		if prefix != "" && strings.Contains(label, prefix) {
			out = append(out, db)
		}
	}
	return out
}

func filterDBByEngine(items []models.DatabaseConnection, engine string) []models.DatabaseConnection {
	out := make([]models.DatabaseConnection, 0, len(items))
	for _, db := range items {
		if db.Engine == engine {
			out = append(out, db)
		}
	}
	return out
}

func websiteRedisItems(item *models.Website, all []models.RedisConnection) []models.RedisConnection {
	if item == nil {
		return nil
	}
	out := make([]models.RedisConnection, 0, len(all))
	prefix := strings.ToLower(item.Name)
	for _, r := range all {
		if r.WebsiteID != nil {
			if *r.WebsiteID == item.ID {
				out = append(out, r)
			}
			continue
		}
		if r.GoAppID != nil {
			continue
		}
		label := strings.ToLower(r.Label)
		if prefix != "" && strings.Contains(label, prefix) {
			out = append(out, r)
		}
	}
	return out
}

func websiteSSLItems(item *models.Website, all []models.SSLCertificate) []models.SSLCertificate {
	if item == nil {
		return nil
	}
	domains := map[string]bool{}
	for _, d := range item.Domains {
		domains[strings.ToLower(strings.TrimSpace(d.Domain))] = true
	}
	out := make([]models.SSLCertificate, 0, len(all))
	for _, cert := range all {
		if domains[strings.ToLower(strings.TrimSpace(cert.Domain))] {
			out = append(out, cert)
		}
	}
	return out
}

func domainSchemeFor(domain string, items []models.SSLCertificate) string {
	domain = strings.ToLower(strings.TrimSpace(domain))
	for _, cert := range items {
		if strings.ToLower(strings.TrimSpace(cert.Domain)) == domain &&
			strings.EqualFold(strings.TrimSpace(cert.Status), "active") &&
			strings.TrimSpace(cert.CertPath) != "" &&
			strings.TrimSpace(cert.KeyPath) != "" {
			return "https"
		}
	}
	return "http"
}

func applyWebsiteDomainSSLState(site *models.Website, items []models.SSLCertificate) {
	if site == nil {
		return
	}
	site.SSLReady = false
	for i := range site.Domains {
		ready := domainSchemeFor(site.Domains[i].Domain, items) == "https"
		site.Domains[i].SSLReady = ready
		if ready {
			site.SSLReady = true
		}
	}
}

func (h *WebsiteHandler) websiteDatabaseItem(websiteID, dbID uint) (*models.Website, *models.DatabaseConnection, error) {
	site, err := h.service.Find(websiteID)
	if err != nil {
		return nil, nil, fmt.Errorf("website not found")
	}
	items, err := h.databases.List()
	if err != nil {
		return site, nil, err
	}
	for _, item := range websiteDBItems(site, items) {
		if item.ID == dbID {
			db := item
			return site, &db, nil
		}
	}
	return site, nil, fmt.Errorf("database connection not found for this platform")
}

func (h *WebsiteHandler) websiteRedisItem(websiteID, redisID uint) (*models.Website, *models.RedisConnection, error) {
	site, err := h.service.Find(websiteID)
	if err != nil {
		return nil, nil, fmt.Errorf("website not found")
	}
	items, err := h.databaseService.ListRedis()
	if err != nil {
		return site, nil, err
	}
	for _, item := range websiteRedisItems(site, items) {
		if item.ID == redisID {
			redis := item
			return site, &redis, nil
		}
	}
	return site, nil, fmt.Errorf("redis connection not found for this platform")
}

func (h *WebsiteHandler) websiteCertificateItem(websiteID, certID uint) (*models.Website, *models.SSLCertificate, error) {
	site, err := h.service.Find(websiteID)
	if err != nil {
		return nil, nil, fmt.Errorf("website not found")
	}
	items, err := h.sslRepo.List()
	if err != nil {
		return site, nil, err
	}
	for _, item := range websiteSSLItems(site, items) {
		if item.ID == certID {
			cert := item
			return site, &cert, nil
		}
	}
	return site, nil, fmt.Errorf("certificate not found for this platform")
}

func websiteRuntimeApp(item *models.Website) *models.GoApp {
	if item == nil {
		return nil
	}
	if strings.TrimSpace(item.AppRuntime) == "" && strings.TrimSpace(item.ServiceName) == "" {
		return nil
	}
	wid := item.ID
	workingDirectory := strings.TrimSpace(item.AppWorkingDirectory)
	if workingDirectory == "" {
		workingDirectory = item.RootPath
	}
	return &models.GoApp{
		ID:                  item.ID,
		Name:                item.Name,
		Runtime:             item.AppRuntime,
		ExecutionMode:       item.ExecutionMode,
		ProcessManager:      item.ProcessManager,
		BinaryPath:          item.BinaryPath,
		EntryPoint:          item.EntryPoint,
		WorkingDirectory:    workingDirectory,
		AppWorkingDirectory: item.AppWorkingDirectory,
		Host:                item.Host,
		Port:                item.Port,
		StartArgs:           item.StartArgs,
		HealthPath:          item.HealthPath,
		RestartPolicy:       item.RestartPolicy,
		Workers:             item.Workers,
		WorkerClass:         item.WorkerClass,
		MaxMemory:           item.MaxMemory,
		CPUQuota:            item.CPUQuota,
		Timeout:             item.Timeout,
		ExecMode:            item.ExecMode,
		StdoutLogPath:       item.StdoutLogPath,
		StderrLogPath:       item.StderrLogPath,
		ServiceName:         item.ServiceName,
		WebsiteID:           &wid,
		Enabled:             item.Enabled,
	}
}

func (h *WebsiteHandler) payload(c *fiber.Ctx, existing *models.Website) (websiteFormInput, error) {
	siteType := strings.TrimSpace(c.FormValue("type"))
	if siteType == "" {
		siteType = "static"
	}

	domains := utils.SplitLinesComma(c.FormValue("domains"))
	if existing != nil {
		domains = domainsFromWebsite(existing.Domains)
		if !submittedField(c, "type") {
			siteType = existing.Type
		}
	}
	if len(domains) == 0 {
		applicationDomain := strings.TrimSpace(strings.ToLower(c.FormValue("application_domain")))
		if applicationDomain != "" {
			domains = []string{applicationDomain}
		}
	}
	if len(domains) == 0 {
		primaryDomain := strings.TrimSpace(strings.ToLower(c.FormValue("primary_domain")))
		if primaryDomain != "" {
			domains = []string{primaryDomain}
		}
	}

	name := strings.TrimSpace(c.FormValue("name"))
	if existing != nil && !submittedField(c, "name") {
		name = existing.Name
	}
	if name == "" && len(domains) > 0 {
		name = websiteNameFromDomain(domains[0])
	}
	if name == "" {
		return websiteFormInput{}, fmt.Errorf("name is required")
	}

	root := strings.TrimSpace(c.FormValue("root_path"))
	message := strings.TrimSpace(c.FormValue("maintenance_message"))
	if existing != nil && !submittedField(c, "maintenance_message") {
		message = existing.MaintenanceMessage
	}
	bypass := c.FormValue("maintenance_bypass_ips")
	if existing != nil && !submittedField(c, "maintenance_bypass_ips") {
		bypass = existing.MaintenanceBypassIPs
	}
	var publicSubpath *string
	if existing != nil && h.base.Config.App.Separated {
		root = existing.RootPath
		if submittedField(c, "root_subpath") {
			value := strings.TrimSpace(c.FormValue("root_subpath"))
			publicSubpath = &value
		}
	} else if existing != nil && submittedField(c, "root_subpath") {
		if submittedSuffix, ok, suffixErr := websiteRootSubpathValue(c.FormValue("root_subpath")); ok {
			if suffixErr != nil {
				return websiteFormInput{}, suffixErr
			}
			root = buildWebsiteRootFromSubpath(platformHomeFromRoot(existing.RootPath), submittedSuffix)
		}
	} else if existing != nil {
		root = existing.RootPath
	}
	if root == "" {
		folder := name
		if len(domains) > 0 {
			folder = strings.ToLower(strings.TrimSpace(domains[0]))
			folder = strings.ReplaceAll(folder, "*.", "wildcard-")
			folder = strings.ReplaceAll(folder, "/", "-")
		}
		root = strings.TrimSuffix(h.base.Config.Paths.DefaultSiteRoot, "/") + "/" + folder + "/htdocs"
	}
	if err := validators.ValidatePath(root); err != nil {
		return websiteFormInput{}, err
	}

	var siteUserID *uint
	if v := c.FormValue("site_user_id"); v != "" {
		if id, err := repositories.ParseID(v); err == nil {
			siteUserID = &id
		}
	}

	phpVersion := strings.TrimSpace(c.FormValue("php_version"))
	proxyTarget := strings.TrimSpace(c.FormValue("proxy_target"))
	directives := c.FormValue("custom_directives")
	shellRuntime := strings.TrimSpace(c.FormValue("shell_runtime"))
	shellRuntimeVersion := strings.TrimSpace(c.FormValue("shell_runtime_version"))
	if existing != nil {
		shellRuntime = existing.ShellRuntime
		shellRuntimeVersion = existing.ShellRuntimeVersion
		// General posts the served folder only. Omission is not a request
		// to clear settings maintained by other sections.
		if !submittedField(c, "php_version") {
			phpVersion = existing.PHPVersion
		}
		if !submittedField(c, "proxy_target") {
			proxyTarget = existing.ProxyTarget
		}
		if !submittedField(c, "custom_directives") {
			directives = existing.CustomDirectives
		}
		if !submittedField(c, "site_user_id") {
			siteUserID = existing.SiteUserID
		}
	}
	if siteType != "php" {
		phpVersion = ""
	}
	if siteType != "proxy" {
		proxyTarget = ""
	}

	// Only an explicit mode change should override the current live state.
	enabled := true
	if existing != nil {
		enabled = existing.Enabled
	}
	if c.FormValue("enabled") != "" {
		enabled = boolFromForm(c, "enabled")
	}

	return websiteFormInput{
		Website: services.WebsiteInput{
			PublicSubpath:        publicSubpath,
			Name:                 name,
			RootPath:             root,
			Type:                 siteType,
			ShellRuntime:         shellRuntime,
			ShellRuntimeVersion:  shellRuntimeVersion,
			PHPVersion:           phpVersion,
			ProxyTarget:          proxyTarget,
			Domains:              domains,
			CustomDirectives:     directives,
			MaintenanceBypassIPs: bypass,
			MaintenanceMessage:   message,
			SiteUserID:           siteUserID,
			Enabled:              enabled,
		},
		SiteUsername: strings.TrimSpace(c.FormValue("site_username")),
		SitePassword: c.FormValue("site_password"),
	}, nil
}

func (h *WebsiteHandler) ensureSiteUser(
	ctx context.Context,
	in *services.WebsiteInput,
	form websiteFormInput,
	actor *uint,
	ip string,
) (uint, string, error) {
	if in.SiteUserID != nil {
		return 0, "", nil
	}
	if form.SiteUsername == "" {
		return 0, "", fmt.Errorf("site username is required")
	}
	if strings.TrimSpace(form.SitePassword) != "" && len(form.SitePassword) < 10 {
		return 0, "", fmt.Errorf("site password must be at least 10 characters or leave blank to auto-generate")
	}

	item, generatedPassword, err := h.siteUserService.Create(ctx, services.SiteUserInput{
		Username:      form.SiteUsername,
		HomeDirectory: platformHomeFromRoot(in.RootPath),
		AllowedRoot:   platformHomeFromRoot(in.RootPath),
		Password:      form.SitePassword,
		SSHEnabled:    true,
	}, actor, ip)
	if err != nil {
		return 0, "", err
	}
	in.SiteUserID = &item.ID
	if strings.TrimSpace(form.SitePassword) == "" {
		return item.ID, generatedPassword, nil
	}
	return item.ID, "", nil
}

// platformHomeFromRoot returns the platform home directory from a web root path.
// If the root ends with /htdocs, the platform home is the parent directory.
// Otherwise the root itself is the platform home.
func platformHomeFromRoot(webRoot string) string {
	clean := filepath.Clean(strings.TrimSpace(webRoot))
	if filepath.Base(clean) == "htdocs" {
		return filepath.Dir(clean)
	}
	if strings.Contains(clean, string(filepath.Separator)+"htdocs"+string(filepath.Separator)) {
		return strings.Split(clean, string(filepath.Separator)+"htdocs"+string(filepath.Separator))[0]
	}
	return clean
}

func normalizeLinkedRuntimeWorkingDirectory(site *models.Website, workdir string) string {
	clean := filepath.Clean(strings.TrimSpace(workdir))
	if clean == "." {
		clean = ""
	}
	if site == nil {
		return clean
	}
	root := filepath.Clean(strings.TrimSpace(site.RootPath))
	if clean == "" {
		return root
	}
	if clean == filepath.Clean(platformHomeFromRoot(root)) {
		return root
	}
	return clean
}

func linkedRuntimeWorkingDirectoryDisplay(site *models.Website, workdir string) string {
	clean := filepath.Clean(strings.TrimSpace(workdir))
	if clean != "." && clean != "" {
		return clean
	}
	if site == nil {
		return ""
	}
	return filepath.Clean(strings.TrimSpace(site.RootPath))
}

func rootPathSuffix(webRoot string) string {
	clean := filepath.Clean(strings.TrimSpace(webRoot))
	marker := string(filepath.Separator) + "htdocs" + string(filepath.Separator)
	_, suffix, _ := strings.Cut(clean, marker)
	return suffix
}

func websiteRootSubpathValue(raw string) (string, bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", true, nil
	}
	clean := filepath.Clean("/" + trimmed)
	if clean == "." || clean == "/" {
		return "", true, nil
	}
	return strings.TrimPrefix(clean, "/"), true, nil
}

func buildWebsiteRootFromSubpath(platformHome, subpath string) string {
	base := filepath.Join(platformHome, "htdocs")
	if strings.TrimSpace(subpath) == "" {
		return base
	}
	return filepath.Join(base, subpath)
}

func websiteNameFromDomain(domain string) string {
	raw := strings.ToLower(strings.TrimSpace(domain))
	raw = strings.TrimPrefix(raw, "*.")
	raw = strings.TrimPrefix(raw, "www.")

	var b strings.Builder
	lastDash := false
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if (r == '.' || r == '-') && b.Len() > 0 && !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}

	name := strings.Trim(b.String(), "-")
	if name == "" {
		return "website"
	}
	if len(name) > 110 {
		name = strings.Trim(name[:110], "-")
	}
	if name == "" {
		return "website"
	}
	return name
}

func managedDatabaseTarget(engine string) (string, int, error) {
	switch strings.ToLower(strings.TrimSpace(engine)) {
	case "", "mariadb":
		return "127.0.0.1", 3306, nil
	case "postgres":
		return "127.0.0.1", 5432, nil
	default:
		return "", 0, fmt.Errorf("unsupported database engine")
	}
}

type phpLimitField struct {
	Name, Value string
	Options     []string
}

func phpLimitFields(cfg services.PhpSettingsData) []phpLimitField {
	fields := []phpLimitField{
		{"memory_limit", cfg.MemoryLimit, []string{"64M", "128M", "256M", "512M", "1024M"}},
		{"max_execution_time", cfg.MaxExecutionTime, []string{"30", "60", "120", "300", "600"}},
		{"max_input_time", cfg.MaxInputTime, []string{"30", "60", "120", "300"}},
		{"max_input_vars", cfg.MaxInputVars, []string{"1000", "5000", "10000"}},
		{"post_max_size", cfg.PostMaxSize, []string{"8M", "16M", "32M", "64M", "128M", "256M"}},
		{"upload_max_filesize", cfg.UploadMaxFilesize, []string{"8M", "16M", "32M", "64M", "128M", "256M"}},
	}
	for i, field := range fields {
		if field.Value != "" && !slices.Contains(field.Options, field.Value) {
			fields[i].Options = append(field.Options, field.Value)
		}
	}
	return fields
}

func (h *WebsiteHandler) phpVersions() []string {
	return h.settings.PHPFPMVersionChoices()
}

func (h *WebsiteHandler) validatePHPFPMSelection(in *services.WebsiteInput) error {
	if in == nil || !strings.EqualFold(strings.TrimSpace(in.Type), "php") {
		return nil
	}
	available := h.phpVersions()
	if len(available) == 0 {
		return fmt.Errorf("no PHP-FPM versions are available on this server")
	}
	if !containsStringFold(available, strings.TrimSpace(in.PHPVersion)) {
		return fmt.Errorf("selected PHP-FPM version is not available on this server")
	}
	return nil
}

func (h *WebsiteHandler) runtimeVersions(runtime string) []string {
	return h.settings.SiteRuntimeVersions(runtime)
}

func lockedWebsiteRuntime(site *models.Website) string {
	if site == nil {
		return ""
	}
	for _, raw := range []string{site.AppRuntime, site.ShellRuntime} {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "go", "python", "node", "binary":
			return strings.ToLower(strings.TrimSpace(raw))
		}
	}
	return ""
}

func runtimeDisplayLabel(runtime string) string {
	switch strings.ToLower(strings.TrimSpace(runtime)) {
	case "go":
		return "Go"
	case "python":
		return "Python"
	case "node":
		return "Node.js"
	case "binary":
		return "Binary / Other"
	default:
		return "Runtime"
	}
}

func containsStringFold(items []string, target string) bool {
	target = strings.TrimSpace(target)
	for _, item := range items {
		if strings.EqualFold(strings.TrimSpace(item), target) {
			return true
		}
	}
	return false
}

// LogFiles returns available log files for a website (JSON).
func (h *WebsiteHandler) LogFiles(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return c.Status(400).JSON(publicError(c, feedback.Failure("CHECK_INPUT", "invalid id", "")))
	}
	files, err := h.service.ListLogFiles(id)
	if err != nil {
		return c.Status(500).JSON(publicError(c, err))
	}
	return c.JSON(fiber.Map{"files": files})
}

// LogContent returns the last N lines of a specific log file (JSON).
func (h *WebsiteHandler) LogContent(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return c.Status(400).JSON(publicError(c, feedback.Failure("CHECK_INPUT", "invalid id", "")))
	}
	filename := c.Query("file")
	if filename == "" {
		return c.Status(400).JSON(publicError(c, feedback.Failure("CHECK_INPUT", "file parameter required", "")))
	}
	if c.Query("download") == "1" {
		return platformLogDownload(c, h.service, id, filename)
	}
	lines, _ := strconv.Atoi(c.Query("lines", "100"))
	if lines <= 0 || lines > 5000 {
		lines = 100
	}
	content, err := h.service.ReadLogFile(id, filename, lines)
	if err != nil {
		return c.Status(500).JSON(publicError(c, err))
	}
	return c.JSON(fiber.Map{"content": content, "file": filename, "lines": lines})
}

func (h *WebsiteHandler) ManageSavePhpSettings(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid ID")
	}
	phpVersion := strings.TrimSpace(c.FormValue("php_version"))
	if !containsStringFold(h.phpVersions(), phpVersion) {
		h.base.Sessions.SetFlash(c, "selected PHP-FPM version is not available on this server")
		return c.Redirect(platformURLWithTab("website", id, "runtime"))
	}
	data := services.PhpSettingsData{
		MemoryLimit:          c.FormValue("memory_limit"),
		MaxExecutionTime:     c.FormValue("max_execution_time"),
		MaxInputTime:         c.FormValue("max_input_time"),
		MaxInputVars:         c.FormValue("max_input_vars"),
		PostMaxSize:          c.FormValue("post_max_size"),
		UploadMaxFilesize:    c.FormValue("upload_max_filesize"),
		AdditionalDirectives: c.FormValue("additional_directives", ""),
	}
	if err := h.service.UpdatePhpSettings(c.Context(), id, phpVersion, data, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", id, "runtime"))
	}
	h.base.Sessions.Success(c, "PHP settings updated and nginx reloaded")
	return c.Redirect(platformURLWithTab("website", id, "runtime"))
}

func (h *WebsiteHandler) ManageCreateLinkedApp(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid ID")
	}
	site, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "website not found")
	}
	if websiteRuntimeApp(site) != nil {
		h.base.Sessions.SetFlash(c, "Application already linked")
		return c.Redirect(platformURLWithTab("website", id, "runtime"))
	}

	runtime := lockedWebsiteRuntime(site)
	if runtime == "" {
		runtime = strings.TrimSpace(c.FormValue("runtime"))
	}
	if runtime == "" {
		runtime = "binary"
	}
	processManager := strings.TrimSpace(c.FormValue("process_manager"))
	if processManager == "" {
		processManager = "systemd"
	}
	binaryPath := strings.TrimSpace(c.FormValue("binary_path"))
	entryPoint := strings.TrimSpace(c.FormValue("entry_point"))
	startArgs := strings.TrimSpace(c.FormValue("start_args"))
	workdir := strings.TrimSpace(c.FormValue("working_directory"))
	if workdir == "" {
		workdir = site.RootPath
	}
	workdir = normalizeLinkedRuntimeWorkingDirectory(site, workdir)

	port := 0
	if site.ProxyTarget != "" {
		if u, uerr := url.Parse(site.ProxyTarget); uerr == nil {
			if p := u.Port(); p != "" {
				port, _ = strconv.Atoi(p)
			}
		}
	}
	if v := strings.TrimSpace(c.FormValue("port")); v != "" {
		parsedPort, portErr := validators.ValidatePort(v)
		if portErr != nil {
			h.base.Sessions.Failure(c, portErr)
			return c.Redirect(platformURLWithTab("website", id, "runtime"))
		}
		port = parsedPort
	}
	if port <= 0 {
		h.base.Sessions.SetFlash(c, "port is required")
		return c.Redirect(platformURLWithTab("website", id, "runtime"))
	}

	execMode := "compiled"
	if runtime == "python" || runtime == "node" {
		execMode = "interpreted"
	}
	if (runtime == "go" || runtime == "binary") && binaryPath == "" {
		h.base.Sessions.SetFlash(c, "Binary path is required. Build or upload your app first, then point Runtime Setup to that binary.")
		return c.Redirect(platformURLWithTab("website", id, "runtime"))
	}

	if binaryPath == "" {
		switch processManager {
		case "gunicorn":
			binaryPath = "gunicorn"
		case "uwsgi":
			binaryPath = "uwsgi"
		case "pm2":
			binaryPath = "pm2"
		default:
			switch runtime {
			case "python":
				binaryPath = "python3"
			case "node":
				binaryPath = "node"
			}
		}
	}
	if entryPoint == "" && execMode == "interpreted" {
		switch runtime {
		case "python":
			if processManager == "gunicorn" || processManager == "uwsgi" {
				entryPoint = "app:app"
			} else {
				entryPoint = "app.py"
			}
		case "node":
			entryPoint = "index.js"
		}
	}

	workers, timeout, err := runtimeNumbers(c)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", id, "runtime"))
	}
	runtimeVersion := strings.TrimSpace(c.FormValue("runtime_version"))
	if lockedWebsiteRuntime(site) != "" {
		runtimeVersion = strings.TrimSpace(site.ShellRuntimeVersion)
	}

	appName := strings.TrimSpace(site.Name)
	if domain := primaryWebsiteDomain(site.Domains); domain != "" {
		appName = domain
	}

	quota, err := cpuQuotaFromForm(c)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("website", id, "runtime"))
	}
	_, err = h.appService.Create(c.Context(), services.AppInput{
		CPUQuota:         quota,
		Name:             appName,
		Runtime:          runtime,
		ExecutionMode:    execMode,
		ProcessManager:   processManager,
		BinaryPath:       binaryPath,
		EntryPoint:       entryPoint,
		WorkingDirectory: workdir,
		Host:             "127.0.0.1",
		Port:             port,
		StartArgs:        startArgs,
		HealthPath:       strings.TrimSpace(c.FormValue("health_path")),
		RestartPolicy:    strings.TrimSpace(c.FormValue("restart_policy")),
		Workers:          workers,
		WorkerClass:      strings.TrimSpace(c.FormValue("worker_class")),
		MaxMemory:        strings.TrimSpace(c.FormValue("max_memory")),
		Timeout:          timeout,
		ExecMode:         strings.TrimSpace(c.FormValue("exec_mode")),
		WebsiteID:        &site.ID,
		Enabled:          true,
		PortEnv:          runtimePortVariable(c),
		Env:              map[string]string{"RUNTIME_VERSION": runtimeVersion, "PORT": strconv.Itoa(port), "HOST": "127.0.0.1"},
	}, currentUserID(c), c.IP())
	if err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, "Runtime configuration created")
	}
	return c.Redirect(platformURLWithTab("website", id, "runtime"))
}

func (h *WebsiteHandler) ManageDeleteLinkedApp(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid ID")
	}
	site, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "website not found")
	}
	if websiteRuntimeApp(site) == nil {
		h.base.Sessions.SetFlash(c, "No linked runtime to delete")
		return c.Redirect(platformURLWithTab("website", id, "runtime"))
	}
	if err := h.service.RemoveRuntime(c.Context(), id, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, "Runtime & service deleted")
	}
	return c.Redirect(platformURLWithTab("website", id, "runtime"))
}

func numberField(c *fiber.Ctx, key string, fallback, minVal, maxVal int) (int, error) {
	raw := strings.TrimSpace(c.FormValue(key))
	if raw == "" {
		return fallback, nil
	}
	n, e := strconv.Atoi(raw)
	if e != nil || n < minVal || n > maxVal {
		return 0, fmt.Errorf("%s must be a whole number between %d and %d", key, minVal, maxVal)
	}
	return n, nil
}
func runtimeNumbers(c *fiber.Ctx) (int, int, error) {
	workers, e := numberField(c, "workers", 0, 0, 256)
	if e != nil {
		return 0, 0, e
	}
	timeout, e := numberField(c, "timeout", 0, 0, 86400)
	return workers, timeout, e
}
func redisNumbers(c *fiber.Ctx) (int, int, error) {
	port, e := numberField(c, "port", 6379, 1, 65535)
	if e != nil {
		return 0, 0, e
	}
	db, e := numberField(c, "db", 0, 0, 2147483647)
	return port, db, e
}

func (b *BaseHandler) deleteManaged(c *fiber.Ctx, id uint, sites *services.WebsiteService, ops *services.PlatformOpsService) error {
	if authUserRole(c) != "admin" {
		return fiber.ErrForbidden
	}
	if len(c.Context().QueryArgs().QueryString()) != 0 {
		return fiber.ErrBadRequest
	}
	options := services.DeleteOptions{Domain: c.FormValue("confirm_domain"), Backups: c.FormValue("backups"), Docker: c.FormValue("purge_docker") == "yes"}
	if err := sites.DeletePermanent(c.Context(), id, options, ops, currentUserID(c), c.IP()); err != nil {
		b.Sessions.Failure(c, err)
	} else {
		msg := "Platform deleted. The site username is available again."
		if options.Backups == "final" {
			msg += fmt.Sprintf(" File backup saved on the server in panel-backups/site-%d.", id)
		}
		b.Sessions.Success(c, msg)
	}
	return c.Redirect("/platforms")
}
