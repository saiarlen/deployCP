package bootstrap

import (
	"html"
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
