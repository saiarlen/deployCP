package repositories

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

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
	bindings, e := apps.PortAssignments(18080)
	if e != nil || len(bindings) != 1 || bindings[0].ID != site.ID || bindings[0].Name != "original" || len(bindings[0].EnvVars) != 0 {
		t.Fatal("runtime port assignment", e)
	}
	if other, e := apps.PortAssignments(18081); e != nil || len(other) != 0 {
		t.Fatal("unrelated port assignment", e)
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

func TestAttachAndDeployPreserveSiteState(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "attach.sqlite")), &gorm.Config{DisableForeignKeyConstraintWhenMigrating: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	if err = db.AutoMigrate(&models.Website{}, &models.AppEnvVar{}, &models.PlatformDeployConfig{}); err != nil {
		t.Fatal(err)
	}
	site := models.Website{Name: "Custom name", Type: "static", RootPath: "/site/htdocs", ShellRuntime: "node", ShellRuntimeVersion: "node24"}
	if err = db.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	stale := site
	if err = db.Model(&site).Updates(map[string]any{"enabled": false, "updated_at": site.UpdatedAt.Add(time.Hour)}).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.First(&site, site.ID).Error; err != nil {
		t.Fatal(err)
	}
	apps := &GoAppRepository{db: db, secret: "test"}
	app := models.GoApp{WebsiteID: &site.ID, Name: "one.test", Runtime: "node", Enabled: true, WorkingDirectory: site.RootPath, Port: 12345, Host: "127.0.0.1"}
	if err = apps.AttachAt(&stale, &app, nil, func() error { t.Fatal("stale attach reached host"); return nil }); err == nil {
		t.Fatal("accepted stale site")
	}
	if err = apps.AttachAt(&site, &app, nil, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	var saved models.Website
	if err = db.First(&saved, site.ID).Error; err != nil || saved.Enabled || saved.Name != "Custom name" || saved.Type != "proxy" || saved.AppRuntime != "node" {
		t.Fatalf("attach changed website metadata: %v, %s, %t", err, saved.Name, saved.Enabled)
	}
	configs := PlatformDeployConfigRepository{db: db}
	cfg := models.PlatformDeployConfig{WebsiteID: site.ID, Branch: "main", DeployKeyPrivateEnc: "fixture", RestartAfterDeploy: true}
	if err = configs.SaveManaged(&cfg); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Second)
	if err = configs.UpdateDeployResult(site.ID, "failed", "check build", at); err != nil {
		t.Fatal(err)
	}
	edit := models.PlatformDeployConfig{WebsiteID: site.ID, Branch: "stable", BuildPreset: "npm-build"}
	if err = configs.SaveManaged(&edit); err != nil {
		t.Fatal(err)
	}
	row, err := configs.FindByWebsite(site.ID)
	if err != nil || row.RestartAfterDeploy || row.Branch != "stable" || row.BuildPreset != "npm-build" || row.DeployKeyPrivateEnc != "fixture" || row.LastDeployStatus != "failed" || row.LastDeployMessage != "check build" || row.LastDeployAt == nil || !row.LastDeployAt.Equal(at) {
		t.Fatalf("configuration save lost deployment state: %v", err)
	}
}

