package services

import (
	"context"
	"deploycp/internal/config"
	"deploycp/internal/feedback"
	"deploycp/internal/hostops"
	"deploycp/internal/jobs"
	"deploycp/internal/models"
	"deploycp/internal/utils"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/redis/go-redis/v9"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type platformBackupManifest struct {
	Release string `json:"release,omitempty"`
	Scope   string `json:"scope,omitempty"`
	Domain  string `json:"domain,omitempty"`

	Version    int                      `json:"version"`
	PlatformID uint                     `json:"platform_id"`
	CreatedAt  time.Time                `json:"created_at"`
	FilesRoot  string                   `json:"files_root"`
	Databases  []platformBackupDatabase `json:"databases"`
	Redis      []platformBackupRedis    `json:"redis"`
}

type platformBackupDatabase struct {
	Created  string `json:"created,omitempty"`
	ID       uint   `json:"id"`
	Engine   string `json:"engine"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Database string `json:"database"`
	Username string `json:"username"`
	DumpPath string `json:"dump_path"`
}

type platformBackupRedis struct {
	Created  string `json:"created,omitempty"`
	ID       uint   `json:"id"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	DB       int    `json:"db"`
	Label    string `json:"label"`
	DumpPath string `json:"dump_path"`
}

const managedBackupRoot = "/var/lib/deploycp/panel-backups"

func (s *PlatformOpsService) CreateBackup(ctx context.Context, websiteID uint, kind string, actor *uint, ip string) (*models.PlatformBackup, error) {
	return jobs.Value(ctx, "site.backup", func(ctx context.Context) (*models.PlatformBackup, error) {
		return s.runCreateBackup(ctx, websiteID, kind, actor, ip)
	})
}

func (s *PlatformOpsService) runCreateBackup(ctx context.Context, websiteID uint, kind string, actor *uint, ip string) (*models.PlatformBackup, error) {
	jobs.Resource(ctx, websiteID)
	site, err := s.website(websiteID)
	if err != nil {
		return nil, err
	}
	kind = strings.TrimSpace(kind)
	if kind == "" {
		kind = "manual"
	}
	root := s.cfg.Paths.BackupRoot
	var archive *hostops.SiteArchive
	if s.cfg.App.Separated {
		if site.SiteUser == nil || !site.SiteUser.IsActive || site.SiteUser.HomeDirectory != platformHomeFromWebRoot(site.RootPath) {
			return nil, fmt.Errorf("backup requires a verified site account")
		}
		archive = &hostops.SiteArchive{User: site.SiteUser.Username, Home: site.SiteUser.HomeDirectory}
		root = managedBackupRoot
	}
	if name := sanitizeName(site.Name); name == "." || name == ".." {
		return nil, fmt.Errorf("invalid backup directory")
	}
	backupDir := filepath.Join(root, sanitizeName(site.Name))
	if archive != nil {
		backupDir = filepath.Join(root, fmt.Sprintf("site-%d", site.ID))
	}
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return nil, err
	}
	if real, e := filepath.EvalSymlinks(backupDir); archive != nil && (e != nil || real != backupDir) {
		return nil, fmt.Errorf("unsafe backup directory")
	}
	filePath := filepath.Join(backupDir, fmt.Sprintf("%s-%s.tar.gz", sanitizeName(site.Name), time.Now().UTC().Format("20060102T150405.000000000Z")))
	item := &models.PlatformBackup{WebsiteID: site.ID, FilePath: filePath, Status: "running", Kind: kind}
	if err := s.repos.Backups.Create(item); err != nil {
		return nil, err
	}
	failed := func(cause error, hint string) (*models.PlatformBackup, error) {
		n, ok := feedback.Known(cause)
		if !ok {
			n = feedback.Failure("BACKUP_FAILED", "Could not complete the backup.", hint)
		}
		item.Status = "failed"
		item.Message = strings.TrimSpace(n.Title + " " + n.Hint)
		if e := s.repos.Backups.Update(item); e != nil {
			return nil, feedback.Failure("BACKUP_STATUS", "Backup failed and its status could not be saved.", "Check storage and backup history before retrying.")
		}
		return nil, n
	}
	tmpDir, err := os.MkdirTemp(root, ".deploycp-platform-backup-*")
	if err != nil {
		return failed(err, "Check temporary storage and permissions.")
	}
	defer os.RemoveAll(tmpDir)
	extras, manifest, err := s.preparePlatformBackupExtras(ctx, site, tmpDir, kind == "files" || kind == "pre-restore-files")
	if err != nil {
		return failed(err, "Check database and Redis access and the backup scope.")
	}
	if archive != nil {
		mac := newBackupMAC(s.cfg.Security.StorageKey(), item)
		err = archiveAsSite(ctx, archive, filePath, extras, mac)
		if err == nil {
			if len(manifest.Databases)+len(manifest.Redis) == 0 && kind == "manual" {
				item.Kind = "files"
			}
			item.DataMAC = fmt.Sprintf("%x", mac.Sum(nil))
		}
	} else {
		err = writeTarGz(platformHomeFromWebRoot(site.RootPath), filePath, extras)
	}
	if err != nil {
		return failed(err, "Check available disk space and site file permissions.")
	}
	st, err := os.Stat(filePath)
	if err != nil {
		return failed(err, "Check the completed archive and storage permissions.")
	}
	now := time.Now()
	item.Status = "completed"
	item.SizeBytes = st.Size()
	item.Message = backupManifestSummary(manifest)
	item.CompletedAt = &now
	if err := s.repos.Backups.Update(item); err != nil {
		return nil, err
	}
	s.audit.Record(actor, "platform.backup.create", "website", strconv.FormatUint(uint64(site.ID), 10), ip, map[string]any{"file": filePath, "size": st.Size(), "kind": kind})
	_ = ctx
	return item, nil
}

