package services

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"deploycp/internal/config"
	"deploycp/internal/models"
	"deploycp/internal/platform"
	"deploycp/internal/platform/dryrun"
	"deploycp/internal/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type rejectingNginxManager struct{}

func (rejectingNginxManager) Validate(context.Context, string) error {
	return errors.New("invalid staged config")
}
func (rejectingNginxManager) Reload(context.Context, string) error { return nil }

type nginxOnlyAdapter struct {
	platform.Adapter
	manager platform.NginxManager
}

func (a nginxOnlyAdapter) Nginx() platform.NginxManager { return a.manager }

type sharedAccessRecorder struct {
	platform.UserManager
	root    string
	owner   string
	group   string
	members []string
}

func (r *sharedAccessRecorder) SyncSharedAccess(_ context.Context, root, primaryUser, groupName string, members []string) error {
	r.root = root
	r.owner = primaryUser
	r.group = groupName
	r.members = append([]string(nil), members...)
	return nil
}

type usersOnlyAdapter struct {
	platform.Adapter
	users platform.UserManager
}

func (a usersOnlyAdapter) Users() platform.UserManager { return a.users }

func TestNginxTransactionRestoresPreviousConfigOnValidationFailure(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "site.conf")
	if err := os.WriteFile(configPath, []byte("old config\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := &WebsiteService{
		cfg:     &config.Config{Paths: config.PathsConfig{NginxBinary: "/usr/sbin/nginx"}},
		adapter: nginxOnlyAdapter{manager: rejectingNginxManager{}},
	}
	err := svc.applyNginxTransaction(context.Background(), []string{configPath}, func() error {
		return os.WriteFile(configPath, []byte("broken config\n"), 0o644)
	})
	if err == nil {
		t.Fatal("expected staged nginx validation to fail")
	}
	content, readErr := os.ReadFile(configPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(content) != "old config\n" {
		t.Fatalf("nginx rollback content = %q", content)
	}
}

func TestSiteUserUsesPlatformHome(t *testing.T) {
	platformHome := "/home/deploycp-sites/example.test"
	cases := []struct {
		name string
		user models.SiteUser
		want bool
	}{
		{name: "matching home", user: models.SiteUser{HomeDirectory: platformHome}, want: true},
		{name: "matching allowed root", user: models.SiteUser{AllowedRoot: platformHome}, want: true},
		{name: "cleaned matching home", user: models.SiteUser{HomeDirectory: platformHome + "/."}, want: true},
		{name: "different platform", user: models.SiteUser{HomeDirectory: "/home/deploycp-sites/other.test"}, want: false},
		{name: "nested directory", user: models.SiteUser{HomeDirectory: platformHome + "/htdocs"}, want: false},
		{name: "empty paths", user: models.SiteUser{}, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := siteUserUsesPlatformHome(tc.user, platformHome); got != tc.want {
				t.Fatalf("siteUserUsesPlatformHome() = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestSelectSharedAccessOwnerUsesScopedUserWhenNoPrimaryExists(t *testing.T) {
	if got := selectSharedAccessOwner("", "launchpadmainusr"); got != "launchpadmainusr" {
		t.Fatalf("owner without primary = %q", got)
	}
	if got := selectSharedAccessOwner("primaryuser", "launchpadmainusr"); got != "primaryuser" {
		t.Fatalf("owner with primary = %q", got)
	}
}

func TestEnsureWebsiteFilesystemAssignsPathScopedUserWithoutPrimary(t *testing.T) {
	tmp := t.TempDir()
	db, err := gorm.Open(sqlite.Open(filepath.Join(tmp, "deploycp.sqlite")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Website{}, &models.SiteUser{}, &models.FTPUser{}); err != nil {
		t.Fatalf("migrate db: %v", err)
	}
	repos := repositories.New(db, "isolated-test-secret")
	platformHome := filepath.Join(tmp, "sites", "example.test")
	site := &models.Website{Name: "example.test", RootPath: filepath.Join(platformHome, "htdocs"), Type: "static"}
	if err := db.Create(site).Error; err != nil {
		t.Fatalf("create platform: %v", err)
	}
	if err := repos.SiteUsers.Create(&models.SiteUser{
		Username:      "launchpadmainusr",
		HomeDirectory: platformHome,
		AllowedRoot:   platformHome,
		Shell:         "/usr/local/bin/deploycp-rshell",
		IsActive:      true,
		SSHEnabled:    true,
	}); err != nil {
		t.Fatalf("create path-scoped user: %v", err)
	}
	recorder := &sharedAccessRecorder{}
	svc := &WebsiteService{
		cfg:       &config.Config{Paths: config.PathsConfig{RestrictedShellPath: "/usr/local/bin/deploycp-rshell"}},
		siteUsers: repos.SiteUsers,
		ftpUsers:  repos.FTPUsers,
		adapter:   usersOnlyAdapter{users: recorder},
	}
	if err := svc.ensureWebsiteFilesystem(context.Background(), site); err != nil {
		t.Fatalf("ensure platform filesystem: %v", err)
	}
	if recorder.owner != "launchpadmainusr" {
		t.Fatalf("shared access owner = %q", recorder.owner)
	}
	if recorder.root != platformHome || recorder.group != websiteSharedGroup(site.ID) {
		t.Fatalf("shared access target = root %q group %q", recorder.root, recorder.group)
	}
	if len(recorder.members) != 1 || recorder.members[0] != "launchpadmainusr" {
		t.Fatalf("shared access members = %#v", recorder.members)
	}
}

func TestUpdatePhpSettingsRewritesNginxSocket(t *testing.T) {
	tmp := t.TempDir()
	cfg := &config.Config{}
	cfg.Features.PlatformMode = "dryrun"
	cfg.Features.EnableNginxManage = true
	cfg.Paths.NginxAvailableDir = filepath.Join(tmp, "sites-available")
	cfg.Paths.NginxEnabledDir = filepath.Join(tmp, "sites-enabled")
	cfg.Paths.NginxBinary = "/bin/echo"

	db, err := gorm.Open(sqlite.Open(filepath.Join(tmp, "deploycp.sqlite")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Website{}, &models.WebsiteDomain{}, &models.NginxSiteConfig{}, &models.AuditLog{}, &models.ActivityLog{}); err != nil {
		t.Fatalf("migrate db: %v", err)
	}
	repos := repositories.New(db, "isolated-test-secret")
	audit := NewAuditService(repos.Audit, repos.Activity)
	svc := NewWebsiteService(
		cfg,
		repos.Websites,
		repos.NginxSites,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		dryrun.New(cfg),
		audit,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
	)
	site := &models.Website{
		Name:          "example.com",
		RootPath:      filepath.Join(tmp, "sites", "example.com", "htdocs"),
		Type:          "php",
		PHPVersion:    "8.3",
		AccessLogPath: filepath.Join(tmp, "sites", "example.com", "logs", "access.log"),
		ErrorLogPath:  filepath.Join(tmp, "sites", "example.com", "logs", "error.log"),
		Enabled:       true,
	}
	if err := repos.Websites.Create(site, []string{"example.com"}); err != nil {
		t.Fatalf("create website: %v", err)
	}
	if err := svc.RefreshConfig(context.Background(), site.ID); err != nil {
		t.Fatalf("refresh config: %v", err)
	}
	configPath := filepath.Join(cfg.Paths.NginxAvailableDir, "example.com.conf")
	before, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read initial config: %v", err)
	}
	if !strings.Contains(string(before), "8.3-fpm.sock") {
		t.Fatalf("initial config does not contain php8.3 socket:\n%s", before)
	}
	catchall, err := os.ReadFile(filepath.Join(cfg.Paths.NginxAvailableDir, "00-deploycp-catchall.conf"))
	if err != nil {
		t.Fatalf("read unknown-host catchall: %v", err)
	}
	catchallText := string(catchall)
	if _, err := os.Stat("/etc/redhat-release"); err == nil && strings.Contains(catchallText, "server_name _;") {
		t.Fatal("catchall conflicts with the stock Enterprise Linux server name")
	}
	if !strings.Contains(catchallText, "listen 443 ssl default_server;") ||
		(!strings.Contains(catchallText, "ssl_reject_handshake on;") &&
			(!strings.Contains(catchallText, "ssl_certificate ") || !strings.Contains(catchallText, "return 444;"))) {
		t.Fatalf("catchall does not reject unknown TLS hosts:\n%s", catchall)
	}

	if err := svc.UpdatePhpSettings(context.Background(), site.ID, "8.4", PhpSettingsData{
		MemoryLimit:          "512M",
		MaxExecutionTime:     "120",
		MaxInputTime:         "60",
		MaxInputVars:         "5000",
		PostMaxSize:          "128M",
		UploadMaxFilesize:    "64M",
		AdditionalDirectives: "display_errors = Off",
	}, nil, ""); err != nil {
		t.Fatalf("update php settings: %v", err)
	}
	after, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read updated config: %v", err)
	}
	if !strings.Contains(string(after), "8.4-fpm.sock") {
		t.Fatalf("updated config does not contain php8.4 socket:\n%s", after)
	}
	if strings.Contains(string(after), "8.3-fpm.sock") {
		t.Fatalf("updated config still contains old php8.3 socket:\n%s", after)
	}
	userINI, err := os.ReadFile(filepath.Join(site.RootPath, ".user.ini"))
	if err != nil {
		t.Fatalf("read .user.ini: %v", err)
	}
	userINIText := string(userINI)
	for _, want := range []string{
		"memory_limit = 512M",
		"max_execution_time = 120",
		"max_input_vars = 5000",
		"post_max_size = 128M",
		"upload_max_filesize = 64M",
		"display_errors = Off",
	} {
		if !strings.Contains(userINIText, want) {
			t.Fatalf(".user.ini missing %q:\n%s", want, userINIText)
		}
	}
}

func TestNormalizePHPAdditionalDirectivesRejectsInvalidLines(t *testing.T) {
	if _, err := normalizePHPAdditionalDirectives("[bad]\ndisplay_errors = Off"); err == nil {
		t.Fatalf("expected section syntax to be rejected")
	}
	if _, err := normalizePHPAdditionalDirectives("display_errors Off"); err == nil {
		t.Fatalf("expected missing equals syntax to be rejected")
	}
}

func TestClientMaxBodySizeFromNginxConfig(t *testing.T) {
	for _, test := range []struct {
		name    string
		content string
		want    string
		ok      bool
	}{
		{name: "manual server directive", content: "server {\n  client_max_body_size 256m;\n}", want: "256M", ok: true},
		{name: "nested location directive", content: "server {\n  location /uploads {\n    client_max_body_size 1G;\n  }\n}", ok: false},
		{name: "invalid zero value", content: "client_max_body_size 0;", ok: false},
		{name: "missing directive", content: "server { listen 80; }", ok: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, ok := ClientMaxBodySizeFromNginxConfig(test.content)
			if got != test.want || ok != test.ok {
				t.Fatalf("ClientMaxBodySizeFromNginxConfig() = (%q, %t), want (%q, %t)", got, ok, test.want, test.ok)
			}
		})
	}
}

func TestManagedMaintenanceSettings(t *testing.T) {
	site := &models.Website{Enabled: true}
	in := WebsiteInput{MaintenanceMessage: "Back soon", MaintenanceBypassIPs: "192.0.2.1/24, 192.0.2.0/24, ::1"}
	if err := setManagedMaintenance(site, in); err != nil || site.MaintenanceMessage != "Back soon" || site.MaintenanceBypassIPs != "192.0.2.0/24\n::1" {
		t.Fatalf("settings not preserved: %q / %q, %v", site.MaintenanceMessage, site.MaintenanceBypassIPs, err)
	}
	if err := setManagedMaintenance(site, WebsiteInput{}); err != nil || site.MaintenanceMessage != "" || site.MaintenanceBypassIPs != "" || !site.Enabled {
		t.Fatal("clearing maintenance preferences should leave the live site enabled")
	}
}

func TestManagedLaunchPatchAndStatus(t *testing.T) {
	vars := []models.AppEnvVar{{Key: "HOST", Value: "127.0.0.1"}, {Key: "SECRET", Value: "retained"}, {Key: "OLD", Value: "delete"}}
	env, err := patchEnvironment(vars, "NEW=a=b\r\n", "OLD")
	if err != nil || env["HOST"] != "127.0.0.1" || env["NEW"] != "a=b" || env["SECRET"] != "retained" || len(env) != 3 {
		t.Fatal("failed environment patch")
	}
	for _, s := range []string{"X", "A=b\nA=c", "LD_PRELOAD=x", "PATH=x", "HOST=x", "PORT=1", "RUNTIME_VERSION=2", "KEY='"} {
		if _, e := patchEnvironment(vars, s, ""); e == nil {
			t.Fatal(s)
		}
	}
	if _, e := patchEnvironment(vars, "NEW=3", "NEW"); e == nil {
		t.Fatal("ambiguous patch")
	}
	if state, auto := appState(platform.ServiceStatus{Active: true}, errors.New("offline")); state != "Unknown" || auto != "Unknown" {
		t.Fatal(state)
	}
	for unit, want := range map[string]string{"enabled": "Enabled", "disabled": "Disabled", "enabled-runtime": "Temporary", "masked": "Masked", "masked-runtime": "Masked", "static": "Unknown"} {
		if _, got := appState(platform.ServiceStatus{UnitFileState: unit}, nil); got != want {
			t.Errorf("autostart for %s: got %s, want %s", unit, got, want)
		}
	}
	for state, label := range map[string]string{"inactive": "Stopped", "failed": "Failed", "activating": "Starting", "": "Unknown"} {
		if value, auto := appState(platform.ServiceStatus{ActiveState: state, UnitFileState: "enabled"}, nil); value != label || auto != "Enabled" {
			t.Fatal(state)
		}
	}
}

func TestExternalRedisNamespaces(t *testing.T) {
	db, e := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "redis.sqlite")), &gorm.Config{})
	if e != nil {
		t.Fatal(e)
	}
	pool, e := db.DB()
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	if e = db.AutoMigrate(&models.RedisConnection{}); e != nil {
		t.Fatal(e)
	}
	svc := DatabaseService{redisRepo: repositories.New(db, "").Redis}
	if e = svc.redisRepo.Create(&models.RedisConnection{Host: "redis.test", Port: 6380, DB: 3}); e != nil {
		t.Fatal(e)
	}
	for port, want := range map[int]int{6379: 3, 6380: 4} {
		if got, changed, e := svc.ensureRedisDBUnique("REDIS.TEST", port, 3); e != nil || got != want || changed != (port == 6380) {
			t.Fatal(port, got, changed, e)
		}
	}
}

func TestManagedPHPControls(t *testing.T) {
	p, e := managedPHPOverrides("LOG_ERRORS = On\nexpose_php=off\nsession.cookie_httponly=On\nsession.cookie_secure=On")
	if e != nil || !p.LogErrors || !p.HideVersion || !p.CookieHTTPOnly || !p.CookieSecure {
		t.Fatal(p, e)
	}
	for _, bad := range []string{"expose_php=on", "session.cookie_secure=Off", "log_errors=On\nLOG_ERRORS=On", "auto_prepend_file=abc.php"} {
		if _, e = managedPHPOverrides(bad); e == nil {
			t.Fatal(bad)
		}
	}
}

func TestPlatformLogTailCountsEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.log")
	for _, tc := range []struct {
		text string
		n    int
		want string
	}{
		{"one\ntwo\n", 1, "two\n"},
		{"one\ntwo", 1, "two"},
		{"one\r\ntwo\r\n", 1, "two\r\n"},
		{"one\n\n", 1, "\n"},
		{"\n", 1, "\n"},
		{"", 100, ""},
		{strings.Repeat("entry\n", 201), 100, strings.Repeat("entry\n", 100)},
		{"first\n" + strings.Repeat("a", 16383) + "\n", 1, strings.Repeat("a", 16383) + "\n"},
	} {
		if err := os.WriteFile(path, []byte(tc.text), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := tailFile(path, tc.n); err != nil || got != tc.want {
			t.Fatalf("tail of %d bytes with %d lines: got %d bytes, want %d, err %v", len(tc.text), tc.n, len(got), len(tc.want), err)
		}
	}
}
