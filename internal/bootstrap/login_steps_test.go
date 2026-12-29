package bootstrap

import (
	"crypto/sha256"
	"fmt"
	"html"
	"io"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"deploycp/internal/models"
	"deploycp/internal/services"
	"deploycp/internal/utils"
	"github.com/pquerna/otp/totp"
)

func testTwoStepLogin(t *testing.T) {
	app := testPanelSecurity(t, false, true)
	const recovery = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "DeployCP", AccountName: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	secret, err := utils.EncryptString("factor/"+app.Config.Security.StorageKey(), key.Secret())
	if err != nil {
		t.Fatal(err)
	}
	if err := app.DB.Create(&models.TwoFactor{UserID: 1, EncryptedSecret: secret, RecoveryHashes: fmt.Sprintf("%x", sha256.Sum256([]byte(recovery)))}).Error; err != nil {
		t.Fatal(err)
	}

	jar, _ := cookiejar.New(nil)
	origin, _ := url.Parse("http://example.com/")
	send := func(path string, fields url.Values, redirect string) string {
		t.Helper()
		method := "GET"
		if fields != nil {
			method = "POST"
		}
		req := httptest.NewRequest(method, path, strings.NewReader(fields.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "text/html")
		for _, c := range jar.Cookies(origin) {
			req.AddCookie(c)
		}
		resp, err := app.Fiber.Test(req, 20000)
		if err != nil {
			t.Error(err)
			return ""
		}
		defer resp.Body.Close()
		jar.SetCookies(origin, resp.Cookies())
		want := 200
		if redirect != "" {
			want = 302
		}
		if resp.StatusCode != want || resp.Header.Get("Location") != redirect {
			t.Errorf("%s %s got %d %q, want %d %q", method, path, resp.StatusCode, resp.Header.Get("Location"), want, redirect)
		}
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Error(err)
			return ""
		}
		return string(data)
	}
	field := func(page, name string) string {
		t.Helper()
		match := regexp.MustCompile("name=\"" + name + "\" value=\"([^\"]+)\"").FindStringSubmatch(page)
		if len(match) != 2 {
			t.Fatalf("missing %s", name)
		}
		return html.UnescapeString(match[1])
	}
	const verify = "/login/verify"
	credentials := func() url.Values {
		t.Helper()
		page := send("/login", nil, "")
		var a, b int
		var op string
		if _, err := fmt.Sscanf(field(page, "captcha_expression"), "%d %s %d", &a, &op, &b); err != nil {
			t.Fatal(err)
		}
		if op == "-" {
			b = -b
		}
		return url.Values{
			"username": {"fixture"}, "password": {"fixture-local-test"},
			"_csrf": {field(page, "_csrf")}, "captcha_token": {field(page, "captcha_token")},
			"captcha_answer": {strconv.Itoa(a + b)},
		}
	}
	begin := func() string {
		t.Helper()
		send("/login", credentials(), verify)
		return send(verify, nil, "")
	}
	submit := func(page, code, next string) {
		t.Helper()
		send(verify, url.Values{"challenge_id": {field(page, "challenge_id")}, "_csrf": {field(page, "_csrf")}, "verification_code": {code}}, next)
	}

	auth := services.NewAuthService(app.Config, app.Repos.Users, app.Repos.Sessions, services.NewAuditService(app.Repos.Audit, app.Repos.Activity))
	_, err = auth.Authenticate("fixture", "fixture-local-test", "")
	pending, ok := err.(*services.LoginChallenge)
	if !ok || !pending.Valid() {
		t.Fatal("missing pending login")
	}
	pending.Expires = time.Now().Unix() - 1
	if pending.Valid() {
		t.Fatal("expired challenge still valid")
	}
	if _, err := auth.VerifyLogin(pending, recovery); err != services.ErrLoginExpired {
		t.Fatal("expired challenge accepted")
	}

	// A refreshed or already submitted calculation must not be accepted again.
	stale := credentials()
	send("/login/captcha", nil, "")
	send("/login", stale, "/login")
	used := credentials()
	used.Set("password", "incorrect")
	send("/login", used, "/login")
	used.Set("password", "fixture-local-test")
	send("/login", used, "/login")
	send(verify, nil, "/login")
	begin()
	send("/profile", nil, "/login")
	page := begin()
	if strings.Contains(page, "captcha_answer") || strings.Contains(page, "name=\"password\"") || !strings.Contains(page, "verification_code") {
		t.Fatal("unexpected verification form")
	}
	if dir := os.Getenv("DEPLOYCP_RENDER_FIXTURES"); dir != "" {
		if err := os.WriteFile(filepath.Join(dir, "verify.html"), []byte(page), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var count int64
	if err := app.DB.Model(&models.AuthSession{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("session created before verification")
	}
	send(verify, url.Values{"challenge_id": {field(page, "challenge_id")}, "_csrf": {field(page, "_csrf")}, "cancel": {"1"}}, "/login")
	send(verify, nil, "/login")
	old := page
	page = begin()
	submit(old, recovery, "/login")
	// All four submissions must count even when they overlap.
	bad := url.Values{"challenge_id": {field(page, "challenge_id")}, "_csrf": {field(page, "_csrf")}, "verification_code": {"wrong"}}
	var attempts sync.WaitGroup
	for range 4 {
		attempts.Go(func() { send(verify, bad, verify) })
	}
	attempts.Wait()
	page = send(verify, nil, "")
	if !strings.Contains(page, "That code is invalid") {
		t.Fatal("missing retry notice")
	}
	submit(page, "wrong", "/login")
	if !strings.Contains(send("/login", nil, ""), "Too many incorrect codes") {
		t.Fatal("incorrect attempt-limit notice")
	}
	send(verify, nil, "/login")
	page = begin()
	if err := app.DB.Model(&models.User{}).Where("id = ?", 1).Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	submit(page, recovery, "/login")
	if err := app.DB.Model(&models.User{}).Where("id = ?", 1).Update("is_active", true).Error; err != nil {
		t.Fatal(err)
	}
	page = begin()
	submit(page, recovery, "/")
	send("/login", nil, "/")
	send("/profile", nil, "")
	jar, _ = cookiejar.New(nil)
	page = begin()
	submit(page, recovery, verify)
	page = send(verify, nil, "")
	code, err := totp.GenerateCode(key.Secret(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	submit(page, code, "/")
	send("/profile", nil, "")
}
