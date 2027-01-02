package middleware

import (
	"deploycp/internal/feedback"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/session"
	storage "github.com/gofiber/storage/sqlite3/v2"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"deploycp/internal/repositories"
)

func TestAuthRequiredPreservesSessionWhenUserLookupIsTemporarilyUnavailable(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "deploycp.sqlite")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	repos := repositories.New(db, "isolated-test-secret")

	store := session.New(session.Config{
		Storage:    storage.New(storage.Config{Database: dbPath, Table: "fiber_sessions"}),
		KeyLookup:  "cookie:deploycp_session",
		CookiePath: "/",
	})
	sessions := NewSessionManager(store)
	seed := fiber.New()
	seed.Get("/", func(c *fiber.Ctx) error {
		return sessions.SetUserID(c, 42)
	})
	seedResponse, err := seed.Test(httptest.NewRequest(http.MethodGet, "/", nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(seedResponse.Cookies()) != 1 {
		t.Fatalf("expected a session cookie, got %d", len(seedResponse.Cookies()))
	}
	cookie := seedResponse.Cookies()[0]

	// Closing only the application database simulates the short outage during a
	// database replacement or migration. The session store remains available.
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatal(err)
	}

	app := fiber.New()
	app.Use(InjectAuthUser(sessions, repos.Users, nil))
	app.Get("/protected", AuthRequired(sessions), func(c *fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})
	request := httptest.NewRequest(http.MethodGet, "/protected", nil)
	request.AddCookie(cookie)
	response, err := app.Test(request)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != fiber.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", response.StatusCode, fiber.StatusServiceUnavailable)
	}

	verify := fiber.New()
	verify.Get("/", func(c *fiber.Ctx) error {
		uid, err := sessions.GetUserID(c)
		if err != nil {
			return err
		}
		if uid != 42 {
			return fiber.NewError(fiber.StatusUnauthorized, "session was cleared")
		}
		return c.SendStatus(fiber.StatusOK)
	})
	verifyRequest := httptest.NewRequest(http.MethodGet, "/", nil)
	verifyRequest.AddCookie(cookie)
	verifyResponse, err := verify.Test(verifyRequest)
	if err != nil {
		t.Fatal(err)
	}
	if verifyResponse.StatusCode != fiber.StatusOK {
		t.Fatalf("session was not preserved: status = %d", verifyResponse.StatusCode)
	}
}

func TestAuthFeedback(t *testing.T) {
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Set("X-Request-ID", "abc-123"); return c.Next() })
	app.Get("/private", AuthRequired(NewSessionManager(session.New())), func(c *fiber.Ctx) error { return c.SendStatus(200) })
	app.Get("/limited", func(c *fiber.Ctx) error { return RateLimited(c, "Wait one minute.") })
	app.Get("/admin", forbidden)
	for _, tc := range []struct {
		path, code string
		status     int
	}{{"/private", "SIGN_IN", 401}, {"/limited", "RATE_LIMIT", 429}, {"/admin", "ACCESS_DENIED", 403}} {
		r := httptest.NewRequest("GET", tc.path, nil)
		r.Header.Set("Accept", "application/json")
		res, err := app.Test(r)
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			Error  string
			Notice feedback.Notice
		}
		if err = json.NewDecoder(res.Body).Decode(&body); err != nil || res.StatusCode != tc.status || body.Notice.Code != tc.code || body.Notice.Reference != "abc-123" || body.Error == "" {
			t.Fatal(tc, body, err)
		}
		res.Body.Close()
	}
	res, err := app.Test(httptest.NewRequest("GET", "/private", nil))
	if err != nil || res.StatusCode != 302 || res.Header.Get("Location") != "/login" {
		t.Fatal(res, err)
	}
	res.Body.Close()
}
