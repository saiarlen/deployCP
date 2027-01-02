package bootstrap

import (
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"deploycp/internal/config"
	"deploycp/internal/jobs"
	"deploycp/internal/models"
	"deploycp/internal/services"
)

// Connection options apply to every pooled handle, including handles reopened
// after an idle interval. Sync committed WAL entries so a host crash cannot
// roll back acknowledged panel changes on storage that honors fsync.
func sqliteDSN(path string) string {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return (&url.URL{Scheme: "file", Path: absolute, RawQuery: "_busy_timeout=5000&_foreign_keys=on&_txlock=immediate&_synchronous=FULL"}).String()
}

func NewDB(cfg *config.Config) (*gorm.DB, error) {
	if err := os.MkdirAll(filepath.Dir(cfg.Database.SQLitePath), 0o755); err != nil {
		return nil, err
	}
	// Keep new controller records independent of host timezone changes.
	db, err := gorm.Open(sqlite.Open(sqliteDSN(cfg.Database.SQLitePath)), &gorm.Config{
		Logger: databaseLogger(), NowFunc: func() time.Time { return time.Now().UTC() },
	})
	if err != nil {
		return nil, err
	}
	pool, err := db.DB()
	if err != nil {
		return nil, err
	}
	pool.SetMaxOpenConns(4)
	pool.SetMaxIdleConns(2)
	if err := migrate(cfg, db); err != nil {
		_ = pool.Close()
		return nil, err
	}
	// Do not change the persistent journal mode of a rejected database.
	var mode string
	if err := pool.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode); err != nil || mode != "wal" {
		_ = pool.Close()
		return nil, fmt.Errorf("enable SQLite WAL (mode %q): %v", mode, err)
	}
	return db, nil
}

func databaseLogger() logger.Interface {
	level := logger.Warn
	switch strings.ToLower(strings.TrimSpace(os.Getenv("DEPLOYCP_DB_LOG_LEVEL"))) {
	case "silent", "quiet", "off":
		level = logger.Silent
	case "info":
		level = logger.Info
	case "error":
		level = logger.Error
	}
	// Slow and failed queries can contain credentials even at the default level.
	return logger.New(log.Default(), logger.Config{LogLevel: level, SlowThreshold: 200 * time.Millisecond, ParameterizedQueries: true, IgnoreRecordNotFoundError: true})
}

// v1.2 never adopts an unknown database. Append future changes to this list
// and write their ledger entry in the same transaction as the schema change.
var schemaMigrations = []func(*gorm.DB) error{
	createSchema, jobs.Migrate, backupAuthentication, publicSubpath, jobs.Migrate,
	maintenanceMessage, managedBuildSettings,
	func(db *gorm.DB) error { return db.AutoMigrate(&models.DockerMetric{}) },
	siteIPAccess, jobs.Migrate,
}

func siteIPAccess(db *gorm.DB) error {
	if db.Migrator().HasColumn(&models.IPBlock{}, "AllowOnly") {
		return nil
	}
	return db.Migrator().AddColumn(&models.IPBlock{}, "AllowOnly")
}

func managedBuildSettings(db *gorm.DB) error {
	for _, field := range []string{"BuildPreset", "BuildSubdir"} {
		if !db.Migrator().HasColumn(&models.PlatformDeployConfig{}, field) {
			if err := db.Migrator().AddColumn(&models.PlatformDeployConfig{}, field); err != nil {
				return err
			}
		}
	}
	return nil
}

func maintenanceMessage(db *gorm.DB) error {
	if db.Migrator().HasColumn(&models.Website{}, "MaintenanceMessage") {
		return nil
	}
	return db.Migrator().AddColumn(&models.Website{}, "MaintenanceMessage")
}

func publicSubpath(db *gorm.DB) error {
	if db.Migrator().HasColumn(&models.Website{}, "PublicSubpath") {
		return nil
	}
	return db.Migrator().AddColumn(&models.Website{}, "PublicSubpath")
}

