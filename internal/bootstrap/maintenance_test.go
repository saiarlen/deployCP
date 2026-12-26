package bootstrap

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"deploycp/internal/config"
	"deploycp/internal/models"
	"deploycp/internal/system"
)

func existingDB(t testing.TB) (*config.Config, *gorm.DB) {
	t.Helper()
	cfg := &config.Config{}
	cfg.Features.PlatformMode = "dryrun"
	cfg.Database.SQLitePath = filepath.Join(t.TempDir(), "client panel.sqlite")
	db, err := gorm.Open(sqlite.Open(cfg.Database.SQLitePath), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	if err := migrate(cfg, db); err != nil {
		t.Fatal(err)
	}
	return cfg, db
}

func TestVerifyPanelStateUsesSiteUserSchema(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires an unprivileged controller")
	}
	cfg, db := existingDB(t)
	cfg.App.Separated = true
	if err := VerifyPanelState(cfg, io.Discard); err != nil {
		t.Fatal(err)
	}
	u := models.SiteUser{Username: "fixture", HomeDirectory: "/home/fixture.test", IsActive: true, SSHEnabled: true}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	if err := VerifyPanelState(cfg, io.Discard); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("unverified SSH login: %v", err)
	}
	if err := db.Model(&u).Update("ssh_enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if err := VerifyPanelState(cfg, io.Discard); err != nil {
		t.Fatal(err)
	}
}

func TestInspectionIsReadOnlyAndScoped(t *testing.T) {
	cfg, db := existingDB(t)
	for _, q := range []string{
		"INSERT INTO platforms(id,name,root_path) VALUES(1,'first','/1'),(2,'second','/2')",
		"INSERT INTO database_connections(label,engine,host,port,database,username,password_enc,website_id) VALUES('x','postgres','localhost',5432,'x','x','hidden-secret',2)",
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	before, err := os.ReadFile(cfg.Database.SQLitePath)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Inspect(cfg, &out, true, 2); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "first") || strings.Contains(out.String(), "Host operations") || !strings.Contains(out.String(), "second") {
		t.Fatal(out.String())
	}
	if err := Inspect(cfg, io.Discard, true, 3); err == nil {
		t.Fatal("missing platform accepted")
	}
	out.Reset()
	if err := Inspect(cfg, &out, false, 0); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "references=1 platform=2") || strings.Contains(out.String(), "hidden-secret") {
		t.Fatal(out.String())
	}
	after, err := os.ReadFile(cfg.Database.SQLitePath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("inspection modified database")
	}
	cfg.Database.SQLitePath += ".missing"
	if err := Inspect(cfg, io.Discard, false, 0); err == nil {
		t.Fatal("opened nonexistent database")
	}
	if _, err := os.Stat(cfg.Database.SQLitePath); !os.IsNotExist(err) {
		t.Fatal("created nonexistent database")
	}
}

func TestCLIAndHTTPShareOperationLock(t *testing.T) {
	db := filepath.Join(t.TempDir(), "panel.sqlite")
	held, err := system.LockOperations(db)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if _, err := system.LockOperations(db); !errors.Is(err, system.ErrOperationBusy) {
		t.Fatalf("second operation accepted: %v", err)
	}
	app := fiber.New()
	app.Use(guardHostChanges(db))
	app.Use(func(c *fiber.Ctx) error { return c.SendStatus(200) })
	check := func(method, path string, want int) {
		t.Helper()
		res, err := app.Test(httptest.NewRequest(method, path, nil))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("%s %s got %d, want %d", method, path, res.StatusCode, want)
		}
	}
	for _, inline := range []bool{false, true} {
		req := httptest.NewRequest("POST", "/platforms", nil)
		req.Header.Set("Accept", "text/html")
		if inline {
			req.Header.Set("X-DeployCP-Async", "platform")
		}
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if inline {
			if res.StatusCode != 409 || !strings.Contains(string(body), "Another operation is running") {
				t.Fatal(res.StatusCode, string(body))
			}
		} else if res.StatusCode != 303 || res.Header.Get("Location") != "/platforms/new?busy=1" {
			t.Fatal(res.StatusCode, res.Header)
		}
	}
	check("GET", "/dashboard/live", 200)
	check("POST", "/apps/3/delete", http.StatusConflict)
	check("GET", "/websites/1/elfinder?cmd=rm", http.StatusConflict)
	held.Close()
	check("POST", "/platforms", 200)
	check("POST", "/apps/3/delete", 200)
}

func BenchmarkSchemaCurrent(b *testing.B) {
	cfg, db := existingDB(b)
	if err := migrate(cfg, db); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := migrate(cfg, db); err != nil {
			b.Fatal(err)
		}
	}
}

func TestReconcileDetectsOperatorEdits(t *testing.T) {
	cfg, db := existingDB(t)
	cfg.Features.EnableNginxManage = true
	cfg.Paths.NginxAvailableDir = t.TempDir()
	site := models.Website{Name: "client.test", RootPath: "/srv/client"}
	if err := db.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg.Paths.NginxAvailableDir, site.Name+".conf")
	managed := []byte("generated")
	if err := os.WriteFile(path, managed, 0640); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.NginxSiteConfig{WebsiteID: site.ID, ConfigPath: path, Checksum: fmt.Sprintf("%x", sha256.Sum256(managed))}).Error; err != nil {
		t.Fatal(err)
	}
	if err := Inspect(cfg, io.Discard, true, site.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("edited"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := Inspect(cfg, io.Discard, true, site.ID); err == nil || !strings.Contains(err.Error(), "modified") {
		t.Fatalf("not protected: %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "edited" {
		t.Fatalf("changed: %s %v", got, err)
	}
}