func TestKeyReplacementAndSiteActivity(t *testing.T) {
	db, e := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "rotation.sqlite")), &gorm.Config{})
	if e != nil {
		t.Fatal(e)
	}
	pool, e := db.DB()
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	if e = db.AutoMigrate(&models.PlatformDeployConfig{}, &models.AuditLog{}); e != nil {
		t.Fatal(e)
	}
	repo := &PlatformDeployConfigRepository{db}
	if e = repo.ReplaceKey(1, "", "pub1", "enc1"); e != nil {
		t.Fatal(e)
	}
	cfg, e := repo.FindByWebsite(1)
	if e != nil || cfg.RestartAfterDeploy {
		t.Fatal("unsafe default", e)
	}
	cfg.RepoURL = "https://example.test/project"
	if e = repo.SaveManaged(cfg); e != nil {
		t.Fatal(e)
	}
	if repo.ReplaceKey(1, "", "pub2", "enc2") == nil || repo.ReplaceKey(1, "pub1", "pub2", "enc2") != nil || repo.SaveManaged(cfg) == nil {
		t.Fatal("stale key accepted")
	}
	current, e := repo.FindByWebsite(1)
	if e != nil || current.DeployKeyPublic != "pub2" || current.RepoURL != cfg.RepoURL {
		t.Fatal("lost settings")
	}
	audit := &AuditLogRepository{db}
	for _, id := range []string{"1", "2"} {
		if e = audit.Create(&models.AuditLog{Action: "website.update", Resource: "website", ResourceID: id, IP: "private", Payload: "private"}); e != nil {
			t.Fatal(e)
		}
	}
	events, e := audit.SiteActivity(1, 0, 10)
	if e != nil || len(events) != 1 || events[0].Payload != "" || events[0].IP != "" {
		t.Fatal("activity scope")
	}
}

func TestLatestCertificateFailure(t *testing.T) {
	db, e := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "renewal.sqlite")), &gorm.Config{})
	if e != nil {
		t.Fatal(e)
	}
	pool, e := db.DB()
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	if e = db.AutoMigrate(&models.AuditLog{}); e != nil {
		t.Fatal(e)
	}
	repo := &SSLCertificateRepository{db}
	now := time.Now().UTC().Truncate(time.Second)
	cert := models.SSLCertificate{ID: 1, UpdatedAt: now.Add(-time.Minute)}
	for _, id := range []string{"1", "2"} {
		if e = db.Create(&models.AuditLog{Action: "tls.renew.failed", Resource: "ssl_certificate", ResourceID: id, CreatedAt: now}).Error; e != nil {
			t.Fatal(e)
		}
		now = now.Add(time.Second)
	}
	if at := repo.LastRenewFailure(cert); at == nil || !at.Equal(now.Add(-2*time.Second)) {
		t.Fatal("incorrect retry source", at)
	}
	cert.UpdatedAt = now
	if repo.LastRenewFailure(cert) != nil {
		t.Fatal("stale failure displayed after renewal")
	}
}

func TestSettingsPlatformsLoadsOnlyRuntimeSelection(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "choices.sqlite")), &gorm.Config{DisableForeignKeyConstraintWhenMigrating: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	if err = db.AutoMigrate(&models.Website{}, &models.WebsiteDomain{}, &models.AppEnvVar{}); err != nil {
		t.Fatal(err)
	}
	site := models.Website{Name: "example", Type: "proxy", AppRuntime: "node", RootPath: "/site", Domains: []models.WebsiteDomain{{Domain: "example.test", Primary: true}}}
	if err = db.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	apps := &GoAppRepository{db: db, secret: "isolated-settings-test"}
	if err = apps.replaceEnvironment(db, site.ID, map[string]string{"RUNTIME_VERSION": "node22", "OTHER": "unused"}); err != nil {
		t.Fatal(err)
	}
	// An unrelated unreadable environment value cannot hide user assignments.
	if err = db.Model(&models.AppEnvVar{}).Where("key = ?", "OTHER").Update("value", "unreadable").Error; err != nil {
		t.Fatal(err)
	}
	for _, versions := range []bool{false, true} {
		rows, err := apps.SettingsPlatforms(versions)
		if err != nil || len(rows) != 1 || rows[0].ID != site.ID || rows[0].ManagedDomain() != "example.test" || rows[0].AppRuntime != "node" || rows[0].RootPath != "" {
			t.Fatalf("platform picker: %v", err)
		}
		env := rows[0].EnvVars
		if (!versions && len(env) != 0) || (versions && (len(env) != 1 || env[0].Key != "RUNTIME_VERSION" || env[0].Value != "node22")) {
			t.Fatal("incorrect runtime projection")
		}
	}
}
