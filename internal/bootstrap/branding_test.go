package bootstrap

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"deploycp/internal/branding"
	"deploycp/internal/services"
)

func TestPanelBranding(t *testing.T) {
	app := testPanel(t, false)
	app.Config.App.Separated = true
	issue, request := panelRequests(t, app)
	admin := issue(1)
	post := func(body string) { t.Helper(); request(admin, "POST", "/settings/branding", body, 302) }
	defaults := branding.Choice{Logo: "bolt"}
	if got := app.SettingsService.Branding(); got != defaults {
		t.Fatal(got)
	}
	if err := app.DB.Exec("INSERT INTO users (username,email,password_hash,role,is_admin,is_active) VALUES ('manager','manager@example.invalid','test','site_manager',0,1)").Error; err != nil {
		t.Fatal(err)
	}
	const form = "logo_name=+Orbit+Cloud+&logo=cloud&favicon=rocket"
	request(issue(2), "POST", "/settings/branding", form, 403)
	if got := app.SettingsService.Branding(); got != defaults {
		t.Fatal(got)
	}
	post(form)
	want := branding.Choice{Name: "Orbit Cloud", Logo: "cloud", Favicon: "rocket"}
	fresh := services.NewSettingsService(app.Config, app.Repos.Settings, app.Repos.UserPrefs, nil)
	if got := fresh.Branding(); got != want {
		t.Fatalf("saved %v", got)
	}
	check := func(page string, b branding.Choice) {
		t.Helper()
		_, encoded, ok := strings.Cut(page, "data:image/svg+xml;base64,")
		data, err := base64.StdEncoding.DecodeString(strings.SplitN(encoded, `"`, 2)[0])
		if !ok || err != nil || !strings.Contains(string(data), b.TabIcon().Path) {
			t.Fatal("wrong favicon", err)
		}
		if !strings.Contains(page, b.Mark().Path) || !strings.Contains(page, b.Name) {
			t.Fatal("missing logo")
		}
	}
	page := request(admin, "GET", "/settings?tab=general", "", 200)
	check(page, want)
	if !strings.Contains(page, `data-logo-name="Orbit Cloud"`) || !strings.Contains(page, `data-logo-id="cloud" data-favicon="rocket"`) || !strings.Contains(page, "<title>Settings - DeployCP</title>") {
		t.Fatal("branding scope")
	}
	guest := &http.Cookie{Name: "guest", Value: "test"}
	login := request(guest, "GET", "/login", "", 200)
	check(login, want)
	if !strings.Contains(login, "Sign in to your DeployCP account.") {
		t.Fatal("product text changed")
	}
	for _, body := range []string{
		"logo_name=Name&logo=cloud", form + "&logo=bolt", "logo_name=x&logo=cloud&favicon=unknown",
		"logo_name=x&logo=custom.svg&favicon=", "logo_name=x%0Ay&logo=bolt&favicon=",
		"logo_name=%09Name&logo=bolt&favicon=", "logo_name=A%E2%80%8BB&logo=bolt&favicon=",
		"logo_name=%FF&logo=bolt&favicon=", form + "&favicon=flag", form + "&logo_name=duplicate",
		"logo_name=" + strings.Repeat("A", 33) + "&logo=cloud&favicon=",
	} {
		post(body)
		if app.SettingsService.Branding() != want {
			t.Fatal("accepted invalid settings", body)
		}
	}
	if app.SettingsService.Update("panel_branding", "{}", nil, "") == nil {
		t.Fatal("generic settings bypass")
	}
	full := strings.Repeat("🌍", 32)
	post("logo_name=" + url.QueryEscape(full) + "&logo=flag&favicon=")
	if app.SettingsService.Branding().Name != full {
		t.Fatal("32 printable code points must fit")
	}
	post("logo_name=" + url.QueryEscape(`A & <test> "name"`) + "&logo=cube&favicon=")
	page = request(admin, "GET", "/settings", "", 200)
	check(page, branding.Choice{Logo: "cube"})
	if strings.Contains(page, "<test>") || !strings.Contains(page, "&lt;test&gt;") {
		t.Fatal("unescaped logo name")
	}
	post("logo_name=&logo=bolt&favicon=")
	if app.SettingsService.Branding() != defaults {
		t.Fatal("reset failed")
	}
	check(request(guest, "GET", "/login", "", 200), defaults)
	// A damaged or incompatible saved setting must never break sign-in.
	if err := app.Repos.Settings.Set("panel_branding", `{"Name":"Invalid","Logo":"missing"}`, false); err != nil {
		t.Fatal(err)
	}
	reloaded := services.NewSettingsService(app.Config, app.Repos.Settings, app.Repos.UserPrefs, nil)
	if reloaded.Branding() != defaults {
		t.Fatal("invalid stored icon did not fall back to defaults")
	}
}

