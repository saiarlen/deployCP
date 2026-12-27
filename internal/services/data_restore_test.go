package services

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"deploycp/internal/config"
	"deploycp/internal/hostops"
	"deploycp/internal/models"
	"deploycp/internal/utils"
)

const restoreSecret = "test-session-secret"

func restoreFixture(t *testing.T) (hostops.SiteRef, models.DatabaseConnection, models.RedisConnection) {
	t.Helper()
	ref := hostops.SiteRef{ID: 5, Domain: "demo.test"}
	pass, err := utils.EncryptString(restoreSecret, "current-password")
	if err != nil {
		t.Fatal(err)
	}
	created := time.Unix(1000, 1)
	db := models.DatabaseConnection{ID: 1, Engine: "postgres", WebsiteID: &ref.ID, Username: "app", Database: "data", Port: 5432, Host: "127.0.0.1", PasswordEnc: pass, CreatedAt: created}
	cache := models.RedisConnection{ID: 2, GoAppID: &ref.ID, Host: "localhost", Port: 6390, DB: 1, PasswordEnc: pass, CreatedAt: created}
	return ref, db, cache
}

func TestDataRestoreRefusesUnsafeDestinations(t *testing.T) {
	for _, name := range []string{"shared-sql", "shared-cache", "conflicting-owners", "remote", "default-cache", "invalid-secret", "missing-identity", "duplicate", "wrong-port", "empty"} {
		t.Run(name, func(t *testing.T) {
			ref, db, cache := restoreFixture(t)
			dbs := []models.DatabaseConnection{db}
			caches := []models.RedisConnection{cache}
			other := uint(6)
			switch name {
			case "shared-sql":
				db.ID++
				db.WebsiteID = &other
				db.Host = "localhost"
				dbs = append(dbs, db)
			case "shared-cache":
				cache.ID++
				cache.GoAppID = &other
				cache.DB++
				caches = append(caches, cache)
			case "conflicting-owners":
				dbs[0].GoAppID = &other
			case "remote":
				dbs[0].Host = "external.test"
			case "default-cache":
				caches[0].Port = 6379
			case "invalid-secret":
				dbs[0].PasswordEnc = "broken"
			case "missing-identity":
				dbs[0].CreatedAt = time.Time{}
			case "duplicate":
				dbs = append(dbs, db)
			case "wrong-port":
				dbs[0].Port = 5433
			case "empty":
				dbs = nil
				caches = nil
			}
			if _, err := planDataRestore(ref, restoreSecret, dbs, caches); err == nil {
				t.Fatal("unsafe restore plan")
			}
		})
	}
}

