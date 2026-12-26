package bootstrap

import (
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"deploycp/internal/services"
	"github.com/pquerna/otp/totp"
)

func TestFactorPolicyEnforcesLiveSessions(t *testing.T) {
	app := testPanel(t, false)
	if err := app.DB.Exec("INSERT INTO users (username,email,password_hash,role,is_admin,is_active) VALUES ('manager','manager@example.invalid','test','site_manager',0,1)").Error; err != nil {
		t.Fatal(err)
	}
	issue, request := panelRequests(t, app)
	admin, manager := issue(1), issue(2)
	const action = "/settings/security/factor-policy"
	const protected = "/platforms"
	request(manager, "POST", "/settings/firewall/ssh-protection", "port=22", 403)
	request(manager, "POST", action, "policy=everyone", 403)
	request(admin, "POST", action, "policy=typo", 302)
	if v, err := app.SettingsService.FactorPolicy(); err != nil || v != "optional" {
		t.Fatal(v, err)
	}
	request(admin, "POST", action, "policy=admins", 302)
	request(admin, "GET", protected, "", 403)
	request(admin, "POST", action, "policy=optional", 403)
	request(manager, "GET", protected, "", 200)
	profile := request(admin, "GET", "/profile", "", 200)
	if !strings.Contains(profile, "Set up an authenticator to continue") {
		t.Fatal("missing enrollment instructions")
	}
	enrollment := request(admin, "POST", "/profile/factor/start", "password=fixture-local-test", 200)
	field := func(pattern string) string {
		found := regexp.MustCompile(pattern).FindStringSubmatch(enrollment)
		if len(found) != 2 {
			t.Fatal("missing enrollment data")
		}
		return html.UnescapeString(found[1])
	}
	code, err := totp.GenerateCode(field("<code[^>]*>([A-Z2-7]+)</code>"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	fields := url.Values{"ticket": {field(`name="ticket" value="([^"]+)"`)}, "code": {code}}
	request(admin, "POST", "/profile/factor/confirm", fields.Encode(), 200)
	request(admin, "GET", protected, "", 200)
	request(admin, "POST", "/profile/factor/disable", "", 403)
	if strings.Contains(request(admin, "GET", "/profile", "", 200), "Disable two-factor authentication") {
		t.Fatal("disable control visible while required")
	}
	request(admin, "POST", action, "policy=everyone", 302)
	request(manager, "GET", protected, "", 403)
	request(manager, "GET", "/profile", "", 200)
	request(admin, "POST", action, "policy=optional", 302)
	request(manager, "GET", protected, "", 200)
	if err := app.Repos.Settings.Set(services.FactorPolicyKey, "unexpected", false); err != nil {
		t.Fatal(err)
	}
	request(admin, "GET", protected, "", 503)
}

// Model a browser following the enrollment response's referrer policy over
// the same HTTPS reverse proxy used by the managed panel domain.
func TestHTTPSFactorEnrollment(t *testing.T) {
	t.Setenv("PANEL_TRUSTED_PROXIES", "0.0.0.0/0,::1")
	app := testPanelSecurity(t, false, true)
	if err := app.Repos.Settings.Set(services.FactorPolicyKey, "admins", false); err != nil {
		t.Fatal(err)
	}
	issue, _ := panelRequests(t, app)
	session := issue(1)
	cookies := map[string]*http.Cookie{session.Name: session}
	const origin = "https://panel.example.test"
	send := func(path, ref string, fields url.Values, want int) (string, string) {
		t.Helper()
		method := "GET"
		if fields != nil {
			method = "POST"
		}
		req := httptest.NewRequest(method, path, strings.NewReader(fields.Encode()))
		req.Host = "panel.example.test"
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("Accept", "text/html")
		if want == http.StatusForbidden {
			req.Header.Set("Accept", "application/json")
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if ref != "" {
			req.Header.Set("Referer", ref)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		resp, err := app.Fiber.Test(req, 20000)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if want == http.StatusFound && resp.Header.Get("Location") != "/profile#two-factor" {
			t.Fatal("missing required enrollment redirect")
		}
		if resp.StatusCode != want || resp.Header.Get("Strict-Transport-Security") == "" {
			t.Fatalf("%s status %d, expected %d over HTTPS", path, resp.StatusCode, want)
		}
		for _, c := range resp.Cookies() {
			cookies[c.Name] = c
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(body), resp.Header.Get("Referrer-Policy")
	}
	field := func(page, pattern string) string {
		t.Helper()
		match := regexp.MustCompile(pattern).FindStringSubmatch(page)
		if len(match) != 2 {
			t.Fatal("missing form field")
		}
		return html.UnescapeString(match[1])
	}
	const token = `name="_csrf" value="([^"]+)"`
	send("/", "", nil, 302)
	send("/settings", "", nil, 302)
	profile, profilePolicy := send("/profile", "", nil, 200)
	if profilePolicy != "same-origin" || !strings.Contains(profile, `action="/logout"`) ||
		!strings.Contains(profile, `action="/profile/factor/start"`) || strings.Contains(profile, `href="/settings"`) {
		t.Fatal("required enrollment must offer setup and sign-out without blocked links")
	}
	start := url.Values{"password": {"fixture-local-test"}, "_csrf": {field(profile, token)}}
	send("/profile/factor/start", "https://outside.example/other", start, 403)
	enroll, policy := send("/profile/factor/start", origin+"/profile", start, 200)
	code, err := totp.GenerateCode(field(enroll, "<code[^>]*>([A-Z2-7]+)</code>"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	confirm := url.Values{"ticket": {field(enroll, `name="ticket" value="([^"]+)"`)}, "code": {code}, "_csrf": {field(enroll, token)}}
	ref := ""
	if policy == "same-origin" {
		ref = origin + "/profile/factor/start"
	}
	send("/profile/factor/confirm", "", confirm, 403)
	send("/profile/factor/confirm", origin+"/profile/factor/start", url.Values{"_csrf": {"invalid"}}, 403)
	page, _ := send("/profile/factor/confirm", ref, confirm, 200)
	if !strings.Contains(page, "Save your recovery codes") {
		t.Fatal("enrollment did not complete")
	}
	send("/platforms", "", nil, 200)
	send("/settings", "", nil, 200)
}
