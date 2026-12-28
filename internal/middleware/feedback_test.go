package middleware

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/session"
)

func TestOneTimeCredential(t *testing.T) {
	app := fiber.New()
	sm := NewSessionManager(session.New())
	app.Get("/issue", func(c *fiber.Ctx) error { sm.Credential(c, "Created", "example"); return nil })
	app.Get("/signin", func(c *fiber.Ctx) error { return sm.SetUserID(c, 2) })
	app.Get("/show", func(c *fiber.Ctx) error {
		n, secret := sm.PullNotice(c)
		return c.SendString(n.Kind + " " + n.Title + " " + secret)
	})
	var cookie *http.Cookie
	get := func(url, want string) {
		t.Helper()
		req := httptest.NewRequest("GET", url, nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		for _, v := range res.Cookies() {
			cookie = v
		}
		b, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != 200 || string(b) != want {
			t.Errorf("%s got %d %q", url, res.StatusCode, b)
		}
		if want == "success Created example" && res.Header.Get("Cache-Control") != "private, no-store" {
			t.Error("credential must not be cached")
		}
	}
	get("/issue", "")
	get("/show", "success Created example")
	get("/show", "  ")
	get("/issue", "")
	get("/signin", "")
	get("/show", "  ")
}
