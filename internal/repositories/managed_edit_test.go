package repositories

import (
	"errors"
	"path/filepath"
	"testing"

	"deploycp/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestManagedEditTransactions(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "edit.sqlite")), &gorm.Config{DisableForeignKeyConstraintWhenMigrating: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	if err = db.AutoMigrate(&models.Website{}, &models.AppEnvVar{}); err != nil {
		t.Fatal(err)
	}
	owner := uint(77)
	site := models.Website{Name: "original", RootPath: "/site/htdocs", SiteUserID: &owner, Type: "proxy", AppRuntime: "node", ShellRuntime: "node", ShellRuntimeVersion: "node18", ServiceName: "deploycp-app-one-test", Port: 18080, Enabled: true}
	if err = db.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	apps := &GoAppRepository{db: db, secret: "isolated-test-secret"}
	if err = apps.replaceEnvironment(db, site.ID, map[string]string{"PRESERVE": "yes"}); err != nil {
		t.Fatal(err)
	}
	site.SiteUser = &models.SiteUser{ID: owner}
	sites := &WebsiteRepository{db: db}
	denied := errors.New("host rejected change")
	reject := func() error { return denied }
	site.Name = "proposed"
	site.Enabled = false
	if err = sites.EditManaged(&site, reject); !errors.Is(err, denied) {
		t.Fatal(err)
	}
	app, err := apps.Find(site.ID)
	if err != nil || app.Name != "original" || !app.Enabled {
		t.Fatalf("site rollback failed: %v", err)
	}
	app.Port = 18081
	if err = apps.EditManaged(app, map[string]string{"RUNTIME_VERSION": "node20"}, reject); !errors.Is(err, denied) {
		t.Fatal(err)
	}
	if err = sites.RetireManaged(&site, false, reject); !errors.Is(err, denied) {
		t.Fatal(err)
	}
	app, err = apps.Find(site.ID)
	if err != nil || app.Port != 18080 || len(app.EnvVars) != 1 || app.EnvVars[0].Key != "PRESERVE" || app.EnvVars[0].Value != "yes" {
		t.Fatalf("app rollback failed: %v", err)
	}
	var stored models.Website
	if err = db.First(&stored, site.ID).Error; err != nil || stored.ShellRuntimeVersion != "node18" {
		t.Fatalf("lost version: %v", err)
	}
	// A stale form must fail before sending any operation to the host.
	if err = db.Model(&models.Website{}).Where("id=?", site.ID).Updates(map[string]any{"name": "newer", "updated_at": site.UpdatedAt.AddDate(0, 0, 1)}).Error; err != nil {
		t.Fatal(err)
	}
	unexpected := func() error { t.Fatal("sent stale state to the worker"); return nil }
	if sites.EditManaged(&site, unexpected) == nil || apps.EditManaged(app, map[string]string{}, unexpected) == nil || sites.RetireManaged(&site, false, unexpected) == nil {
		t.Fatal("accepted stale platform")
	}
}

func TestPlatformEnvironmentScope(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "fixture.sqlite")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.AutoMigrate(&models.Website{}, &models.AppEnvVar{}); err != nil {
		t.Fatal(err)
	}
	repo := New(db, "fixture-configuration").GoApps
	for _, name := range []string{"node", "python"} {
		app := models.GoApp{Name: name, Runtime: name, WorkingDirectory: "/fixture/" + name}
		if err := repo.Create(&app, map[string]string{"DATABASE_PASSWORD": "private-value"}); err != nil {
			t.Fatal(err)
		}
	}
	var rows []models.AppEnvVar
	if err := db.Order("id").Find(&rows).Error; err != nil || len(rows) != 2 || rows[0].Value == "private-value" || rows[1].Value == "private-value" || rows[0].Value == rows[1].Value {
		t.Fatal("plaintext or missing protection", err)
	}
	items, err := repo.List()
	if err != nil || len(items) != 2 || len(items[0].EnvVars) != 1 || items[0].EnvVars[0].Value != "private-value" {
		t.Fatal(err)
	}
	if _, err := New(db, "wrong-secret").GoApps.Find(rows[0].GoAppID); err == nil {
		t.Fatal("accepted wrong secret")
	}
	if err := db.Model(&rows[1]).Update("value", rows[0].Value).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Find(rows[1].GoAppID); err == nil {
		t.Fatal("accepted platform substitution")
	}
	if err := db.Model(&rows[0]).Update("key", "RENAMED").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Find(rows[0].GoAppID); err == nil {
		t.Fatal("accepted variable substitution")
	}
}
