package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"

	"deploycp/internal/version"

	"github.com/joho/godotenv"
)

type Config struct {
	App          AppConfig
	Database     DatabaseConfig
	Security     SecurityConfig
	Paths        PathsConfig
	Integrations IntegrationConfig
	Features     FeatureConfig
	Managed      ManagedConfig
}

type AppConfig struct {
	panelURL    *atomic.Pointer[string]
	Separated   bool // Set only for the restricted HTTP controller and platform CLI worker.
	PanelRunAs  string
	Name        string
	Env         string
	Host        string
	Port        int
	BaseURL     string
	Version     string
	ReleaseRepo string
}

type DatabaseConfig struct {
	SQLitePath string
}

type SecurityConfig struct {
	SiteRunAsOwner       bool
	SessionSecret        string
	DataSecret           string
	SessionCookieName    string
	SessionHours         int
	SetupTokenRequired   bool
	RequireHTTPS         bool
	TrustedProxies       []string
	CheckProxy           bool
	SessionSecureCookies string
	CSRFEnabled          bool
	LoginRateLimitPerMin int
	BootstrapAdminUser   string
	BootstrapAdminEmail  string
	BootstrapAdminPass   string
}

type PathsConfig struct {
	StorageRoot         string
	DefaultSiteRoot     string
	LogRoot             string
	RuntimeRoot         string
	HTPasswdRoot        string
	BackupRoot          string
	CronDir             string
	NginxBinary         string
	NginxConfigDir      string
	NginxEnabledDir     string
	NginxAvailableDir   string
	SystemctlBinary     string
	LaunchctlBinary     string
	PlistDir            string
	RestrictedShellPath string
	RunuserBinary       string
	CertbotBinary       string
	UFWBinary           string
	FirewallCMDBinary   string
	IPTablesBinary      string
}

type IntegrationConfig struct {
	AdminerURL          string
	AdminerRunAs        string
	RedisInfoTimeoutSec int
	AlertWebhookURL     string
}

type FeatureConfig struct {
	EnableServiceManage bool
	EnableNginxManage   bool
	PlatformMode        string // "auto" (default) | "dryrun" — dryrun simulates all OS operations
}

type ManagedConfig struct {
	MariaDBAdminUser   string
	MariaDBAdminPass   string
	MariaDBAdminHost   string
	MariaDBAdminPort   int
	PostgresAdminUser  string
	PostgresAdminPass  string
	PostgresAdminHost  string
	PostgresAdminPort  int
	PostgresAdminDB    string
	FTPNoLoginShell    string
	ProFTPDConfDir     string
	ProFTPDServiceName string
	RedisServerBinary  string
	VarnishConfigDir   string
	VarnishServiceName string
	VarnishMainVCL     string
	VarnishIncludeVCL  string
	VarnishdBinary     string
	VarnishadmBinary   string
	VarnishAdminAddr   string
	VarnishSecretFile  string
}

