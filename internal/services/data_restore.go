package services

import (
	"archive/tar"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"deploycp/internal/feedback"
	"deploycp/internal/hostops"
	"deploycp/internal/jobs"
	"deploycp/internal/models"
	"deploycp/internal/utils"
)

func databaseEntry(db models.DatabaseConnection, managed bool) platformBackupDatabase {
	engine := strings.ToLower(strings.TrimSpace(db.Engine))
	ext := "sql"
	if managed && (engine == "postgres" || engine == "postgresql") {
		ext = "dump"
	}
	return platformBackupDatabase{ID: db.ID, Created: db.CreatedAt.UTC().Format(time.RFC3339Nano), Engine: engine, Host: db.Host, Port: db.Port, Database: db.Database, Username: db.Username,
		DumpPath: fmt.Sprintf(".deploycp-backup/databases/%s-%d-%s.%s", sanitizeName(engine), db.ID, sanitizeName(db.Database), ext)}
}

func redisEntry(db models.RedisConnection) platformBackupRedis {
	return platformBackupRedis{ID: db.ID, Created: db.CreatedAt.UTC().Format(time.RFC3339Nano), Label: db.Label, Host: db.Host, Port: db.Port, DB: db.DB,
		DumpPath: fmt.Sprintf(".deploycp-backup/redis/redis-%d-db%d.json", db.ID, db.DB)}
}

func newBackupMAC(secret string, backup *models.PlatformBackup) hash.Hash {
	h := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(h, "deploycp/platform-archive/v1/%d/%d\n", backup.WebsiteID, backup.ID)
	return h
}

type dataTarget struct {
	request hostops.DataTarget
	member  string
}
type restorePlan struct {
	ref     hostops.SiteRef
	targets []dataTarget
	sql     map[uint]platformBackupDatabase
	caches  map[uint]platformBackupRedis
}

// Rebuild the destination set exclusively from current panel records. A
// reassigned connection or a shared endpoint must never be overwritten.
func planDataRestore(ref hostops.SiteRef, secret string, dbs []models.DatabaseConnection, caches []models.RedisConnection) (restorePlan, error) {
	p := restorePlan{ref: ref, sql: make(map[uint]platformBackupDatabase), caches: make(map[uint]platformBackupRedis)}
	seen := map[string]bool{}
	owns := func(site, app *uint) bool { return (site == nil || *site == ref.ID) && (app == nil || *app == ref.ID) }
	for _, db := range dbs {
		if !databaseBelongsToPlatform(&db, ref.ID) {
			continue
		}
		entry := databaseEntry(db, true)
		if !owns(db.WebsiteID, db.GoAppID) || db.ID == 0 || db.CreatedAt.IsZero() || !isManagedLocalHost(db.Host) || !(entry.Engine == "mariadb" && db.Port == 3306 || entry.Engine == "postgres" && db.Port == 5432) {
			return p, fmt.Errorf("connection %d requires a single local managed database", db.ID)
		}
		for _, other := range dbs {
			if other.ID != db.ID && isManagedLocalHost(other.Host) && other.Port == db.Port && strings.EqualFold(other.Database, db.Database) {
				return p, fmt.Errorf("database %d is shared", db.ID)
			}
		}
		pass, err := utils.DecryptString(secret, db.PasswordEnc)
		if err != nil || pass == "" || seen[entry.DumpPath] {
			return p, fmt.Errorf("invalid database credentials or duplicate target")
		}
		seen[entry.DumpPath] = true
		p.sql[db.ID] = entry
		p.targets = append(p.targets, dataTarget{member: entry.DumpPath, request: hostops.DataTarget{SiteRef: ref, SQL: &hostops.Database{Engine: entry.Engine, Name: db.Database, User: db.Username, Password: pass}}})
	}
	for _, cache := range caches {
		if !redisBelongsToPlatform(&cache, ref.ID) {
			continue
		}
		entry := redisEntry(cache)
		if !owns(cache.WebsiteID, cache.GoAppID) || cache.ID == 0 || cache.CreatedAt.IsZero() || !isManagedLocalHost(cache.Host) || cache.Port < 6380 || cache.Port > 65535 || cache.DB < 0 || cache.DB > 255 {
			return p, fmt.Errorf("Redis connection %d requires a dedicated managed instance", cache.ID)
		}
		for _, other := range caches {
			if other.ID != cache.ID && isManagedLocalHost(other.Host) && other.Port == cache.Port {
				return p, fmt.Errorf("Redis instance %d is shared", cache.ID)
			}
		}
		pass, err := utils.DecryptString(secret, cache.PasswordEnc)
		if err != nil || pass == "" || seen[entry.DumpPath] {
			return p, fmt.Errorf("invalid Redis credentials or duplicate target")
		}
		seen[entry.DumpPath] = true
		p.caches[cache.ID] = entry
		p.targets = append(p.targets, dataTarget{member: entry.DumpPath, request: hostops.DataTarget{SiteRef: ref, Cache: &hostops.Redis{ID: cache.ID, Port: cache.Port, DB: cache.DB, Password: pass}}})
	}
	if len(p.targets) == 0 || secret == "" {
		return p, fmt.Errorf("no eligible data stores")
	}
	return p, nil
}

