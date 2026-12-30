package services

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deploycp/internal/config"
	"deploycp/internal/models"
	"deploycp/internal/platform"
	"deploycp/internal/platform/dryrun"
	"deploycp/internal/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestSharedServiceDependencies(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "state.sqlite")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(&models.ManagedService{}, &models.Setting{}, &models.Website{},
		&models.DatabaseConnection{}, &models.RedisConnection{}, &models.FTPUser{}, &models.CronJob{},
		&models.VarnishConfig{}, &models.AuditLog{}, &models.ActivityLog{}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{}
	cfg.App.Separated, cfg.Features.EnableServiceManage = true, true
	cfg.Paths.CronDir = t.TempDir()
	repos := repositories.New(db, "test-secret")
	adapter := dryrun.New(cfg)
	s := NewServiceService(cfg, repos.Services, repos.Settings, adapter, NewAuditService(repos.Audit, repos.Activity), nil)
	ctx := t.Context()
	check := func(unit string, blocked bool) {
		t.Helper()
		item := &models.ManagedService{Name: unit}
		for _, action := range []string{"start", "enable", "reload", "restart", "stop", "disable"} {
			err := s.Action(ctx, item, action, nil, "127.0.0.1")
			if blocked && (action == "stop" || action == "disable") {
				if err == nil || !strings.Contains(err.Error(), "depends on it") {
					t.Fatalf("%s %s should be blocked, got %v", action, unit, err)
				}
			} else if err != nil {
				t.Fatalf("%s %s failed: %v", action, unit, err)
			}
		}
		if !blocked && s.Action(ctx, item, "reload", nil, "127.0.0.1") == nil {
			t.Fatalf("inactive %s accepted reload", unit)
		}
		state, err := adapter.Services().Status(ctx, unit)
		if err != nil || state.Active != blocked || state.Enabled != blocked {
			t.Fatalf("wrong final state for %s: %+v, %v", unit, state, err)
		}
	}
	insert := func(row any) {
		t.Helper()
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	check("nginx", false)
	insert(&models.Website{Type: "php", PHPVersion: "8.2", Enabled: true})
	check("nginx", true)
	check("php8.2-fpm", true)
	check("deploycp-php8.2-fpm", true)
	check("deploycp-php8.3-fpm", false)
	check("php-fpm", true)
	check("php8.3-fpm", false)
	if err := db.Model(&models.Website{}).Where("type = ?", "php").Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	check("php8.2-fpm", false)
	check("nginx", true) // Nginx still serves the maintenance page.
	if err := db.Model(&models.Website{}).Where("type = ?", "php").Update("maintenance_bypass_ips", "192.0.2.1").Error; err != nil {
		t.Fatal(err)
	}
	check("php8.2-fpm", true)
	check("php8.3-fpm", false)
	if err := db.Where("type = ?", "php").Delete(&models.Website{}).Error; err != nil {
		t.Fatal(err)
	}
	check("nginx", false)
	insert(&models.Setting{Key: "panel_custom_domain", Value: "panel.example.test"})
	check("nginx.service", true)
	insert(&models.DatabaseConnection{Engine: "mariadb", Host: "db.example.test"})
	check("mariadb", false)
	insert(&models.DatabaseConnection{Engine: "mariadb", Host: "LocalHost"})
	check("mysql.service", true)
	check("mariadb", true)
	check("postgresql", false)
	insert(&models.DatabaseConnection{Engine: "postgres", Host: "::1"})
	check("postgresql", true)
	insert(&models.RedisConnection{Host: "127.0.0.1", Port: 6380})
	check("redis-server", false)
	insert(&models.RedisConnection{Host: "127.0.0.1", Port: 6379})
	check("redis-server", true)
	check("redis", true)
	insert(&models.FTPUser{IsActive: true})
	insert(&models.VarnishConfig{Enabled: true})
	check("proftpd", true)
	check("varnish", true)
	check("cron", false)
	backup := filepath.Join(cfg.Paths.CronDir, "deploycp-backup")
	if err := os.WriteFile(backup, []byte("schedule"), 0600); err != nil {
		t.Fatal(err)
	}
	check("cron", true)
	if err := os.Remove(backup); err != nil {
		t.Fatal(err)
	}
	catalog := filepath.Join(cfg.Paths.CronDir, "deploycp-catalog")
	if err := os.WriteFile(catalog, []byte("refresh-runtime-catalogs"), 0600); err != nil {
		t.Fatal(err)
	}
	check("cron", true)
	check("crond", true)
	if err := os.Remove(catalog); err != nil {
		t.Fatal(err)
	}
	insert(&models.CronJob{WebsiteID: 1})
	check("cron", true)
	if err := db.Migrator().DropTable(&models.DatabaseConnection{}); err != nil {
		t.Fatal(err)
	}
	if err := s.ActionByRef(ctx, "mariadb", "stop", nil, "127.0.0.1"); err == nil || !strings.Contains(err.Error(), "cannot verify dependencies") {
		t.Fatalf("database lookup failure was not handled: %v", err)
	}
	state, _ := adapter.Services().Status(ctx, "mariadb")
	if !state.Active {
		t.Fatal("service stopped after failed lookup")
	}
}