func Load() (*Config, error) {
	cfg, err := Read()
	if err != nil {
		return nil, err
	}
	if err := cfg.prepareDirectories(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Read resolves configuration without provisioning any directories.
func Read() (*Config, error) {
	if err := loadEnvFiles(); err != nil {
		return nil, err
	}
	proxyList, configured := os.LookupEnv("PANEL_TRUSTED_PROXIES")
	requireHTTPS := getEnvBool("PANEL_REQUIRE_HTTPS", false)
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SITE_RUN_AS_OWNER"))) {
	case "", "0", "1", "on", "off", "true", "false", "yes", "no":
	default:
		return nil, errors.New("invalid SITE_RUN_AS_OWNER setting")
	}
	var proxies []string
	for _, raw := range strings.Split(proxyList, ",") {
		addr := strings.TrimSpace(raw)
		if addr == "" {
			continue
		}
		if net.ParseIP(addr) == nil {
			if _, _, err := net.ParseCIDR(addr); err != nil {
				return nil, fmt.Errorf("invalid PANEL_TRUSTED_PROXIES entry %q", addr)
			}
		}
		proxies = append(proxies, addr)
	}

	cfg := &Config{
		App: AppConfig{
			PanelRunAs:  os.Getenv("PANEL_RUN_AS"),
			Name:        getEnv("APP_NAME", "DeployCP"),
			Env:         getEnv("APP_ENV", "development"),
			Host:        getEnv("APP_HOST", "127.0.0.1"),
			Port:        getEnvInt("APP_PORT", 2024),
			BaseURL:     getEnv("APP_BASE_URL", "http://localhost:2024"),
			Version:     getEnv("APP_VERSION", version.Release),
			ReleaseRepo: getEnv("DEPLOYCP_REPO", "saiarlen/deployCP"),
		},
		Database: DatabaseConfig{
			SQLitePath: getEnv("SQLITE_PATH", "./storage/db/deploycp.sqlite"),
		},
		Security: SecurityConfig{
			SiteRunAsOwner:       getEnvBool("SITE_RUN_AS_OWNER", false),
			DataSecret:           os.Getenv("DATA_SECRET"),
			SessionSecret:        getEnv("SESSION_SECRET", "change-me-in-production-now"),
			SetupTokenRequired:   getEnvBool("SETUP_TOKEN_REQUIRED", false),
			RequireHTTPS:         requireHTTPS,
			CheckProxy:           configured || requireHTTPS,
			TrustedProxies:       proxies,
			SessionHours:         getEnvInt("SESSION_HOURS", 24),
			SessionCookieName:    getEnv("SESSION_COOKIE_NAME", "deploycp_session"),
			SessionSecureCookies: normalizeSecureCookieMode(getEnv("SESSION_SECURE_COOKIES", "auto")),
			CSRFEnabled:          getEnvBool("CSRF_ENABLED", true),
			LoginRateLimitPerMin: getEnvInt("LOGIN_RATE_LIMIT_PER_MIN", 20),
			BootstrapAdminUser:   getEnv("BOOTSTRAP_ADMIN_USERNAME", ""),
			BootstrapAdminEmail:  getEnv("BOOTSTRAP_ADMIN_EMAIL", ""),
			BootstrapAdminPass:   getEnv("BOOTSTRAP_ADMIN_PASSWORD", ""),
		},
		Paths: defaultPaths(),
		Integrations: IntegrationConfig{
			AdminerRunAs:        getEnv("ADMINER_RUN_AS", ""),
			AdminerURL:          getEnv("ADMINER_URL", "http://127.0.0.1:8081"),
			RedisInfoTimeoutSec: getEnvInt("REDIS_INFO_TIMEOUT_SEC", 3),
			AlertWebhookURL:     getEnv("ALERT_WEBHOOK_URL", ""),
		},
		Features: FeatureConfig{
			EnableServiceManage: getEnvBool("FEATURE_SERVICE_MANAGE", true),
			EnableNginxManage:   getEnvBool("FEATURE_NGINX_MANAGE", true),
			PlatformMode:        strings.ToLower(getEnv("PLATFORM_MODE", "auto")),
		},
		Managed: ManagedConfig{
			MariaDBAdminUser:   getEnv("MARIADB_ADMIN_USER", ""),
			MariaDBAdminPass:   getEnv("MARIADB_ADMIN_PASSWORD", ""),
			MariaDBAdminHost:   getEnv("MARIADB_ADMIN_HOST", "127.0.0.1"),
			MariaDBAdminPort:   getEnvInt("MARIADB_ADMIN_PORT", 3306),
			PostgresAdminUser:  getEnv("POSTGRES_ADMIN_USER", ""),
			PostgresAdminPass:  getEnv("POSTGRES_ADMIN_PASSWORD", ""),
			PostgresAdminHost:  getEnv("POSTGRES_ADMIN_HOST", "127.0.0.1"),
			PostgresAdminPort:  getEnvInt("POSTGRES_ADMIN_PORT", 5432),
			PostgresAdminDB:    getEnv("POSTGRES_ADMIN_DB", "postgres"),
			FTPNoLoginShell:    getEnv("FTP_NOLOGIN_SHELL", "/usr/sbin/nologin"),
			ProFTPDConfDir:     getEnv("PROFTPD_CONF_DIR", "/etc/proftpd/conf.d"),
			ProFTPDServiceName: getEnv("PROFTPD_SERVICE_NAME", "proftpd"),
			RedisServerBinary:  getEnv("REDIS_SERVER_BINARY", "/usr/bin/redis-server"),
			VarnishConfigDir:   getEnv("VARNISH_CONFIG_DIR", "/etc/varnish/deploycp.d"),
			VarnishServiceName: getEnv("VARNISH_SERVICE_NAME", "varnish"),
			VarnishMainVCL:     getEnv("VARNISH_MAIN_VCL", "/etc/varnish/default.vcl"),
			VarnishIncludeVCL:  getEnv("VARNISH_INCLUDE_VCL", "/etc/varnish/deploycp.d/deploycp.vcl"),
			VarnishdBinary:     getEnv("VARNISHD_BINARY", "/usr/sbin/varnishd"),
			VarnishadmBinary:   getEnv("VARNISHADM_BINARY", "/usr/bin/varnishadm"),
			VarnishAdminAddr:   getEnv("VARNISH_ADMIN_ADDR", "127.0.0.1:6082"),
			VarnishSecretFile:  getEnv("VARNISH_SECRET_FILE", "/etc/varnish/secret"),
		},
	}

	cfg.Paths.StorageRoot = getEnv("STORAGE_ROOT", cfg.Paths.StorageRoot)
	cfg.Paths.DefaultSiteRoot = getEnv("DEFAULT_SITE_ROOT", cfg.Paths.DefaultSiteRoot)
	cfg.Paths.LogRoot = getEnv("LOG_ROOT", cfg.Paths.LogRoot)
	cfg.Paths.RuntimeRoot = getEnv("RUNTIME_ROOT", cfg.Paths.RuntimeRoot)
	cfg.Paths.HTPasswdRoot = getEnv("HTPASSWD_ROOT", cfg.Paths.HTPasswdRoot)
	cfg.Paths.BackupRoot = getEnv("BACKUP_TARGET_DIR", defaultBackupRoot(cfg.Paths.DefaultSiteRoot, cfg.Paths.StorageRoot))
	cfg.Paths.CronDir = getEnv("CRON_DIR", cfg.Paths.CronDir)
	cfg.Paths.NginxBinary = getEnv("NGINX_BINARY", cfg.Paths.NginxBinary)
	cfg.Paths.NginxConfigDir = getEnv("NGINX_CONFIG_DIR", cfg.Paths.NginxConfigDir)
	cfg.Paths.NginxEnabledDir = getEnv("NGINX_ENABLED_DIR", cfg.Paths.NginxEnabledDir)
	cfg.Paths.NginxAvailableDir = getEnv("NGINX_AVAILABLE_DIR", cfg.Paths.NginxAvailableDir)
	cfg.Paths.SystemctlBinary = getEnv("SYSTEMCTL_BINARY", cfg.Paths.SystemctlBinary)
	cfg.Paths.LaunchctlBinary = getEnv("LAUNCHCTL_BINARY", cfg.Paths.LaunchctlBinary)
	cfg.Paths.PlistDir = getEnv("LAUNCHD_PLIST_DIR", cfg.Paths.PlistDir)
	cfg.Paths.RestrictedShellPath = getEnv("RESTRICTED_SHELL_PATH", cfg.Paths.RestrictedShellPath)
	cfg.Paths.RunuserBinary = getEnv("RUNUSER_BINARY", cfg.Paths.RunuserBinary)
	cfg.Paths.CertbotBinary = getEnv("CERTBOT_BINARY", cfg.Paths.CertbotBinary)
	cfg.Paths.UFWBinary = getEnv("UFW_BINARY", cfg.Paths.UFWBinary)
	cfg.Paths.FirewallCMDBinary = getEnv("FIREWALLCMD_BINARY", cfg.Paths.FirewallCMDBinary)
	cfg.Paths.IPTablesBinary = getEnv("IPTABLES_BINARY", cfg.Paths.IPTablesBinary)

	if cfg.Features.PlatformMode == "dryrun" {
		cfg.applyDryrunPaths()
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func loadEnvFiles() error {
	// Installed root commands never inherit a working directory's .env.
	// systemd supplies configuration to the unprivileged controller.
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe == "/opt/deploycp/bin/deploycp" {
		if os.Geteuid() == 0 {
			if godotenv.Overload("/etc/deploycp/config.env") != nil {
				return errors.New("cannot load /etc/deploycp/config.env")
			}
		}
		return nil
	}
	candidates := make([]string, 0, 4)
	if explicit := strings.TrimSpace(os.Getenv("DEPLOYCP_ENV_FILE")); explicit != "" {
		candidates = append(candidates, explicit)
	}
	candidates = append(candidates, ".env")
	if exePath, err := os.Executable(); err == nil && strings.TrimSpace(exePath) != "" {
		exeDir := filepath.Dir(exePath)
		candidates = append(candidates,
			filepath.Join(exeDir, ".env"),
			filepath.Join(filepath.Dir(exeDir), ".env"),
		)
	}
	seen := map[string]struct{}{}
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if _, ok := seen[candidate]; ok {
			continue
		}
		seen[candidate] = struct{}{}
		if _, err := os.Stat(candidate); err == nil {
			_ = godotenv.Overload(candidate)
		}
	}
	return nil
}

// applyDryrunPaths redirects system paths to local storage so dryrun mode
// never touches /etc, /usr/local, /Library, or any other privileged location.
func (c *Config) applyDryrunPaths() {
	root := c.Paths.StorageRoot
	if root == "" {
		root = "./storage"
	}
	c.Paths.NginxConfigDir = filepath.Join(root, "dryrun", "nginx")
	c.Paths.NginxAvailableDir = filepath.Join(root, "dryrun", "nginx", "sites-available")
	c.Paths.NginxEnabledDir = filepath.Join(root, "dryrun", "nginx", "sites-enabled")
	c.Paths.NginxBinary = "/bin/echo"
	c.Paths.SystemctlBinary = "/bin/echo"
	c.Paths.LaunchctlBinary = "/bin/echo"
	c.Paths.CronDir = filepath.Join(root, "dryrun", "cron.d")
	c.Paths.RuntimeRoot = filepath.Join(root, "dryrun", "runtimes")
	c.Paths.HTPasswdRoot = filepath.Join(root, "dryrun", "htpasswd")
	c.Paths.BackupRoot = filepath.Join(root, "dryrun", "backups")
	c.Paths.CertbotBinary = "/bin/echo"
	c.Paths.RunuserBinary = "/bin/echo"
	c.Paths.UFWBinary = "/bin/echo"
	c.Paths.FirewallCMDBinary = "/bin/echo"
	c.Paths.IPTablesBinary = "/bin/echo"
	c.Paths.PlistDir = filepath.Join(root, "dryrun", "launchd")
	c.Paths.RestrictedShellPath = filepath.Join(root, "dryrun", "bin", "deploycp-rshell")
	c.Managed.ProFTPDConfDir = filepath.Join(root, "dryrun", "proftpd", "conf.d")
	c.Managed.VarnishConfigDir = filepath.Join(root, "dryrun", "varnish")
	c.Managed.VarnishMainVCL = filepath.Join(root, "dryrun", "varnish", "default.vcl")
	c.Managed.VarnishIncludeVCL = filepath.Join(root, "dryrun", "varnish", "deploycp.vcl")
	c.Managed.VarnishdBinary = "/bin/echo"
	c.Managed.VarnishadmBinary = "/bin/echo"
	c.Managed.VarnishAdminAddr = "127.0.0.1:6082"
	c.Managed.VarnishSecretFile = filepath.Join(root, "dryrun", "varnish", "secret")
	c.Managed.RedisServerBinary = "/bin/echo"
}

func normalizeSecureCookieMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "yes", "on":
		return "true"
	case "false", "0", "no", "off":
		return "false"
	default:
		return "auto"
	}
}

