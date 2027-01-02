package bootstrap

import (
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deploycp/internal/models"
)

func TestPanelAndSiteLogDownloads(t *testing.T) {
	app := testPanel(t, false)
	sessionFor, request := panelRequests(t, app)
	admin := sessionFor(1)
	logDir := filepath.Join(app.Config.Paths.LogRoot, "panel")
	if err := os.MkdirAll(logDir, 0700); err != nil {
		t.Fatal(err)
	}
	content := strings.Repeat("2026-01-15T12:00:00Z earlier\n", 2050)
	access := filepath.Join(t.TempDir(), "access.log")
	for _, name := range []string{filepath.Join(logDir, "app-error.log"), access} {
		if err := os.WriteFile(name, []byte(content+"2026-03-14T12:00:00Z later\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	site := models.Website{Name: "logs.test", Type: "static", Enabled: true, RootPath: filepath.Join(t.TempDir(), "htdocs"), AccessLogPath: access, Domains: []models.WebsiteDomain{{Domain: "logs.test", Primary: true}}}
	if err := app.DB.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	date := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	record := models.AuditLog{CreatedAt: date, Action: "fixture.record", Resource: "website", ResourceID: "1", Payload: "admin-only"}
	if err := app.DB.Create(&record).Error; err != nil {
		t.Fatal(err)
	}
	page := request(admin, "GET", "/settings/panel-logs/app-error", "", 200)
	if !strings.Contains(page, "data-log-export") {
		t.Fatal("missing download controls")
	}
	if dir := os.Getenv("DEPLOYCP_RENDER_FIXTURES"); dir != "" {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "panel-log.html"), []byte(page), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(path string) string {
		t.Helper()
		body := request(admin, "GET", path+"download=1&period=custom&from=2026-01-15&to=2026-01-15&lines=1", "", 200)
		z, err := gzip.NewReader(strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer z.Close()
		text, err := io.ReadAll(z)
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}
	install := "[2026-01-15T12:00:00Z] Installing\noutput from the installer\n"
	if err := os.WriteFile(filepath.Join(app.Config.Paths.StorageRoot, "logs", "self-update.log"), []byte(install+"[2026-01-17T12:00:00Z] done\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if out := check("/updates/status?"); out != install {
		t.Fatal(out)
	}
	base := "/websites/1/manage/log-content?file="
	for _, path := range []string{base + "access.log&", "/settings/panel-logs/app-error?"} {
		if out := check(path); out != content {
			t.Fatal(path, len(out))
		}
	}
	if out := check("/settings?tab=events&event=fixture.record&actor=system&"); !strings.Contains(out, "admin-only") {
		t.Fatal("admin activity missing")
	}
	request(admin, "GET", base+"../access.log&download=1&period=all", "", 422)
	app.Config.App.Separated = true
	uid := 12001
	owner := models.SiteUser{Username: "fixturelogs", HomeDirectory: "/home/deploycp-sites/logs.test", Shell: "/usr/sbin/nologin", WebsiteID: &site.ID, UID: &uid, GID: &uid, IsActive: true}
	if err := app.DB.Create(&owner).Error; err != nil {
		t.Fatal(err)
	}
	if err := app.DB.Model(&site).Updates(map[string]any{"root_path": owner.HomeDirectory + "/htdocs", "site_user_id": owner.ID}).Error; err != nil {
		t.Fatal(err)
	}
	if out := check(base + "deploycp-panel-filtered.log&"); out != fmt.Sprintf("%s fixture.record\n", date.Format(time.RFC3339)) {
		t.Fatalf("site scope %.150s", out)
	}
}
