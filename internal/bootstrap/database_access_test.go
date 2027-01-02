package bootstrap

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"deploycp/internal/config"
	"deploycp/internal/jobs"
	"deploycp/internal/middleware"
	"deploycp/internal/models"
	"deploycp/internal/repositories"
	"deploycp/internal/services"
	"deploycp/internal/utils"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/session"
	storage "github.com/gofiber/storage/sqlite3/v2"
	"github.com/pquerna/otp/totp"
)

func TestGeneralDirectoryKeepsDomains(t *testing.T) {
	app := testPanel(t, false)
	site := models.Website{Name: "example", Type: "static", RootPath: "/site/htdocs", Domains: []models.WebsiteDomain{
		{Domain: "alias.test"}, {Domain: "main.test", Primary: true, SSLReady: true},
	}}
	if err := app.DB.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	repo := app.Repos.Websites
	load := func() *models.Website {
		t.Helper()
		row, err := repo.Find(site.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(row.Domains) != 2 {
			t.Fatalf("unexpected domains: %+v", row.Domains)
		}
		return row
	}
	before := load()
	before.RootPath += "/build"
	if err := repo.Update(before, []string{before.Domains[0].Domain, before.Domains[1].Domain}); err != nil {
		t.Fatal(err)
	}
	after := load()
	if after.RootPath != before.RootPath {
		t.Fatal("directory change was lost")
	}
	for i, d := range after.Domains {
		old := before.Domains[i]
		if d.ID != old.ID || d.Domain != old.Domain || d.Primary != old.Primary || d.SSLReady != old.SSLReady {
			t.Fatalf("directory change replaced domain %+v with %+v", old, d)
		}
	}
	if err := repo.Update(after, []string{"main.test", "new.test"}); err != nil {
		t.Fatal(err)
	}
	if got := load().Domains; got[0].Domain != "main.test" || !got[0].Primary || got[1].Domain != "new.test" {
		t.Fatalf("explicit domain change ignored: %+v", got)
	}
}

func TestDatabasePolicyPersistsAcrossRestart(t *testing.T) {
	cfg, db := existingDB(t)
	if err := db.Create(&models.User{Username: "existing", Email: "user@example.invalid", PasswordHash: "preserve"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrate(cfg, db); err != nil {
		t.Fatal(err)
	}
	var item models.Setting
	if err := db.Where("key=?", services.DatabaseAccessKey).First(&item).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(item.Value, `"auto_login":false`) || strings.Count(item.Value, `"admin"`) != 3 {
		t.Fatal(item.Value)
	}
}

func testPanel(t *testing.T, initial bool) *Application {
	t.Helper()
	return testPanelSecurity(t, initial, initial)
}

func testPanelSecurity(t *testing.T, initial, csrfEnabled bool) *Application {
	t.Helper()
	root := t.TempDir()
	templates, err := filepath.Abs("../../frontend")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(templates, filepath.Join(root, "frontend")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	t.Setenv("PLATFORM_MODE", "dryrun")
	t.Setenv("DEPLOYCP_ENV_FILE", "")
	t.Setenv("DEPLOYCP_DB_LOG_LEVEL", "silent")
	t.Setenv("BOOTSTRAP_ADMIN_USERNAME", "fixture")
	t.Setenv("BOOTSTRAP_ADMIN_PASSWORD", "fixture-local-test")
	t.Setenv("STORAGE_ROOT", root)
	t.Setenv("LOG_ROOT", filepath.Join(root, "logs"))
	t.Setenv("DEFAULT_SITE_ROOT", filepath.Join(root, "sites"))
	t.Setenv("SQLITE_PATH", filepath.Join(root, "panel.sqlite"))
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if initial {
		cfg.Security.BootstrapAdminUser = ""
		cfg.Security.BootstrapAdminPass = ""
		cfg.Security.SetupTokenRequired = true
	}
	cfg.Security.CSRFEnabled = csrfEnabled
	app, err := BuildConfigured(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := app.DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	return app
}

func panelRequests(t *testing.T, app *Application, clientIP ...string) (func(uint) *http.Cookie, func(*http.Cookie, string, string, string, int) string) {
	t.Helper()
	cfg := app.Config
	// Use a separate in-process test app to issue fixture sessions through
	// the same store as the real handlers. No login endpoint is exposed.
	sessionFor := func(id uint) *http.Cookie {
		issuer := fiber.New()
		issuer.Get("/", func(c *fiber.Ctx) error { return app.Sessions.SetUserID(c, id) })
		req := httptest.NewRequest("GET", "/", nil)
		req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh) Chrome/120.0")
		res, err := issuer.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		for _, cookie := range res.Cookies() {
			if cookie.Name == cfg.Security.SessionCookieName {
				return cookie
			}
		}
		t.Fatal("no session")
		return nil
	}

	request := func(who *http.Cookie, method, path, form string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(form))
		req.AddCookie(who)
		if len(clientIP) > 0 {
			req.Header.Set("X-Real-IP", clientIP[0])
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		resp, err := app.Fiber.Test(req, 20000)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != want {
			t.Fatalf("%s %s = %d want %d: %.200s", method, path, resp.StatusCode, want, body)
		}
		return string(body)
	}
	return sessionFor, request
}

func TestAccessFormReturnTabs(t *testing.T) {
	app := testPanel(t, false)
	sessionFor, _ := panelRequests(t, app)
	admin := sessionFor(1)
	site := models.Website{Name: "site.test", Type: "static", Enabled: true, RootPath: t.TempDir(), Domains: []models.WebsiteDomain{{Domain: "site.test", Primary: true}}}
	if err := app.DB.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct{ path, body, tab string }{
		{"/manage/domain", "domain=", "ssl"},
		{"", "type=static&maintenance_bypass_ips=invalid", "security"},
		{"", "type=static&maintenance_bypass_ips=192.0.2.1&maintenance_message=Testing", "security"},
	} {
		path := fmt.Sprintf("/websites/%d%s", site.ID, step.path)
		req := httptest.NewRequest("POST", path, strings.NewReader(step.body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(admin)
		res, err := app.Fiber.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if got, want := res.Header.Get("Location"), utils.PlatformShowURLWithAnchor("website", site.ID, step.tab); got != want {
			t.Fatalf("%s returned %d %q, want %q", path, res.StatusCode, got, want)
		}
	}
	saved, err := app.Repos.Websites.Find(site.ID)
	if err != nil || saved.MaintenanceMessage != "Testing" || saved.MaintenanceBypassIPs != "192.0.2.1" || !saved.Enabled || len(saved.Domains) != 1 || saved.Domains[0].Domain != "site.test" {
		t.Fatalf("maintenance did not preserve the enabled site and domain: %v", err)
	}
}

func TestRuntimeQuota(t *testing.T) {
	app := testPanel(t, false)
	sessionFor, request := panelRequests(t, app)
	admin := sessionFor(1)
	root := t.TempDir()
	site := models.Website{Name: "runtime.test", RootPath: root, AppWorkingDirectory: root, Type: "proxy", Host: "127.0.0.1", Port: 19080, AppRuntime: "binary", BinaryPath: "/bin/true", ProcessManager: "systemd", ServiceName: "deploycp-test", CPUQuota: 150, MaxMemory: "512M"}
	if err := app.DB.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	runtimePage := request(admin, "GET", utils.PlatformShowURL("website", site.ID)+"?tab=settings", "", 200)
	if !strings.Contains(runtimePage, `name="cpu_quota"`) || !strings.Contains(runtimePage, `value="150"`) {
		t.Fatal("missing saved quota")
	}
	for _, kind := range []string{"app", "website"} {
		req := httptest.NewRequest("POST", fmt.Sprintf("/apps/%d/actions/restart", site.ID), nil)
		req.AddCookie(admin)
		if kind == "website" {
			req.Header.Set("Referer", utils.PlatformShowURL(kind, site.ID))
		}
		res, err := app.Fiber.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if got, want := res.Header.Get("Location"), utils.PlatformShowURLWithAnchor(kind, site.ID, "runtime"); got != want {
			t.Fatalf("service action redirected to %q, want %q", got, want)
		}
	}
	path := fmt.Sprintf("/apps/%d/manage/runtime-settings", site.ID)
	for _, tc := range []struct {
		q    string
		want int
	}{{"", 150}, {"&cpu_quota=-1", 150}, {"&cpu_quota=wrong", 150}, {"&cpu_quota=200", 200}, {"&cpu_quota=0", 0}} {
		request(admin, "POST", path, "process_manager=systemd&port=19080&max_memory=512M"+tc.q, 302)
		item, err := app.Repos.GoApps.Find(site.ID)
		if err != nil || item.CPUQuota != tc.want || item.MaxMemory != "512M" {
			t.Fatalf("quota %q expected %d with 512M, got %+v %v", tc.q, tc.want, item, err)
		}
	}
}

func TestDatabaseAccessSettingsAndRoutes(t *testing.T) {
	app := testPanel(t, false)
	cfg := app.Config
	policy, err := app.SettingsService.DatabaseAccess()
	if err != nil || policy != services.InitialDatabaseAccess() {
		t.Fatalf("fresh policy %+v: %v", policy, err)
	}
	if err := app.DB.Exec("INSERT INTO users (username,email,password_hash,role,is_admin,is_active) VALUES ('manager','manager@example.invalid','test','site_manager',0,1)").Error; err != nil {
		t.Fatal(err)
	}
	sessionFor, request := panelRequests(t, app)
	admin, manager := sessionFor(1), sessionFor(2)
	loginPage := request(&http.Cookie{Name: "guest", Value: "test"}, "GET", "/login", "", 200)
	if strings.Contains(loginPage, "verification_code") || !strings.Contains(loginPage, "captcha_answer") {
		t.Fatal("unexpected credentials step")
	}
	second := sessionFor(1)
	profile := request(admin, "GET", "/profile", "", 200)
	if !strings.Contains(profile, "This device") || !strings.Contains(profile, "Sign out other devices") || strings.Contains(profile, second.Value) {
		t.Fatal("profile did not render active devices safely")
	}
	others, err := app.Repos.Sessions.ListActive(1)
	if err != nil || len(others) != 2 {
		t.Fatalf("sessions %v %v", others, err)
	}
	revoke := fmt.Sprintf("/profile/sessions/%d/revoke", others[0].ID)
	request(manager, "POST", revoke, "", 302)
	request(second, "GET", "/profile", "", 200)
	request(admin, "POST", revoke, "", 302)
	request(second, "GET", "/profile", "", 401)
	third := sessionFor(1)
	request(admin, "POST", "/profile/sessions/others/revoke", "", 302)
	request(third, "GET", "/profile", "", 401)
	request(manager, "GET", "/profile", "", 200)
	expiring := sessionFor(1)
	if err := app.DB.Model(&models.AuthSession{}).Where("user_id = ? AND id > ?", 1, others[0].ID).Update("expires_at", time.Now().UTC().Add(-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	request(expiring, "GET", "/profile", "", 401)
	t.Run("OptionalAuthenticator", func(t *testing.T) {
		other := sessionFor(1)
		const password = "fixture-local-test"
		enrollment := request(admin, "POST", "/profile/factor/start", "password="+password, 200)
		first := func(pattern string) string {
			match := regexp.MustCompile(pattern).FindStringSubmatch(enrollment)
			if len(match) != 2 {
				t.Fatal("missing enrollment field")
			}
			return html.UnescapeString(match[1])
		}
		secret := first("<code[^>]*>([A-Z2-7]+)</code>")
		ticket := first("name=\"ticket\" value=\"([^\"]+)\"")
		code, err := totp.GenerateCode(secret, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		fields := url.Values{"ticket": {ticket}, "code": {code}}
		request(other, "POST", "/profile/factor/confirm", fields.Encode(), 302)
		if f, err := app.Repos.Users.Factor(1); err != nil || f != nil {
			t.Fatal("ticket accepted for different session")
		}
		recovery := request(admin, "POST", "/profile/factor/confirm", fields.Encode(), 200)
		request(other, "GET", "/profile", "", 401)
		codes := regexp.MustCompile("<code>([A-Z2-7]{26})</code>").FindAllStringSubmatch(recovery, -1)
		if len(codes) != 8 {
			t.Fatal("expected eight recovery codes")
		}
		factor, err := app.Repos.Users.Factor(1)
		if err != nil || factor == nil || strings.Contains(factor.EncryptedSecret, secret) || strings.Contains(factor.RecoveryHashes, codes[0][1]) {
			t.Fatal("factor storage invalid")
		}
		auth := services.NewAuthService(cfg, app.Repos.Users, app.Repos.Sessions, services.NewAuditService(app.Repos.Audit, app.Repos.Activity))
		for _, invalid := range []string{"", code, "invalid"} {
			if _, err := auth.Authenticate("fixture", password, invalid); err == nil {
				t.Fatal("accepted missing, replayed or invalid code")
			}
		}
		if _, err := auth.Authenticate("fixture", password, codes[0][1]); err != nil {
			t.Fatal(err)
		}
		if _, err := auth.Authenticate("fixture", password, codes[0][1]); err == nil {
			t.Fatal("reused recovery code")
		}
		request(admin, "POST", "/profile/factor/disable", "password="+password+"&code="+codes[1][1], 302)
		if _, err := auth.Authenticate("fixture", password, ""); err != nil {
			t.Fatal(err)
		}
	})
	installation := request(admin, "GET", "/settings?tab=services&profile=standard", "", 200)
	if !strings.Contains(installation, "Installation profile") || strings.Contains(installation, "Install missing services") {
		t.Fatal("dryrun should show read-only profiles")
	}
	request(manager, "GET", "/services/nginx/logs", "", 403)
	request(manager, "POST", "/services/nginx/actions/enable", "", 403)
	request(manager, "POST", "/services", "name=nginx", 403)
	request(manager, "POST", "/settings/services/expand", "profile=full&components=php", 403)
	request(admin, "POST", "/settings/services/expand", "profile=full&components=php", 302)
	if _, err := app.SettingsService.Get("installed_profile"); err == nil {
		t.Fatal("dryrun expanded profile")
	}
	page := request(admin, "GET", "/settings?tab=security", "", 200)
	if !strings.Contains(page, "Save database access") {
		t.Fatal("missing controls")
	}
	settings := "/settings/security/database-access"
	form := "mariadb=disabled&postgres=disabled&redis=disabled"
	request(manager, "POST", settings, form, 403)
	request(admin, "POST", settings, "mariadb=invalid", 302)
	if saved, err := app.SettingsService.DatabaseAccess(); err != nil || saved != policy {
		t.Fatal("unauthorized or invalid update")
	}
	request(manager, "GET", "/websites/1/manage/database/1/adminer/", "", 403)
	const tool = "/websites/1/manage/database/1/adminer"
	const approve = "/profile/database-approval"
	request(admin, "POST", settings, "mariadb=admin&postgres=admin&redis=admin&reconfirm=on", 302)
	request(admin, "POST", tool+"/", "", 403)
	request(admin, "GET", approve+"?target=//example.invalid", "", 400)
	approval := request(admin, "GET", approve+"?target="+url.QueryEscape(tool), "", 200)
	if !strings.Contains(approval, "Confirm database access") {
		t.Fatal("missing database confirmation")
	}
	request(admin, "POST", approve, "target="+url.QueryEscape(tool)+"&password=wrong", 403)
	request(admin, "POST", tool+"/", "", 403)
	request(admin, "POST", approve, "target="+url.QueryEscape(tool)+"&password=fixture-local-test", 303)
	// Missing database redirects to platform after passing the gate.
	request(admin, "POST", tool+"/", "", 302)
	request(sessionFor(1), "POST", tool+"/", "", 403)
	request(admin, "POST", settings, form, 302)
	for _, resource := range []string{"websites", "apps"} {
		for _, tool := range []string{"database/1/adminer", "database/1/postgres-adminer", "redis/1/info"} {
			path := "/" + resource + "/1/manage/" + tool
			request(admin, "GET", path, "", 403)
			if strings.HasSuffix(tool, "adminer") {
				request(admin, "GET", path+"/?file=style.css", "", 403)
				request(admin, "POST", path+"/", "", 403)
			}
		}
	}
	request(admin, "POST", settings, "mariadb=platform&postgres=admin&redis=disabled&auto_login=on", 302)
	saved, err := app.SettingsService.DatabaseAccess()
	if err != nil || !saved.AutoLogin || !saved.Allows("mariadb", "user") || saved.Allows("postgres", "user") || saved.Allows("redis", "admin") {
		t.Fatalf("%+v %v", saved, err)
	}
	if err := app.Repos.Settings.Set(services.DatabaseAccessKey, "broken", false); err != nil {
		t.Fatal(err)
	}
	request(admin, "GET", "/apps/1/manage/database/1/adminer/", "", 503)
}

func TestUnregisteredSessionRemainsInvalidOnRestart(t *testing.T) {
	cfg, db := existingDB(t)
	if err := db.Create(&models.User{Username: "old", Email: "old@example.invalid", PasswordHash: "preserve"}).Error; err != nil {
		t.Fatal(err)
	}
	backend := storage.New(storage.Config{Database: cfg.Database.SQLitePath, Table: "fiber_sessions"})
	defer backend.Close()
	sm := middleware.NewSessionManager(session.New(session.Config{Storage: backend, KeyLookup: "cookie:test"}))
	issuer := fiber.New()
	issuer.Get("/", func(c *fiber.Ctx) error { return sm.SetUserID(c, 1) })
	res, err := issuer.Test(httptest.NewRequest("GET", "/", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	cookie := res.Cookies()[0]
	if err := migrate(cfg, db); err != nil {
		t.Fatal(err)
	}
	sm.Registry = repositories.New(db, "isolated-test-secret").Sessions
	verify := fiber.New()
	verify.Get("/", func(c *fiber.Ctx) error {
		id, err := sm.GetUserID(c)
		if err != nil {
			return err
		}
		return c.SendString(fmt.Sprint(id))
	})
	check := func(want string) {
		req := httptest.NewRequest("GET", "/", nil)
		req.AddCookie(cookie)
		response, err := verify.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		if err != nil || string(data) != want {
			t.Fatalf("unregistered login: %q expected %q (%v)", data, want, err)
		}
	}
	check("0")
	if err := sm.Registry.DeleteBySessionID(repositories.SessionFingerprint(cookie.Value)); err != nil {
		t.Fatal(err)
	}
	if err := migrate(cfg, db); err != nil {
		t.Fatal(err)
	}
	check("0")
}

func TestManagedPublicSubfolderForm(t *testing.T) {
	app := testPanel(t, false)
	issue, request := panelRequests(t, app)
	admin := issue(1)
	site := models.Website{Name: "server.test", RootPath: "/home/deploycp-sites/server.test/htdocs", PublicSubpath: "build/public", Type: "static"}
	if err := app.DB.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	app.Config.App.Separated = true
	page := request(admin, "GET", utils.PlatformShowURL("website", site.ID), "", 200)
	for _, fragment := range []string{site.RootPath + "/build/public", `name="root_subpath" value="build/public"`, `name="root_path" value="` + site.RootPath + `"`} {
		if !strings.Contains(page, fragment) {
			t.Fatalf("platform form missing %q", fragment)
		}
	}
}

func TestLegacyVhostAndVarnishForms(t *testing.T) {
	app := testPanel(t, false)
	app.Config.App.Separated = false
	issue, request := panelRequests(t, app)
	admin := issue(1)
	root := t.TempDir()
	site := models.Website{Name: "legacy.test", RootPath: root, Type: "static"}
	if err := app.DB.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "nginx.conf")
	config := models.NginxSiteConfig{WebsiteID: site.ID, ConfigPath: path}
	if err := app.DB.Create(&config).Error; err != nil {
		t.Fatal(err)
	}
	manage := fmt.Sprintf("/websites/%d/manage/", site.ID)
	request(admin, "POST", manage+"vhost", "vhost_content=server", 302)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("a missing configuration was overwritten", err)
	}
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	request(admin, "POST", manage+"vhost", "directives=gzip+on", 400)
	if data, err := os.ReadFile(path); err != nil || string(data) != "original" {
		t.Fatal("managed form changed a legacy vhost", err)
	}
	// A regular file in place of the VCL directory simulates a failed apply.
	app.Config.Managed.VarnishConfigDir = path
	request(admin, "POST", manage+"varnish", "enabled=true&cache_lifetime=120&excludes=%2Fcart%2F", 302)
	page := request(admin, "GET", utils.PlatformShowURL("website", site.ID)+"?tab=varnish", "", 200)
	if !strings.Contains(page, "Varnish could not apply") || strings.Contains(page, "Varnish config saved") {
		t.Fatal("expected a warning about the unapplied policy")
	}
	request(admin, "POST", manage+"varnish", "cache_action=purge-site", 400)
	saved, err := app.Repos.Varnish.FindByWebsite(site.ID)
	if err != nil || !saved.Enabled || saved.CacheLifetime != 120 || saved.Excludes != "/cart/" {
		t.Fatalf("legacy settings changed by a purge: %+v (%v)", saved, err)
	}
}

func TestManagedVhostAndJobHistory(t *testing.T) {
	app := testPanel(t, false)
	issue, request := panelRequests(t, app)
	admin := issue(1)
	site := models.Website{Name: "server.test", RootPath: t.TempDir(), Type: "static", CustomDirectives: "gzip on;"}
	if err := app.DB.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	app.Config.App.Separated = true
	page := request(admin, "GET", utils.PlatformShowURL("website", site.ID)+"?tab=vhost", "", 200)
	if strings.Contains(page, `name="vhost_content"`) || !strings.Contains(page, `name="directives"`) || !strings.Contains(page, "gzip on;") {
		t.Fatal("managed vhost unavailable")
	}
	vhost := fmt.Sprintf("/websites/%d/manage/vhost", site.ID)
	request(admin, "POST", vhost, "vhost_content=foo", 400)
	if !strings.Contains(page, `id="dc-nginx"`) || !strings.Contains(page, `name="revision"`) {
		t.Fatal("missing advanced controls")
	}
	request(admin, "POST", vhost, "vhost_action=unknown", 422)
	request(admin, "POST", vhost, "vhost_action=save&draft=invalid", 422)
	request(admin, "GET", "/settings/jobs", "", 200)
	if err := app.DB.Exec("INSERT INTO users (username,email,password_hash,role,is_admin,is_active) VALUES ('manager','manager@example.invalid','test','site_manager',0,1)").Error; err != nil {
		t.Fatal(err)
	}
	request(issue(2), "GET", "/settings/jobs", "", 403)
	for _, action := range []string{"view", "test", "save"} {
		request(issue(2), "POST", vhost, "vhost_action="+action, 403)
	}
	path := fmt.Sprintf("/websites/%d/manage/site-user/42/forwarding", site.ID)
	for _, method := range []string{"GET", "POST"} {
		request(issue(2), method, path, "", 403)
		request(admin, method, path, "", 404)
	}
}

func TestSaveAndDeployJob(t *testing.T) {
	app := testPanel(t, false)
	issue, _ := panelRequests(t, app)
	admin := issue(1)
	root := t.TempDir()
	// Refuse checkout before invoking Git, even when Git is installed.
	if err := os.WriteFile(filepath.Join(root, "preserve.txt"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	site := models.Website{Name: "job.test", Type: "static", RootPath: root}
	if err := app.DB.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	url := utils.PlatformShowURL("website", site.ID) + "/manage/ops/deploy-config"
	for _, tc := range []struct {
		repo string
		code int
	}{{"invalid", 400}, {"https://example.invalid/test.git", 202}} {
		req := httptest.NewRequest("POST", url, strings.NewReader("deploy_config_action=save_deploy&branch=release&repo_url="+tc.repo))
		req.AddCookie(admin)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Prefer", "respond-async")
		req.Header.Set("Accept", "application/json")
		resp, e := app.Fiber.Test(req, 10000)
		if e != nil {
			t.Fatal(e)
		}
		body, e := io.ReadAll(resp.Body)
		resp.Body.Close()
		if e != nil || resp.StatusCode != tc.code || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
			t.Fatalf("response %v %d %.150s", e, resp.StatusCode, body)
		}
	}
	if e := jobs.Drain(t.Context()); e != nil {
		t.Fatal(e)
	}
	var history []jobs.Record
	if e := app.DB.Find(&history).Error; e != nil || len(history) != 1 || history[0].Kind != "git.deploy" || history[0].State != "failed" || history[0].ResourceID != site.ID {
		t.Fatalf("unexpected jobs %+v %v", history, e)
	}
	saved, e := app.Repos.DeployConfigs.FindByWebsite(site.ID)
	if e != nil || saved.Branch != "release" || saved.LastDeployStatus != "failed" {
		t.Fatal("missing saved branch or failure result", e)
	}
	if data, e := os.ReadFile(filepath.Join(root, "preserve.txt")); e != nil || string(data) != "keep" {
		t.Fatal("changed live content")
	}
}

func TestDatabaseDeletionConfirmation(t *testing.T) {
	app := testPanel(t, false)
	issue, request := panelRequests(t, app)
	admin := issue(1)
	site := models.Website{Name: "confirm.test", Type: "proxy", AppRuntime: "node", RootPath: t.TempDir()}
	if err := app.DB.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"websites", "apps"} {
		db := models.DatabaseConnection{WebsiteID: &site.ID, GoAppID: &site.ID, Engine: "postgres", Database: "demo_db", Username: "owner", Host: "LOCALHOST", Port: 5432}
		if err := app.DB.Create(&db).Error; err != nil {
			t.Fatal(err)
		}
		path := fmt.Sprintf("/%s/%d/manage/database/%d/delete", kind, site.ID, db.ID)
		for _, bad := range []string{"", "confirm_database=Demo_db", "confirm_database=other"} {
			request(admin, "POST", path, bad, 302)
			if err := app.DB.First(&models.DatabaseConnection{}, db.ID).Error; err != nil {
				t.Fatal("unconfirmed database removed", kind, err)
			}
		}
		request(admin, "POST", path, "confirm_database=demo_db", 302)
		var count int64
		if err := app.DB.Model(&models.DatabaseConnection{}).Where("id=?", db.ID).Count(&count).Error; err != nil || count != 0 {
			t.Fatal("confirmed deletion failed", kind, err)
		}
	}
}

func TestBackupAndRestoreJobs(t *testing.T) {
	app := testPanel(t, false)
	issue, _ := panelRequests(t, app)
	admin := issue(1)
	site := models.Website{Name: "jobs.test", RootPath: t.TempDir(), Type: "static"}
	if err := app.DB.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	// Without a managed owner the job must fail safely, before any host call.
	app.Config.App.Separated = true
	for _, tc := range []struct {
		action, body string
		code         int
	}{
		{"backup", "scope=invalid", 400},
		{"restore", "scope=data&backup_id=12", 400},
		{"backup", "scope=files", 202},
		{"restore", "scope=files&backup_id=12", 202},
	} {
		req := httptest.NewRequest("POST", utils.PlatformShowURL("website", site.ID)+"/manage/ops/"+tc.action, strings.NewReader(tc.body))
		req.AddCookie(admin)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Prefer", "respond-async")
		req.Header.Set("Accept", "application/json")
		resp, err := app.Fiber.Test(req, 5000)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.code {
			t.Fatalf("%s %s status %d", tc.action, tc.body, resp.StatusCode)
		}
		if err = jobs.Drain(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	var history []jobs.Record
	if err := app.DB.Order("id").Find(&history).Error; err != nil || len(history) != 2 {
		t.Fatal("expected only two jobs", history, err)
	}
	for i, kind := range []string{"site.backup", "site.restore"} {
		if history[i].Kind != kind || history[i].ResourceID != site.ID || history[i].State != "failed" {
			t.Fatal(history)
		}
	}
}

func TestManagedCacheForm(t *testing.T) {
	app := testPanel(t, false)
	issue, request := panelRequests(t, app)
	admin := issue(1)
	site := models.Website{Name: "cache.test", RootPath: t.TempDir(), Type: "static"}
	if err := app.DB.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	app.Config.App.Separated = true
	saved := &models.VarnishConfig{WebsiteID: site.ID, Enabled: true, CacheLifetime: 90, Excludes: "/private"}
	if err := app.DB.Create(saved).Error; err != nil {
		t.Fatal(err)
	}
	path := utils.PlatformShowURL("website", site.ID)
	for _, value := range []string{"", "0", "31536001"} {
		request(admin, "POST", fmt.Sprintf("/websites/%d/manage/varnish", site.ID), "enabled=true&cache_lifetime="+value, 302)
		if !strings.Contains(request(admin, "GET", path+"?tab=varnish", "", 200), "Enter a cache lifetime") {
			t.Fatalf("expected validation message for lifetime %q", value)
		}
	}
	// Switching off ignores edits, and a rejected host change rolls back the switch.
	off := &models.VarnishConfig{WebsiteID: site.ID, CacheLifetime: 123}
	for _, reject := range []bool{true, false} {
		err := app.Repos.Websites.ManagedCache(off, func() error {
			if reject {
				return fmt.Errorf("host refused change")
			}
			return nil
		})
		if (err != nil) != reject {
			t.Fatalf("unexpected cache change result %v", err)
		}
		got, err := app.Repos.Varnish.FindByWebsite(site.ID)
		if err != nil || got.Enabled != reject || got.CacheLifetime != saved.CacheLifetime || got.Excludes != saved.Excludes {
			t.Fatalf("cache settings changed unexpectedly: %+v (%v)", got, err)
		}
	}
}

func TestManagedFileRestoreForm(t *testing.T) {
	app := testPanel(t, false)
	issue, request := panelRequests(t, app)
	admin := issue(1)
	site := models.Website{Name: "server.test", RootPath: t.TempDir(), Type: "static"}
	if err := app.DB.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	backup := models.PlatformBackup{WebsiteID: site.ID, Status: "completed", FilePath: "/var/lib/deploycp/panel-backups/server.test/server.test-20261223T121023.000000000Z.tar.gz", SizeBytes: 354812}
	if err := app.DB.Create(&backup).Error; err != nil {
		t.Fatal(err)
	}
	app.Config.App.Separated = true
	path := utils.PlatformShowURL("website", site.ID)
	page := request(admin, "GET", path+"?tab=operations", "", 200)
	for _, want := range []string{`name="scope" value="files"`, "Restore backup", "Repair platform", "Databases, Redis and site settings stay unchanged."} {
		if !strings.Contains(page, want) {
			t.Fatalf("restore missing %q", want)
		}
	}
	if strings.Contains(page, `name="confirm_data"`) {
		t.Fatal("unsigned backup offered data restore")
	}
	backup.DataMAC = strings.Repeat("a", 64)
	backup.Message = "files, 2 database dumps, 1 Redis dump"
	if err := app.DB.Save(&backup).Error; err != nil {
		t.Fatal(err)
	}
	page = request(admin, "GET", path+"?tab=operations", "", 200)
	for _, want := range []string{`name="scope" value="data"`, `name="scope" value="full"`, `name="confirm_data" value="replace"`, backup.Message} {
		if !strings.Contains(page, want) {
			t.Fatalf("missing %q", want)
		}
	}
	if strings.Contains(page, backup.DataMAC) {
		t.Fatal("exposed backup authentication code")
	}
	for _, scope := range []string{"invalid", "full", "data"} {
		request(admin, "POST", path+"/manage/ops/restore", "backup_id=1&scope="+scope, 400)
	}
}

func TestSecurityChangeRevokesDevicesAndPolicyFailureBlocksAccess(t *testing.T) {
	app := testPanel(t, false)
	issue, request := panelRequests(t, app)
	first, second := issue(1), issue(1)
	request(first, "GET", "/profile", "", 200)
	request(second, "GET", "/profile", "", 200)
	profile, err := app.Repos.Users.FindByID(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Repos.Users.UpdatePassword(1, profile.PasswordHash, "fixture-changed"); err != nil {
		t.Fatal(err)
	}
	if err := app.Repos.Users.UpdatePassword(1, profile.PasswordHash, "stale"); err == nil {
		t.Fatal("accepted stale password change")
	}
	profile.Name = "Edited"
	if err := app.Repos.Users.UpdateProfile(profile); err != nil {
		t.Fatal(err)
	}
	if current, e := app.Repos.Users.FindByID(1); e != nil || current.PasswordHash != "fixture-changed" || current.Name != "Edited" {
		t.Fatal("profile overwrite", e)
	}
	if active, e := app.Repos.Sessions.ListActive(1); e != nil || len(active) != 0 {
		t.Fatal(active, e)
	}
	for _, cookie := range []*http.Cookie{first, second} {
		req := httptest.NewRequest("GET", "/profile", nil)
		req.AddCookie(cookie)
		resp, e := app.Fiber.Test(req, 10000)
		if e != nil {
			t.Fatal(e)
		}
		resp.Body.Close()
		if resp.StatusCode != 302 && resp.StatusCode != 401 {
			t.Fatalf("stale session got %d", resp.StatusCode)
		}
	}
	if err := app.DB.Exec("DROP TABLE settings").Error; err != nil {
		t.Fatal(err)
	}
	request(first, "GET", "/login", "", 503)
}

func TestSettingsBasicAuth(t *testing.T) {
	app := testPanel(t, false)
	issue, request := panelRequests(t, app)
	admin := issue(1)
	app.Config.App.Separated = true
	const password = " fixture:With spaces "
	form := url.Values{"panel_rate_limit_per_min": {"350"}, "panel_basic_auth_enabled": {"on"}, "panel_basic_auth_username": {"FixtureAdmin"}, "panel_basic_auth_password": {password}}
	request(admin, "POST", "/settings/security", form.Encode(), 302)
	for _, tc := range []struct {
		password string
		want     int
	}{{password, 200}, {strings.TrimSpace(password), 401}} {
		req := httptest.NewRequest("GET", "/settings?tab=security", nil)
		req.AddCookie(admin)
		req.SetBasicAuth("FixtureAdmin", tc.password)
		resp, err := app.Fiber.Test(req, 20000)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Fatalf("Basic Auth status %d, want %d", resp.StatusCode, tc.want)
		}
	}
}

func TestSettingsAssignmentLabels(t *testing.T) {
	app := testPanel(t, false)
	issue, request := panelRequests(t, app)
	sites := []models.Website{
		{Name: "worker", Type: "proxy", AppRuntime: "node"},
		{Name: "api", Type: "proxy", AppRuntime: "go", Domains: []models.WebsiteDomain{{Domain: "api.test", Primary: true}}},
		{Name: "blog", Type: "php", Domains: []models.WebsiteDomain{{Domain: "blog.test", Primary: true}}},
	}
	if err := app.DB.Create(&sites).Error; err != nil {
		t.Fatal(err)
	}
	page := request(issue(1), "GET", "/settings?tab=users", "", 200)
	for i, label := range []string{"worker (node)", "api (api.test · go)", "blog (blog.test)"} {
		want := fmt.Sprintf(`name="platform_ids" value="%d" data-label="%s"`, sites[i].ID, label)
		if !strings.Contains(page, want) {
			t.Errorf("missing assigned platform option %s", want)
		}
	}
}

func TestSettingsEdits(t *testing.T) {
	app := testPanel(t, false)
	issue, request := panelRequests(t, app)
	admin := issue(1)
	app.Config.App.Separated = true
	post := func(tab, fields string) {
		request(admin, "POST", "/settings/"+tab, fields, 302)
	}
	post("general", "panel_timezone=UTC")
	if tz, err := app.Repos.Settings.Get("panel_timezone"); err != nil || tz != "UTC" {
		t.Fatal("independent timezone edit failed", err)
	}
	post("security", "panel_rate_limit_per_min=350&panel_rate_limit_enabled=on&panel_basic_auth_username=example")
	for _, fields := range []string{"panel_basic_auth_username=bad%3Aname", "panel_basic_auth_password=%20%20", "panel_basic_auth_username=other&panel_basic_auth_enabled=on", "panel_basic_auth_username=changed&panel_basic_auth_password=" + strings.Repeat("a", 73)} {
		post("security", "panel_rate_limit_per_min=150&"+fields)
		policy, err := app.Repos.Settings.PanelPolicy()
		if err != nil || policy["panel_basic_auth_username"] != "example" || policy["panel_rate_limit_per_min"] != "350" || policy["panel_basic_auth_enabled"] != "false" {
			t.Fatal("invalid policy partially saved", err)
		}
	}
	post("users", "username=testinactive&name=Inactive&email=inactive@localhost&role=site_manager&status=notactive&password=+initialFixturePass+")
	inactive, err := app.Repos.Users.FindByUsername("testinactive")
	if err != nil || inactive.IsActive || inactive.IsAdmin || !utils.VerifyPassword(inactive.PasswordHash, " initialFixturePass ") {
		t.Fatal("inactive manager creation did not preserve account flags and password", err)
	}
	post("users", "username=testinvalid&name=Invalid&email=invalid@example.org&role=user&platform_ids=999999&status=active&password=initialFixturePass")
	if _, err := app.Repos.Users.FindByUsername("testinvalid"); err == nil {
		t.Fatal("invalid platform grant left a partial account")
	}
	post("users", "username=testmanager&name=Test&email=test@example.org&role=site_manager&status=active&password=initialFixturePass")
	account, err := app.Repos.Users.FindByUsername("testmanager")
	if err != nil {
		t.Fatal(err)
	}
	if !account.IsActive || account.IsAdmin {
		t.Error("active manager flags incorrect")
	}
	update := fmt.Sprintf("users/%d", account.ID)
	fields := "username=testmanager&name=Edited&email=test@example.org&role=site_manager&status=active&password="
	post(update, fields)
	edited, err := app.Repos.Users.FindByID(account.ID)
	if err != nil || edited.Name != "Edited" || edited.PasswordHash != account.PasswordHash {
		t.Fatal("blank password changed credentials", err)
	}
	post(update, fields+"replacementFixturePass")
	edited, err = app.Repos.Users.FindByID(account.ID)
	if err != nil || !utils.VerifyPassword(edited.PasswordHash, "replacementFixturePass") {
		t.Fatal("password reset failed", err)
	}
	post("firewall", "name=bad&protocol=icmp&port=any&source=0.0.0.0/0&action=allow&status=notactive")
	post("firewall", "name=draft&protocol=tcp&port=18443&source=192.0.2.0/24&action=allow&status=notactive")
	rules, err := app.Repos.Firewalls.List()
	if err != nil || len(rules) != 1 || rules[0].Enabled || rules[0].Name != "draft" {
		t.Fatalf("unexpected draft state %v %v", rules, err)
	}
	request(admin, "GET", "/settings/panel-logs/nginx-access", "", 404)
}

func TestSettingsFirewallEdits(t *testing.T) {
	app := testPanel(t, false)
	issue, request := panelRequests(t, app)
	admin := issue(1)
	app.Config.App.Separated = true
	const draft = "name=changed&protocol=tcp&port=18443&source=192.0.2.0/24&action=allow&status=notactive"
	post := func(path, fields string) { request(admin, "POST", "/settings/firewall"+path, fields, 302) }
	post("", draft)
	rules, err := app.Repos.Firewalls.List()
	if err != nil || len(rules) != 1 {
		t.Fatal("missing draft", err)
	}
	path := fmt.Sprintf("/%d", rules[0].ID)
	post("", draft)
	post("", strings.Replace(strings.Replace(draft, "18443", "18445", 1), "notactive", "active", 1)+"&adopt=yes")
	if rows, e := app.Repos.Firewalls.List(); e != nil || len(rows) != 1 {
		t.Fatal("duplicate or failed adoption created an extra rule", e)
	}
	post(path, "toggle=enable")
	post(path, "toggle=disable")
	post(path, strings.Replace(draft, "changed", "stale", 1)+"&revision=1")
	post(path+"/delete", "revision=1")
	post(path, strings.Replace(draft, "notactive", "active", 1))
	post(path, strings.Replace(draft, "changed", "18443%2Ftcp", 1)+"&description=Detected+from+host+UFW")
	saved, err := app.Repos.Firewalls.Find(rules[0].ID)
	if err != nil || saved.Enabled || saved.Name != "changed" {
		t.Fatal("failed activation or reserved name changed draft", err)
	}
	post(path, strings.Replace(draft, "changed", "edited", 1)+fmt.Sprintf("&revision=%d", saved.UpdatedAt.UnixNano()))
	saved, err = app.Repos.Firewalls.Find(rules[0].ID)
	if err != nil || saved.Enabled || saved.Name != "edited" || saved.CreatedAt.IsZero() {
		t.Fatal("draft edit failed", err)
	}
	post(path+"/delete", "")
	if err := app.Repos.Firewalls.Update(saved); err == nil {
		t.Fatal("stale update recreated deleted rule")
	}
	post(path+"/delete", "")
	if page := request(admin, "GET", "/settings?tab=firewall", "", 200); !strings.Contains(page, "firewall rule not found") {
		t.Fatal("missing rule reported as deleted")
	}
	for _, imported := range []models.PanelFirewallRule{
		{Name: "18443/tcp (v6)", Port: "18443", Protocol: "tcp", Enabled: true, Description: "Detected from host UFW"},
		{Name: "18443/tcp", Port: "18443", Protocol: "tcp", Description: "Detected from host firewalld ports"},
		{Name: "http", Port: "http", Protocol: "service", Description: "Detected from host firewalld services"},
		{Name: "-A INPUT -p tcp", Protocol: "tcp", Description: "Detected from host iptables INPUT chain"},
	} {
		if err := app.Repos.Firewalls.Create(&imported); err != nil {
			t.Fatal(err)
		}
		path = fmt.Sprintf("/%d", imported.ID)
		post(path, draft)
		post(path+"/delete", "")
		if got, err := app.Repos.Firewalls.Find(imported.ID); err != nil || got.Name != imported.Name {
			t.Fatal("edited imported host rule", err)
		}
	}
	// No sites or managed rules exist in this dry-run panel. The worker
	// rejects all host changes, including attempts to alter external rules.
	if _, err := app.ReconcileService.Run(t.Context(), nil, ""); err != nil {
		t.Fatal("reconcile attempted to apply a host snapshot", err)
	}
	if _, err := app.HostLifecycle.TeardownManaged(t.Context(), nil, ""); err != nil {
		t.Fatal("teardown attempted to delete a host rule", err)
	}
}

func TestSettingsPortLookupFailure(t *testing.T) {
	app := testPanel(t, false)
	if err := app.DB.Migrator().DropTable(&models.Website{}); err != nil {
		t.Fatal(err)
	}
	view := services.NewPortInfoService(app.Config, app.Repos.GoApps, nil).View(t.Context(), "3000")
	if !view.Unavailable || !view.Check.Checked || view.Check.Available || !strings.Contains(view.Check.Message, "unknown") {
		t.Fatal(view)
	}
}

func TestSettingsRollback(t *testing.T) {
	app := testPanel(t, false)
	if err := app.DB.Exec(`CREATE TRIGGER settings_failure AFTER INSERT ON settings
		WHEN NEW.key='panel_rate_limit_per_min' BEGIN SELECT RAISE(ABORT, 'test failure'); END`).Error; err != nil {
		t.Fatal(err)
	}
	err := app.Repos.Settings.SavePanelPolicy(map[string]string{"panel_rate_limit_per_min": "555", "panel_basic_auth_username": "changed"})
	policy, readErr := app.Repos.Settings.PanelPolicy()
	if err == nil || readErr != nil || policy["panel_basic_auth_username"] == "changed" || policy["panel_rate_limit_per_min"] == "555" {
		t.Fatal("partial security update", err, readErr)
	}
}

func TestOfflineHostingViews(t *testing.T) {
	t.Run("two step login", testTwoStepLogin)
	if dir := os.Getenv("DEPLOYCP_RENDER_FIXTURES"); dir != "" {
		t.Run("first setup", func(t *testing.T) {
			initial := testPanelSecurity(t, true, true)
			_, request := panelRequests(t, initial)
			page := request(&http.Cookie{Name: "guest", Value: "test"}, "GET", "/setup", "", 200)
			if err := os.WriteFile(filepath.Join(dir, "setup.html"), []byte(page), 0600); err != nil {
				t.Fatal(err)
			}
		})
	}
	// Fiber's in-memory transport uses 0.0.0.0 as the proxy peer.
	t.Setenv("PANEL_TRUSTED_PROXIES", "0.0.0.0")
	app := testPanelSecurity(t, false, true)
	issue, request := panelRequests(t, app, "2001:db8:1234:5678:abcd:1234:5678:abcd")
	if dir := os.Getenv("DEPLOYCP_RENDER_FIXTURES"); dir != "" {
		page := request(&http.Cookie{Name: "deploycp_theme", Value: "system"}, "GET", "/login", "", 200)
		if err := os.WriteFile(filepath.Join(dir, "login.html"), []byte(page), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cookie := issue(1)
	site := models.Website{Name: "studio.test", Type: "static", RootPath: "/home/deploycp-sites/studio.test/htdocs", Enabled: true, Domains: []models.WebsiteDomain{{Domain: "studio.test", Primary: true}, {Domain: "www.studio.test"}}}
	if err := app.DB.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	if dir := os.Getenv("DEPLOYCP_RENDER_FIXTURES"); dir != "" {
		app.Config.App.Separated = false
		page := request(cookie, "GET", utils.PlatformShowURL("website", site.ID), "", 200)
		if err := os.WriteFile(filepath.Join(dir, "legacy-site.html"), []byte(page), 0600); err != nil {
			t.Fatal(err)
		}
	}
	app.Config.App.Separated = true
	studioID := 12001
	owner := models.SiteUser{Username: "studio", HomeDirectory: "/home/deploycp-sites/studio.test", Shell: "/usr/sbin/nologin", WebsiteID: &site.ID, UID: &studioID, GID: &studioID}
	if err := app.DB.Create(&owner).Error; err != nil {
		t.Fatal(err)
	}
	if err := app.DB.Model(&owner).Update("ssh_enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if err := app.DB.Model(&site).Update("site_user_id", owner.ID).Error; err != nil {
		t.Fatal(err)
	}
	for _, record := range []any{
		&models.SiteUser{Username: "studio_dev", HomeDirectory: owner.HomeDirectory, Shell: "/usr/local/bin/deploycp-rshell", WebsiteID: &site.ID, RestrictedPolicy: "managed-ssh", SSHEnabled: true, IsActive: true},
		&models.PlatformHealthCheck{WebsiteID: site.ID, Status: "warning", ServiceStatus: "unknown", SSLStatus: "unknown", DiskUsedPct: -1, Message: "HTTP check unavailable", CheckedAt: time.Now()},
		&models.VarnishConfig{WebsiteID: site.ID, Enabled: true},
		&models.SSLCertificate{Domain: site.Name, Issuer: "Imported", Status: "active"},
		&models.DatabaseConnection{WebsiteID: &site.ID, Engine: "mariadb", Database: "studio_main", Username: "studio_owner", Host: "127.0.0.1", Port: 3306},
		&models.DatabaseConnection{WebsiteID: &site.ID, Engine: "postgres", Database: "sample", Username: "reader", Host: "db.example.test", Port: 5432},
		&models.RedisConnection{WebsiteID: &site.ID, Host: "localhost", Port: 6381},
		&models.RedisConnection{WebsiteID: &site.ID, Host: "cache.example.test", Port: 6379},
		&models.PlatformBackup{WebsiteID: site.ID, Status: "completed", FilePath: "studio.tar.gz", Kind: "manual", SizeBytes: 3 << 20, DataMAC: strings.Repeat("a", 64)},
		&models.PlatformBackup{WebsiteID: site.ID, Status: "completed", FilePath: "safety.tar.gz", Kind: "pre-restore-files", SizeBytes: 24576, DataMAC: strings.Repeat("b", 64)},
		&models.PlatformBackup{WebsiteID: site.ID, Status: "failed", Kind: "manual"},
	} {
		if err := app.DB.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := app.Platform.Services().Start(t.Context(), "varnish"); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"node", "go", "python", "php", "phpcustom", "pending", "docker"} {
		name := kind + ".test"
		linked := models.Website{Name: name, RootPath: "/home/deploycp-sites/" + name + "/htdocs", Domains: []models.WebsiteDomain{{Domain: name, Primary: true}}, Enabled: true, Type: "proxy", ShellRuntime: kind, ShellRuntimeVersion: map[string]string{"node": "node24.1.2", "python": "python3.14", "go": "go1.26.1"}[kind]}
		switch kind {
		case "docker":
			linked.Type = "docker"
			linked.ShellRuntime = ""
		case "php", "phpcustom":
			linked.Type = "php"
			linked.ShellRuntime = ""
			linked.PHPVersion = "8.5"
			if kind == "phpcustom" {
				linked.PHPVersion = "7.3"
				linked.PhpSettings = `{"memory_limit":"384M","max_execution_time":"90","max_input_time":"75","max_input_vars":"2500","post_max_size":"96M","upload_max_filesize":"80M"}`
			}
		case "pending":
			linked.Type = "static"
			linked.ShellRuntime = "python"
			linked.ShellRuntimeVersion = "python3.14"
		default:
			linked.AppRuntime = kind
			linked.ProcessManager = "systemd"
			linked.ServiceName = "deploycp-" + kind
			linked.Port = 18080
			linked.Host = "127.0.0.1"
		}
		if err := app.DB.Create(&linked).Error; err != nil {
			t.Fatal(err)
		}
		if kind == "php" {
			uid := 12002
			login := models.SiteUser{Username: "phpowner", HomeDirectory: "/home/deploycp-sites/php.test", Shell: "/usr/local/bin/deploycp-rshell", WebsiteID: &linked.ID, UID: &uid, GID: &uid, SSHEnabled: true, IsActive: true}
			if err := app.DB.Create(&login).Error; err != nil {
				t.Fatal(err)
			}
			if err := app.DB.Model(&linked).Update("site_user_id", login.ID).Error; err != nil {
				t.Fatal(err)
			}
		}
		if kind == "node" {
			if e := app.Repos.IPBlocks.Create(&models.IPBlock{WebsiteID: linked.ID, IP: "192.0.2.6"}); e != nil {
				t.Fatal(e)
			}
			if e := app.Repos.DeployConfigs.ReplaceKey(linked.ID, "", "fixture-public", "fixture-encrypted"); e != nil {
				t.Fatal(e)
			}
		}
		page := request(cookie, "GET", utils.PlatformShowURL("website", linked.ID)+"?tab=settings", "", 200)
		if kind == "php" && (!strings.Contains(page, `type="password" name="password" id="siteuser-pw"`) || !strings.Contains(page, "revokes this login’s TCP forwarding permissions")) {
			t.Fatal("missing protected password reset")
		}
		if kind == "pending" && (!strings.Contains(page, "Set up runtime") || !strings.Contains(page, "Site owner missing") || strings.Contains(page, "siteuser-new-pw")) {
			t.Fatal("pending site offered an invalid primary login or omitted the runtime shortcut")
		}
		if kind == "phpcustom" && (!strings.Contains(page, "PHP 7.3 unavailable") || !strings.Contains(page, `value="384M" selected`)) {
			t.Fatal("saved PHP settings or unavailable version missing")
		}
		if kind == "node" && (strings.Contains(page, "fixture-encrypted") || !strings.Contains(page, `name="replace_public"`)) {
			t.Fatal("unsafe or missing key controls")
		}
		if strings.Contains(page, `name="root_subpath"`) != (linked.Type == "php") || strings.Contains(page, ".deploycp/python-venv") || strings.Contains(page, "on-abnormal") || !strings.Contains(page, `value="2000"`) {
			t.Fatalf("misleading managed controls for %s", kind)
		}
		if strings.Contains(page, `name="build_preset"`) != (kind == "go" || kind == "node") {
			t.Fatalf("wrong build controls for %s", kind)
		}
		if dir := os.Getenv("DEPLOYCP_RENDER_FIXTURES"); dir != "" {
			if kind == "docker" {
				for _, engine := range []string{"postgres", "redis"} {
					path := fmt.Sprintf("/websites/%d/docker/%s/db/1827791095001", linked.ID, engine)
					tool := request(cookie, "GET", path, "", 200)
					if e := os.WriteFile(filepath.Join(dir, engine+"db.html"), []byte(tool), 0600); e != nil {
						t.Fatal(e)
					}
				}
			}
			if err := os.WriteFile(filepath.Join(dir, kind+".html"), []byte(page), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, rule := range []*models.PanelFirewallRule{
		{Name: "Runtime staging", Protocol: "tcp", Port: "18443", Source: "192.0.2.1", Action: "allow", Enabled: false},
		{Name: "Unverified", Protocol: "udp", Port: "18444", Source: "192.0.2.2", Action: "deny", Enabled: true},
		{Name: "22/tcp", Protocol: "tcp", Port: "22", Description: "Detected from host UFW", Enabled: true},
	} {
		if err := app.Repos.Firewalls.Create(rule); err != nil {
			t.Fatal(err)
		}
	}
	// The listing consumes stored checks. These fixtures do not probe hosts.
	for _, name := range []string{"go.test", "python.test", "node.test", "php.test", "docker.test"} {
		var site models.Website
		if err := app.DB.Where("name = ?", name).First(&site).Error; err != nil {
			t.Fatal(err)
		}
		if name == "python.test" {
			if err := app.DB.Model(&site).Update("enabled", false).Error; err != nil {
				t.Fatal(err)
			}
			continue
		}
		check := models.PlatformHealthCheck{WebsiteID: site.ID, CheckedAt: time.Now(), Status: "ok", HTTPStatusCode: 200}
		if name == "node.test" {
			check.HTTPStatusCode = 0
			check.ServiceStatus = "running"
		}
		if name == "docker.test" {
			check.Status = "warning"
			check.HTTPStatusCode = 403
		}
		if err := app.DB.Create(&check).Error; err != nil {
			t.Fatal(err)
		}
		expiry := time.Now().Add(60 * 24 * time.Hour)
		if name == "docker.test" {
			expiry = time.Now().Add(8 * 24 * time.Hour)
		}
		if err := app.DB.Create(&models.SSLCertificate{Domain: name, Status: "active", NotAfter: &expiry, CertPath: "/fixture/test.crt", KeyPath: "/fixture/test.key"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for name, path := range map[string]string{"docker-workspace": "/docker", "updates": "/updates", "dashboard": "/", "platforms": "/platforms", "general": "/settings?tab=general", "users": "/settings?tab=users", "events": "/settings?tab=events", "ports": "/settings?tab=ports", "access": utils.PlatformShowURL("website", site.ID) + "?tab=settings", "create": "/platforms/new", "services": "/settings?tab=services", "profile": "/profile", "security": "/settings?tab=security", "firewall": "/settings?tab=firewall", "site": utils.PlatformShowURL("website", site.ID) + "?tab=ssl", "operations": utils.PlatformShowURL("website", site.ID) + "?tab=operations"} {
		page := request(cookie, "GET", path, "", 200)
		if strings.Contains(page, "<script src=\"https:") || strings.Contains(page, "fonts.googleapis.com") {
			t.Fatal("remote frontend asset", name)
		}
		if name == "access" && (!strings.Contains(page, "SSH access is disabled.") || strings.Contains(page, "SSH command copied") || strings.Contains(page, "Reset SSH Password")) {
			t.Fatal("disabled owner offered an SSH command or reset")
		}
		if name == "site" && (!strings.Contains(page, "Manual replacement") || strings.Contains(page, "/ssl/1/renew") || !strings.Contains(page, "Traffic routing is unverified") || !strings.Contains(page, "This will replace any active certificate")) {
			t.Fatalf("wrong cache or certificate actions")
		}
		if name == "site" && (!strings.Contains(page, "/manage/domain/2/delete") || strings.Contains(page, "name=\"deploy_command\"")) {
			t.Fatal("managed alias or git control missing/misleading")
		}
		if name == "operations" && (strings.Contains(page, "name=\"restart_after_deploy\"") || strings.Contains(page, "/ops/runtime-restart\"")) {
			t.Fatal("static site offered a linked runtime restart")
		}
		if dir := os.Getenv("DEPLOYCP_RENDER_FIXTURES"); dir != "" {
			if name == "events" {
				// Show the Linux installation path instead of the test runner's temporary directory.
				page = strings.ReplaceAll(page, app.Config.Paths.LogRoot, "/var/log/deploycp")
			}
			if err := os.WriteFile(filepath.Join(dir, name+".html"), []byte(page), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if dir := os.Getenv("DEPLOYCP_RENDER_FIXTURES"); dir != "" {
		for _, job := range []models.CronJob{
			{WebsiteID: site.ID, Schedule: "7 22 * * 0", Command: "cd htdocs\nphp artisan schedule:run"},
			{WebsiteID: site.ID, Schedule: "*/15 * * * 1-5", Command: "python refresh.py"},
			{WebsiteID: site.ID, Schedule: "@daily", Command: "echo '<test>'"},
		} {
			if err := app.DB.Create(&job).Error; err != nil {
				t.Fatal(err)
			}
		}
		restricted := models.User{Username: "assigned", Email: "assigned@example.test", Role: "user", IsActive: true, PasswordHash: "unused"}
		if err := app.DB.Create(&restricted).Error; err != nil {
			t.Fatal(err)
		}
		if err := app.Repos.UserPlatformAccess.ReplaceForUser(restricted.ID, []uint{site.ID}); err != nil {
			t.Fatal(err)
		}
		assigned := request(issue(restricted.ID), "GET", "/platforms", "", 200)
		limitedSite := request(issue(restricted.ID), "GET", utils.PlatformShowURL("website", site.ID), "", 200)
		if err := os.WriteFile(filepath.Join(dir, "site-limited.html"), []byte(limitedSite), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "platforms-limited.html"), []byte(assigned), 0600); err != nil {
			t.Fatal(err)
		}
		limitedProfile := request(issue(restricted.ID), "GET", "/profile", "", 200)
		if err := os.WriteFile(filepath.Join(dir, "profile-limited.html"), []byte(limitedProfile), 0600); err != nil {
			t.Fatal(err)
		}
		if err := app.Repos.Settings.Set(services.FactorPolicyKey, "admins", false); err != nil {
			t.Fatal(err)
		}
		page := request(cookie, "GET", "/profile", "", 200)
		if err := os.WriteFile(filepath.Join(dir, "enroll.html"), []byte(page), 0600); err != nil {
			t.Fatal(err)
		}
		// Render the policy-locked state without generating any enrollment secrets.
		if err := app.DB.Create(&models.TwoFactor{UserID: 1}).Error; err != nil {
			t.Fatal(err)
		}
		locked := request(cookie, "GET", "/profile", "", 200)
		if err := os.WriteFile(filepath.Join(dir, "profile-required.html"), []byte(locked), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPlatformDirectoryScope(t *testing.T) {
	app := testPanel(t, false)
	issue, request := panelRequests(t, app)
	if err := app.DB.Exec("INSERT INTO users (username,email,password_hash,role,is_admin,is_active) VALUES ('limited','limited@example.invalid','test','user',0,1)").Error; err != nil {
		t.Fatal(err)
	}
	limited := issue(2)
	const route = "/platforms/directory"
	site := models.Website{Name: "visible.test", Type: "static", RootPath: "/sensitive", Domains: []models.WebsiteDomain{{Domain: "visible.test", Primary: true}, {Domain: "alias.test"}}}
	other := models.Website{Name: "hidden.test", Type: "static", RootPath: "/other", Domains: []models.WebsiteDomain{{Domain: "secret-alias.test", Primary: true}}}
	for _, w := range []*models.Website{&site, &other} {
		if err := app.DB.Create(w).Error; err != nil {
			t.Fatal(err)
		}
	}
	if got := request(limited, "GET", route, "", 200); got != "[]" {
		t.Fatalf("unassigned platforms: %s", got)
	}
	if page := request(limited, "GET", "/platforms", "", 200); !strings.Contains(page, `data-items="[]"`) || strings.Contains(page, "/platforms/new") {
		t.Fatal("unassigned platform list exposed sites or creation")
	}
	expiry := time.Now().Add(30 * 24 * time.Hour)
	if err := app.DB.Create(&models.SSLCertificate{Domain: "visible.test", Status: "active", CertPath: "/private/cert", KeyPath: "/private/key", NotAfter: &expiry}).Error; err != nil {
		t.Fatal(err)
	}
	if err := app.Repos.UserPlatformAccess.ReplaceForUser(2, []uint{site.ID}); err != nil {
		t.Fatal(err)
	}
	page := request(limited, "GET", "/platforms?type=static", "", 200)
	for _, bad := range []string{other.Name, "secret-alias.test", "/sensitive", "/private/", "/platforms/new"} {
		if strings.Contains(page, bad) {
			t.Fatalf("restricted list exposed %s", bad)
		}
	}
	for _, want := range []string{`href="https://visible.test/"`, `href="http://alias.test/"`, "partial", `data-create="false"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("missing %s", want)
		}
	}
	got := request(limited, "GET", route, "", 200)
	if !strings.Contains(got, site.Name) || !strings.Contains(got, utils.PlatformShowURL("website", site.ID)) || strings.Contains(got, other.Name) || strings.Contains(got, "sensitive") {
		t.Fatalf("incorrect directory: %s", got)
	}
	var directory []services.DashboardPlatform
	for _, data := range []string{got, request(limited, "GET", "/dashboard/platforms", "", 200)} {
		if !strings.Contains(data, "alias.test") || strings.Contains(data, "secret-alias.test") {
			t.Fatalf("incorrect search domain scope: %s", data)
		}
	}
	if err := json.Unmarshal([]byte(got), &directory); err != nil || len(directory) != 1 || directory[0].ID != site.ID {
		t.Fatalf("incorrect scoped directory identities: %s", got)
	}
	all := request(issue(1), "GET", route, "", 200)
	if err := json.Unmarshal([]byte(all), &directory); err != nil || len(directory) != 2 {
		t.Fatalf("incorrect admin directory: %s", all)
	}
	for _, row := range directory {
		if row.ID == 0 || row.Link != utils.PlatformShowURL("website", row.ID) {
			t.Errorf("cannot match recent jobs to platform: %+v", row)
		}
	}
	if !strings.Contains(all, other.Name) {
		t.Error("admin missing site")
	}
}

func TestAppearanceRequests(t *testing.T) {
	app := testPanelSecurity(t, false, true)
	issue, request := panelRequests(t, app)
	user := issue(1)
	get := httptest.NewRequest("GET", "/profile", nil)
	get.AddCookie(user)
	resp, err := app.Fiber.Test(get, 5000)
	if err != nil {
		t.Fatal(err)
	}
	page, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	token := regexp.MustCompile(`name="csrf-token" content="([^"]+)"`).FindSubmatch(page)
	if err != nil || len(token) != 2 {
		t.Fatal("missing panel CSRF metadata", err)
	}
	cookies := resp.Cookies()
	for _, tc := range []struct {
		body     string
		csrf     bool
		want     int
		contains string
	}{
		{"theme=dark", false, 403, "SESSION_EXPIRED"},
		{"theme=system", true, 200, `"ok":true`},
		{"accent=violet", true, 200, `"ok":true`},
		{"accent=%232857dd", false, 403, "SESSION_EXPIRED"},
		{"accent=unknown", true, 400, "could not be saved"},
		{"accent=%232857DD", true, 200, `"light":"#2857dd"`},
		{"accent=%23fff", true, 400, "could not be saved"},
		{"accent=%23ffffff%3Bcolor%3Ared", true, 400, "could not be saved"},
	} {
		if tc.body == "accent=%232857DD" && !strings.Contains(request(user, "GET", "/profile", "", 200), `data-accent="violet"`) {
			t.Fatal("invalid requests changed the preset")
		}
		req := httptest.NewRequest("POST", "/profile/theme", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("X-Request-ID", "forged-reference")
		req.AddCookie(user)
		for _, cookie := range cookies {
			if cookie.Name == "deploycp_csrf" {
				req.AddCookie(cookie)
			}
		}
		if tc.csrf {
			req.Header.Set("X-CSRF-Token", string(token[1]))
		}
		response, err := app.Fiber.Test(req, 5000)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(response.Body)
		response.Body.Close()
		if tc.body == "theme=system" && !strings.Contains(strings.Join(response.Header.Values("Set-Cookie"), "\n"), "deploycp_theme=system") {
			t.Error("system theme should also apply before login")
		}
		if err != nil || response.StatusCode != tc.want || !strings.Contains(string(body), tc.contains) || strings.Contains(string(body), "forged-reference") {
			t.Errorf("appearance %q: %d %.220s", tc.body, response.StatusCode, body)
		}
	}
	saved := request(user, "GET", "/profile", "", 200)
	if !strings.Contains(saved, `data-theme="system"`) || !strings.Contains(saved, `data-accent="#2857DD"`) ||
		!strings.Contains(saved, `--custom-light:#2857dd;--custom-dark:#`) {
		t.Fatal("preferences not persisted")
	}
}

func TestSettingsActivityFilters(t *testing.T) {
	app := testPanel(t, false)
	issue, request := panelRequests(t, app)
	admin := issue(1)
	actor := uint(1)
	start := time.Date(2026, 1, 7, 0, 0, 0, 0, utils.PanelLocation())
	for i := 0; i < 30; i++ {
		item := models.AuditLog{ActorUserID: &actor, Action: "settings.test&verify", CreatedAt: start.UTC().Add(time.Duration(i) * time.Minute)}
		switch i {
		case 27:
			item.ActorUserID = nil
		case 28:
			item.CreatedAt = start.AddDate(0, 0, 1).UTC()
		case 29:
			item.Action = "other"
		}
		if err := app.Repos.Audit.Create(&item); err != nil {
			t.Fatal(err)
		}
	}
	path := "/settings?tab=events&date=2026-01-07&event=test%26verify&actor=1"
	page := request(admin, "GET", path, "", 200)
	if !strings.Contains(page, "of 27 events") || strings.Count(page, "<strong data-event>") != 25 || !strings.Contains(html.UnescapeString(page), "events_page=2&actor=1&date=2026-01-07&event=test%26verify") {
		t.Fatal("activity filters or pagination lost")
	}
	page = request(admin, "GET", path+"&events_page=2", "", 200)
	if strings.Count(page, "<strong data-event>") != 2 {
		t.Fatal("wrong activity page")
	}
	page = request(admin, "GET", strings.Replace(path, "actor=1", "actor=system", 1), "", 200)
	if strings.Count(page, "<strong data-event>") != 1 {
		t.Fatal("system filter lost")
	}
}

func TestSettingsServicesPreservesDryRunCatalog(t *testing.T) {
	app := testPanel(t, false)
	issue, request := panelRequests(t, app)
	admin := issue(1)
	app.Config.App.Separated = false
	app.Config.Features.PlatformMode = "dryrun"
	for key, value := range map[string]string{"php_versions": "8.4,8.2", "node_versions": "node22"} {
		if err := app.Repos.Settings.Set(key, value, false); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		request(admin, "GET", "/settings?tab=services", "", 200)
	}
	for key, want := range map[string]string{"php_versions": "8.4,8.2", "node_versions": "node22"} {
		if got, err := app.Repos.Settings.Get(key); err != nil || got != want {
			t.Fatalf("%s changed on Services visit: %q %v", key, got, err)
		}
	}
}

func TestProfileDetailsAndPasswordValidation(t *testing.T) {
	app := testPanel(t, false)
	issue, request := panelRequests(t, app)
	admin := issue(1)
	user := func() models.User {
		var u models.User
		if err := app.DB.First(&u, 1).Error; err != nil {
			t.Fatal(err)
		}
		return u
	}
	before := user()
	if err := app.DB.Create(&models.User{Username: "other", Email: "other@example.test", PasswordHash: "unused"}).Error; err != nil {
		t.Fatal(err)
	}
	for _, fields := range [][2]string{
		{" ", "person@example.test"},
		{"Jane\nDoe", "person@example.test"},
		{"User", "OTHER@EXAMPLE.TEST"},
		{strings.Repeat("a", 151), "person@example.test"},
		{"User", "Other <person@example.test>"},
		{"User", "new@localhost"},
		{"User", strings.Repeat("x", 140) + "@example.test"},
	} {
		request(admin, "POST", "/profile", url.Values{"name": {fields[0]}, "email": {fields[1]}}.Encode(), 302)
		if got := user(); got.Name != before.Name || got.Email != before.Email {
			t.Fatal("invalid profile persisted")
		}
	}
	request(admin, "POST", "/profile", url.Values{"name": {"Jane"}, "email": {before.Email}}.Encode(), 302)
	if got := user(); got.Name != "Jane" || got.Email != before.Email {
		t.Fatal("name-only update with existing bootstrap address failed")
	}
	request(admin, "POST", "/profile", "name=+Jane+&email=Jane%40Example.test&role=site_manager", 302)
	if got := user(); got.Name != "Jane" || got.Email != "jane@example.test" || got.Role != before.Role {
		t.Fatal("unexpected profile change")
	}
	password := func(next, confirm string) {
		request(admin, "POST", "/profile/password", url.Values{"current_password": {"fixture-local-test"}, "new_password": {next}, "confirm_password": {confirm}}.Encode(), 302)
	}
	for _, invalid := range []string{strings.Repeat("é", 8), strings.Repeat("é", 37), strings.Repeat(" ", 10)} {
		password(invalid, invalid)
	}
	password("valid-length", "different-password")
	request(admin, "POST", "/profile/password", "current_password=wrong&new_password=valid-length&confirm_password=valid-length", 302)
	if user().PasswordHash != before.PasswordHash {
		t.Fatal("invalid password persisted")
	}
	other := issue(1)
	valid := strings.Repeat("é", 36)
	password(valid, valid)
	if !utils.VerifyPassword(user().PasswordHash, valid) {
		t.Fatal("valid password did not persist")
	}
	for _, cookie := range []*http.Cookie{admin, other} {
		request(cookie, "GET", "/profile", "", 401)
	}
}

func TestProfileProtectedForms(t *testing.T) {
	app := testPanelSecurity(t, false, true)
	issue, request := panelRequests(t, app)
	admin := issue(1)
	for _, path := range []string{"/profile", "/profile/password", "/profile/factor/start", "/profile/factor/confirm", "/profile/factor/disable", "/profile/sessions/others/revoke", "/profile/sessions/1/revoke"} {
		request(admin, "POST", path, "", http.StatusForbidden)
	}
}

func TestProfilePasswordRateLimit(t *testing.T) {
	app := testPanel(t, false)
	issue, request := panelRequests(t, app)
	admin := issue(1)
	for range 10 {
		request(admin, "POST", "/profile/password", "", http.StatusFound)
	}
	request(admin, "POST", "/profile/password", "", http.StatusTooManyRequests)
	request(admin, "GET", "/profile", "", http.StatusOK)
}

func TestUnavailablePlatformSections(t *testing.T) {
	app := testPanelSecurity(t, false, true)
	issue, request := panelRequests(t, app)
	site := models.Website{Name: "feedback.test", Type: "static", RootPath: "/home/deploycp-sites/feedback.test/htdocs", Enabled: true, Domains: []models.WebsiteDomain{{Domain: "feedback.test", Primary: true}}}
	if err := app.DB.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	cookie := issue(1)
	read := func() string { return request(cookie, "GET", utils.PlatformShowURL("website", site.ID), "", 200) }
	if strings.Contains(read(), "Platform data unavailable") {
		t.Fatal("Absent optional records should be valid")
	}
	if err := app.DB.Migrator().DropTable(&models.CronJob{}, &models.PlatformBackup{}); err != nil {
		t.Fatal(err)
	}
	page := read()
	if strings.Count(page, "Platform data unavailable") != 2 || strings.Contains(page, "id=\"cron-panel-title\"") || strings.Contains(page, "id=\"backup-progress\"") || !strings.Contains(page, "id=\"fm\"") {
		t.Fatal("Missing sections must not look empty or disable unrelated controls")
	}
}
