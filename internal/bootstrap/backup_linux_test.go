package bootstrap

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"deploycp/internal/models"
	"deploycp/internal/utils"

	"github.com/joho/godotenv"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// tests/adminer-linux.sh supplies an isolated database pair and the panel executable.
func TestScheduledDatabaseBackups(t *testing.T) {
	if os.Getenv("DEPLOYCP_DISPOSABLE_DB_TEST") != "1" || os.Geteuid() != 0 {
		t.Skip("requires Linux database fixtures")
	}
	if _, err := os.Stat("/.dockerenv"); err != nil {
		t.Skip("requires disposable container")
	}
	// Only touch the freshly installed panel in the disposable test suite.
	// The managed layout uses fixed paths and ignores CORE_DIR and ENV_FILE overrides.
	const configPath = "/etc/deploycp/config.env"
	const backupScript = "/opt/deploycp/scripts/linux/backup.sh"
	const live = "/var/lib/deploycp/db/deploycp.sqlite"
	const archives = "/var/lib/deploycp/backups"
	routes, err := os.ReadFile("/proc/net/route")
	if err != nil || len(strings.Split(strings.TrimSpace(string(routes)), "\n")) != 1 || os.Getenv("DEPLOYCP_DUMP_FIXTURE") == "" {
		t.Fatal("requires the isolated installed database fixture")
	}
	cfg, err := godotenv.Read(configPath)
	if err != nil || cfg["SQLITE_PATH"] != live || cfg["SESSION_SECRET"] == "" || cfg["DATA_SECRET"] == "" || cfg["DATA_SECRET"] == cfg["SESSION_SECRET"] || cfg["BACKUP_TARGET_DIR"] != archives || cfg["BACKUP_INCLUDE_DATABASES"] != "true" {
		t.Fatal("unexpected backup configuration")
	}
	db, err := gorm.Open(sqlite.Open("file:"+live+"?mode=rw&_busy_timeout=10000"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var prior int64
	if err = db.Model(&models.DatabaseConnection{}).Count(&prior).Error; err != nil || prior != 0 {
		t.Fatal("expected fresh database")
	}
	pw, err := utils.EncryptString(cfg["DATA_SECRET"], "fixture-password")
	if err != nil {
		t.Fatal(err)
	}
	for _, engine := range []string{"mariadb", "postgres"} {
		if err := db.Create(&models.DatabaseConnection{Engine: engine, Label: engine, Host: "127.0.0.1", Database: "dcp_fixture", Username: "dcp_fixture", PasswordEnc: pw}).Error; err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("bash", backupScript)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	archive := strings.TrimSpace(string(out))
	if filepath.Dir(archive) != archives {
		t.Fatal("unexpected archive location")
	}
	database, err := exec.Command("tar", "-xzOf", archive, strings.TrimPrefix(live, "/")).Output()
	if err != nil || !bytes.HasPrefix(database, []byte("SQLite format 3\x00")) {
		t.Fatal("missing panel snapshot", err)
	}
	for _, name := range []string{"1.sql", "2.sql"} {
		data, err := exec.Command("tar", "-xzOf", strings.TrimSpace(string(out)), "deploycp-databases/"+name).Output()
		if err != nil || !strings.Contains(string(data), "dcp_sentinel") {
			t.Fatalf("missing table in %s: %v", name, err)
		}
		if bytes.Contains(data, []byte("fixture-password")) || bytes.Contains(data, []byte(cfg["SESSION_SECRET"])) || bytes.Contains(data, []byte(cfg["DATA_SECRET"])) {
			t.Fatal("SQL dump contained credentials")
		}
		if err := os.WriteFile(filepath.Join(os.Getenv("DEPLOYCP_DUMP_FIXTURE"), name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&models.DatabaseConnection{}).Where("id=2").Update("password_enc", "invalid").Error; err != nil {
		t.Fatal(err)
	}
	log, err := exec.Command("bash", backupScript).CombinedOutput()
	if err == nil || !strings.Contains(string(log), "connection 2 dump failed") {
		t.Fatalf("bad credential accepted or unexpected error: %s", log)
	}
	files, err := os.ReadDir(archives)
	if err != nil || len(files) != 1 {
		t.Fatal("partial backup left behind")
	}
}