type dataStage struct {
	backupID  uint
	documents bool
	manifest  platformBackupManifest
	paths     map[string]string
	dir       string
}

func (s *dataStage) extract(h *tar.Header, r io.Reader) error {
	path, ok := s.paths[h.Name]
	if !ok || path != "" || h.Typeflag != tar.TypeReg || h.Size <= 0 {
		return fmt.Errorf("unexpected, empty or duplicate backup payload")
	}
	f, err := os.CreateTemp(s.dir, "dump-*")
	if err != nil {
		return err
	}
	n, err := io.Copy(f, r)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if n != h.Size {
		return io.ErrUnexpectedEOF
	}
	s.paths[h.Name] = f.Name()
	return nil
}

func managedBackupPath(root string, site *models.Website, b *models.PlatformBackup) bool {
	dir := filepath.Dir(b.FilePath)
	if b.WebsiteID != site.ID || site.ID == 0 || filepath.Clean(b.FilePath) != b.FilePath || filepath.Dir(dir) != root {
		return false
	}
	if dir == filepath.Join(root, fmt.Sprintf("site-%d", site.ID)) {
		return true
	}
	// Prior name-based archives may follow a rename only with a valid MAC
	// (checked on the open file before any restore operation).
	return dir == filepath.Join(root, sanitizeName(site.Name)) || (b.DataMAC != "" && strings.HasPrefix(filepath.Base(b.FilePath), filepath.Base(dir)+"-"))
}

func authenticateBackup(file io.ReadSeeker, b *models.PlatformBackup, secret string) error {
	tag, err := hex.DecodeString(b.DataMAC)
	if err != nil || len(tag) != sha256.Size || secret == "" || b.ID == 0 {
		return feedback.Failure("BACKUP_INTEGRITY", "invalid backup authentication", "Verify the backup file and original server key before restoring.")
	}
	mac := newBackupMAC(secret, b)
	if _, err = io.Copy(mac, file); err != nil || !hmac.Equal(tag, mac.Sum(nil)) {
		return feedback.Failure("BACKUP_INTEGRITY", "backup authentication failed", "Verify the backup file and original server key before restoring.")
	}
	_, err = file.Seek(0, io.SeekStart)
	return err
}

func (p restorePlan) stage(file io.ReadSeeker, backup *models.PlatformBackup, secret, dir string, docs *os.File) (*dataStage, error) {
	tag, err := hex.DecodeString(backup.DataMAC)
	if err != nil || len(tag) != sha256.Size || backup.WebsiteID != p.ref.ID || backup.ID == 0 {
		return nil, fmt.Errorf("this backup is not eligible for data restore")
	}
	// Authenticate compressed bytes before extracting anything. Recheck the
	// same stream during extraction in case the file changes between passes.
	if err = authenticateBackup(file, backup, secret); err != nil {
		return nil, err
	}
	stage := &dataStage{backupID: backup.ID, dir: dir, paths: map[string]string{}, documents: docs != nil}
	for _, t := range p.targets {
		stage.paths[t.member] = ""
	}
	mac := newBackupMAC(secret, backup)
	in := io.TeeReader(file, mac)
	var dst io.Writer = io.Discard
	if docs != nil {
		dst = docs
	}
	if err = splitArchive(dst, in, p.ref, true, stage); err != nil {
		return nil, err
	}
	if _, err = io.Copy(io.Discard, in); err != nil || !hmac.Equal(tag, mac.Sum(nil)) {
		return nil, feedback.Failure("BACKUP_INTEGRITY", "backup authentication failed", "Verify the backup file and original server key before restoring.")
	}
	if err = p.checkManifest(stage); err != nil {
		return nil, err
	}
	for _, entry := range stage.manifest.Redis {
		f, err := os.Open(stage.paths[entry.DumpPath])
		if err != nil {
			return nil, err
		}
		err = readRedisArchive(f, nil)
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("invalid Redis payload")
		}
	}
	if docs != nil {
		if _, err = docs.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
	}
	return stage, nil
}