func backupAuthentication(db *gorm.DB) error {
	if db.Migrator().HasColumn(&models.PlatformBackup{}, "DataMAC") {
		return nil
	}
	return db.Migrator().AddColumn(&models.PlatformBackup{}, "DataMAC")
}

func migrate(_ *config.Config, db *gorm.DB) error {
	return applySchema(db, schemaMigrations)
}

func applySchema(db *gorm.DB, steps []func(*gorm.DB) error) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var versions []int
		if !tx.Migrator().HasTable("deploycp_schema") {
			var objects int64
			if err := tx.Raw("SELECT count(*) FROM sqlite_master WHERE name NOT GLOB 'sqlite_*'").Scan(&objects).Error; err != nil {
				return err
			}
			if objects != 0 {
				return fmt.Errorf("unrecognized database, DeployCP v1.2 requires a fresh installation or v1.2 backup")
			}
			if err := tx.Exec("CREATE TABLE deploycp_schema (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP)").Error; err != nil {
				return err
			}
		} else {
			if err := tx.Table("deploycp_schema").Order("version").Pluck("version", &versions).Error; err != nil {
				return err
			}
			if len(versions) == 0 || len(versions) > len(steps) {
				return fmt.Errorf("empty or unsupported DeployCP v1.2 schema history")
			}
			for i, version := range versions {
				if version != i+1 {
					return fmt.Errorf("invalid DeployCP v1.2 schema history at version %d", version)
				}
			}
		}
		for i := len(versions); i < len(steps); i++ {
			if err := steps[i](tx); err != nil {
				return fmt.Errorf("schema version %d: %w", i+1, err)
			}
			if err := tx.Exec("INSERT INTO deploycp_schema(version) VALUES (?)", i+1).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func createSchema(db *gorm.DB) error {
	// Website owns the platforms schema. GoApp is a projection of that table.
	if err := db.AutoMigrate(
		&models.User{},
		&models.AuthSession{},
		&models.UserPlatformAccess{},
		&models.SiteUser{},
		&models.Website{},
		&models.WebsiteDomain{},

		&models.TwoFactor{},
		&models.AppEnvVar{},
		&models.ManagedService{},
		&models.DatabaseConnection{},
		&models.RedisConnection{},
		&models.SSLCertificate{},
		&models.NginxSiteConfig{},
		&models.PlatformHealthCheck{},
		&models.PlatformBackup{},
		&models.PlatformDeployConfig{},
		&models.AlertEvent{},
		&models.AuditLog{},
		&models.ActivityLog{},
		&models.Setting{},
		&models.UserPreference{},
		&models.PanelFirewallRule{},
		&models.SystemMetricSnapshot{},
		&models.CronJob{},
		&models.VarnishConfig{},
		&models.IPBlock{},
		&models.BotBlock{},
		&models.BasicAuth{},
		&models.CloudflareConfig{},
		&models.FTPUser{},
	); err != nil {
		return err
	}
	policy, err := json.Marshal(services.InitialDatabaseAccess())
	if err != nil {
		return err
	}
	return db.Create(&[]models.Setting{
		{Key: services.DatabaseAccessKey, Value: string(policy)},
		{Key: services.FactorPolicyKey, Value: "optional"},
	}).Error
}

func SeedDefaults(db *gorm.DB) error {
	defaults := []models.Setting{
		{Key: "theme", Value: "light", Secret: false},
		{Key: "ssl_issue_hook", Value: "", Secret: false},
		{Key: "ssl_renew_hook", Value: "", Secret: false},
	}
	for _, d := range defaults {
		var existing models.Setting
		err := db.Where("key = ?", d.Key).First(&existing).Error
		if err == nil {
			continue
		}
		if err := db.Create(&d).Error; err != nil {
			return fmt.Errorf("seed %s: %w", d.Key, err)
		}
	}
	return nil
}