// StorageKey preserves existing ciphertext on upgrades that predate DATA_SECRET.
// Rotating the login key is safe after the original key has been pinned here.
func (s SecurityConfig) StorageKey() string {
	if s.DataSecret != "" {
		return s.DataSecret
	}
	return s.SessionSecret
}

func (c *Config) Validate() error {
	var errs []string
	if key := c.Security.DataSecret; key != "" && (len(strings.TrimSpace(key)) < 32 || strings.HasPrefix(strings.TrimSpace(key), "change-") || key == c.Security.SessionSecret) {
		errs = append(errs, "DATA_SECRET must be a separate key of at least 32 characters")
	}
	if c.Security.SessionSecret == "" || len(c.Security.SessionSecret) < 16 {
		errs = append(errs, "SESSION_SECRET must be at least 16 characters")
	}
	if strings.EqualFold(c.App.Env, "production") {
		secret := strings.TrimSpace(c.Security.SessionSecret)
		if len(secret) < 32 || strings.HasPrefix(secret, "change-") {
			errs = append(errs, "production requires a unique SESSION_SECRET of at least 32 characters")
		}
		if !c.Security.SetupTokenRequired && c.Security.BootstrapAdminPass == "" {
			errs = append(errs, "production requires protected administrator setup")
		}
		if !c.Security.CSRFEnabled {
			errs = append(errs, "production requires CSRF protection")
		}
		if !c.Security.RequireHTTPS && c.App.Host != "127.0.0.1" && c.App.Host != "localhost" && c.App.Host != "::1" {
			errs = append(errs, "public panel listeners require HTTPS")
		}
	}
	if c.Security.SessionHours < 1 || c.Security.SessionHours > 720 {
		errs = append(errs, "SESSION_HOURS must be between 1 and 720")
	}
	if c.App.Port < 1 || c.App.Port > 65535 {
		errs = append(errs, "APP_PORT must be a valid TCP port")
	}
	if !strings.Contains(c.Database.SQLitePath, ".sqlite") && !strings.Contains(c.Database.SQLitePath, ".db") {
		errs = append(errs, "SQLITE_PATH should be a sqlite file path")
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func (c *Config) prepareDirectories() error {
	dirs := []string{
		filepath.Dir(c.Database.SQLitePath),
		c.Paths.StorageRoot,
		c.Paths.DefaultSiteRoot,
		c.Paths.LogRoot,
		c.Paths.RuntimeRoot,
		c.Paths.HTPasswdRoot,
		c.Paths.BackupRoot,
		filepath.Join(c.Paths.StorageRoot, "generated"),
		filepath.Join(c.Paths.StorageRoot, "ssl"),
	}
	if c.Features.PlatformMode == "dryrun" {
		dirs = append(dirs,
			c.Paths.NginxConfigDir,
			c.Paths.NginxAvailableDir,
			c.Paths.NginxEnabledDir,
			c.Paths.CronDir,
			c.Managed.ProFTPDConfDir,
			c.Managed.VarnishConfigDir,
			filepath.Dir(c.Managed.VarnishMainVCL),
			filepath.Dir(c.Managed.VarnishIncludeVCL),
			c.Paths.PlistDir,
			filepath.Dir(c.Paths.RestrictedShellPath),
		)
	}
	for _, d := range dirs {
		if d == "" {
			continue
		}
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fmt.Errorf("create directory %s: %w", d, err)
		}
	}
	if c.Features.PlatformMode == "dryrun" {
		if err := ensureDryrunFile(c.Managed.VarnishIncludeVCL, "sub deploycp_recv {\n}\n\nsub deploycp_backend_response {\n}\n"); err != nil {
			return err
		}
		if err := ensureDryrunFile(c.Managed.VarnishMainVCL, fmt.Sprintf("vcl 4.1;\ninclude %q;\n\nsub vcl_recv {\n    call deploycp_recv;\n}\n\nsub vcl_backend_response {\n    call deploycp_backend_response;\n}\n", c.Managed.VarnishIncludeVCL)); err != nil {
			return err
		}
	}
	return nil
}

func ensureDryrunFile(path string, content string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write dryrun file %s: %w", path, err)
	}
	return nil
}

