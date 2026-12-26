package bootstrap

import (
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

func panelRequests(t *testing.T, app *Application) (func(uint) *http.Cookie, func(*http.Cookie, string, string, string, int) string) {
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
	if !strings.Contains(loginPage, "verification_code") {
		t.Fatal("missing second factor")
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
	request(second, "GET", "/profile", "", 302)
	third := sessionFor(1)
	request(admin, "POST", "/profile/sessions/others/revoke", "", 302)
	request(third, "GET", "/profile", "", 302)
	request(manager, "GET", "/profile", "", 200)
	expiring := sessionFor(1)
	if err := app.DB.Model(&models.AuthSession{}).Where("user_id = ? AND id > ?", 1, others[0].ID).Update("expires_at", time.Now().UTC().Add(-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	request(expiring, "GET", "/profile", "", 302)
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
		request(other, "GET", "/profile", "", 302)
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
	request(admin, "POST", fmt.Sprintf("/websites/%d/manage/vhost", site.ID), "vhost_content=foo", 400)
	request(admin, "GET", "/settings/jobs", "", 200)
	if err := app.DB.Exec("INSERT INTO users (username,email,password_hash,role,is_admin,is_active) VALUES ('manager','manager@example.invalid','test','site_manager',0,1)").Error; err != nil {
		t.Fatal(err)
	}
	request(issue(2), "GET", "/settings/jobs", "", 403)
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
	for _, want := range []string{`name="scope" value="files"`, "Restore files", "Repair Platform", "Databases, Redis and site settings stay unchanged."} {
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

func TestOfflineHostingViews(t *testing.T) {
	app := testPanelSecurity(t, false, true)
	issue, request := panelRequests(t, app)
	cookie := issue(1)
	app.Config.App.Separated = true
	site := models.Website{Name: "studio.test", Type: "static", RootPath: "/home/deploycp-sites/studio.test/htdocs", Enabled: true, Domains: []models.WebsiteDomain{{Domain: "studio.test", Primary: true}, {Domain: "www.studio.test"}}}
	if err := app.DB.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	owner := models.SiteUser{Username: "studio", HomeDirectory: "/home/deploycp-sites/studio.test", Shell: "/usr/sbin/nologin", WebsiteID: &site.ID}
	if err := app.DB.Create(&owner).Error; err != nil {
		t.Fatal(err)
	}
	if err := app.DB.Model(&owner).Update("ssh_enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if err := app.DB.Model(&site).Update("site_user_id", owner.ID).Error; err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"access": utils.PlatformShowURL("website", site.ID) + "?tab=settings", "create": "/platforms/new", "services": "/settings?tab=services", "profile": "/profile", "security": "/settings?tab=security", "firewall": "/settings?tab=firewall", "site": utils.PlatformShowURL("website", site.ID) + "?tab=ssl", "operations": utils.PlatformShowURL("website", site.ID) + "?tab=operations"} {
		page := request(cookie, "GET", path, "", 200)
		if strings.Contains(page, "<script src=\"https:") || strings.Contains(page, "fonts.googleapis.com") {
			t.Fatal("remote frontend asset", name)
		}
		if name == "access" && (!strings.Contains(page, "SSH access is disabled.") || strings.Contains(page, "SSH command copied") || strings.Contains(page, "Reset SSH Password")) {
			t.Fatal("disabled owner offered an SSH command or reset")
		}
		if name == "site" && (!strings.Contains(page, "/manage/domain/2/delete") || strings.Contains(page, "name=\"deploy_command\"")) {
			t.Fatal("managed alias or git control missing/misleading")
		}
		if name == "operations" && (strings.Contains(page, "name=\"restart_after_deploy\"") || strings.Contains(page, "/ops/runtime-restart\"")) {
			t.Fatal("static site offered a linked runtime restart")
		}
		if dir := os.Getenv("DEPLOYCP_RENDER_FIXTURES"); dir != "" {
			if err := os.WriteFile(filepath.Join(dir, name+".html"), []byte(page), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if dir := os.Getenv("DEPLOYCP_RENDER_FIXTURES"); dir != "" {
		if err := app.Repos.Settings.Set(services.FactorPolicyKey, "admins", false); err != nil {
			t.Fatal(err)
		}
		page := request(cookie, "GET", "/profile", "", 200)
		if err := os.WriteFile(filepath.Join(dir, "enroll.html"), []byte(page), 0600); err != nil {
			t.Fatal(err)
		}
	}
}
