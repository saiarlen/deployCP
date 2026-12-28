package middleware

import (
	"net/http/httptest"
	"testing"

	"deploycp/internal/repositories"
	"github.com/gofiber/fiber/v2"
)

func TestManagedPlatformAccess(t *testing.T) {
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("auth_user_role", "user")
		c.Locals("auth_platform_access_ids", []uint{12})
		return c.Next()
	})
	app.Use(PlatformAccess(nil, nil))
	handler := func(c *fiber.Ctx) error {
		if _, err := repositories.ParseID(c.Params("id")); err != nil {
			return fiber.ErrBadRequest
		}
		return c.SendStatus(204)
	}
	for _, prefix := range []string{"/websites", "/apps"} {
		app.Get(prefix+"/:id/manage/log-files", handler)
		app.Get(prefix+"/:id/manage/log-content", handler)
		app.Post(prefix+"/:id/manage/domain", handler)
		app.Post(prefix+"/:id/manage/security/ip-access", handler)
		app.Post(prefix+"/:id/manage/site-user", handler)
	}
	for method, tests := range map[string]map[string]int{
		"GET": {
			"/apps/12/manage/log-files":                            204,
			"/websites/12/manage/log-content?file=access.log":      204,
			"/apps/15/manage/log-content?file=runtime-journal.log": 403,
			"/websites/15/manage/log-files":                        403,
		},
		"POST": {
			"/websites/12/manage/domain":             204,
			"/websites/12/manage/security/ip-access": 204,
			"/websites/15/manage/security/ip-access": 403,
			"/apps/12/manage/site-user":              204,
			"/apps/15/manage/domain":                 403,
			"/websites/15/manage/site-user":          403,
			"/Apps/15/manage/site-user":              403,
			"/Websites/15/manage/domain":             403,
			"/apps/15x/manage/site-user":             400,
			"/websites/12.1/manage/domain":           400,
		},
	} {
		for path, want := range tests {
			req := httptest.NewRequest(method, path, nil)
			req.Header.Set("Accept", "application/json")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != want {
				t.Errorf("%s got %d, want %d", path, resp.StatusCode, want)
			}
		}
	}
}
