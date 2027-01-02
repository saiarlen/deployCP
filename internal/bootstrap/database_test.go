package bootstrap

import (
	"errors"
	"path/filepath"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"deploycp/internal/config"
	"deploycp/internal/jobs"
	"deploycp/internal/models"
)

func TestPublicSubpathSchemaPreservesPlatform(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "previous.db")))
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.Exec(`CREATE TABLE deploycp_schema(version INTEGER PRIMARY KEY);
		INSERT INTO deploycp_schema VALUES (1),(2),(3);
		CREATE TABLE platforms(id INTEGER PRIMARY KEY, root_path TEXT);
		INSERT INTO platforms VALUES (19,'/site/htdocs')`).Error; err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"", "public"} {
		if err := applySchema(db, schemaMigrations[:4]); err != nil {
			t.Fatal(err)
		}
		var site models.Website
		if err := db.First(&site, 19).Error; err != nil || site.RootPath != "/site/htdocs" || site.PublicSubpath != want {
			t.Fatalf("unexpected platform after migration: %+v, %v", site, err)
		}
		if err := db.Exec("UPDATE platforms SET public_subpath='public' WHERE id=19").Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestRefuseNonV2DatabaseWithoutModifyingIt(t *testing.T) {
	for _, q := range []string{
		"CREATE TABLE go_apps(id integer)",
		"CREATE TABLE deploycp_migrations(version integer); INSERT INTO deploycp_migrations VALUES(5)",
		"CREATE TABLE deploycp_schema(version integer)",
		"CREATE TABLE deploycp_schema(version integer); INSERT INTO deploycp_schema VALUES(2)",
		"CREATE TABLE deploycp_schema(version integer); INSERT INTO deploycp_schema VALUES(1),(999)",
	} {
		db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "legacy.sqlite")), &gorm.Config{})
		if err != nil {
			t.Fatal(err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { sqlDB.Close() })
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
		if err := migrate(&config.Config{}, db); err == nil {
			t.Fatalf("adopted %s", q)
		}
		var count int
		if err := db.Raw("SELECT count(*) FROM sqlite_master WHERE type='table'").Scan(&count).Error; err != nil || count != 1 {
			t.Fatalf("schema changed %d %v", count, err)
		}
	}
}

func TestV2UpgradeIsAtomicAndNeverReplays(t *testing.T) {
	_, db := existingDB(t)
	if err := db.Exec("INSERT INTO platforms(name,root_path,type,enabled,app_runtime,cpu_quota) VALUES('specimen','/site','proxy',0,'node',50)").Error; err != nil {
		t.Fatal(err)
	}
	fail := errors.New("fixture failure")
	attempts := 0
	steps := append([]func(*gorm.DB) error{}, schemaMigrations...)
	steps = append(steps, func(tx *gorm.DB) error {
		attempts++
		if err := tx.Exec("CREATE TABLE trial_column(id integer)").Error; err != nil {
			return err
		}
		if attempts == 1 {
			return fail
		}
		return nil
	})
	if err := applySchema(db, steps); !errors.Is(err, fail) || db.Migrator().HasTable("trial_column") {
		t.Fatalf("partial upgrade: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := applySchema(db, steps); err != nil {
			t.Fatal(err)
		}
	}
	if attempts != 2 {
		t.Fatalf("ran %d times", attempts)
	}
	var app models.GoApp
	if err := db.First(&app).Error; err != nil || app.Enabled || app.Runtime != "node" || app.CPUQuota != 50 || app.WorkingDirectory != "/site" {
		t.Fatalf("app changed: %+v %v", app, err)
	}
	if err := applySchema(db, schemaMigrations); err == nil {
		t.Fatal("older release accepted future schema")
	}
}

func TestV2BackupAuthenticationMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "oldv2.db")))
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err = db.Exec("CREATE TABLE deploycp_schema(version INTEGER PRIMARY KEY); INSERT INTO deploycp_schema VALUES(1),(2); CREATE TABLE platform_backups(id INTEGER PRIMARY KEY,website_id INTEGER,file_path TEXT); INSERT INTO platform_backups VALUES(4,2,'archive.tar.gz')").Error; err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := applySchema(db, schemaMigrations[:3]); err != nil {
			t.Fatal(err)
		}
		var backup models.PlatformBackup
		if err := db.First(&backup, 4).Error; err != nil || backup.WebsiteID != 2 || backup.FilePath != "archive.tar.gz" || backup.DataMAC != "" || !db.Migrator().HasColumn(&backup, "DataMAC") {
			t.Fatal("changed or authenticated an existing backup", err)
		}
	}
}

