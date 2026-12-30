package handlers

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"deploycp/internal/config"
	"deploycp/internal/models"
	"github.com/gofiber/fiber/v2"
)

func TestGeneralDirectoryPayload(t *testing.T) {
	id := uint(42)
	for _, kind := range []string{"static", "php", "proxy"} {
		t.Run(kind, func(t *testing.T) {
			site := &models.Website{Name: "Custom name", Type: kind, RootPath: "/srv/example/htdocs/old", SiteUserID: &id,
				CustomDirectives: "gzip on;", MaintenanceMessage: "offline", Domains: []models.WebsiteDomain{{Domain: "example.test", Primary: true}}}
			if kind == "php" {
				site.PHPVersion = "8.5"
			}
			if kind == "proxy" {
				site.ProxyTarget = "http://127.0.0.1:3801"
			}
			h := WebsiteHandler{base: &BaseHandler{Config: &config.Config{}}}
			app := fiber.New()
			var got websiteFormInput
			app.Post("/", func(c *fiber.Ctx) error {
				var err error
				got, err = h.payload(c, site)
				return err
			})
			for _, tc := range []struct {
				form url.Values
				root string
			}{
				{url.Values{"root_subpath": {"build/public"}, "type": {kind}, "primary_domain": {"example.test"}, "root_path": {site.RootPath}}, "/srv/example/htdocs/build/public"},
				{url.Values{"root_subpath": {""}}, "/srv/example/htdocs"},
				{url.Values{"root_path": {"/srv/other/htdocs"}}, site.RootPath},
			} {
				req := httptest.NewRequest("POST", "/", strings.NewReader(tc.form.Encode()))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				res, err := app.Test(req)
				if err != nil {
					t.Fatal(err)
				}
				res.Body.Close()
				w := got.Website
				if res.StatusCode != 200 || w.RootPath != tc.root || w.Name != site.Name || w.Type != kind ||
					w.SiteUserID == nil || *w.SiteUserID != id || w.PHPVersion != site.PHPVersion || w.ProxyTarget != site.ProxyTarget ||
					w.CustomDirectives != site.CustomDirectives || w.Enabled || w.MaintenanceMessage != site.MaintenanceMessage {
					t.Fatalf("General expected root %q with other settings unchanged, got %+v", tc.root, w)
				}
			}
		})
	}
}
