package bootstrap

import (
	"context"
	"crypto/sha256"
	"deploycp/internal/feedback"
	"deploycp/internal/jobs"
	"deploycp/internal/middleware"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/joho/godotenv"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"deploycp/internal/config"
	"deploycp/internal/hostops"
	"deploycp/internal/models"
	"deploycp/internal/panelcli"
	"deploycp/internal/platform/linux"
	"deploycp/internal/repositories"
	"deploycp/internal/services"
	"deploycp/internal/system"
)

func guardHostChanges(path string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		// The file connector accepts mutations over GET too. Keep dashboard,
		// log and update status requests available during long operations.
		if strings.HasSuffix(strings.ToLower(strings.TrimRight(c.Path(), "/")), "/elfinder") {
			switch c.FormValue("cmd", c.Query("cmd")) {
			case "open", "tree", "parents", "ls", "get", "search", "size", "file":
				return c.Next()
			}
		} else if c.Method() != fiber.MethodPost {
			return c.Next()
		}

		lock, err := system.LockOperations(path)
		if errors.Is(err, system.ErrPendingUpdate) {
			return fiber.NewError(fiber.StatusServiceUnavailable, err.Error())
		}
		if errors.Is(err, system.ErrOperationBusy) {
			if c.Method() == fiber.MethodPost && strings.TrimRight(c.Path(), "/") == "/platforms" {
				if c.Get("X-DeployCP-Async") == "platform" {
					return c.Status(fiber.StatusConflict).JSON(middleware.ErrorResponse(c, feedback.Failure("BUSY", "Another operation is running.", "Wait for it to finish, then deploy again.").WithAction("jobs")))
				}
				if strings.Contains(c.Get("Accept"), "text/html") {
					return c.Redirect("/platforms/new?busy=1", fiber.StatusSeeOther)
				}
			}
			return fiber.NewError(fiber.StatusConflict, err.Error())
		}
		if err != nil {
			return fiber.NewError(fiber.StatusServiceUnavailable, "Cannot lock host operations. Check the database directory permissions.")
		}
		defer lock.Close()
		c.Locals("operation_lock", lock)
		return c.Next()
	}
}

// Fresh bootstrap, root update and verification commands do not initialize application
// state. Schema upgrades run at controller startup under the service UID.
func HostTools(cfg *config.Config, fresh bool) *Application {
	runner := system.NewRunner(nil)
	adapter := linux.New(cfg, runner)
	return &Application{Config: cfg, Platform: adapter,
		PreflightService: services.NewPreflightService(cfg, nil, adapter),
		HostLifecycle:    services.NewHostTools(cfg, adapter, runner, fresh),
	}
}

// The installed launcher holds the operation lock. Send the setting to the
// validated socket operation without passing database output back to root.
func RepairFTPDefaults(cfg *config.Config) error {
	if !cfg.App.Separated || os.Geteuid() == 0 {
		return errors.New("FTP settings repair requires the controller")
	}
	return readInventory(cfg, func(db *gorm.DB) error {
		address, err := repositories.New(db, "").Settings.Get("proftpd_masquerade_address")
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		_, err = hostops.Call(context.Background(), hostops.Request{Operation: "ftp-config-repair", Masquerade: &hostops.FTPMasquerade{Address: address}}, nil)
		if err != nil {
			return fmt.Errorf("check FTP settings for operator edits and verify the host socket: %w", err)
		}
		return nil
	})
}

func VerifyPanelState(cfg *config.Config, out io.Writer) error {
	if !cfg.App.Separated || os.Geteuid() == 0 {
		return errors.New("database verification requires the controller")
	}
	return readInventory(cfg, func(db *gorm.DB) error {
		var result string
		if err := db.Raw("PRAGMA quick_check(1)").Scan(&result).Error; err != nil || result != "ok" {
			return errors.New("panel database failed SQLite quick_check")
		}
		for _, item := range []struct {
			name  string
			model any
		}{
			{"platforms", &models.Website{}}, {"redis_connections", &models.RedisConnection{}}, {"database_connections", &models.DatabaseConnection{}},
		} {
			var count int64
			if err := db.Model(item.model).Count(&count).Error; err != nil {
				return err
			}
			fmt.Fprintf(out, "[OK] db:%s: %d rows\n", item.name, count)
		}
		var users []models.SiteUser
		if err := db.Select("Username", "HomeDirectory", "UID", "GID").Where("is_active AND ssh_enabled").Find(&users).Error; err != nil {
			return err
		}
		for _, u := range users {
			if u.UID == nil || u.GID == nil || !hostops.RestrictedLogin(u.Username, u.HomeDirectory, *u.UID, *u.GID) {
				return fmt.Errorf("SSH account %q does not match the installed login", u.Username)
			}
		}
		return nil
	})
}