func (s *PlatformOpsService) RestoreBackup(ctx context.Context, websiteID, backupID uint, actor *uint, ip string) error {
	return jobs.Run(ctx, "site.restore", func(ctx context.Context) error { return s.runRestoreBackup(ctx, websiteID, backupID, actor, ip, "") })
}

func (s *PlatformOpsService) RestoreFiles(ctx context.Context, websiteID, backupID uint, actor *uint, ip string) error {
	if !s.cfg.App.Separated {
		return fmt.Errorf("file restore requires a managed installation")
	}
	return jobs.Run(ctx, "site.restore", func(ctx context.Context) error {
		return s.runRestoreBackup(ctx, websiteID, backupID, actor, ip, "files")
	})
}

func (s *PlatformOpsService) runRestoreBackup(ctx context.Context, websiteID, backupID uint, actor *uint, ip string, scope string) error {
	jobs.Resource(ctx, websiteID)
	site, err := s.website(websiteID)
	if err != nil {
		return err
	}
	backup, err := s.repos.Backups.Find(backupID)
	if err != nil {
		return err
	}
	if backup.WebsiteID != site.ID {
		return fmt.Errorf("backup does not belong to this platform")
	}
	if backup.Status != "completed" {
		return fmt.Errorf("backup is not completed")
	}
	if s.cfg.App.Separated {
		if site.ManagedDomain() == "" {
			return fmt.Errorf("restore requires a managed site")
		}
		ref := hostops.SiteRef{ID: site.ID, Domain: site.ManagedDomain()}
		if site.RootPath != ref.Home()+"/htdocs" {
			return fmt.Errorf("unexpected website directory")
		}
		if scope == "" {
			dbs, err := s.scopedDatabases(site.ID)
			if err != nil || len(dbs) != 0 {
				return fmt.Errorf("database restores require host review")
			}
			redis, err := s.scopedRedis(site.ID)
			if err != nil || len(redis) != 0 {
				return fmt.Errorf("Redis restores require host review")
			}
		}
		root := managedBackupRoot
		if !managedBackupPath(root, site, backup) {
			return fmt.Errorf("unmanaged backup")
		}
		real, err := filepath.EvalSymlinks(backup.FilePath)
		if err != nil || real != backup.FilePath {
			return fmt.Errorf("invalid backup path")
		}
		file, err := os.Open(backup.FilePath)
		if err != nil {
			return err
		}
		defer file.Close()
		st, err := file.Stat()
		if err != nil || !st.Mode().IsRegular() || st.Size() != backup.SizeBytes {
			return feedback.Failure("BACKUP_INTEGRITY", "The archive no longer matches the backup record.", "Choose a verified backup before restoring.")
		}
		if scope == "full" || scope == "data" {
			return s.restoreManagedData(ctx, ref, backup, file, actor, ip, scope)
		}
		if backup.DataMAC != "" {
			if err := authenticateBackup(file, backup, s.cfg.Security.StorageKey()); err != nil {
				return err
			}
		} else if filepath.Dir(backup.FilePath) == filepath.Join(root, fmt.Sprintf("site-%d", site.ID)) {
			return feedback.Failure("BACKUP_INTEGRITY", "The archive is missing authentication data.", "Choose a verified backup before restoring.")
		}
		jobs.Stage(ctx, "safety backup")
		safety, err := s.CreateBackup(ctx, websiteID, "pre-restore-files", actor, ip)
		if err != nil {
			return fmt.Errorf("pre-restore backup failed: %w", err)
		}
		check, err := os.Open(safety.FilePath)
		if err != nil {
			return err
		}
		err = authenticateBackup(check, safety, s.cfg.Security.StorageKey())
		check.Close()
		if err != nil {
			return fmt.Errorf("invalid safety backup: %w", err)
		}
		jobs.Stage(ctx, "restoring document root")
		if err = restoreAsSite(ctx, ref, file, scope == "files"); err != nil {
			return errors.Join(feedback.Failure("FILE_RESTORE", "File restore failed.", fmt.Sprintf("Check the archive, managed service and safety backup #%d before retrying.", safety.ID)), err)
		}
		s.audit.Record(actor, "platform.backup.restore", "website", fmt.Sprint(websiteID), ip, map[string]uint{"backup_id": backupID})
		return nil
	}
	if _, err := os.Stat(backup.FilePath); err != nil {
		return fmt.Errorf("backup archive is unavailable: %w", err)
	}
	if _, err := s.CreateBackup(ctx, websiteID, "pre-restore", actor, ip); err != nil {
		return fmt.Errorf("pre-restore backup failed: %w", err)
	}
	tmpDir, err := os.MkdirTemp(s.cfg.Paths.BackupRoot, ".deploycp-platform-restore-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)
	if err := extractBackupMetadata(backup.FilePath, tmpDir); err != nil {
		return err
	}
	if err := extractTarGzSafe(backup.FilePath, platformHomeFromWebRoot(site.RootPath)); err != nil {
		return err
	}
	if err := s.restorePlatformBackupData(ctx, site, tmpDir); err != nil {
		return err
	}
	if err := s.RepairPlatform(ctx, site.ID, actor, ip); err != nil {
		return errors.Join(feedback.Failure("RESTORE_REPAIR", "The backup was restored, but platform repair failed.", "Check platform status and run a repair preview before resuming traffic."), err)
	}
	s.audit.Record(actor, "platform.backup.restore", "website", strconv.FormatUint(uint64(site.ID), 10), ip, map[string]any{"backup_id": backup.ID})
	return nil
}

func (s *PlatformOpsService) preparePlatformBackupExtras(ctx context.Context, site *models.Website, tmpDir string, filesOnly bool) (map[string]string, platformBackupManifest, error) {
	metadataRoot := filepath.Join(tmpDir, ".deploycp-backup")
	dbRoot := filepath.Join(metadataRoot, "databases")
	redisRoot := filepath.Join(metadataRoot, "redis")
	if err := os.MkdirAll(dbRoot, 0o700); err != nil {
		return nil, platformBackupManifest{}, err
	}
	if err := os.MkdirAll(redisRoot, 0o700); err != nil {
		return nil, platformBackupManifest{}, err
	}
	manifest := platformBackupManifest{
		Version:    1,
		PlatformID: site.ID,
		CreatedAt:  time.Now().UTC(),
		FilesRoot:  platformHomeFromWebRoot(site.RootPath),
	}
	extras := map[string]string{}
	addExtra := func(archiveName, diskPath string) {
		extras[filepath.ToSlash(archiveName)] = diskPath
	}

	manifest.Scope = "files"
	manifest.Release = s.cfg.App.Version
	manifest.Domain = site.ManagedDomain()
	if !filesOnly {
		databases, err := s.scopedDatabases(site.ID)
		if err != nil {
			return nil, platformBackupManifest{}, err
		}
		for _, db := range databases {
			entry := databaseEntry(db, s.cfg.App.Separated)
			archiveName := entry.DumpPath
			name := filepath.Base(archiveName)
			diskPath := filepath.Join(dbRoot, name)
			if err := s.dumpDatabase(ctx, &db, diskPath); err != nil {
				return nil, platformBackupManifest{}, fmt.Errorf("database backup failed for %s: %w", db.Label, err)
			}
			manifest.Databases = append(manifest.Databases, entry)
			addExtra(archiveName, diskPath)
		}

		redisItems, err := s.scopedRedis(site.ID)
		if err != nil {
			return nil, platformBackupManifest{}, err
		}
		for _, item := range redisItems {
			entry := redisEntry(item)
			archiveName := entry.DumpPath
			name := filepath.Base(archiveName)
			diskPath := filepath.Join(redisRoot, name)
			if err := s.dumpRedis(ctx, &item, diskPath); err != nil {
				return nil, platformBackupManifest{}, fmt.Errorf("redis backup failed for %s: %w", item.Label, err)
			}
			manifest.Redis = append(manifest.Redis, entry)
			addExtra(archiveName, diskPath)
		}

		if len(manifest.Databases)+len(manifest.Redis) > 0 {
			manifest.Scope = "files-and-data"
		}
	}
	manifestPath := filepath.Join(metadataRoot, "manifest.json")
	payload, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, platformBackupManifest{}, err
	}
	if err := os.WriteFile(manifestPath, append(payload, '\n'), 0o600); err != nil {
		return nil, platformBackupManifest{}, err
	}
	addExtra(filepath.Join(".deploycp-backup", "manifest.json"), manifestPath)
	return extras, manifest, nil
}