func (p restorePlan) checkManifest(s *dataStage) error {
	m := s.manifest
	mismatch := feedback.Failure("RESTORE_CONNECTIONS", "backup data stores do not match current platform connections", "Check the database and Redis connections before retrying.")
	if len(m.Databases) != len(p.sql) || len(m.Redis) != len(p.caches) {
		return mismatch
	}
	seen := map[string]bool{}
	for _, db := range m.Databases {
		expected, ok := p.sql[db.ID]
		if !ok || expected != db || seen[db.DumpPath] || s.paths[db.DumpPath] == "" {
			return mismatch
		}
		seen[db.DumpPath] = true
	}
	for _, cache := range m.Redis {
		expected, ok := p.caches[cache.ID]
		expected.Label = cache.Label
		if !ok || expected != cache || seen[cache.DumpPath] || s.paths[cache.DumpPath] == "" {
			return mismatch
		}
		seen[cache.DumpPath] = true
	}
	return nil
}

func (s *PlatformOpsService) RestoreData(ctx context.Context, websiteID, backupID uint, actor *uint, ip, scope string) error {
	if !s.cfg.App.Separated || (scope != "data" && scope != "full") {
		return fmt.Errorf("invalid data restore request")
	}
	return jobs.Run(ctx, "site.restore", func(ctx context.Context) error { return s.runRestoreBackup(ctx, websiteID, backupID, actor, ip, scope) })
}

func (s *PlatformOpsService) restoreManagedData(ctx context.Context, ref hostops.SiteRef, b *models.PlatformBackup, file *os.File, actor *uint, ip, scope string) error {
	jobs.Stage(ctx, "checking platform data and archive")
	dbs, err := s.repos.Databases.List()
	if err != nil {
		return err
	}
	caches, err := s.repos.Redis.List()
	if err != nil {
		return err
	}
	secret := s.cfg.Security.StorageKey()
	plan, err := planDataRestore(ref, secret, dbs, caches)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp(filepath.Dir(b.FilePath), ".restore-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	var docs *os.File
	if scope == "full" {
		docs, err = os.CreateTemp(dir, "htdocs-*")
		if err != nil {
			return err
		}
		defer docs.Close()
	}
	source, err := plan.stage(file, b, secret, dir, docs)
	if err != nil {
		return err
	}
	for _, target := range plan.targets {
		if _, err = hostops.Call(ctx, hostops.Request{Operation: "site-data-check", Data: &target.request}, nil); err != nil {
			return fmt.Errorf("check managed database ownership and service status before restoring")
		}
	}
	jobs.Stage(ctx, "creating and verifying safety backup")
	safety, err := s.CreateBackup(ctx, ref.ID, "pre-restore", actor, ip)
	if err != nil {
		return fmt.Errorf("pre-restore backup failed: %w", err)
	}
	rollbackFile, err := os.Open(safety.FilePath)
	if err != nil {
		return err
	}
	defer rollbackFile.Close()
	previous, err := plan.stage(rollbackFile, safety, secret, dir, nil)
	if err != nil {
		return fmt.Errorf("could not verify safety backup: %w", err)
	}
	jobs.Stage(ctx, "restoring platform data")
	err = plan.apply(ctx, source, previous, docs, importTarget)
	audit := map[string]any{"backup_id": b.ID, "safety_backup_id": safety.ID, "scope": scope, "success": err == nil}
	s.audit.Record(actor, "platform.backup.restore", "website", fmt.Sprint(ref.ID), ip, audit)
	if err != nil {
		return fmt.Errorf("restore failed. %w", err)
	}
	return nil
}

type importer func(context.Context, hostops.DataTarget, string) error

func (p restorePlan) apply(ctx context.Context, next, old *dataStage, docs *os.File, importOne importer) error {
	var err error
	attempted := 0
	for _, t := range p.targets {
		attempted++
		if err = importOne(ctx, t.request, next.paths[t.member]); err != nil {
			break
		}
	}
	if err == nil && docs != nil {
		jobs.Stage(ctx, "restoring document root")
		req := hostops.Request{Operation: "site-restore", Restore: &hostops.Restore{SiteRef: p.ref}}
		err = pipeToHost(ctx, req, func(w io.Writer) error { _, err := io.Copy(w, docs); return err })
	}
	if err == nil {
		return nil
	}
	jobs.Stage(ctx, "recovering previous data")
	// MariaDB DDL can commit before the failing statement. Include the
	// failed target and keep trying other targets if recovery itself fails.
	recovery, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	var failed bool
	for i := attempted - 1; i >= 0; i-- {
		t := p.targets[i]
		if importOne(recovery, t.request, old.paths[t.member]) != nil {
			failed = true
		}
	}
	return jobs.RestoreFailure{SafetyID: old.backupID, Incomplete: failed}
}

func importTarget(ctx context.Context, t hostops.DataTarget, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if t.Cache != nil {
		return replaceRedisData(ctx, *t.Cache, f)
	}
	return pipeToHost(ctx, hostops.Request{Operation: "site-import", Data: &t}, func(w io.Writer) error { _, err := io.Copy(w, f); return err })
}