func TestPanelBrandingCSRF(t *testing.T) {
	app := testPanelSecurity(t, false, true)
	issue, request := panelRequests(t, app)
	request(issue(1), "POST", "/settings/accent", "accent=blue", 403)
	request(issue(1), "POST", "/settings/branding", "logo_name=Test&logo=cloud&favicon=", 403)
	if app.SettingsService.Branding().Name != "" {
		t.Fatal("missing CSRF accepted")
	}

	admin := issue(1)
	req := httptest.NewRequest("GET", "/settings", nil)
	req.AddCookie(admin)
	resp, err := app.Fiber.Test(req, 20000)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	content, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	token := regexp.MustCompile(`id="dc-shell"[^>]+data-token="([^"]+)"`).FindSubmatch(content)
	if len(token) != 2 {
		t.Fatal("missing shell CSRF token")
	}
	fields := url.Values{"_csrf": {string(token[1])}, "logo_name": {"Orbit Cloud"}, "logo": {"cloud"}, "favicon": {"rocket"}}
	req = httptest.NewRequest("POST", "/settings/branding", strings.NewReader(fields.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(admin)
	for _, cookie := range resp.Cookies() {
		if cookie.Name == "deploycp_csrf" {
			req.AddCookie(cookie)
		}
	}
	saved, err := app.Fiber.Test(req, 20000)
	if err != nil {
		t.Fatal(err)
	}
	defer saved.Body.Close()
	if saved.Header.Get("Location") != "/settings?tab=general#panel-branding" || app.SettingsService.Branding().Name != "Orbit Cloud" {
		t.Fatal("valid branding submission failed")
	}
	if dir := os.Getenv("DEPLOYCP_RENDER_FIXTURES"); dir != "" {
		page := request(admin, "GET", "/settings?tab=general", "", 200)
		login := request(&http.Cookie{Name: "guest", Value: "test"}, "GET", "/login", "", 200)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for name, body := range map[string]string{"branded.html": page, "branded-login.html": login} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestPanelAccent(t *testing.T) {
	app := testPanel(t, false)
	issue, request := panelRequests(t, app)
	if err := app.DB.Exec("INSERT INTO users (username,email,password_hash,role,is_admin,is_active) VALUES ('manager','manager@example.invalid','test','site_manager',0,1)").Error; err != nil {
		t.Fatal(err)
	}
	admin, manager := issue(1), issue(2)
	guest := &http.Cookie{Name: "visitor", Value: "fresh"}
	request(admin, "POST", "/settings/branding", "logo_name=Orbit&logo=cube&favicon=rocket", 302)
	request(admin, "POST", "/profile/theme", "accent=%232857DD", 200)
	request(manager, "POST", "/profile/theme", "accent=violet", 200)
	check := func(who *http.Cookie, path, accent, fill string) {
		t.Helper()
		html := request(who, "GET", path, "", 200)
		if !strings.Contains(html, `data-accent="`+accent+`"`) || strings.Contains(html, "deploycp.loginAccent") {
			t.Fatalf("%s: wrong accent, want %s", path, accent)
		}
		_, encoded, ok := strings.Cut(html, "data:image/svg+xml;base64,")
		svg, err := base64.StdEncoding.DecodeString(strings.SplitN(encoded, `"`, 2)[0])
		if !ok || err != nil || !strings.Contains(string(svg), `fill="`+fill+`"`) || !strings.Contains(string(svg), app.SettingsService.Branding().TabIcon().Path) {
			t.Fatalf("%s: wrong favicon for %s", path, accent)
		}
	}
	request(admin, "POST", "/settings/accent", "accent=rose", 200)
	for _, value := range []string{"", "accent=default", "accent=blue&accent=amber", "accent=%23ff", "accent=invalid"} {
		request(admin, "POST", "/settings/accent", value, 400)
	}
	request(manager, "POST", "/settings/accent", "accent=amber", 403)
	if app.SettingsService.Update("panel_accent", "blue", nil, "") == nil {
		t.Fatal("generic settings bypassed accent validation")
	}
	check(guest, "/login", "rose", "#bf3560")
	check(issue(1), "/settings", "rose", "#bf3560")
	check(manager, "/profile", "violet", "#7243c4")
	request(manager, "POST", "/profile/theme", "accent=default", 200)
	check(manager, "/profile", "rose", "#bf3560")
	request(admin, "POST", "/settings/accent", "accent=%232857dd", 200)
	check(guest, "/login", "#2857dd", "#2857dd")
	check(issue(2), "/profile", "#2857dd", "#2857dd")
	request(admin, "POST", "/settings/accent", "accent=amber", 200)
	check(guest, "/login", "amber", "#995504")
	check(issue(1), "/settings", "amber", "#995504")

	// A personal override must not change the colors of the panel preview or sign-in.
	request(admin, "POST", "/settings/accent", "accent=%23000000", 200)
	request(admin, "POST", "/profile/theme", "accent=violet", 200)
	page := request(admin, "GET", "/settings", "", 200)
	shades := branding.CustomAccent("#000000")
	if !strings.Contains(page, `data-panel-vars="--custom-light:`+shades.Light+`;--custom-dark:`+shades.Dark+`"`) ||
		!strings.Contains(page, `data-personal-accent="true"`) {
		t.Fatal("panel preview lost its own light and dark shades")
	}
	check(guest, "/login", "#000000", "#000000")
	check(issue(1), "/settings", "violet", "#7243c4")
}