type inventoryAdapter struct {
	platform.Adapter
	platform.ServiceManager
	probes []string
}

func (a *inventoryAdapter) Services() platform.ServiceManager { return a }

func (a *inventoryAdapter) Status(ctx context.Context, name string) (platform.ServiceStatus, error) {
	a.probes = append(a.probes, name)
	if name == "proftpd" {
		return platform.ServiceStatus{LoadState: "not-found"}, nil
	}
	return a.ServiceManager.Status(ctx, name)
}

func TestDashboardServiceInventory(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "state.sqlite")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(&models.ManagedService{}, &models.Setting{}, &models.Website{}, &models.SiteUser{},
		&models.DatabaseConnection{}, &models.RedisConnection{}, &models.FTPUser{}, &models.CronJob{}, &models.VarnishConfig{}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{}
	cfg.App.Separated = true
	cfg.Features.PlatformMode = "dryrun"
	repos := repositories.New(db, "test-secret")
	base := dryrun.New(cfg)
	adapter := &inventoryAdapter{Adapter: base, ServiceManager: base.Services()}
	svc := NewServiceService(cfg, repos.Services, repos.Settings, adapter, nil, nil)
	dashboard := NewDashboardService(repos, svc)
	check := func() int {
		t.Helper()
		items, err := svc.ListSystem(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			if item.Record.Name == "proftpd" {
				t.Fatal("missing optional unit counted")
			}
		}
		adapter.probes = nil
		m, err := dashboard.Build(t.Context(), true)
		if len(adapter.probes) != 3 {
			t.Fatalf("unexpected dashboard status probes: %v", adapter.probes)
		}
		if err != nil || m.ServicesUnavailable || m.ServicesCount != len(items) || len(items) < 5 {
			t.Fatalf("dashboard %d vs settings %d: %v", m.ServicesCount, len(items), err)
		}
		return len(items)
	}
	n := check()
	adapter.probes = nil
	if m, err := dashboard.Build(t.Context(), false); err != nil || len(adapter.probes) != 0 || m.ServicesCount != 0 {
		t.Fatal("non-admin page ran privileged inventory checks")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if m, _ := dashboard.Build(ctx, true); !m.ServicesUnavailable {
		t.Fatal("canceled inventory presented as a count")
	}
	for _, row := range []any{&models.ManagedService{Name: "nginx.service", Type: "web"}, &models.ManagedService{Name: "deploycp-app-example", Type: "app"}, &models.RedisConnection{Host: "localhost", Port: 6381}} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if got := check(); got != n+1 {
		t.Fatalf("only dedicated Redis should increase inventory: %d to %d", n, got)
	}
	if err := db.Migrator().DropTable(&models.ManagedService{}); err != nil {
		t.Fatal(err)
	}
	if m, _ := dashboard.Build(t.Context(), true); !m.ServicesUnavailable {
		t.Fatal("inventory error presented as zero services")
	}
}

func TestDashboardInventoryDoesNotBlockSummary(t *testing.T) {
	cfg := &config.Config{}
	cfg.Features.PlatformMode = "linux"
	s := NewDashboardService(nil, &ServiceService{cfg: cfg})
	s.healthMu.Lock()
	done := make(chan error, 1)
	go func() { _, err := s.serviceCount(t.Context()); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("busy inventory presented as available")
		}
	case <-time.After(time.Second):
		t.Error("summary waited for the health probe")
	}
	count := 9
	s.health = DashboardHealth{Checked: time.Now().Unix(), InventoryCount: &count}
	s.healthMu.Unlock()
	if n, err := s.serviceCount(t.Context()); err != nil || n != count {
		t.Fatal("cached inventory count unavailable")
	}
}