func defaultPaths() PathsConfig {
	if runtime.GOOS == "darwin" {
		return PathsConfig{
			StorageRoot:         "./storage",
			DefaultSiteRoot:     "./storage/sites",
			LogRoot:             "./storage/logs",
			RuntimeRoot:         "./storage/runtimes",
			HTPasswdRoot:        "./storage/generated/htpasswd",
			BackupRoot:          "./storage/backups",
			CronDir:             "/etc/cron.d",
			NginxBinary:         "/opt/homebrew/bin/nginx",
			NginxConfigDir:      "/opt/homebrew/etc/nginx",
			NginxEnabledDir:     "/opt/homebrew/etc/nginx/servers-enabled",
			NginxAvailableDir:   "/opt/homebrew/etc/nginx/servers-available",
			SystemctlBinary:     "/bin/false",
			LaunchctlBinary:     "/bin/launchctl",
			PlistDir:            "/Library/LaunchDaemons",
			RestrictedShellPath: "/usr/local/bin/deploycp-rshell",
			RunuserBinary:       "/usr/bin/su",
			CertbotBinary:       "/opt/homebrew/bin/certbot",
			UFWBinary:           "/opt/homebrew/bin/ufw",
			FirewallCMDBinary:   "/opt/homebrew/bin/firewall-cmd",
			IPTablesBinary:      "/opt/homebrew/bin/iptables",
		}
	}

	return PathsConfig{
		StorageRoot:         "./storage",
		DefaultSiteRoot:     "/home/deploycp-sites",
		LogRoot:             "./storage/logs",
		RuntimeRoot:         "./storage/runtimes",
		HTPasswdRoot:        "./storage/generated/htpasswd",
		BackupRoot:          "/var/lib/deploycp/backups",
		CronDir:             "/etc/cron.d",
		NginxBinary:         "/usr/sbin/nginx",
		NginxConfigDir:      "/etc/nginx",
		NginxEnabledDir:     "/etc/nginx/sites-enabled",
		NginxAvailableDir:   "/etc/nginx/sites-available",
		SystemctlBinary:     "/bin/systemctl",
		LaunchctlBinary:     "/bin/false",
		PlistDir:            "/Library/LaunchDaemons",
		RestrictedShellPath: "/usr/local/bin/deploycp-rshell",
		RunuserBinary:       "/usr/sbin/runuser",
		CertbotBinary:       "/usr/bin/certbot",
		UFWBinary:           "/usr/sbin/ufw",
		FirewallCMDBinary:   "/usr/bin/firewall-cmd",
		IPTablesBinary:      "/usr/sbin/iptables",
	}
}