// Installed repair and inspection never migrate, seed or modify SQLite.
func RepairInstalled(cfg *config.Config, out io.Writer) error {
	if !cfg.App.Separated || os.Geteuid() == 0 {
		return errors.New("installed repair requires the controller")
	}
	return readInventory(cfg, func(db *gorm.DB) error {
		repos := repositories.New(db, cfg.Security.StorageKey())
		return services.RepairInstalled(context.Background(), repos, cfg.Security.StorageKey(), out)
	})
}

func readInventory(cfg *config.Config, read func(*gorm.DB) error) error {
	path, err := filepath.Abs(cfg.Database.SQLitePath)
	if err != nil {
		return err
	}
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_query_only=1"}
	db, err := gorm.Open(sqlite.Open(uri.String()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return fmt.Errorf("open existing panel database read-only: %w", err)
	}
	pool, err := db.DB()
	if err != nil {
		return err
	}
	defer pool.Close()
	return read(db)
}

// Inspect deliberately bypasses Build, migration, seeding, and the HTTP session store.
func Inspect(cfg *config.Config, out io.Writer, preview bool, selected uint) error {
	return readInventory(cfg, func(db *gorm.DB) error { return inspectInventory(cfg, db, out, preview, selected) })
}

func inspectInventory(cfg *config.Config, db *gorm.DB, out io.Writer, preview bool, selected uint) error {
	var sites []models.Website
	query := db.Select("id", "name", "type", "app_runtime", "service_name", "php_version", "enabled", "root_path", "site_user_id").Order("id")
	if preview && cfg.App.Separated {
		query = query.Preload("Domains")
	}
	if selected != 0 {
		query = query.Where("id = ?", selected)
	}
	if err := query.Find(&sites).Error; err != nil {
		return err
	}
	if selected != 0 && len(sites) == 0 {
		return fmt.Errorf("platform %d does not exist", selected)
	}
	if preview {
		fmt.Fprintln(out, "Reconciliation preview (no changes)")
		if selected == 0 {
			fmt.Fprintln(out, "Host operations: FTP users and configuration, managed Redis, firewall rules, per-site cron and Varnish")
		}
		var conflicts []error
		for _, site := range sites {
			if cfg.App.Separated {
				if site.SiteUserID == nil && len(site.Domains) == 0 {
					fmt.Fprintf(out, "Platform %d %q: unmanaged, review before repair\n", site.ID, site.Name)
					continue
				}
				ref := hostops.SiteRef{ID: site.ID, Domain: site.ManagedDomain()}
				fmt.Fprintf(out, "Platform %d %q: check registered site and restore missing managed configuration\n", site.ID, site.Name)
				if ref.Domain == "" || site.RootPath != ref.Home()+"/htdocs" {
					conflicts = append(conflicts, fmt.Errorf("platform %d: invalid managed root or primary domain", site.ID))
				} else if _, err := hostops.Call(context.Background(), hostops.Request{Operation: "site-repair-check", Repair: &ref}, nil); err != nil {
					conflicts = append(conflicts, fmt.Errorf("platform %d: check host worker, registry and operator edits before repair: %w", site.ID, err))
				}
				continue
			}
			fmt.Fprintf(out, "Platform %d %q: filesystem and permissions, runtime environment, nginx configuration", site.ID, site.Name)
			if site.AppRuntime != "" {
				fmt.Fprintf(out, ", runtime service %q (may restart)", site.ServiceName)
			}
			fmt.Fprintln(out)
			if err := checkManagedVhost(cfg, db, site); err != nil {
				conflicts = append(conflicts, err)
			}
		}
		return errors.Join(conflicts...)
	}
	fmt.Fprintf(out, "Custom (existing installation) | %d platforms\n", len(sites))
	for _, site := range sites {
		fmt.Fprintf(out, "Platform %d %q type=%s enabled=%t php=%q runtime=%q service=%q\n", site.ID, site.Name, site.Type, site.Enabled, site.PHPVersion, site.AppRuntime, site.ServiceName)
	}
	// Never report credentials. Connections can point at a remote database,
	// so count them as references, not proof of local service ownership.
	var refs []struct {
		Engine   string
		Platform uint
		Total    int
	}
	if err := db.Model(&models.DatabaseConnection{}).Select("engine, coalesce(website_id, go_app_id, 0) AS platform, count(*) AS total").Group("engine, platform").Order("engine, platform").Scan(&refs).Error; err != nil {
		return err
	}
	for _, ref := range refs {
		fmt.Fprintf(out, "%q references=%d platform=%d\n", ref.Engine, ref.Total, ref.Platform)
	}
	for _, item := range []struct {
		label string
		model any
	}{{"Redis", &models.RedisConnection{}}, {"FTP", &models.FTPUser{}}, {"Varnish", &models.VarnishConfig{}}, {"Cron", &models.CronJob{}}} {
		var count int64
		if err := db.Model(item.model).Count(&count).Error; err != nil {
			return err
		}
		fmt.Fprintf(out, "%s records=%d\n", item.label, count)
	}
	if runtime.GOOS == "linux" && cfg.Features.PlatformMode != "dryrun" {
		runner := system.NewRunner(nil)
		repos := repositories.New(db, cfg.Security.StorageKey())
		svc := services.NewServiceService(cfg, repos.Services, repos.Settings, linux.New(cfg, runner), nil, services.NewSystemPackageService(cfg, runner))
		entries, err := svc.ListSystem(context.Background())
		if err != nil {
			return err
		}
		for _, entry := range entries {
			fmt.Fprintf(out, "Service %q %s installed=%t\n", entry.Record.Name, entry.State, entry.Installed)
		}
	} else {
		fmt.Fprintln(out, "Live Linux service checks skipped")
	}
	return nil
}

// The generated checksum records the last configuration DeployCP wrote.
// Reconciliation is not permission to overwrite later operator edits.
func checkManagedVhost(cfg *config.Config, db *gorm.DB, site models.Website) error {
	if !cfg.Features.EnableNginxManage {
		return nil
	}
	path := filepath.Join(cfg.Paths.NginxAvailableDir, site.Name+".conf")
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("platform %d: refusing to replace non-regular vhost %s", site.ID, path)
	}
	var managed models.NginxSiteConfig
	err = db.Where("website_id = ?", site.ID).First(&managed).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if managed.Checksum != fmt.Sprintf("%x", sha256.Sum256(content)) {
		return fmt.Errorf("platform %d: review modified or unmanaged vhost %s before repair", site.ID, path)
	}
	return nil
}