func (s *PlatformOpsService) restorePlatformBackupData(ctx context.Context, site *models.Website, tmpDir string) error {
	manifestPath := filepath.Join(tmpDir, ".deploycp-backup", "manifest.json")
	payload, err := os.ReadFile(manifestPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var manifest platformBackupManifest
	if err := json.Unmarshal(payload, &manifest); err != nil {
		return fmt.Errorf("invalid backup manifest: %w", err)
	}
	if manifest.Version != 1 {
		return fmt.Errorf("unsupported backup manifest version: %d", manifest.Version)
	}
	if manifest.PlatformID != 0 && manifest.PlatformID != site.ID {
		return fmt.Errorf("backup belongs to platform %d, not %d", manifest.PlatformID, site.ID)
	}
	for _, entry := range manifest.Databases {
		dumpPath := filepath.Join(tmpDir, filepath.Clean(entry.DumpPath))
		if !pathWithin(dumpPath, tmpDir) {
			return fmt.Errorf("database dump path escapes restore root: %s", entry.DumpPath)
		}
		item, err := s.repos.Databases.Find(entry.ID)
		if err != nil {
			return fmt.Errorf("database connection %d is missing; restore panel metadata before restoring data", entry.ID)
		}
		if !databaseBelongsToPlatform(item, site.ID) {
			return fmt.Errorf("database connection %d is not attached to this platform", entry.ID)
		}
		if err := s.restoreDatabase(ctx, item, dumpPath); err != nil {
			return fmt.Errorf("database restore failed for %s: %w", item.Label, err)
		}
	}
	for _, entry := range manifest.Redis {
		dumpPath := filepath.Join(tmpDir, filepath.Clean(entry.DumpPath))
		if !pathWithin(dumpPath, tmpDir) {
			return fmt.Errorf("redis dump path escapes restore root: %s", entry.DumpPath)
		}
		item, err := s.repos.Redis.Find(entry.ID)
		if err != nil {
			return fmt.Errorf("redis connection %d is missing; restore panel metadata before restoring data", entry.ID)
		}
		if !redisBelongsToPlatform(item, site.ID) {
			return fmt.Errorf("redis connection %d is not attached to this platform", entry.ID)
		}
		if err := s.restoreRedis(ctx, item, dumpPath); err != nil {
			return fmt.Errorf("redis restore failed for %s: %w", item.Label, err)
		}
	}
	return nil
}

func (s *PlatformOpsService) scopedDatabases(platformID uint) ([]models.DatabaseConnection, error) {
	if s == nil || s.repos == nil || s.repos.Databases == nil {
		return nil, fmt.Errorf("database repository unavailable")
	}
	items, err := s.repos.Databases.List()
	if err != nil {
		return nil, err
	}
	out := make([]models.DatabaseConnection, 0, len(items))
	for _, item := range items {
		if databaseBelongsToPlatform(&item, platformID) {
			out = append(out, item)
		}
	}
	return out, nil
}

func (s *PlatformOpsService) scopedRedis(platformID uint) ([]models.RedisConnection, error) {
	if s == nil || s.repos == nil || s.repos.Redis == nil {
		return nil, fmt.Errorf("redis repository unavailable")
	}
	items, err := s.repos.Redis.List()
	if err != nil {
		return nil, err
	}
	out := make([]models.RedisConnection, 0, len(items))
	for _, item := range items {
		if redisBelongsToPlatform(&item, platformID) {
			out = append(out, item)
		}
	}
	return out, nil
}

// DumpLocalDatabases uses stable connection IDs as filenames. Do not turn a
// scheduled backup into an unattended network client for arbitrary hosts.
func DumpLocalDatabases(ctx context.Context, secret string, items []models.DatabaseConnection, dest string, caches ...models.RedisConnection) error {
	cfg := &config.Config{}
	cfg.Security.SessionSecret = secret
	service := PlatformOpsService{cfg: cfg}
	if err := os.Mkdir(dest, 0700); err != nil {
		return err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(dest)
		}
	}()
	for _, item := range items {
		switch item.Host {
		case "127.0.0.1", "::1", "localhost":
		default:
			return fmt.Errorf("connection %d is not local, use separate database backups", item.ID)
		}
		name := filepath.Join(dest, fmt.Sprintf("%d.sql", item.ID))
		if err := service.dumpDatabase(ctx, &item, name); err != nil {
			return fmt.Errorf("connection %d dump failed, check client tools, credentials and dump privileges", item.ID)
		}
		if info, err := os.Stat(name); err != nil || info.Size() == 0 {
			return fmt.Errorf("connection %d dump was empty", item.ID)
		}
	}
	used := map[int]bool{}
	for i := range caches {
		c := &caches[i]
		if c.ID == 0 || !isManagedLocalHost(c.Host) || c.Port < 6380 || c.Port > 65535 || used[c.Port] || c.DB < 0 || c.DB > 255 || c.PasswordEnc == "" {
			return fmt.Errorf("Redis connection %d requires separate recovery or a dedicated local endpoint", c.ID)
		}
		used[c.Port] = true
		if e := service.dumpRedis(ctx, c, filepath.Join(dest, fmt.Sprintf("%d.redis.json", c.ID))); e != nil {
			return fmt.Errorf("Redis connection %d export failed", c.ID)
		}
	}
	complete = true
	return nil
}