func defaultBackupRoot(defaultSiteRoot, storageRoot string) string {
	defaultSiteRoot = filepath.Clean(strings.TrimSpace(defaultSiteRoot))
	if defaultSiteRoot == "/home/deploycp-sites" {
		return filepath.Join(storageRoot, "backups")
	}
	if defaultSiteRoot != "" && defaultSiteRoot != "." {
		parent := filepath.Dir(defaultSiteRoot)
		if parent != "." && parent != string(filepath.Separator) {
			return filepath.Join(parent, "backups")
		}
	}
	storageRoot = strings.TrimSpace(storageRoot)
	if storageRoot == "" {
		storageRoot = "./storage"
	}
	return filepath.Join(storageRoot, "backups")
}

func getEnv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok {
		return strings.TrimSpace(v)
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	v := getEnv(key, "")
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func getEnvBool(key string, fallback bool) bool {
	v := strings.ToLower(getEnv(key, ""))
	if v == "" {
		return fallback
	}
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

// The separated controller reads the installer URL once. A hostname change
// only overrides the effective URL, leaving the root-owned environment alone.
func (a *AppConfig) InitPanelDomain(name string) {
	a.panelURL = new(atomic.Pointer[string])
	a.SetPanelDomain(name)
}
func (a *AppConfig) SetPanelDomain(name string) {
	if a.panelURL == nil {
		return
	}
	if name == "" {
		a.panelURL.Store(nil)
		return
	}
	url := "https://" + name
	a.panelURL.Store(&url)
}
func (a *AppConfig) EffectiveURL() string {
	if a.panelURL != nil {
		if value := a.panelURL.Load(); value != nil {
			return *value
		}
	}
	return a.BaseURL
}
