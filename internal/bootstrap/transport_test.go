package bootstrap

import (
	"io"
	"net"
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
	"github.com/gofiber/fiber/v2"
)

func TestInitialSetup(t *testing.T) {
	app := testPanel(t, true)
	token := strings.Repeat("abcd", 12)
	tokenPath := filepath.Join(app.Config.Paths.StorageRoot, "setup-token")
	if err := os.WriteFile(tokenPath, []byte(token+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cookies := map[string]*http.Cookie{}
	request := func(method string, fields url.Values, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/setup", strings.NewReader(fields.Encode()))
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		resp, err := app.Fiber.Test(req, 20000)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		for _, cookie := range resp.Cookies() {
			cookies[cookie.Name] = cookie
		}
		data, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != want {
			t.Fatalf("setup %s: status %d %v", method, resp.StatusCode, err)
		}
		return string(data)
	}
	setupPage := request("GET", nil, 200)
	if !strings.Contains(setupPage, "setup_token") || strings.Contains(setupPage, token) {
		t.Fatal("setup token field unavailable or disclosed")
	}
	fields := url.Values{"setup_token": {token}, "email": {"test@example.invalid"}, "name": {"Test"}, "username": {"owner"}, "password": {"test-password"}}
	request("POST", fields, 403)
	for _, value := range []string{"", "incorrect", "expired", token} {
		stamp := time.Now()
		if value == "expired" {
			stamp = stamp.Add(-61 * time.Minute)
		}
		if e := os.Chtimes(tokenPath, stamp, stamp); e != nil {
			t.Fatal(e)
		}
		page := request("GET", nil, 200)
		match := regexp.MustCompile(`name="_csrf" value="([^"]+)"`).FindStringSubmatch(page)
		if len(match) != 2 {
			t.Fatal("missing csrf token")
		}
		fields.Set("_csrf", match[1])
		fields.Set("setup_token", value)
		if value == "expired" {
			fields.Set("setup_token", token)
		}
		request("POST", fields, 302)
		user, err := app.Repos.Users.FirstAdmin()
		if value == token {
			if err != nil || user.Username != "owner" {
				t.Fatalf("valid setup failed: %v", err)
			}
		} else if err == nil {
			t.Fatal("setup succeeded without valid token")
		}
	}
	if _, err := os.Stat(tokenPath); !os.IsNotExist(err) {
		t.Fatal("setup file was not removed")
	}
	request("GET", nil, 302)
}

func TestPanelTransport(t *testing.T) {
	cfg := &config.Config{}
	cfg.Security.CheckProxy = true
	cfg.Security.RequireHTTPS = true
	cfg.Security.SessionSecureCookies = "false"
	for _, tt := range []struct {
		peer, real, proto, path, want string
		status                        int
	}{
		{"192.0.2.1", "198.51.100.42", "https", "/", "", 403},
		{"192.0.2.1", "", "https", "/robots.txt", "", 403},
		{"127.0.0.1", "", "http", "/robots.txt", "", 200},
		{"127.0.0.1", "198.51.100.42", "http", "/", "", 403},
		{"10.2.0.8", "198.51.100.42", "https", "/", "198.51.100.42", 200},
		{"127.0.0.1", "198.51.100.42,192.0.2.1", "https", "/", "127.0.0.1", 200},
		{"::1", "2001:db8::a", "https", "/", "2001:db8::a", 200},
	} {
		app := fiber.New(fiber.Config{EnableTrustedProxyCheck: true, TrustedProxies: []string{"127.0.0.1", "::1", "10.2.0.0/16"}, ProxyHeader: "X-Real-IP", EnableIPValidation: true})
		app.Use(func(c *fiber.Ctx) error {
			c.Context().SetRemoteAddr(&net.TCPAddr{IP: net.ParseIP(tt.peer)})
			return c.Next()
		})
		app.Use(panelTransport(cfg))
		app.Get("/", func(c *fiber.Ctx) error {
			c.Cookie(&fiber.Cookie{Name: "test", Value: "test"})
			enforceSecureCookies(c, cfg)
			return c.SendString(c.IP())
		})
		req := httptest.NewRequest("GET", tt.path, nil)
		req.Header.Set("X-Forwarded-Proto", tt.proto)
		req.Header.Set("X-Forwarded-Ssl", "on")
		req.Header.Set("X-Real-IP", tt.real)
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != tt.status || (tt.want != "" && (string(body) != tt.want || len(res.Cookies()) != 1 || !res.Cookies()[0].Secure)) {
			t.Errorf("%+v: got %d %q %v", tt, res.StatusCode, body, res.Header)
		}
	}
}

func TestAccountAttemptLimit(t *testing.T) {
	app := fiber.New()
	app.Post("/", middleware.AccountRateLimit(2), func(c *fiber.Ctx) error { return c.SendStatus(200) })
	for i, user := range []string{"Owner", "owner", " OWNER ", "other"} {
		req := httptest.NewRequest("POST", "/", strings.NewReader(url.Values{"username": {user}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if (res.StatusCode == 429) != (i == 2) {
			t.Fatalf("attempt %d: %d", i, res.StatusCode)
		}
	}
}

func TestPanelAccessLoggerPreservesStream(t *testing.T) {
	cfg := &config.Config{}
	cfg.Paths.LogRoot = t.TempDir()
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		err := c.Next()
		if !c.Response().IsBodyStream() {
			t.Error("access logger buffered the stream")
		}
		return err
	})
	app.Use(panelAccessLogger(cfg))
	app.Get("/dashboard/stream", func(c *fiber.Ctx) error {
		c.Set("Content-Type", "text/event-stream")
		return c.SendStream(strings.NewReader("data: {}\n\n"))
	})
	resp, err := app.Test(httptest.NewRequest("GET", "/dashboard/stream", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || string(body) != "data: {}\n\n" {
		t.Fatalf("stream %q: %v", body, err)
	}
}

func TestPanelLogsExcludeSessionAndQuery(t *testing.T) {
	cfg := &config.Config{}
	cfg.Paths.LogRoot = t.TempDir()
	app := fiber.New()
	app.Use(panelAccessLogger(cfg))
	app.Post("/profile/sessions/:session/revoke", func(c *fiber.Ctx) error { return c.SendStatus(204) })
	req := httptest.NewRequest("POST", "/profile/sessions/private-id/revoke?token=secret", nil)
	req.Header.Set("Referer", "https://example.test/?password=hidden")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	data, err := os.ReadFile(panelLogPath(cfg, "app-access.log"))
	if err != nil {
		t.Fatal(err)
	}
	line := string(data)
	if !strings.Contains(line, "/profile/sessions/:session/revoke") || strings.Contains(line, "private-id") || strings.Contains(line, "secret") || strings.Contains(line, "hidden") {
		t.Fatal("unsafe request log")
	}
}
