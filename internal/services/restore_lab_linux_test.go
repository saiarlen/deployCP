//go:build restorelab

package services

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deploycp/internal/config"
	"deploycp/internal/hostops"
	"deploycp/internal/models"
	"deploycp/internal/panelidentity"
	"deploycp/internal/repositories"
	"deploycp/internal/utils"

	"github.com/redis/go-redis/v9"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func requireRestoreLab(t *testing.T) {
	t.Helper()
	uid, err := panelidentity.UID()
	if err != nil || int(uid) != os.Geteuid() || os.Getenv("DEPLOYCP_RESTORE_LAB") != "1" {
		t.Fatal("requires disposable controller")
	}
	if _, err := os.Stat("/.dockerenv"); err != nil && os.Getenv("DEPLOYCP_LAB_FULL") != "1" {
		t.Fatal(err)
	}
}
func TestRestoreLabSQL(t *testing.T) {
	requireRestoreLab(t)
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "state.db")))
	check(err)
	check(db.AutoMigrate(&models.Website{}, &models.WebsiteDomain{}, &models.SiteUser{}, &models.DatabaseConnection{}, &models.RedisConnection{}, &models.PlatformBackup{}, &models.AuditLog{}, &models.ActivityLog{}))
	const secret = "restore-test-secret"
	cfg := &config.Config{}
	cfg.App.Separated = true
	cfg.Security.SessionSecret = secret
	repos := repositories.New(db, secret)
	svc := NewPlatformOpsService(cfg, repos, nil, nil, nil, NewAuditService(repos.Audit, repos.Activity))
	ref := hostops.SiteRef{ID: 57, Domain: "lab.test"}
	uid, gid := 1057, 1057
	owner := models.SiteUser{Username: "dcp57", HomeDirectory: ref.Home(), IsActive: true, UID: &uid, GID: &gid}
	check(db.Create(&owner).Error)
	site := models.Website{ID: ref.ID, Name: ref.Domain, RootPath: ref.Home() + "/htdocs", Type: "static", SiteUserID: &owner.ID, Domains: []models.WebsiteDomain{{Domain: ref.Domain, Primary: true}}}
	check(db.Create(&site).Error)
	enc, err := utils.EncryptString(secret, "fixture-pass")
	check(err)
	query := func(engine, sql string) string {
		t.Helper()
		cmd := exec.Command("mariadb", "--no-defaults", "--host=127.0.0.1", "--user=fixtureuser", "-BN", "fixturedb", "-e", sql)
		if engine == "postgres" {
			cmd = exec.Command("psql", "-XAtw", "-v", "ON_ERROR_STOP=1", "-h", "127.0.0.1", "-U", "fixtureuser", "-d", "fixturedb", "-c", sql)
		}
		cmd.Env = []string{"PATH=/usr/bin:/bin", "PGPASSWORD=fixture-pass", "MYSQL_PWD=fixture-pass"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(engine, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	for _, engine := range []string{"mariadb", "postgres"} {
		port := 3306
		if engine == "postgres" {
			port = 5432
		}
		check(db.Create(&models.DatabaseConnection{WebsiteID: &site.ID, Label: engine, Engine: engine, Host: "127.0.0.1", Port: port, Database: "fixturedb", Username: "fixtureuser", PasswordEnc: enc}).Error)
		query(engine, "DROP TABLE IF EXISTS messages;CREATE TABLE messages (id INT PRIMARY KEY, body TEXT); INSERT INTO messages VALUES (1,'original')")
	}
	change := func() {
		for _, e := range []string{"mariadb", "postgres"} {
			query(e, "UPDATE messages SET body='later'")
		}
	}
	verify := func(want string) {
		t.Helper()
		for _, e := range []string{"mariadb", "postgres"} {
			if got := query(e, "SELECT body FROM messages"); got != want {
				t.Fatalf("%s got %q expected %q", e, got, want)
			}
		}
	}
	b, err := svc.CreateBackup(ctx, site.ID, "manual", nil, "lab")
	check(err)
	if len(b.DataMAC) != 64 {
		t.Fatal("missing authenticator")
	}
	change()
	original, err := os.ReadFile(b.FilePath)
	check(err)
	original[4] ^= 1 // gzip timestamp, valid gzip, same length
	check(os.WriteFile(b.FilePath, original, 0600))
	if err := svc.RestoreData(ctx, site.ID, b.ID, nil, "lab", "data"); err == nil || !strings.Contains(err.Error(), "authentication") {
		t.Fatalf("modified archive: %v", err)
	}
	verify("later")
	original[4] ^= 1
	check(os.WriteFile(b.FilePath, original, 0600))
	check(svc.RestoreData(ctx, site.ID, b.ID, nil, "lab", "data"))
	verify("original")
	change()
	var safety models.PlatformBackup
	check(db.Where("kind = ?", "pre-restore").First(&safety).Error)
	items, err := repos.Databases.List()
	check(err)
	plan, err := planDataRestore(ref, secret, items, nil)
	check(err)
	stage := func(b *models.PlatformBackup) *dataStage {
		f, err := os.Open(b.FilePath)
		check(err)
		defer f.Close()
		result, err := plan.stage(f, b, secret, t.TempDir(), nil)
		check(err)
		return result
	}
	old := stage(&safety)
	next := stage(b)
	// PostgreSQL is first. Fail MariaDB after a committed DROP.
	if plan.targets[1].request.SQL.Engine != "mariadb" {
		t.Fatal("expected MariaDB last")
	}
	check(os.WriteFile(next.paths[plan.targets[1].member], []byte("DROP TABLE messages;\nINVALID STATEMENT;\n"), 0600))
	err = plan.apply(ctx, next, old, nil, importTarget)
	if err == nil || !strings.Contains(err.Error(), "reapplied") {
		t.Fatalf("recovery: %v", err)
	}
	verify("later")
	check(os.WriteFile(next.paths[plan.targets[0].member], []byte("invalid dump"), 0600))
	if importTarget(ctx, plan.targets[0].request, next.paths[plan.targets[0].member]) == nil {
		t.Fatal("accepted invalid postgres dump")
	}
	verify("later")
	if os.Getenv("DEPLOYCP_LAB_FULL") != "1" {
		return
	}
	t.Run("files-and-three-stores", func(t *testing.T) {
		check := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		cache := models.RedisConnection{ID: 57, WebsiteID: &site.ID, Label: "managed", Host: "127.0.0.1", Port: 16389, DB: 2, PasswordEnc: enc}
		check(db.Create(&cache).Error)
		client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:16389", DB: 2, Password: "fixture-pass"})
		defer client.Close()
		check(client.Set(ctx, "session", "at-backup", 0).Err())
		full, err := svc.CreateBackup(ctx, site.ID, "manual", nil, "lab")
		check(err)
		check(client.Set(ctx, "session", "after", 0).Err())
		for _, engine := range []string{"postgres", "mariadb"} {
			query(engine, "UPDATE messages SET body='after'")
		}
		// Exercise the actual tenant file worker to replace the document root.
		root := t.TempDir()
		check(os.Mkdir(root+"/htdocs", 0755))
		check(os.WriteFile(root+"/htdocs/index.html", []byte("changed"), 0644))
		manifest, err := json.Marshal(platformBackupManifest{Version: 1, PlatformID: site.ID, FilesRoot: ref.Home()})
		check(err)
		tmp := t.TempDir()
		check(os.WriteFile(tmp+"/manifest", manifest, 0600))
		check(writeTarGz(root, tmp+"/changed.tar.gz", map[string]string{".deploycp-backup/manifest.json": tmp + "/manifest"}))
		changed, err := os.Open(tmp + "/changed.tar.gz")
		check(err)
		defer changed.Close()
		check(restoreAsSite(ctx, ref, changed, true))
		// Exercise the real file worker failing after all three imports. Damage
		// only the staged file stream, leaving both signed backups intact.
		before, err := svc.CreateBackup(ctx, site.ID, "manual", nil, "lab")
		check(err)
		assertLabIndex(t, before, "changed")
		all, err := planDataRestore(ref, secret, items, []models.RedisConnection{cache})
		check(err)
		docs, err := os.CreateTemp(tmp, "htdocs-")
		check(err)
		defer docs.Close()
		load := func(b *models.PlatformBackup, files *os.File) *dataStage {
			f, err := os.Open(b.FilePath)
			check(err)
			defer f.Close()
			staged, err := all.stage(f, b, secret, tmp, files)
			check(err)
			return staged
		}
		source, previous := load(full, docs), load(before, nil)
		check(docs.Truncate(8))
		var applied []string
		err = all.apply(ctx, source, previous, docs, func(ctx context.Context, target hostops.DataTarget, path string) error {
			if err := importTarget(ctx, target, path); err != nil {
				return err
			}
			name := "redis"
			if target.SQL != nil {
				name = target.SQL.Engine
			}
			applied = append(applied, name)
			return nil
		})
		if err == nil || !strings.Contains(err.Error(), "reapplied") || strings.Join(applied, ",") != "postgres,mariadb,redis,redis,mariadb,postgres" {
			t.Fatalf("file failure recovery: %v, imports %v", err, applied)
		}
		for _, engine := range []string{"postgres", "mariadb"} {
			if query(engine, "SELECT body FROM messages") != "after" {
				t.Fatalf("%s did not roll back", engine)
			}
		}
		if client.Get(ctx, "session").Val() != "after" {
			t.Fatal("Redis did not roll back")
		}
		t.Log("rejected staged files, rolled back PostgreSQL, MariaDB and Redis")
		check(svc.RestoreData(ctx, site.ID, full.ID, nil, "lab", "full"))
		var latest models.PlatformBackup
		check(db.Where("kind = ? AND id > ?", "pre-restore", before.ID).Last(&latest).Error)
		assertLabIndex(t, &latest, "changed")
		if client.Get(ctx, "session").Val() != "at-backup" {
			t.Fatal("dedicated Redis was not restored")
		}
	})
	verify("later")
	check(db.AutoMigrate(&models.FTPUser{}, &models.CronJob{}, &models.VarnishConfig{}, &models.ManagedService{}, &models.Setting{}, &models.PanelFirewallRule{}))
	if os.Getenv("DEPLOYCP_LAB_REPAIR") == "1" {
		check(db.Create(&models.CronJob{WebsiteID: site.ID, Schedule: "5 2 * * *", Command: "/bin/true"}).Error)
		check(db.Create(&models.FTPUser{WebsiteID: site.ID, Username: "labftp57", PasswordEnc: enc, HomeDir: site.RootPath, IsActive: true}).Error)
		check(db.Create(&models.VarnishConfig{WebsiteID: site.ID, Server: "127.0.0.1:6081", Enabled: true, CacheLifetime: 120}).Error)
		check(db.Create(&models.PanelFirewallRule{Protocol: "tcp", Port: "15579", Source: "192.0.2.12", Action: "allow", Enabled: true}).Error)
	}
	check(db.Exec("VACUUM INTO '/var/lib/deploycp/db/inspection.sqlite'").Error)
}

func assertLabIndex(t *testing.T, b *models.PlatformBackup, want string) {
	t.Helper()
	f, err := os.Open(b.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err != nil {
			t.Fatalf("missing document in backup %d: %v", b.ID, err)
		}
		if h.Name == "htdocs/index.html" {
			body, err := io.ReadAll(tr)
			if err != nil || string(body) != want {
				t.Fatalf("document in backup %d: %q (%v)", b.ID, body, err)
			}
			return
		}
	}
}

func TestRestoreLabRedis(t *testing.T) {
	requireRestoreLab(t)
	ctx := context.Background()
	target := hostops.Redis{Port: 16388, DB: 4, Password: "fixture-pass"}
	open := func(index int) *redis.Client {
		client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:16388", Password: target.Password, DB: index})
		t.Cleanup(func() { client.Close() })
		return client
	}
	c, other := open(4), open(0)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(other.Set(ctx, "sentinel", "other", 0).Err())
	check(c.FlushDB(ctx).Err())
	check(c.Set(ctx, "permanent", "original", 0).Err())
	check(c.Set(ctx, "\xff\x00", "\x00\xfe", 5*time.Minute).Err())
	path := filepath.Join(t.TempDir(), "cache.json")
	check(writeRedisArchive(ctx, c, path))
	data, err := os.ReadFile(path)
	check(err)
	check(c.Set(ctx, "permanent", "later", 0).Err())
	check(c.Set(ctx, "extra", "new", 0).Err())
	if replaceRedisData(ctx, target, bytes.NewReader(bytes.TrimSpace(data)[:len(bytes.TrimSpace(data))-1])) == nil || c.Get(ctx, "permanent").Val() != "later" || c.Get(ctx, "extra").Val() != "new" {
		t.Fatal("broken archive changed Redis")
	}
	check(replaceRedisData(ctx, target, bytes.NewReader(data)))
	if c.DBSize(ctx).Val() != 2 || c.Get(ctx, "permanent").Val() != "original" || c.TTL(ctx, "permanent").Val() != -1 || c.Get(ctx, "\xff\x00").Val() != "\x00\xfe" || c.TTL(ctx, "\xff\x00").Val() <= 0 || other.Get(ctx, "sentinel").Val() != "other" {
		t.Fatal("Redis restore mismatch")
	}
}
