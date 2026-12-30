package bootstrap

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"deploycp/internal/models"
	"deploycp/internal/services"
)

func TestDashboardVisibilityAndHealth(t *testing.T) {
	app := testPanel(t, false)
	create := func(row any) {
		t.Helper()
		if err := app.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	issue, request := panelRequests(t, app)
	admin := issue(1)
	user := models.User{Username: "scoped", Email: "scoped@example.invalid", PasswordHash: "unused", IsActive: true, Role: "user"}
	create(&user)
	scoped := issue(user.ID)
	a := models.Website{Name: "php.example.test", Type: "php", PHPVersion: "8.5", RootPath: "/private/site", Domains: []models.WebsiteDomain{{Domain: "php.example.test", Primary: true}}}
	b := models.Website{Name: "docker.example.test", Type: "docker", RootPath: "/private/docker"}
	create(&a)
	create(&b)
	now := time.Now()
	expires := now.Add(48 * time.Hour)
	create(&models.SSLCertificate{Domain: a.Name, Status: "active", CertPath: "/private/cert", KeyPath: "/private/key", NotAfter: &expires})
	create(&models.PlatformHealthCheck{WebsiteID: a.ID, Status: "ok", HTTPStatusCode: 200, CheckedAt: now, Message: "private probe data"})
	create(&models.DockerMetric{WebsiteID: b.ID, At: now, Status: "Degraded", Total: 3})
	create(&models.PlatformBackup{WebsiteID: b.ID, FilePath: "/private/files", Status: "failed", Message: "private backup data"})
	const platforms = "/dashboard/platforms"
	if body := request(scoped, "GET", platforms, "", 200); body != "[]" {
		t.Fatal("unassigned user was shown platforms")
	}
	request(scoped, "GET", "/dashboard/health", "", 403)
	for _, who := range []bool{false, true} {
		cookie := scoped
		if who {
			cookie = admin
		}
		var summary map[string]any
		raw := request(cookie, "GET", "/dashboard/summary", "", 200)
		if err := json.Unmarshal([]byte(raw), &summary); err != nil || summary["host"] == nil {
			t.Fatal("missing host summary")
		}
		for _, key := range []string{"websites", "apps", "databases", "services"} {
			if _, ok := summary[key]; ok != who {
				t.Fatalf("summary field %s, admin=%t", key, who)
			}
		}
	}
	if err := app.Repos.UserPlatformAccess.ReplaceForUser(user.ID, []uint{a.ID}); err != nil {
		t.Fatal(err)
	}
	visible := request(scoped, "GET", platforms, "", 200)
	var rows []services.DashboardPlatform
	if err := json.Unmarshal([]byte(visible), &rows); err != nil || len(rows) != 1 || rows[0].ID != a.ID || rows[0].Health != "healthy" || rows[0].SSL != "expiring" || rows[0].Version != "8.5" || strings.Contains(visible, "private") {
		t.Fatalf("scoped dashboard %s", visible)
	}
	if raw := request(admin, "GET", platforms, "", 200); !strings.Contains(raw, `"health":"degraded"`) || strings.Contains(raw, "private") {
		t.Fatal(raw)
	}
	// A more recent container sample must not hide a failed HTTP probe.
	create(&models.PlatformHealthCheck{WebsiteID: b.ID, Status: "critical", HTTPStatusCode: 503, CheckedAt: time.Now()})
	create(&models.DockerMetric{WebsiteID: b.ID, At: time.Now(), Status: "Healthy", Running: 3, Total: 3})
	details, err := app.Dashboard.Platforms(nil, true)
	if err != nil || len(details) != 2 || details[0].Health != "critical" || details[0].Docker == nil || details[0].Docker.Running != 3 || details[1].Docker != nil {
		t.Fatalf("website and container health confused: %+v, %v", details, err)
	}
	if err := app.Repos.UserPlatformAccess.ReplaceForUser(user.ID, []uint{b.ID}); err != nil {
		t.Fatal(err)
	}
	if raw := request(scoped, "GET", platforms, "", 200); strings.Contains(raw, `"docker":`) || !strings.Contains(raw, `"health":"critical"`) {
		t.Fatal(raw)
	}
	if err := app.Repos.UserPlatformAccess.ReplaceForUser(user.ID, []uint{a.ID}); err != nil {
		t.Fatal(err)
	}
	if err := app.DB.Model(&models.Website{}).Where("id=?", b.ID).UpdateColumn("updated_at", now.Add(-2*time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	if err := app.DB.Model(&models.PlatformHealthCheck{}).Where("website_id=?", b.ID).Update("checked_at", now.Add(-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	if err := app.DB.Model(&models.DockerMetric{}).Where("website_id=?", b.ID).Update("at", now.Add(-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	details, err = app.Dashboard.Platforms([]uint{b.ID}, true)
	if err != nil || len(details) != 1 || details[0].Docker == nil || details[0].Docker.Status != "Healthy" || !details[0].DockerHistorical || details[0].Health != "unverified" {
		t.Fatal("stale container metric presented as current")
	}
	if raw := request(admin, "GET", "/dashboard/health", "", 200); !strings.Contains(raw, `"backup":"failed"`) || strings.Contains(raw, "private") || strings.Contains(raw, `"running"`) {
		t.Fatal(raw)
	}
	if err := app.DB.Model(&models.PlatformHealthCheck{}).Where("website_id=?", a.ID).Update("checked_at", now.Add(-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	if raw := request(scoped, "GET", platforms, "", 200); !strings.Contains(raw, `"health":"unverified"`) {
		t.Fatal("stale check reported healthy")
	}
	if raw := request(scoped, "GET", "/", "", 200); strings.Contains(raw, "data-websites=") || strings.Contains(raw, "data-databases=") {
		t.Fatal("global counts exposed")
	}
}

func TestDashboardHistoryRanges(t *testing.T) {
	app := testPanel(t, false)
	issue, request := panelRequests(t, app)
	admin := issue(1)
	now := time.Now()
	for i, age := range []time.Duration{time.Minute, 2 * time.Hour, 8 * time.Hour, 25 * time.Hour, 8 * 24 * time.Hour, 31 * 24 * time.Hour} {
		if err := app.DB.Create(&models.SystemMetricSnapshot{CreatedAt: now.Add(-age), CPUUsage: float64(10 + i)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := app.DB.Create(&models.SystemMetricSnapshot{CreatedAt: now.Add(time.Hour), CPUUsage: 99}).Error; err != nil {
		t.Fatal(err)
	}
	for key, n := range map[string]int{"1h": 1, "6h": 2, "1d": 3, "24h": 3, "7d": 4, "30d": 5, "90d": 6} {
		var result services.DashboardHistory
		b := request(admin, "GET", "/dashboard/history?range="+key, "", 200)
		if err := json.Unmarshal([]byte(b), &result); err != nil || result.Count != n || result.Peak["cpu_usage"] != float64(9+n) {
			t.Fatalf("%s history: %s", key, b)
		}
	}
}

func TestPlatformIndexObservations(t *testing.T) {
	app := testPanel(t, false)
	create := func(row any) {
		t.Helper()
		if err := app.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	start := now.Add(-2 * time.Hour)
	site := models.Website{Name: "runtime.test", Type: "static", ShellRuntime: "python", ShellRuntimeVersion: "python3.14", RootPath: "/private/app", UpdatedAt: start, Domains: []models.WebsiteDomain{{Domain: "runtime.test", Primary: true}}}
	create(&site)
	create(&models.PlatformHealthCheck{WebsiteID: site.ID, Status: "ok", HTTPStatusCode: 200, CheckedAt: now})
	read := func(id uint) services.DashboardPlatform {
		t.Helper()
		rows, err := app.PlatformOps.PlatformIndex([]uint{id})
		if err != nil || len(rows) != 1 {
			t.Fatalf("index: %v %v", rows, err)
		}
		return rows[0]
	}
	if row := read(site.ID); row.Health != "setup" || row.Kind != "python" || row.Version != "3.14" || !row.RuntimeSetup || row.Proxy {
		t.Fatalf("unattached runtime: %+v", row)
	}
	web := models.Website{Name: "active.test", Type: "php", PHPVersion: "8.5", RootPath: "/private/web", UpdatedAt: start, Domains: []models.WebsiteDomain{{Domain: "alias.test"}, {Domain: "active.test", Primary: true}}}
	create(&web)
	create(&models.PlatformHealthCheck{WebsiteID: web.ID, Status: "critical", HTTPStatusCode: 503, CheckedAt: now.Add(-time.Minute)})
	for _, at := range []time.Time{now.Add(-2 * time.Minute), now.Add(time.Hour)} {
		create(&models.PlatformHealthCheck{WebsiteID: web.ID, Status: "ok", HTTPStatusCode: 200, CheckedAt: at})
	}
	if row := read(web.ID); row.Health != "critical" {
		t.Fatalf("out-of-order health: %+v", row)
	}
	for i, domain := range []string{"active.test", "alias.test"} {
		expiry := now.Add(time.Duration(7-i*5) * 24 * time.Hour)
		create(&models.SSLCertificate{Domain: domain, CertPath: "/crt", KeyPath: "/key", Status: "active", NotAfter: &expiry})
	}
	if row := read(web.ID); row.ExpiryDays != 2 || row.SSL != "expiring" || len(row.Domains) != 2 || row.Domains[0].URL != "https://active.test/" {
		t.Fatalf("domain order or expiry: %+v", row)
	}
	future := now.Add(24 * time.Hour)
	if err := app.DB.Model(&models.SSLCertificate{}).Where("domain=?", "alias.test").Update("not_before", future).Error; err != nil {
		t.Fatal(err)
	}
	if row := read(web.ID); row.SSL != "not_yet_valid" || row.ExpiryDays != 0 {
		t.Fatalf("future certificate: %+v", row)
	}
	docker := models.Website{Name: "containers.test", Type: "docker", RootPath: "/private/docker", UpdatedAt: start}
	create(&docker)
	create(&models.DockerMetric{WebsiteID: docker.ID, Status: "Stopped", At: now.Add(-time.Minute)})
	create(&models.DockerMetric{WebsiteID: docker.ID, Status: "Running", At: now.Add(-2 * time.Minute)})
	if row := read(docker.ID); row.Health != "stopped" {
		t.Fatalf("out-of-order container: %+v", row)
	}
	if err := app.DB.Migrator().DropTable(&models.SSLCertificate{}); err != nil {
		t.Fatal(err)
	}
	if row := read(web.ID); row.SSL != "unknown" || len(row.Domains) != 2 || row.Domains[0].URL != "" {
		t.Fatal("certificate lookup failure must not offer HTTP")
	}
}
