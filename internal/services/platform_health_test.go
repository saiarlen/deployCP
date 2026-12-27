package services

import (
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deploycp/internal/config"
	"deploycp/internal/models"
	"deploycp/internal/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type healthResponse int

func (code healthResponse) RoundTrip(r *http.Request) (*http.Response, error) {
	if code == 0 {
		return nil, errors.New("probe unavailable")
	}
	return &http.Response{StatusCode: int(code), Body: io.NopCloser(strings.NewReader("")), Header: make(http.Header), Request: r}, nil
}

func TestPlatformHealthAlerts(t *testing.T) {
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "health.db")))
	check(err)
	pool, err := db.DB()
	check(err)
	t.Cleanup(func() { pool.Close() })
	check(db.AutoMigrate(&models.Website{}, &models.WebsiteDomain{}, &models.SiteUser{}, &models.SSLCertificate{}, &models.PlatformHealthCheck{}, &models.AlertEvent{}, &models.AuditLog{}, &models.ActivityLog{}))
	repos := repositories.New(db, "test")
	svc := NewPlatformOpsService(&config.Config{}, repos, nil, nil, nil, NewAuditService(repos.Audit, repos.Activity))
	site := models.Website{Name: "review.test", Type: "static", RootPath: filepath.Join(t.TempDir(), "htdocs"), Enabled: true, Domains: []models.WebsiteDomain{{Domain: "review.test", Primary: true}}}
	check(db.Create(&site).Error)
	// A busy build host may itself be above the alert threshold.
	disk := 30.0
	usage := func(string) (float64, error) { return disk, nil }
	run := func(code int, want string) {
		t.Helper()
		client := &http.Client{Transport: healthResponse(code)}
		h, err := svc.checkHealth(t.Context(), site.ID, nil, "", client, usage)
		check(err)
		if h.HTTPStatusCode != code || h.Status != want || (want != "ok" && strings.Contains(h.Message, "all checks passed")) {
			t.Fatalf("HTTP %d: %+v", code, h)
		}
	}
	open := func(n int) []models.AlertEvent {
		t.Helper()
		alerts, e := repos.Alerts.ListOpenByWebsite(site.ID)
		check(e)
		if len(alerts) != n {
			t.Fatalf("expected %d open alerts, got %+v", n, alerts)
		}
		return alerts
	}
	disk = defaultDiskAlertPct
	run(401, "critical")
	if alert := open(1)[0]; alert.Type != "disk_high" {
		t.Fatal(alert)
	}
	disk = defaultDiskAlertPct - 1
	run(401, "warning")
	open(0)
	run(404, "critical")
	first := open(1)[0]
	run(500, "critical")
	next := open(1)[0]
	if next.ID != first.ID || !next.OpenedAt.Equal(first.OpenedAt) || next.Type != "http_failure" || !strings.Contains(next.Message, "500") {
		t.Fatal(next)
	}
	run(302, "ok")
	open(1)
	run(403, "warning")
	run(0, "warning")
	open(1)
	run(200, "ok")
	open(0)
	run(500, "critical")
	open(1)
	run(204, "ok")
	open(0)

	h := models.PlatformHealthCheck{WebsiteID: site.ID, CheckedAt: time.Now(), ServiceStatus: "stopped", SSLStatus: "expired", DiskUsedPct: 99}
	svc.syncAlerts(&h, "unknown")
	open(3)
	h.ServiceStatus, h.SSLStatus, h.DiskUsedPct = "unknown", "unknown", -1
	svc.syncAlerts(&h, "unknown")
	open(3)
	h.ServiceStatus, h.SSLStatus, h.DiskUsedPct = "running", "valid", 0
	svc.syncAlerts(&h, "ok")
	open(0)
}

func TestPlatformCertificateHealth(t *testing.T) {
	now := time.Now()
	past, soon, later := now.Add(-time.Minute), now.Add(time.Hour), now.Add(60*24*time.Hour)
	site := &models.Website{Domains: []models.WebsiteDomain{{Domain: "site.test", Primary: true}, {Domain: "alias.test"}}}
	cert := func(domain, status string, expiry *time.Time) models.SSLCertificate {
		return models.SSLCertificate{Domain: domain, Status: status, NotAfter: expiry, CertPath: "cert", KeyPath: "key"}
	}
	for _, tc := range []struct {
		expiry *time.Time
		want   string
	}{{&past, "expired"}, {&now, "expired"}, {&soon, "expiring"}, {&later, "valid"}, {nil, "unknown"}} {
		active := activeWebsiteCertificates(site, []models.SSLCertificate{
			cert("site.test", "inactive", &later), cert("other.test", "active", &past),
			cert("alias.test", "active", &later), cert("site.test", "active", tc.expiry),
		})
		if got, msg := certificateHealth(active, nil, now); got != tc.want || strings.Contains(msg, " 0 day") {
			t.Errorf("%v: %s %s", tc.expiry, got, msg)
		}
	}
	if got, _ := certificateHealth(nil, errors.New("unavailable"), now); got != "unknown" {
		t.Fatal(got)
	}
}