// DumpLocalDatabases is invoked by backup.sh while it holds the operation lock.
// Read only the captured SQLite database and its matching environment.
func DumpLocalDatabases(ctx context.Context, env, snapshot, dest string) error {
	values, err := godotenv.Read(env)
	if err != nil || values["SESSION_SECRET"] == "" {
		return fmt.Errorf("cannot read SESSION_SECRET for application database backups")
	}
	if strings.EqualFold(values["PLATFORM_MODE"], "dryrun") {
		return fmt.Errorf("real application database backups require a live platform")
	}
	security := config.SecurityConfig{SessionSecret: values["SESSION_SECRET"], DataSecret: values["DATA_SECRET"]}
	if panelcli.Installed() {
		return panelcli.Export(security.StorageKey(), snapshot, dest)
	}
	return DumpSnapshot(ctx, security.StorageKey(), snapshot, dest)
}

func DumpSnapshot(ctx context.Context, secret, snapshot, dest string) error {
	path, err := filepath.Abs(snapshot)
	if err != nil {
		return err
	}
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&immutable=1&_query_only=1"}
	db, err := gorm.Open(sqlite.Open(uri.String()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return err
	}
	pool, err := db.DB()
	if err != nil {
		return err
	}
	defer pool.Close()
	var items []models.DatabaseConnection
	if err := db.Order("id").Find(&items).Error; err != nil {
		return err
	}
	var caches []models.RedisConnection
	if err := db.Order("id").Find(&caches).Error; err != nil {
		return err
	}
	return services.DumpLocalDatabases(ctx, secret, items, dest, caches...)
}

// Called after the host lock has been taken. If an installer survived the
// last restart, this is the first safe point to reconcile stale jobs.
func (a *Application) jobScope(c *fiber.Ctx) error {
	if c.Method() == fiber.MethodPost && c.Locals("operation_lock") != nil {
		if err := jobs.Recover(a.DB); err != nil {
			return fiber.ErrServiceUnavailable
		}
		actor, _ := c.Locals("auth_user_id").(uint)
		c.Locals(jobs.Key, jobs.Scope{DB: a.DB, Actor: actor, Reference: middleware.Reference(c)})
	}
	return c.Next()
}
func (a *Application) recentJobs(c *fiber.Ctx) error {
	var records []jobs.Record
	if err := a.DB.Order("id DESC").Limit(30).Find(&records).Error; err != nil {
		return fiber.ErrServiceUnavailable
	}
	c.Set("Cache-Control", "no-store")
	return c.JSON(records)
}