func TestStageAuthenticatedData(t *testing.T) {
	ref, db, cache := restoreFixture(t)
	plan, err := planDataRestore(ref, restoreSecret, []models.DatabaseConnection{db}, []models.RedisConnection{cache})
	if err != nil {
		t.Fatal(err)
	}
	if plan.targets[0].request.SQL.Password != "current-password" {
		t.Fatal("current database password unavailable")
	}
	for _, name := range []string{"valid", "unsigned", "other-key", "other-id", "other-site", "changed", "wrong-account", "recreated", "wrong-db", "missing", "duplicate", "unknown", "broken-redis", "missing-root"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			backup := models.PlatformBackup{ID: 7, WebsiteID: ref.ID}
			mac := newBackupMAC(restoreSecret, &backup)
			var data bytes.Buffer
			gz := gzip.NewWriter(io.MultiWriter(&data, mac))
			tw := tar.NewWriter(gz)
			write := func(path, payload string, kind byte) {
				t.Helper()
				if err := tw.WriteHeader(&tar.Header{Name: path, Typeflag: kind, Mode: 0700, Size: int64(len(payload))}); err != nil {
					t.Fatal(err)
				}
				if _, err := io.WriteString(tw, payload); err != nil {
					t.Fatal(err)
				}
			}
			if name != "missing-root" {
				write("htdocs", "", tar.TypeDir)
			}
			write("htdocs/app", "content", tar.TypeReg)
			sql := plan.sql[db.ID]
			r := plan.caches[cache.ID]
			if name == "wrong-account" {
				sql.Username = "other"
			}
			if name == "recreated" {
				sql.Created = time.Now().UTC().Format(time.RFC3339Nano)
			}
			if name == "wrong-db" {
				r.DB++
			}
			r.Label = "old display label"
			m := platformBackupManifest{Version: 1, PlatformID: ref.ID, FilesRoot: ref.Home(), Databases: []platformBackupDatabase{sql}, Redis: []platformBackupRedis{r}}
			body, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			write(".deploycp-backup/manifest.json", string(body), tar.TypeReg)
			if name != "missing" {
				write(sql.DumpPath, "confidential", tar.TypeReg)
			}
			if name == "duplicate" {
				write(sql.DumpPath, "confidential", tar.TypeReg)
			}
			if name == "unknown" {
				write(".deploycp-backup/unknown", "confidential", tar.TypeReg)
			}
			payload := "[]"
			if name == "broken-redis" {
				payload = "["
			}
			write(r.DumpPath, payload, tar.TypeReg)
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			if err := gz.Close(); err != nil {
				t.Fatal(err)
			}
			backup.DataMAC = hex.EncodeToString(mac.Sum(nil))
			secret := restoreSecret
			switch name {
			case "unsigned":
				backup.DataMAC = ""
			case "other-id":
				backup.ID++
			case "other-site":
				backup.WebsiteID++
			case "other-key":
				secret = "different"
			case "changed":
				data.Bytes()[4] ^= 1
			}
			docs, err := os.CreateTemp(dir, "docs-")
			if err != nil {
				t.Fatal(err)
			}
			defer docs.Close()
			stage, err := plan.stage(bytes.NewReader(data.Bytes()), &backup, secret, dir, docs)
			if name != "valid" {
				if err == nil {
					t.Fatal("invalid archive accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(stage.paths[sql.DumpPath])
			if err != nil || string(got) != "confidential" {
				t.Fatal("SQL dump missing")
			}
			reader, err := gzip.NewReader(docs)
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			tree, err := io.ReadAll(reader)
			if err != nil || bytes.Contains(tree, []byte("confidential")) || !bytes.Contains(tree, []byte("content")) {
				t.Fatal("incorrect site stream")
			}
		})
	}
}
func TestRestoreRecoveryAfterCancellation(t *testing.T) {
	p := restorePlan{targets: []dataTarget{{member: "a"}, {member: "b"}, {member: "c"}}}
	next := &dataStage{paths: map[string]string{"a": "a", "b": "b", "c": "c"}}
	old := &dataStage{backupID: 47, paths: map[string]string{"a": "old-a", "b": "old-b", "c": "old-c"}}
	for _, failRecovery := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		var calls []string
		err := p.apply(ctx, next, old, nil, func(active context.Context, _ hostops.DataTarget, path string) error {
			calls = append(calls, path)
			if active.Err() != nil {
				t.Fatal("recovery inherited cancellation")
			}
			if path == "b" {
				cancel()
				return context.Canceled
			}
			if path == "old-b" && failRecovery {
				return errors.New("unavailable")
			}
			return nil
		})
		cancel()
		if strings.Join(calls, ",") != "a,b,old-b,old-a" || err == nil || !strings.Contains(err.Error(), "#47") || strings.Contains(err.Error(), "incomplete") != failRecovery {
			t.Fatalf("calls %v result %v", calls, err)
		}
	}
}

func TestBackupAuthenticationAfterRenameAndSessionRotation(t *testing.T) {
	cfg := &config.Config{}
	cfg.Security.DataSecret = strings.Repeat("d", 32)
	cfg.Security.SessionSecret = strings.Repeat("a", 32)
	svc := &PlatformOpsService{cfg: cfg}
	site := &models.Website{ID: 31, Name: "renamed", RootPath: "/home/deploycp-sites/demo.test/htdocs"}
	// There are intentionally no repositories. A files-only safety backup must
	// work even when a linked database is unavailable.
	extras, m, err := svc.preparePlatformBackupExtras(context.Background(), site, t.TempDir(), true)
	if err != nil || len(extras) != 1 || m.Scope != "files" || m.PlatformID != site.ID {
		t.Fatal(m, err)
	}
	b := &models.PlatformBackup{ID: 42, WebsiteID: site.ID, FilePath: "/backups/older/older-archive.tar.gz"}
	data := []byte("archive")
	mac := newBackupMAC(cfg.Security.StorageKey(), b)
	mac.Write(data)
	b.DataMAC = hex.EncodeToString(mac.Sum(nil))
	cfg.Security.SessionSecret = strings.Repeat("b", 32)
	if !managedBackupPath("/backups", site, b) || authenticateBackup(bytes.NewReader(data), b, cfg.Security.StorageKey()) != nil {
		t.Fatal("authentic renamed backup refused")
	}
	if authenticateBackup(bytes.NewReader([]byte("Archive")), b, cfg.Security.StorageKey()) == nil {
		t.Fatal("tampering accepted")
	}
	b.WebsiteID++
	if managedBackupPath("/backups", site, b) || authenticateBackup(bytes.NewReader(data), b, cfg.Security.StorageKey()) == nil {
		t.Fatal("cross-site restore accepted")
	}
	b.WebsiteID = site.ID
	for _, file := range []string{"/backups/../older/older-archive.tar.gz", "/backups/site-31/sub/archive", "/tmp/older/older-archive.tar.gz"} {
		b.FilePath = file
		if managedBackupPath("/backups", site, b) {
			t.Fatal(file)
		}
	}
}