func (s *PlatformOpsService) dumpDatabase(ctx context.Context, item *models.DatabaseConnection, destPath string) error {
	if item == nil {
		return fmt.Errorf("database connection is nil")
	}
	// Apply the same restriction to manual and pre-restore dumps. pg_dump
	// accepts connection strings here and mysql accepts option arguments.
	if item.Database == "" || strings.HasPrefix(item.Database, "-") || strings.ContainsAny(item.Database, "=/") {
		return fmt.Errorf("connection %d requires a plain database name", item.ID)
	}
	if s.cfg.Features.PlatformMode == "dryrun" {
		return os.WriteFile(destPath, []byte("-- deploycp dry-run database dump\n"), 0o600)
	}
	password, err := utils.DecryptString(s.cfg.Security.StorageKey(), item.PasswordEnc)
	if err != nil {
		return err
	}
	engine := strings.ToLower(strings.TrimSpace(item.Engine))
	switch engine {
	case "mariadb", "mysql":
		bin, err := findExecutable("mariadb-dump", "mysqldump")
		if err != nil {
			return err
		}
		port := item.Port
		if port <= 0 {
			port = 3306
		}
		args := []string{
			"--host", item.Host,
			"--port", strconv.Itoa(port),
			"--user", item.Username,
			"--single-transaction",
			"--routines",
			"--triggers",
			"--default-character-set=utf8mb4",
			item.Database,
		}
		return runCommandToFile(ctx, "", []string{"MYSQL_PWD=" + password}, destPath, bin, args...)
	case "postgres", "postgresql":
		bin, err := findExecutable("pg_dump")
		if err != nil {
			return err
		}
		port := item.Port
		if port <= 0 {
			port = 5432
		}
		args := []string{
			"--host", item.Host,
			"--port", strconv.Itoa(port),
			"--username", item.Username,
			"--format", "plain",
			"--clean",
			"--if-exists",
			"--no-owner",
			"--no-privileges",
			"--dbname", item.Database,
		}
		if s.cfg.App.Separated {
			args = []string{"--host", item.Host, "--port", strconv.Itoa(port), "--username", item.Username, "--no-password", "--format=custom", "--compress=0", "--no-owner", "--no-privileges", "--dbname", item.Database}
		}
		return runCommandToFile(ctx, "", []string{"PGPASSWORD=" + password}, destPath, bin, args...)
	default:
		return fmt.Errorf("unsupported database engine: %s", item.Engine)
	}
}