func TestMaintenanceSchemaUpgrade(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "previous.db")))
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.Exec("CREATE TABLE deploycp_schema(version INTEGER PRIMARY KEY); INSERT INTO deploycp_schema VALUES (1),(2),(3),(4),(5); CREATE TABLE ip_blocks(id INTEGER PRIMARY KEY,website_id INTEGER,ip TEXT); CREATE TABLE platforms(id INTEGER PRIMARY KEY, enabled INTEGER, maintenance_bypass_ips TEXT); INSERT INTO platforms VALUES (19,0,'192.0.2.1'); CREATE TABLE platform_deploy_configs(id INTEGER PRIMARY KEY,website_id INTEGER,branch TEXT,restart_after_deploy INTEGER); INSERT INTO platform_deploy_configs VALUES(2,19,'release',0)").Error; err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"", "Opening tomorrow"} {
		if err := applySchema(db, schemaMigrations); err != nil {
			t.Fatal(err)
		}
		var deploy models.PlatformDeployConfig
		if err := db.First(&deploy, 2).Error; err != nil || deploy.WebsiteID != 19 || deploy.Branch != "release" || deploy.RestartAfterDeploy || deploy.BuildPreset != "" || deploy.BuildSubdir != "" || !db.Migrator().HasColumn(&deploy, "BuildPreset") || !db.Migrator().HasColumn(&deploy, "BuildSubdir") {
			t.Fatalf("deployment config changed or missing columns: %v", err)
		}
		var site models.Website
		if err := db.First(&site, 19).Error; err != nil || site.Enabled || site.MaintenanceBypassIPs != "192.0.2.1" || site.MaintenanceMessage != want {
			t.Fatalf("maintenance settings changed on upgrade: %q %q %t %v", site.MaintenanceMessage, site.MaintenanceBypassIPs, site.Enabled, err)
		}
		if err := db.Model(&site).UpdateColumn("maintenance_message", "Opening tomorrow").Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestDockerMigrationFromManagedV129(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "existing.sqlite")))
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err = applySchema(db, schemaMigrations[:7]); err != nil {
		t.Fatal(err)
	}
	if db.Migrator().HasTable(&models.DockerMetric{}) {
		t.Fatal("previous schema contains metrics")
	}
	site := models.Website{Name: "existing.test", Type: "php", PHPVersion: "8.5", RootPath: "/home/deploycp-sites/existing.test/htdocs"}
	if err = db.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = applySchema(db, schemaMigrations); err != nil {
			t.Fatal(err)
		}
		var got models.Website
		if err = db.First(&got, site.ID).Error; err != nil || got.Type != site.Type || got.RootPath != site.RootPath || got.PHPVersion != site.PHPVersion || !db.Migrator().HasTable(&models.DockerMetric{}) {
			t.Fatalf("existing site changed or metrics missing: %v", err)
		}
	}
}

func TestSiteIPAccessMigrationFromV131(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "v131.sqlite")))
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err = db.Exec(`CREATE TABLE deploycp_schema(version INTEGER PRIMARY KEY);
 INSERT INTO deploycp_schema VALUES(1),(2),(3),(4),(5),(6),(7),(8);
 CREATE TABLE ip_blocks(id INTEGER PRIMARY KEY, website_id INTEGER NOT NULL, ip TEXT NOT NULL, created_at DATETIME);
 INSERT INTO ip_blocks(id,website_id,ip) VALUES(13,7,'192.0.2.4');`).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = migrate(nil, db); err != nil {
			t.Fatal(err)
		}
		var block models.IPBlock
		if err = db.Select("id,website_id,ip,allow_only").First(&block, 13).Error; err != nil || block.AllowOnly || block.WebsiteID != 7 || block.IP != "192.0.2.4" {
			t.Fatalf("lost prior block: %+v %v", block, err)
		}
	}
	if err = db.Create(&models.IPBlock{WebsiteID: 8, IP: "2001:db8::/48", AllowOnly: true}).Error; err != nil {
		t.Fatal(err)
	}
}

func TestJobNoticesUpgrade(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "previous.sqlite")))
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err = applySchema(db, schemaMigrations[:9]); err != nil {
		t.Fatal(err)
	}
	// The old ledger is current through siteIPAccess. Recreate the old job columns.
	for _, column := range []string{"code", "reference"} {
		if err = db.Exec("ALTER TABLE operation_jobs DROP COLUMN " + column).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Exec("INSERT INTO operation_jobs(id,kind,state,detail) VALUES(10,'site.backup','failed','Check storage')").Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = applySchema(db, schemaMigrations); err != nil {
			t.Fatal(err)
		}
		var old jobs.Record
		if err = db.First(&old, 10).Error; err != nil || old.Detail != "Check storage" || old.Reference != "" || old.Code != "" {
			t.Fatal(old, err)
		}
	}
	if err = db.Create(&jobs.Record{Code: "TEST", Reference: "abc-123"}).Error; err != nil {
		t.Fatal(err)
	}
}