func (s *PlatformOpsService) restoreDatabase(ctx context.Context, item *models.DatabaseConnection, dumpPath string) error {
	if item == nil {
		return fmt.Errorf("database connection is nil")
	}
	if s.cfg.Features.PlatformMode == "dryrun" {
		return nil
	}
	password, err := utils.DecryptString(s.cfg.Security.StorageKey(), item.PasswordEnc)
	if err != nil {
		return err
	}
	engine := strings.ToLower(strings.TrimSpace(item.Engine))
	switch engine {
	case "mariadb", "mysql":
		bin, err := findExecutable("mariadb", "mysql")
		if err != nil {
			return err
		}
		port := item.Port
		if port <= 0 {
			port = 3306
		}
		args := []string{
			"--host", item.Host,
			"--port", strconv.Itoa(port),
			"--user", item.Username,
			"--binary-mode",
			item.Database,
		}
		return runCommandFromFile(ctx, "", []string{"MYSQL_PWD=" + password}, dumpPath, bin, args...)
	case "postgres", "postgresql":
		bin, err := findExecutable("psql")
		if err != nil {
			return err
		}
		port := item.Port
		if port <= 0 {
			port = 5432
		}
		args := []string{
			"--host", item.Host,
			"--port", strconv.Itoa(port),
			"--username", item.Username,
			"--dbname", item.Database,
			"--set", "ON_ERROR_STOP=1",
			"--file", dumpPath,
		}
		return runCommand(ctx, "", []string{"PGPASSWORD=" + password}, bin, args...)
	default:
		return fmt.Errorf("unsupported database engine: %s", item.Engine)
	}
}

func (s *PlatformOpsService) dumpRedis(ctx context.Context, item *models.RedisConnection, destPath string) error {
	if item == nil {
		return fmt.Errorf("redis connection is nil")
	}
	if s.cfg.Features.PlatformMode == "dryrun" {
		return os.WriteFile(destPath, []byte("[]\n"), 0o600)
	}
	password := ""
	if strings.TrimSpace(item.PasswordEnc) != "" {
		var err error
		password, err = utils.DecryptString(s.cfg.Security.StorageKey(), item.PasswordEnc)
		if err != nil {
			return err
		}
	}
	port := item.Port
	if port <= 0 {
		port = 6379
	}
	client := redis.NewClient(&redis.Options{Addr: net.JoinHostPort(item.Host, strconv.Itoa(port)), Password: password, DB: item.DB})
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	return writeRedisArchive(ctx, client, destPath)
}

func (s *PlatformOpsService) restoreRedis(ctx context.Context, item *models.RedisConnection, dumpPath string) error {
	if item == nil {
		return fmt.Errorf("redis connection is nil")
	}
	if s.cfg.Features.PlatformMode == "dryrun" {
		return nil
	}
	file, err := os.Open(dumpPath)
	if err != nil {
		return err
	}
	defer file.Close()
	// Validate the entire stream before making any change to the destination.
	if err = readRedisArchive(file, nil); err != nil {
		return err
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	password := ""
	if strings.TrimSpace(item.PasswordEnc) != "" {
		password, err = utils.DecryptString(s.cfg.Security.StorageKey(), item.PasswordEnc)
		if err != nil {
			return err
		}
	}
	port := item.Port
	if port <= 0 {
		port = 6379
	}
	client := redis.NewClient(&redis.Options{Addr: net.JoinHostPort(item.Host, strconv.Itoa(port)), Password: password, DB: item.DB})
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if err := client.FlushDB(ctx).Err(); err != nil {
		return err
	}
	return readRedisArchive(file, func(key string, ttl time.Duration, value []byte) error {
		return client.RestoreReplace(ctx, key, ttl, string(value)).Err()
	})
}

func databaseBelongsToPlatform(item *models.DatabaseConnection, platformID uint) bool {
	if item == nil {
		return false
	}
	return (item.WebsiteID != nil && *item.WebsiteID == platformID) || (item.GoAppID != nil && *item.GoAppID == platformID)
}

func redisBelongsToPlatform(item *models.RedisConnection, platformID uint) bool {
	if item == nil {
		return false
	}
	return (item.WebsiteID != nil && *item.WebsiteID == platformID) || (item.GoAppID != nil && *item.GoAppID == platformID)
}

func backupManifestSummary(manifest platformBackupManifest) string {
	parts := []string{"files"}
	if len(manifest.Databases) == 1 {
		parts = append(parts, "1 database dump")
	} else if len(manifest.Databases) > 1 {
		parts = append(parts, fmt.Sprintf("%d database dumps", len(manifest.Databases)))
	}
	if len(manifest.Redis) == 1 {
		parts = append(parts, "1 redis dump")
	} else if len(manifest.Redis) > 1 {
		parts = append(parts, fmt.Sprintf("%d redis dumps", len(manifest.Redis)))
	}
	return strings.Join(parts, " + ")
}

func findExecutable(names ...string) (string, error) {
	for _, name := range names {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("required executable not found: %s", strings.Join(names, " or "))
}

func runCommandToFile(ctx context.Context, dir string, extraEnv []string, destPath, bin string, args ...string) error {
	out, err := os.OpenFile(destPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, bin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), extraEnv...)
	cmd.Stdout = out
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		_ = out.Close()
		return fmt.Errorf("%s failed: %w: %s", filepath.Base(bin), err, strings.TrimSpace(stderr.String()))
	}
	return out.Close()
}

func runCommandFromFile(ctx context.Context, dir string, extraEnv []string, srcPath, bin string, args ...string) error {
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer in.Close()
	cmdCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, bin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), extraEnv...)
	cmd.Stdin = in
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s failed: %w: %s", filepath.Base(bin), err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func runCommand(ctx context.Context, dir string, extraEnv []string, bin string, args ...string) error {
	cmdCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, bin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), extraEnv...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s failed: %w: %s", filepath.Base(bin), err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
