package repositories

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"deploycp/internal/models"
)

type Repositories struct {
	Users              *UserRepository
	Sessions           *SessionRepository
	UserPlatformAccess *UserPlatformAccessRepository
	Websites           *WebsiteRepository
	SiteUsers          *SiteUserRepository
	GoApps             *GoAppRepository
	Services           *ManagedServiceRepository
	Databases          *DatabaseConnectionRepository
	Redis              *RedisConnectionRepository
	SSL                *SSLCertificateRepository
	Audit              *AuditLogRepository
	Activity           *ActivityLogRepository
	Settings           *SettingRepository
	UserPrefs          *UserPreferenceRepository
	SystemData         *SystemMetricRepository
	NginxSites         *NginxSiteRepository
	HealthChecks       *PlatformHealthRepository
	Backups            *PlatformBackupRepository
	DeployConfigs      *PlatformDeployConfigRepository
	Alerts             *AlertEventRepository
	CronJobs           *CronJobRepository
	Varnish            *VarnishConfigRepository
	IPBlocks           *IPBlockRepository
	BotBlocks          *BotBlockRepository
	BasicAuths         *BasicAuthRepository
	CloudflareConfigs  *CloudflareConfigRepository
	FTPUsers           *FTPUserRepository
	Firewalls          *PanelFirewallRuleRepository
}

func New(db *gorm.DB, secret string) *Repositories {
	return &Repositories{
		Users:              &UserRepository{db},
		Sessions:           &SessionRepository{db},
		UserPlatformAccess: &UserPlatformAccessRepository{db},
		Websites:           &WebsiteRepository{db},
		SiteUsers:          &SiteUserRepository{db},
		GoApps:             &GoAppRepository{db: db, secret: secret},
		Services:           &ManagedServiceRepository{db},
		Databases:          &DatabaseConnectionRepository{db},
		Redis:              &RedisConnectionRepository{db},
		SSL:                &SSLCertificateRepository{db},
		Audit:              &AuditLogRepository{db},
		Activity:           &ActivityLogRepository{db},
		Settings:           &SettingRepository{db},
		UserPrefs:          &UserPreferenceRepository{db},
		SystemData:         &SystemMetricRepository{db},
		NginxSites:         &NginxSiteRepository{db},
		HealthChecks:       &PlatformHealthRepository{db},
		Backups:            &PlatformBackupRepository{db},
		DeployConfigs:      &PlatformDeployConfigRepository{db},
		Alerts:             &AlertEventRepository{db},
		CronJobs:           &CronJobRepository{db},
		Varnish:            &VarnishConfigRepository{db},
		IPBlocks:           &IPBlockRepository{db},
		BotBlocks:          &BotBlockRepository{db},
		BasicAuths:         &BasicAuthRepository{db},
		CloudflareConfigs:  &CloudflareConfigRepository{db},
		FTPUsers:           &FTPUserRepository{db},
		Firewalls:          &PanelFirewallRuleRepository{db},
	}
}

type UserRepository struct{ db *gorm.DB }

func (r *UserRepository) Create(u *models.User) error { return r.db.Create(u).Error }
func (r *UserRepository) List() ([]models.User, error) {
	var items []models.User
	err := r.db.Order("id asc").Find(&items).Error
	return items, err
}
func (r *UserRepository) FirstAdmin() (*models.User, error) {
	var u models.User
	if err := r.db.Where("is_admin = ? OR role = ?", true, "admin").First(&u).Error; err != nil {
		return nil, err
	}
	return &u, nil
}
func (r *UserRepository) FindByID(id uint) (*models.User, error) {
	var u models.User
	if err := r.db.First(&u, id).Error; err != nil {
		return nil, err
	}
	return &u, nil
}
func (r *UserRepository) FindByUsername(username string) (*models.User, error) {
	var u models.User
	if err := r.db.Where("LOWER(username) = LOWER(?)", username).First(&u).Error; err != nil {
		return nil, err
	}
	return &u, nil
}
func (r *UserRepository) FindByEmail(email string) (*models.User, error) {
	var u models.User
	if err := r.db.Where("LOWER(email) = LOWER(?)", email).First(&u).Error; err != nil {
		return nil, err
	}
	return &u, nil
}
func (r *UserRepository) UpdateProfile(u *models.User) error {
	return r.db.Model(u).Select("Name", "Email").Updates(u).Error
}

// CreateAccount commits the requested account flags and site grants together.
func (r *UserRepository) CreateAccount(u *models.User, ids []uint) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		// GORM replaces explicit false booleans with the legacy true defaults on insert.
		admin, active := u.IsAdmin, u.IsActive
		if err := tx.Create(u).Error; err != nil {
			return err
		}
		if u.IsAdmin != admin || u.IsActive != active {
			u.IsAdmin, u.IsActive = admin, active
			if err := tx.Model(u).Select("is_admin", "is_active").Updates(u).Error; err != nil {
				return err
			}
		}
		return (&UserPlatformAccessRepository{tx}).ReplaceForUser(u.ID, ids)
	})
}

// SaveAccount invalidates all outstanding authorizations in the same commit.
func (r *UserRepository) SaveAccount(u *models.User, ids []uint) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		fields := []string{"username", "email", "name", "role", "is_admin", "is_active"}
		// A profile-only edit must not overwrite a concurrent password change.
		if u.PasswordHash != "" {
			fields = append(fields, "password_hash")
		}
		result := tx.Model(&models.User{}).Where("id=?", u.ID).Select(fields).Updates(u)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		if err := (&UserPlatformAccessRepository{tx}).ReplaceForUser(u.ID, ids); err != nil {
			return err
		}
		return tx.Where("user_id=?", u.ID).Delete(&models.AuthSession{}).Error
	})
}
func (r *UserRepository) CreateFirstAdmin(u *models.User) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var admins int64
		if err := tx.Model(&models.User{}).Where("is_admin = ? OR role = ?", true, "admin").Count(&admins).Error; err != nil {
			return err
		}
		if admins != 0 {
			return errors.New("admin already exists")
		}
		return tx.Create(u).Error
	})
}
func (r *UserRepository) Delete(id uint) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id=?", id).Delete(&models.TwoFactor{}).Error; err != nil {
			return err
		}
		if err := tx.Where("user_id=?", id).Delete(&models.AuthSession{}).Error; err != nil {
			return err
		}
		return tx.Delete(&models.User{}, id).Error
	})
}
func (r *UserRepository) UpdatePassword(id uint, previous, hash string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&models.User{}).Where("id = ? AND password_hash = ?", id, previous).Update("password_hash", hash)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		return tx.Where("user_id=?", id).Delete(&models.AuthSession{}).Error
	})
}
func (r *UserRepository) UpdateLastLogin(id uint) error {
	return r.db.Exec("UPDATE users SET last_login_at = CURRENT_TIMESTAMP WHERE id = ?", id).Error
}

type SessionRepository struct{ db *gorm.DB }

func (r *SessionRepository) Create(s *models.AuthSession) error { return r.db.Create(s).Error }
func (r *SessionRepository) DeleteBySessionID(sessionID string) error {
	return r.db.Where("session_id = ?", sessionID).Delete(&models.AuthSession{}).Error
}

// SessionFingerprint identifies a login without exposing the browser cookie.
func SessionFingerprint(sid string) string { return fmt.Sprintf("v1:%x", sha256.Sum256([]byte(sid))) }

func (r *SessionRepository) Active(uid uint, key string) (bool, error) {
	var n int64
	err := r.db.Model(&models.AuthSession{}).Where("user_id=? AND session_id=? AND expires_at>?", uid, key, time.Now().UTC()).Count(&n).Error
	return n != 0, err
}

func (r *SessionRepository) ListActive(uid uint) ([]models.AuthSession, error) {
	var sessions []models.AuthSession
	err := r.db.Where("user_id=? AND session_id LIKE 'v1:%' AND expires_at>?", uid, time.Now().UTC()).Order("id DESC").Find(&sessions).Error
	return sessions, err
}

func (r *SessionRepository) RevokeOthers(uid uint, current string, target uint) error {
	q := r.db.Where("user_id=? AND session_id LIKE 'v1:%' AND session_id<>?", uid, current)
	if target != 0 {
		q = q.Where("id=?", target)
	}
	res := q.Delete(&models.AuthSession{})
	if res.Error != nil {
		return res.Error
	}
	if target != 0 && res.RowsAffected != 1 {
		return fmt.Errorf("session not found or is the current session")
	}
	return nil
}

type UserPlatformAccessRepository struct{ db *gorm.DB }

func (r *UserPlatformAccessRepository) List() ([]models.UserPlatformAccess, error) {
	var items []models.UserPlatformAccess
	err := r.db.Order("id asc").Find(&items).Error
	return items, err
}

func (r *UserPlatformAccessRepository) ListPlatformIDsByUser(userID uint) ([]uint, error) {
	var rows []models.UserPlatformAccess
	if err := r.db.Where("user_id = ?", userID).Order("platform_id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]uint, 0, len(rows))
	for _, row := range rows {
		if row.PlatformID == 0 {
			continue
		}
		out = append(out, row.PlatformID)
	}
	return out, nil
}

func (r *UserPlatformAccessRepository) ReplaceForUser(userID uint, platformIDs []uint) error {
	seen := make(map[uint]struct{}, len(platformIDs))
	clean := make([]uint, 0, len(platformIDs))
	for _, id := range platformIDs {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		clean = append(clean, id)
	}
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", userID).Delete(&models.UserPlatformAccess{}).Error; err != nil {
			return err
		}
		for _, pid := range clean {
			row := models.UserPlatformAccess{UserID: userID, PlatformID: pid}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *UserPlatformAccessRepository) DeleteByUser(userID uint) error {
	return r.db.Where("user_id = ?", userID).Delete(&models.UserPlatformAccess{}).Error
}

type WebsiteRepository struct{ db *gorm.DB }

func (r *WebsiteRepository) List() ([]models.Website, error) {
	var items []models.Website
	err := r.db.Preload("Domains").Preload("SiteUser").Order("id desc").Find(&items).Error
	return items, err
}
func (r *WebsiteRepository) Count() (int64, error) {
	var c int64
	return c, r.db.Model(&models.Website{}).Count(&c).Error
}
func (r *WebsiteRepository) Find(id uint) (*models.Website, error) {
	var item models.Website
	err := r.db.Preload("Domains").Preload("SiteUser").First(&item, id).Error
	if err != nil {
		return nil, err
	}
	return &item, nil
}
func (r *WebsiteRepository) FindDomainOwner(domain string, excludeWebsiteID uint) (*models.WebsiteDomain, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if domain == "" {
		return nil, nil
	}
	var item models.WebsiteDomain
	q := r.db.Where("LOWER(domain) = ?", domain)
	if excludeWebsiteID > 0 {
		q = q.Where("website_id <> ?", excludeWebsiteID)
	}
	if err := q.First(&item).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &item, nil
}
func (r *WebsiteRepository) Create(item *models.Website, domains []string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(item).Error; err != nil {
			return err
		}
		for i, d := range domains {
			if d == "" {
				continue
			}
			dom := models.WebsiteDomain{WebsiteID: item.ID, Domain: d, Primary: i == 0}
			if err := tx.Create(&dom).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
func (r *WebsiteRepository) Update(item *models.Website, domains []string) error {
	// Saving a directory or another setting must not recreate unchanged
	// aliases, discard their SSL state, or promote the first row to primary.
	if len(domains) > 0 && slices.EqualFunc(item.Domains, domains, func(d models.WebsiteDomain, name string) bool {
		return d.ID != 0 && d.WebsiteID == item.ID && d.Domain == name
	}) {
		return r.db.Omit("Domains").Save(item).Error
	}
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(item).Error; err != nil {
			return err
		}
		if err := tx.Where("website_id = ?", item.ID).Delete(&models.WebsiteDomain{}).Error; err != nil {
			return err
		}
		for i, d := range domains {
			if d == "" {
				continue
			}
			dom := models.WebsiteDomain{WebsiteID: item.ID, Domain: d, Primary: i == 0}
			if err := tx.Create(&dom).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
func (r *WebsiteRepository) Delete(id uint) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("website_id = ?", id).Delete(&models.DockerMetric{}).Error; err != nil {
			return err
		}
		if err := tx.Where("website_id = ?", id).Delete(&models.WebsiteDomain{}).Error; err != nil {
			return err
		}
		if err := tx.Where("website_id = ?", id).Delete(&models.NginxSiteConfig{}).Error; err != nil {
			return err
		}
		if err := tx.Where("website_id = ?", id).Delete(&models.PlatformHealthCheck{}).Error; err != nil {
			return err
		}
		if err := tx.Where("website_id = ?", id).Delete(&models.PlatformBackup{}).Error; err != nil {
			return err
		}
		if err := tx.Where("website_id = ?", id).Delete(&models.PlatformDeployConfig{}).Error; err != nil {
			return err
		}
		if err := tx.Where("website_id = ?", id).Delete(&models.AlertEvent{}).Error; err != nil {
			return err
		}
		if err := tx.Where("website_id = ?", id).Delete(&models.CronJob{}).Error; err != nil {
			return err
		}
		if err := tx.Where("website_id = ?", id).Delete(&models.VarnishConfig{}).Error; err != nil {
			return err
		}
		if err := tx.Where("website_id = ?", id).Delete(&models.IPBlock{}).Error; err != nil {
			return err
		}
		if err := tx.Where("website_id = ?", id).Delete(&models.BotBlock{}).Error; err != nil {
			return err
		}
		if err := tx.Where("website_id = ?", id).Delete(&models.BasicAuth{}).Error; err != nil {
			return err
		}
		if err := tx.Where("website_id = ?", id).Delete(&models.CloudflareConfig{}).Error; err != nil {
			return err
		}
		if err := tx.Where("website_id = ?", id).Delete(&models.FTPUser{}).Error; err != nil {
			return err
		}
		if err := tx.Where("website_id = ?", id).Delete(&models.DatabaseConnection{}).Error; err != nil {
			return err
		}
		if err := tx.Where("website_id = ?", id).Delete(&models.RedisConnection{}).Error; err != nil {
			return err
		}
		if err := tx.Where("go_app_id = ?", id).Delete(&models.AppEnvVar{}).Error; err != nil {
			return err
		}
		if err := tx.Where("go_app_id = ?", id).Delete(&models.DatabaseConnection{}).Error; err != nil {
			return err
		}
		if err := tx.Where("go_app_id = ?", id).Delete(&models.RedisConnection{}).Error; err != nil {
			return err
		}
		if err := tx.Where("platform_id = ?", id).Delete(&models.UserPlatformAccess{}).Error; err != nil {
			return err
		}
		return tx.Delete(&models.Website{}, id).Error
	})
}

func (r *WebsiteRepository) CountBySiteUserIDExcept(siteUserID, excludeWebsiteID uint) (int64, error) {
	var count int64
	err := r.db.Model(&models.Website{}).
		Where("site_user_id = ? AND id <> ?", siteUserID, excludeWebsiteID).
		Count(&count).Error
	return count, err
}

type SiteUserRepository struct{ db *gorm.DB }

func (r *SiteUserRepository) List() ([]models.SiteUser, error) {
	var items []models.SiteUser
	err := r.db.Order("id desc").Find(&items).Error
	return items, err
}
func (r *SiteUserRepository) Count() (int64, error) {
	var c int64
	return c, r.db.Model(&models.SiteUser{}).Count(&c).Error
}
func (r *SiteUserRepository) Find(id uint) (*models.SiteUser, error) {
	var item models.SiteUser
	if err := r.db.First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}
func (r *SiteUserRepository) FindByUsername(username string) (*models.SiteUser, error) {
	var item models.SiteUser
	if err := r.db.Where("LOWER(username) = LOWER(?)", username).First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}
func (r *SiteUserRepository) ListByWebsite(websiteID uint) ([]models.SiteUser, error) {
	var items []models.SiteUser
	err := r.db.Where("website_id = ?", websiteID).Order("id asc").Find(&items).Error
	return items, err
}
func (r *SiteUserRepository) Create(item *models.SiteUser) error { return r.db.Create(item).Error }
func (r *SiteUserRepository) Update(item *models.SiteUser) error { return r.db.Save(item).Error }
func (r *SiteUserRepository) Delete(id uint) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.Website{}).Where("site_user_id = ?", id).Update("site_user_id", nil).Error; err != nil {
			return err
		}
		return tx.Delete(&models.SiteUser{}, id).Error
	})
}

type GoAppRepository struct {
	db     *gorm.DB
	secret string
}

// Port checks only need binding metadata, including stopped runtimes.
func (r *GoAppRepository) PortAssignments(port int) ([]models.GoApp, error) {
	var rows []models.GoApp
	err := r.db.Select("id", "name", "host", "port").Where("app_runtime <> '' AND port = ?", port).Find(&rows).Error
	return rows, err
}

// SettingsPlatforms reads the unified platforms table once. Only the
// Services tab needs the protected runtime selection for assignment counts.
func (r *GoAppRepository) SettingsPlatforms(versions bool) ([]models.Website, error) {
	var sites []models.Website
	q := r.db.Select("id", "name", "type", "app_runtime", "shell_runtime", "shell_runtime_version", "php_version").Preload("Domains")
	if versions {
		q = q.Preload("EnvVars", "upper(trim(key)) = ?", "RUNTIME_VERSION")
	}
	if err := q.Order("id desc").Find(&sites).Error; err != nil {
		return nil, err
	}
	for i := range sites {
		if len(sites[i].EnvVars) == 0 {
			continue
		}
		if err := r.openEnvironment(&models.GoApp{ID: sites[i].ID, EnvVars: sites[i].EnvVars}); err != nil {
			return nil, err
		}
	}
	return sites, nil
}

func (r *GoAppRepository) List() ([]models.GoApp, error) {
	var items []models.GoApp
	err := r.db.Preload("EnvVars").Where("app_runtime <> ''").Order("id desc").Find(&items).Error
	if err == nil {
		for i := range items {
			if err := r.openEnvironment(&items[i]); err != nil {
				return nil, err
			}
			if strings.TrimSpace(items[i].AppWorkingDirectory) != "" {
				items[i].WorkingDirectory = items[i].AppWorkingDirectory
			}
			wid := items[i].ID
			items[i].WebsiteID = &wid
		}
	}
	return items, err
}
func (r *GoAppRepository) Count() (int64, error) {
	var c int64
	return c, r.db.Model(&models.GoApp{}).Where("app_runtime <> ''").Count(&c).Error
}
func (r *GoAppRepository) Find(id uint) (*models.GoApp, error) {
	var item models.GoApp
	if err := r.db.Preload("EnvVars").Where("id = ? AND app_runtime <> ''", id).First(&item).Error; err != nil {
		return nil, err
	}
	if err := r.openEnvironment(&item); err != nil {
		return nil, err
	}
	if strings.TrimSpace(item.AppWorkingDirectory) != "" {
		item.WorkingDirectory = item.AppWorkingDirectory
	}
	wid := item.ID
	item.WebsiteID = &wid
	return &item, nil
}
func (r *GoAppRepository) Create(item *models.GoApp, env map[string]string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if item.Type == "" {
			item.Type = "proxy"
		}
		if item.WorkingDirectory == "" {
			item.WorkingDirectory = filepath.Join("./storage/sites", strings.ToLower(strings.ReplaceAll(strings.TrimSpace(item.Name), " ", "-")))
		}
		if item.ProxyTarget == "" {
			item.ProxyTarget = fmt.Sprintf("http://%s:%d", item.Host, item.Port)
		}

		targetID := uint(0)
		if item.WebsiteID != nil && *item.WebsiteID > 0 {
			targetID = *item.WebsiteID
			if err := tx.Model(&models.GoApp{}).Where("id = ?", targetID).Updates(map[string]any{
				"name":                  item.Name,
				"type":                  item.Type,
				"app_runtime":           item.Runtime,
				"execution_mode":        item.ExecutionMode,
				"process_manager":       item.ProcessManager,
				"binary_path":           item.BinaryPath,
				"entry_point":           item.EntryPoint,
				"app_working_directory": item.WorkingDirectory,
				"host":                  item.Host,
				"port":                  item.Port,
				"start_args":            item.StartArgs,
				"health_path":           item.HealthPath,
				"restart_policy":        item.RestartPolicy,
				"workers":               item.Workers,
				"worker_class":          item.WorkerClass,
				"max_memory":            item.MaxMemory,
				"cpu_quota":             item.CPUQuota,
				"timeout":               item.Timeout,
				"exec_mode":             item.ExecMode,
				"stdout_log_path":       item.StdoutLogPath,
				"stderr_log_path":       item.StderrLogPath,
				"service_name":          item.ServiceName,
				"proxy_target":          item.ProxyTarget,
				"enabled":               item.Enabled,
			}).Error; err != nil {
				return err
			}
		} else {
			if err := tx.Omit("EnvVars").Create(item).Error; err != nil {
				return err
			}
			targetID = item.ID
		}
		item.ID = targetID
		wid := targetID
		item.WebsiteID = &wid

		return r.replaceEnvironment(tx, targetID, env)
	})
}
func (r *GoAppRepository) Update(item *models.GoApp, env map[string]string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if item.Type == "" {
			item.Type = "proxy"
		}
		if item.ProxyTarget == "" {
			item.ProxyTarget = fmt.Sprintf("http://%s:%d", item.Host, item.Port)
		}
		updates := map[string]any{
			"name":            item.Name,
			"type":            item.Type,
			"app_runtime":     item.Runtime,
			"execution_mode":  item.ExecutionMode,
			"process_manager": item.ProcessManager,
			"binary_path":     item.BinaryPath,
			"entry_point":     item.EntryPoint,
			"host":            item.Host,
			"port":            item.Port,
			"start_args":      item.StartArgs,
			"health_path":     item.HealthPath,
			"restart_policy":  item.RestartPolicy,
			"workers":         item.Workers,
			"worker_class":    item.WorkerClass,
			"max_memory":      item.MaxMemory,
			"cpu_quota":       item.CPUQuota,
			"timeout":         item.Timeout,
			"exec_mode":       item.ExecMode,
			"stdout_log_path": item.StdoutLogPath,
			"stderr_log_path": item.StderrLogPath,
			"service_name":    item.ServiceName,
			"proxy_target":    item.ProxyTarget,
			"enabled":         item.Enabled,
		}
		if strings.TrimSpace(item.AppWorkingDirectory) != "" {
			updates["app_working_directory"] = item.WorkingDirectory
		} else {
			updates["root_path"] = item.WorkingDirectory
		}
		if err := tx.Model(&models.GoApp{}).Where("id = ? AND app_runtime <> ''", item.ID).Updates(updates).Error; err != nil {
			return err
		}
		return r.replaceEnvironment(tx, item.ID, env)
	})
}
func (r *GoAppRepository) Delete(id uint) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("go_app_id = ?", id).Delete(&models.AppEnvVar{}).Error; err != nil {
			return err
		}
		if err := tx.Where("platform_id = ?", id).Delete(&models.UserPlatformAccess{}).Error; err != nil {
			return err
		}
		return tx.Delete(&models.GoApp{}, id).Error
	})
}

func (r *GoAppRepository) ClearRuntime(id uint) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("go_app_id = ?", id).Delete(&models.AppEnvVar{}).Error; err != nil {
			return err
		}
		return tx.Model(&models.GoApp{}).Where("id = ?", id).Updates(map[string]any{
			"app_runtime":           "",
			"type":                  "static",
			"execution_mode":        "",
			"process_manager":       "",
			"binary_path":           "",
			"entry_point":           "",
			"app_working_directory": "",
			"host":                  "",
			"port":                  0,
			"start_args":            "",
			"health_path":           "",
			"restart_policy":        "",
			"workers":               0,
			"worker_class":          "",
			"max_memory":            "",
			"cpu_quota":             0,
			"timeout":               0,
			"exec_mode":             "",
			"stdout_log_path":       "",
			"stderr_log_path":       "",
			"service_name":          "",
			"proxy_target":          "",
		}).Error
	})
}

func (r *GoAppRepository) FindByWebsiteID(websiteID uint) (*models.GoApp, error) {
	return r.Find(websiteID)
}

func (r *GoAppRepository) ListByWebsiteID(websiteID uint) ([]models.GoApp, error) {
	item, err := r.Find(websiteID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return []models.GoApp{}, nil
		}
		return nil, err
	}
	return []models.GoApp{*item}, nil
}

type ManagedServiceRepository struct{ db *gorm.DB }

// Dependency checks the shared unit before a generic stop or disable. Dedicated
// app and Redis units have their own lifecycle and do not use the shared daemon.
func (r *ManagedServiceRepository) Dependency(unit string) (string, error) {
	if strings.HasPrefix(unit, "deploycp-php") {
		unit = strings.TrimPrefix(unit, "deploycp-")
	}
	const local = "lower(trim(host)) IN ('', 'localhost', '127.0.0.1', '::1')"
	var query *gorm.DB
	var reason string
	switch {
	case unit == "nginx":
		domain := r.db.Model(&models.Setting{}).Select("1").Where("key = ? AND trim(value) <> ''", "panel_custom_domain")
		// Nginx still serves the maintenance response and ACME challenge
		// when a site's application is disabled.
		query = r.db.Model(&models.Website{})
		var inUse bool
		err := r.db.Raw("SELECT EXISTS (?) OR EXISTS (?)", domain, query.Select("1")).Scan(&inUse).Error
		if err != nil || !inUse {
			return "", err
		}
		return "a configured site or the panel hostname", nil
	case strings.HasPrefix(unit, "php") && strings.HasSuffix(unit, "-fpm"):
		reason = "a PHP site with live access"
		query = r.db.Model(&models.Website{}).Where("type = ? AND (enabled = ? OR trim(maintenance_bypass_ips) <> '')", "php", true)
		if unit != "php-fpm" {
			version := strings.TrimSuffix(strings.TrimPrefix(unit, "php"), "-fpm")
			query = query.Where("php_version = ? OR php_version = ''", version)
		}
	case unit == "mysql" || unit == "mysqld" || unit == "mariadb" || unit == "postgresql":
		reason = "a local database connection"
		engines := []string{"mysql", "mariadb"}
		if unit == "postgresql" {
			engines = []string{"postgres", "postgresql"}
		}
		query = r.db.Model(&models.DatabaseConnection{}).Where(local).Where("lower(trim(engine)) IN ?", engines)
	case unit == "redis" || unit == "redis-server":
		reason = "a local Redis connection"
		query = r.db.Model(&models.RedisConnection{}).Where(local).Where("port = ?", 6379)
	case unit == "varnish":
		reason = "an enabled site cache"
		query = r.db.Model(&models.VarnishConfig{}).Where("enabled = ?", true)
	case unit == "proftpd":
		reason = "an active FTP account"
		query = r.db.Model(&models.FTPUser{}).Where("is_active = ?", true)
	case unit == "cron":
		reason = "a scheduled site job"
		query = r.db.Model(&models.CronJob{})
	default:
		return "", nil
	}
	var inUse bool
	err := r.db.Raw("SELECT EXISTS (?)", query.Select("1")).Scan(&inUse).Error
	if err != nil || !inUse {
		return "", err
	}
	return reason, nil
}

// Derive dedicated services from the connection table. This works for existing
// sites and does not leave duplicate service rows after a restore or removal.
func (r *ManagedServiceRepository) LocalRedisServices() ([]models.RedisConnection, error) {
	var items []models.RedisConnection
	err := r.db.Select("id", "label", "port").Where("lower(trim(host)) IN ('','localhost','127.0.0.1','::1') AND port BETWEEN 6380 AND 65535").Find(&items).Error
	return items, err
}

func (r *ManagedServiceRepository) List() ([]models.ManagedService, error) {
	var items []models.ManagedService
	err := r.db.Order("id desc").Find(&items).Error
	return items, err
}
func (r *ManagedServiceRepository) Count() (int64, error) {
	var c int64
	return c, r.db.Model(&models.ManagedService{}).Count(&c).Error
}
func (r *ManagedServiceRepository) FindByName(name string) (*models.ManagedService, error) {
	var item models.ManagedService
	if err := r.db.Where("name = ?", name).First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}
func (r *ManagedServiceRepository) Find(id uint) (*models.ManagedService, error) {
	var item models.ManagedService
	if err := r.db.First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}
func (r *ManagedServiceRepository) Create(item *models.ManagedService) error {
	return r.db.Create(item).Error
}
func (r *ManagedServiceRepository) Update(item *models.ManagedService) error {
	return r.db.Save(item).Error
}

// A service action can finish after an administrator renames or untracks
// the unit. Never save a stale copy of the row or recreate it.
func (r *ManagedServiceRepository) UpdateAutostart(id uint, name string, enabled bool) error {
	return r.db.Model(&models.ManagedService{}).Where("id = ? AND name = ?", id, name).Update("enabled", enabled).Error
}

func (r *ManagedServiceRepository) Upsert(item *models.ManagedService) error {
	var existing models.ManagedService
	err := r.db.Where("name = ?", item.Name).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return r.db.Create(item).Error
	}
	if err != nil {
		return err
	}
	existing.Type = item.Type
	existing.PlatformName = item.PlatformName
	existing.UnitPath = item.UnitPath
	existing.Tags = item.Tags
	existing.Description = item.Description
	existing.Enabled = item.Enabled
	return r.db.Save(&existing).Error
}

func (r *ManagedServiceRepository) DeleteByName(name string) error {
	return r.db.Where("name = ?", name).Delete(&models.ManagedService{}).Error
}
func (r *ManagedServiceRepository) Delete(id uint) error {
	return r.db.Delete(&models.ManagedService{}, id).Error
}

type PlatformHealthRepository struct{ db *gorm.DB }

func (r *PlatformHealthRepository) Create(item *models.PlatformHealthCheck) error {
	return r.db.Create(item).Error
}
func (r *PlatformHealthRepository) HistoryByWebsite(websiteID uint, limit int) ([]models.PlatformHealthCheck, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	var items []models.PlatformHealthCheck
	err := r.db.Where("website_id = ?", websiteID).Order("checked_at desc, id desc").Limit(limit).Find(&items).Error
	return items, err
}

type PlatformBackupRepository struct{ db *gorm.DB }

func (r *PlatformBackupRepository) Create(item *models.PlatformBackup) error {
	return r.db.Create(item).Error
}
func (r *PlatformBackupRepository) Update(item *models.PlatformBackup) error {
	return r.db.Save(item).Error
}
func (r *PlatformBackupRepository) Find(id uint) (*models.PlatformBackup, error) {
	var item models.PlatformBackup
	if err := r.db.First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}
func (r *PlatformBackupRepository) ListByWebsite(websiteID uint) ([]models.PlatformBackup, error) {
	var items []models.PlatformBackup
	err := r.db.Where("website_id = ?", websiteID).Order("created_at desc, id desc").Find(&items).Error
	return items, err
}
func (r *PlatformBackupRepository) Delete(id uint) error {
	return r.db.Delete(&models.PlatformBackup{}, id).Error
}

type PlatformDeployConfigRepository struct{ db *gorm.DB }

func (r *PlatformDeployConfigRepository) FindByWebsite(websiteID uint) (*models.PlatformDeployConfig, error) {
	var item models.PlatformDeployConfig
	if err := r.db.Where("website_id = ?", websiteID).First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}
func (r *PlatformDeployConfigRepository) Upsert(item *models.PlatformDeployConfig) error {
	var existing models.PlatformDeployConfig
	err := r.db.Where("website_id = ?", item.WebsiteID).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return r.db.Create(item).Error
	}
	if err != nil {
		return err
	}
	item.ID = existing.ID
	item.CreatedAt = existing.CreatedAt
	if item.DeployKeyPrivateEnc == "" {
		item.DeployKeyPrivateEnc = existing.DeployKeyPrivateEnc
	}
	if item.DeployKeyPublic == "" {
		item.DeployKeyPublic = existing.DeployKeyPublic
	}
	if item.DeployKeyPath == "" {
		item.DeployKeyPath = existing.DeployKeyPath
	}
	// Results belong to the deploy job, including any result recorded
	// between reading this config and saving the settings form.
	return r.db.Model(item).Select("*").Omit("LastDeployStatus", "LastDeployMessage", "LastDeployAt").Updates(item).Error
}
func (r *PlatformDeployConfigRepository) UpdateDeployResult(websiteID uint, status, message string, at time.Time) error {
	return r.db.Model(&models.PlatformDeployConfig{}).Where("website_id = ?", websiteID).Updates(map[string]any{
		"last_deploy_status":  status,
		"last_deploy_message": message,
		"last_deploy_at":      at,
	}).Error
}

type AlertEventRepository struct{ db *gorm.DB }

func (r *AlertEventRepository) ListOpenByWebsite(websiteID uint) ([]models.AlertEvent, error) {
	var items []models.AlertEvent
	err := r.db.Where("website_id = ? AND status = ?", websiteID, "open").Order("opened_at desc, id desc").Find(&items).Error
	return items, err
}
func (r *AlertEventRepository) ListRecentByWebsite(websiteID uint, limit int) ([]models.AlertEvent, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	var items []models.AlertEvent
	err := r.db.Where("website_id = ?", websiteID).Order("opened_at desc, id desc").Limit(limit).Find(&items).Error
	return items, err
}
func (r *AlertEventRepository) OpenOrUpdate(websiteID uint, typ, severity, message string, openedAt time.Time) (*models.AlertEvent, bool, error) {
	var existing models.AlertEvent
	err := r.db.Where("website_id = ? AND type = ? AND status = ?", websiteID, typ, "open").First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		item := &models.AlertEvent{WebsiteID: websiteID, Type: typ, Severity: severity, Status: "open", Message: message, OpenedAt: openedAt}
		return item, true, r.db.Create(item).Error
	}
	if err != nil {
		return nil, false, err
	}
	existing.Severity = severity
	existing.Message = message
	return &existing, false, r.db.Save(&existing).Error
}
func (r *AlertEventRepository) Resolve(websiteID uint, typ string, closedAt time.Time) error {
	return r.db.Model(&models.AlertEvent{}).
		Where("website_id = ? AND type = ? AND status = ?", websiteID, typ, "open").
		Updates(map[string]any{"status": "resolved", "closed_at": closedAt}).Error
}

type DatabaseConnectionRepository struct{ db *gorm.DB }

func (r *DatabaseConnectionRepository) List() ([]models.DatabaseConnection, error) {
	var items []models.DatabaseConnection
	err := r.db.Order("id desc").Find(&items).Error
	return items, err
}

// Include unassigned legacy connections for the existing label matching rules.
func (r *DatabaseConnectionRepository) ForWebsite(id uint) ([]models.DatabaseConnection, error) {
	var items []models.DatabaseConnection
	err := r.db.Where("website_id = ? OR (website_id IS NULL AND go_app_id IS NULL)", id).Order("id desc").Find(&items).Error
	return items, err
}
func (r *DatabaseConnectionRepository) Count() (int64, error) {
	var c int64
	return c, r.db.Model(&models.DatabaseConnection{}).Count(&c).Error
}
func (r *DatabaseConnectionRepository) Find(id uint) (*models.DatabaseConnection, error) {
	var item models.DatabaseConnection
	if err := r.db.First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}
func (r *DatabaseConnectionRepository) Create(item *models.DatabaseConnection) error {
	return r.db.Create(item).Error
}
func (r *DatabaseConnectionRepository) Update(item *models.DatabaseConnection) error {
	return r.db.Save(item).Error
}
func (r *DatabaseConnectionRepository) Delete(id uint) error {
	return r.db.Delete(&models.DatabaseConnection{}, id).Error
}

func (r *DatabaseConnectionRepository) ListByWebsiteID(websiteID uint) ([]models.DatabaseConnection, error) {
	var items []models.DatabaseConnection
	err := r.db.Where("website_id = ?", websiteID).Order("id desc").Find(&items).Error
	return items, err
}

func (r *DatabaseConnectionRepository) ListByGoAppID(goAppID uint) ([]models.DatabaseConnection, error) {
	var items []models.DatabaseConnection
	err := r.db.Where("go_app_id = ?", goAppID).Order("id desc").Find(&items).Error
	return items, err
}

type RedisConnectionRepository struct{ db *gorm.DB }

func (r *RedisConnectionRepository) List() ([]models.RedisConnection, error) {
	var items []models.RedisConnection
	err := r.db.Order("id desc").Find(&items).Error
	return items, err
}

// Include unassigned legacy connections for the existing label matching rules.
func (r *RedisConnectionRepository) ForWebsite(id uint) ([]models.RedisConnection, error) {
	var items []models.RedisConnection
	err := r.db.Where("website_id = ? OR (website_id IS NULL AND go_app_id IS NULL)", id).Order("id desc").Find(&items).Error
	return items, err
}
func (r *RedisConnectionRepository) Count() (int64, error) {
	var c int64
	return c, r.db.Model(&models.RedisConnection{}).Count(&c).Error
}
func (r *RedisConnectionRepository) Find(id uint) (*models.RedisConnection, error) {
	var item models.RedisConnection
	if err := r.db.First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}
func (r *RedisConnectionRepository) Create(item *models.RedisConnection) error {
	return r.db.Create(item).Error
}
func (r *RedisConnectionRepository) Update(item *models.RedisConnection) error {
	return r.db.Save(item).Error
}
func (r *RedisConnectionRepository) Delete(id uint) error {
	return r.db.Delete(&models.RedisConnection{}, id).Error
}

func (r *RedisConnectionRepository) ListByWebsiteID(websiteID uint) ([]models.RedisConnection, error) {
	var items []models.RedisConnection
	err := r.db.Where("website_id = ?", websiteID).Order("id desc").Find(&items).Error
	return items, err
}

func (r *RedisConnectionRepository) ListByGoAppID(goAppID uint) ([]models.RedisConnection, error) {
	var items []models.RedisConnection
	err := r.db.Where("go_app_id = ?", goAppID).Order("id desc").Find(&items).Error
	return items, err
}

type SSLCertificateRepository struct{ db *gorm.DB }

func (r *SSLCertificateRepository) LastRenewFailure(cert models.SSLCertificate) *time.Time {
	var rows []models.AuditLog
	query := r.db.Select("created_at").Where("resource=? AND resource_id=? AND action=?", "ssl_certificate", fmt.Sprint(cert.ID), "tls.renew.failed")
	if query.Order("id desc").Limit(1).Find(&rows).Error == nil && len(rows) > 0 && rows[0].CreatedAt.After(cert.UpdatedAt) {
		return &rows[0].CreatedAt
	}
	return nil
}
func (r *SSLCertificateRepository) List() ([]models.SSLCertificate, error) {
	var items []models.SSLCertificate
	err := r.db.Order("id desc").Find(&items).Error
	return items, err
}
func (r *SSLCertificateRepository) Create(item *models.SSLCertificate) error {
	return r.db.Create(item).Error
}
func (r *SSLCertificateRepository) Update(item *models.SSLCertificate) error {
	return r.db.Save(item).Error
}
func (r *SSLCertificateRepository) Delete(id uint) error {
	return r.db.Delete(&models.SSLCertificate{}, id).Error
}

type AuditLogRepository struct{ db *gorm.DB }

func (r *AuditLogRepository) Create(item *models.AuditLog) error { return r.db.Create(item).Error }
func (r *AuditLogRepository) List(limit int) ([]models.AuditLog, error) {
	var items []models.AuditLog
	err := r.db.Order("id desc").Limit(limit).Find(&items).Error
	return items, err
}

// Site diagnostics expose only event times and action names.
func (r *AuditLogRepository) SiteActivity(site, app uint, lines int) ([]models.AuditLog, error) {
	var events []models.AuditLog
	q := r.db.Select("action", "created_at").Where("resource = ? AND resource_id = ?", "website", fmt.Sprint(site))
	if app != 0 {
		q = q.Or("resource = ? AND resource_id = ?", "app", fmt.Sprint(app))
	}
	err := q.Order("id DESC").Limit(min(max(1, lines), 2000)).Find(&events).Error
	return events, err
}

func (r *AuditLogRepository) Count() (int64, error) {
	var count int64
	err := r.db.Model(&models.AuditLog{}).Count(&count).Error
	return count, err
}

// AuditFilter is applied before both counting and paging the admin activity log.
type AuditFilter struct {
	Event, Actor string
	Start, End   time.Time
}

func (r *AuditLogRepository) filtered(filter AuditFilter) *gorm.DB {
	query := r.db.Model(&models.AuditLog{})
	if filter.Event != "" {
		query = query.Where("instr(lower(action), lower(?)) > 0 OR instr(lower(resource), lower(?)) > 0 OR instr(lower(resource_id), lower(?)) > 0", filter.Event, filter.Event, filter.Event)
	}
	if filter.Actor == "system" {
		query = query.Where("actor_user_id IS NULL")
	} else if filter.Actor != "" {
		query = query.Where("actor_user_id = ?", filter.Actor)
	}
	if !filter.Start.IsZero() {
		// Older SQLite rows include local UTC offsets. Bound the index scan
		// first, then compare instants so an offset cannot change the day.
		// SQLite rounds subseconds to milliseconds. Drop the fraction before
		// converting the stored timestamp so 23:59:59.999999 stays in its day.
		const second = "unixepoch(substr(created_at,1,19) || CASE WHEN substr(created_at,-6,1) IN ('+','-') THEN substr(created_at,-6) ELSE '' END)"
		query = query.Where("created_at >= ? AND created_at < ? AND "+second+" BETWEEN ? AND ?",
			filter.Start.UTC().Add(-15*time.Hour), filter.End.UTC().Add(15*time.Hour), filter.Start.Unix(), filter.End.Unix()-1)
	}
	return query
}

// Stream complete exports without loading the full activity table. A site
// export cannot include other resources, client addresses or payloads.
func (r *AuditLogRepository) ExportActivity(ctx context.Context, filter AuditFilter, site, app uint, emit func(models.AuditLog) error) error {
	q := r.filtered(filter).WithContext(ctx)
	if site != 0 {
		scope := r.db.Where("resource=? AND resource_id=?", "website", fmt.Sprint(site))
		if app != 0 {
			scope = scope.Or("resource=? AND resource_id=?", "app", fmt.Sprint(app))
		}
		q = q.Select("id", "created_at", "action").Where(scope)
	}
	var batch []models.AuditLog
	return q.FindInBatches(&batch, 250, func(_ *gorm.DB, _ int) error {
		for _, event := range batch {
			if err := emit(event); err != nil {
				return err
			}
		}
		return nil
	}).Error
}

func (r *AuditLogRepository) FilterPage(filter AuditFilter, limit, offset int) ([]models.AuditLog, int64, error) {
	query := r.filtered(filter)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []models.AuditLog
	err := query.Order("id desc").Limit(limit).Offset(offset).Find(&items).Error
	return items, total, err
}

type ActivityLogRepository struct{ db *gorm.DB }

func (r *ActivityLogRepository) Create(item *models.ActivityLog) error {
	return r.db.Create(item).Error
}
func (r *ActivityLogRepository) List(limit int) ([]models.ActivityLog, error) {
	var items []models.ActivityLog
	err := r.db.Order("id desc").Limit(limit).Find(&items).Error
	return items, err
}

type NginxSiteRepository struct{ db *gorm.DB }

func (r *NginxSiteRepository) FindByWebsite(websiteID uint) (*models.NginxSiteConfig, error) {
	var item models.NginxSiteConfig
	err := r.db.Where("website_id = ?", websiteID).First(&item).Error
	if err != nil {
		return nil, err
	}
	return &item, nil
}
func (r *NginxSiteRepository) Upsert(item *models.NginxSiteConfig) error {
	var existing models.NginxSiteConfig
	err := r.db.Where("website_id = ?", item.WebsiteID).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return r.db.Create(item).Error
	}
	if err != nil {
		return err
	}
	existing.ConfigPath = item.ConfigPath
	existing.EnabledPath = item.EnabledPath
	existing.Checksum = item.Checksum
	existing.Enabled = item.Enabled
	existing.LastValidatedAt = item.LastValidatedAt
	return r.db.Save(&existing).Error
}

func (r *NginxSiteRepository) DeleteByWebsite(websiteID uint) error {
	return r.db.Where("website_id = ?", websiteID).Delete(&models.NginxSiteConfig{}).Error
}

type SettingRepository struct{ db *gorm.DB }

func (r *SettingRepository) Set(key, value string, secret bool) error {
	var item models.Setting
	err := r.db.Where("key = ?", key).First(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return r.db.Create(&models.Setting{Key: key, Value: value, Secret: secret}).Error
	}
	if err != nil {
		return err
	}
	item.Value = value
	item.Secret = secret
	return r.db.Save(&item).Error
}

// Read both defaults with one query, including on unauthenticated pages.
func (r *SettingRepository) Appearance() (theme, accent string) {
	var rows []models.Setting
	if r.db.Select("key", "value").Where("key IN ?", []string{"theme", "panel_accent"}).Find(&rows).Error == nil {
		for _, row := range rows {
			if row.Key == "theme" {
				theme = row.Value
			} else {
				accent = row.Value
			}
		}
	}
	return
}

// A panel change also returns the administrator who made it to the default.
// Other accounts keep any explicit profile preference.
func (r *SettingRepository) SetPanelAccent(uid uint, accent string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := (&SettingRepository{tx}).Set("panel_accent", accent, false); err != nil {
			return err
		}
		return (&UserPreferenceRepository{tx}).ClearAccent(uid)
	})
}

func (r *UserPreferenceRepository) ClearAccent(uid uint) error {
	return r.db.Where("user_id = ? AND key = ?", uid, "ui_accent").Delete(&models.UserPreference{}).Error
}

func (r *SettingRepository) Get(key string) (string, error) {
	var item models.Setting
	// Optional settings are routinely absent on upgraded installations.
	// Preserve the missing-key contract without logging a query error per request.
	result := r.db.Where("key = ?", key).Order("id").Limit(1).Find(&item)
	if result.Error != nil {
		return "", result.Error
	}
	if result.RowsAffected == 0 {
		return "", gorm.ErrRecordNotFound
	}
	return item.Value, nil
}

// A version, release link and check timestamp must describe the same check.
func (r *SettingRepository) SaveReleaseCheck(values map[string]string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		settings := &SettingRepository{tx}
		for key, value := range values {
			if err := settings.Set(key, value, false); err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *SettingRepository) SavePanelPolicy(values map[string]string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		settings := &SettingRepository{tx}
		if values["panel_basic_auth_enabled"] == "true" && values["panel_basic_auth_password_hash"] == "" {
			hash, err := settings.Get("panel_basic_auth_password_hash")
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			if strings.TrimSpace(hash) == "" {
				return errors.New("basic auth password is required before enabling")
			}
		}
		for key, value := range values {
			if err := settings.Set(key, value, key == "panel_basic_auth_password_hash"); err != nil {
				return err
			}
		}
		return nil
	})
}

// Read all access restrictions from one SQLite snapshot. A failed query
// must never be interpreted as a disabled policy.
func (r *SettingRepository) PanelPolicy() (map[string]string, error) {
	policy := map[string]string{"panel_basic_auth_enabled": "false", "panel_rate_limit_enabled": "true", "panel_rate_limit_per_min": "300", "panel_robots_block_enabled": "true"}
	var items []models.Setting
	if err := r.db.Select("key", "value").Where("key IN ?", []string{"panel_ip_allowlist", "panel_ip_denylist", "panel_user_agent_denylist", "panel_basic_auth_enabled", "panel_basic_auth_username", "panel_basic_auth_password_hash", "panel_rate_limit_enabled", "panel_rate_limit_per_min", "panel_robots_block_enabled"}).Find(&items).Error; err != nil {
		return nil, err
	}
	for _, v := range items {
		policy[v.Key] = strings.TrimSpace(v.Value)
	}
	return policy, nil
}

func (r *SettingRepository) List() ([]models.Setting, error) {
	var items []models.Setting
	err := r.db.Order("key asc").Find(&items).Error
	return items, err
}

type UserPreferenceRepository struct{ db *gorm.DB }

func (r *UserPreferenceRepository) Set(userID uint, key, value string) error {
	var item models.UserPreference
	err := r.db.Where("user_id = ? AND key = ?", userID, key).First(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return r.db.Create(&models.UserPreference{
			UserID: userID,
			Key:    key,
			Value:  value,
		}).Error
	}
	if err != nil {
		return err
	}
	item.Value = value
	return r.db.Save(&item).Error
}

func (r *UserPreferenceRepository) Get(userID uint, key string) (string, error) {
	var item models.UserPreference
	result := r.db.Where("user_id = ? AND key = ?", userID, key).Order("id").Limit(1).Find(&item)
	if result.Error != nil {
		return "", result.Error
	}
	if result.RowsAffected == 0 {
		return "", gorm.ErrRecordNotFound
	}
	return item.Value, nil
}

type SystemMetricRepository struct{ db *gorm.DB }

func (r *SystemMetricRepository) Create(item *models.SystemMetricSnapshot) error {
	return r.db.Create(item).Error
}

func (r *SystemMetricRepository) ListSince(since time.Time, max int) ([]models.SystemMetricSnapshot, error) {
	var items []models.SystemMetricSnapshot
	query := r.db.Where("created_at >= ? AND julianday(created_at) >= julianday(?)", since.UTC().Add(-15*time.Hour), since.UTC()).Order("julianday(created_at), id")
	if max > 0 {
		query = query.Limit(max)
	}
	err := query.Find(&items).Error
	return items, err
}

// PruneHistory shares the hourly metrics sweep. Bound each write transaction
// so an old backlog cannot monopolize the SQLite writer.
func (r *SystemMetricRepository) PruneHistory(now time.Time) error {
	now = now.UTC()
	for _, q := range []struct {
		sql    string
		before time.Time
	}{
		{"DELETE FROM auth_sessions WHERE id IN (SELECT id FROM auth_sessions WHERE expires_at <= ? ORDER BY expires_at LIMIT 5000)", now},
		{"DELETE FROM operation_jobs WHERE id IN (SELECT id FROM operation_jobs WHERE julianday(created_at) < julianday(?) AND state NOT IN ('queued','running') ORDER BY created_at LIMIT 5000)", now.AddDate(0, 0, -30)},
		{"DELETE FROM activity_logs WHERE id IN (SELECT id FROM activity_logs WHERE julianday(created_at) < julianday(?) ORDER BY created_at LIMIT 5000)", now.AddDate(0, 0, -30)},
		{"DELETE FROM audit_logs WHERE id IN (SELECT id FROM audit_logs WHERE julianday(created_at) < julianday(?) ORDER BY created_at LIMIT 5000)", now.AddDate(0, 0, -90)},
	} {
		if err := r.db.Exec(q.sql, q.before).Error; err != nil {
			return err
		}
	}
	return r.db.Exec("PRAGMA wal_checkpoint(PASSIVE)").Error
}

func (r *SystemMetricRepository) DeleteOlderThan(before time.Time) error {
	return r.db.Where("created_at < ? AND julianday(created_at) < julianday(?)", before.UTC().Add(15*time.Hour), before.UTC()).Delete(&models.SystemMetricSnapshot{}).Error
}

// ── CronJob ──

type CronJobRepository struct{ db *gorm.DB }

func (r *CronJobRepository) ListByWebsite(websiteID uint) ([]models.CronJob, error) {
	var items []models.CronJob
	err := r.db.Where("website_id = ?", websiteID).Order("id desc").Find(&items).Error
	return items, err
}
func (r *CronJobRepository) Create(item *models.CronJob) error { return r.db.Create(item).Error }
func (r *CronJobRepository) FindForWebsite(siteID, id uint) (*models.CronJob, error) {
	var job models.CronJob
	if err := r.db.Where("website_id = ? AND id = ?", siteID, id).First(&job).Error; err != nil {
		return nil, err
	}
	return &job, nil
}

func (r *CronJobRepository) UpdateForWebsite(job *models.CronJob) error {
	result := r.db.Model(&models.CronJob{}).Where("website_id = ? AND id = ?", job.WebsiteID, job.ID).
		Updates(map[string]any{"schedule": job.Schedule, "command": job.Command})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *CronJobRepository) Delete(id uint) error {
	return r.db.Delete(&models.CronJob{}, id).Error
}

func (r *CronJobRepository) DeleteByWebsite(websiteID uint) error {
	return r.db.Where("website_id = ?", websiteID).Delete(&models.CronJob{}).Error
}

// ── VarnishConfig ──

type VarnishConfigRepository struct{ db *gorm.DB }

func (r *VarnishConfigRepository) FindByWebsite(websiteID uint) (*models.VarnishConfig, error) {
	var item models.VarnishConfig
	err := r.db.Where("website_id = ?", websiteID).First(&item).Error
	if err != nil {
		return nil, err
	}
	return &item, nil
}
func (r *VarnishConfigRepository) Upsert(item *models.VarnishConfig) error {
	var existing models.VarnishConfig
	err := r.db.Where("website_id = ?", item.WebsiteID).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return r.db.Create(item).Error
	}
	if err != nil {
		return err
	}
	existing.Enabled = item.Enabled
	existing.Server = item.Server
	existing.CacheLifetime = item.CacheLifetime
	existing.CacheTagPrefix = item.CacheTagPrefix
	existing.ExcludedParams = item.ExcludedParams
	existing.Excludes = item.Excludes
	return r.db.Save(&existing).Error
}

func (r *VarnishConfigRepository) DeleteByWebsite(websiteID uint) error {
	return r.db.Where("website_id = ?", websiteID).Delete(&models.VarnishConfig{}).Error
}

// ── IPBlock ──

type IPBlockRepository struct{ db *gorm.DB }

func (r *IPBlockRepository) ListByWebsite(websiteID uint) ([]models.IPBlock, error) {
	var items []models.IPBlock
	err := r.db.Where("website_id = ?", websiteID).Order("id asc").Find(&items).Error
	return items, err
}
func (r *IPBlockRepository) Create(item *models.IPBlock) error { return r.db.Create(item).Error }
func (r *IPBlockRepository) Delete(id uint) error {
	return r.db.Delete(&models.IPBlock{}, id).Error
}

func (r *IPBlockRepository) DeleteByWebsite(websiteID uint) error {
	return r.db.Where("website_id = ?", websiteID).Delete(&models.IPBlock{}).Error
}

// ── BotBlock ──

type BotBlockRepository struct{ db *gorm.DB }

func (r *BotBlockRepository) ListByWebsite(websiteID uint) ([]models.BotBlock, error) {
	var items []models.BotBlock
	err := r.db.Where("website_id = ?", websiteID).Order("id desc").Find(&items).Error
	return items, err
}
func (r *BotBlockRepository) Create(item *models.BotBlock) error { return r.db.Create(item).Error }
func (r *BotBlockRepository) Delete(id uint) error {
	return r.db.Delete(&models.BotBlock{}, id).Error
}

func (r *BotBlockRepository) DeleteByWebsite(websiteID uint) error {
	return r.db.Where("website_id = ?", websiteID).Delete(&models.BotBlock{}).Error
}

// ── BasicAuth ──

type BasicAuthRepository struct{ db *gorm.DB }

func (r *BasicAuthRepository) FindByWebsite(websiteID uint) (*models.BasicAuth, error) {
	var item models.BasicAuth
	err := r.db.Where("website_id = ?", websiteID).First(&item).Error
	if err != nil {
		return nil, err
	}
	return &item, nil
}
func (r *BasicAuthRepository) Upsert(item *models.BasicAuth) error {
	var existing models.BasicAuth
	err := r.db.Where("website_id = ?", item.WebsiteID).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return r.db.Create(item).Error
	}
	if err != nil {
		return err
	}
	existing.Enabled = item.Enabled
	existing.Username = item.Username
	if strings.TrimSpace(item.PasswordEnc) != "" {
		existing.PasswordEnc = item.PasswordEnc
	}
	existing.WhitelistedIPs = item.WhitelistedIPs
	return r.db.Save(&existing).Error
}

func (r *BasicAuthRepository) DeleteByWebsite(websiteID uint) error {
	return r.db.Where("website_id = ?", websiteID).Delete(&models.BasicAuth{}).Error
}

// ── CloudflareConfig ──

type CloudflareConfigRepository struct{ db *gorm.DB }

func (r *CloudflareConfigRepository) FindByWebsite(websiteID uint) (*models.CloudflareConfig, error) {
	var item models.CloudflareConfig
	if err := r.db.Where("website_id = ?", websiteID).First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *CloudflareConfigRepository) Upsert(item *models.CloudflareConfig) error {
	var existing models.CloudflareConfig
	err := r.db.Where("website_id = ?", item.WebsiteID).First(&existing).Error
	if err == nil {
		existing.Enabled = item.Enabled
		return r.db.Save(&existing).Error
	}
	return r.db.Create(item).Error
}

func (r *CloudflareConfigRepository) DeleteByWebsite(websiteID uint) error {
	return r.db.Where("website_id = ?", websiteID).Delete(&models.CloudflareConfig{}).Error
}

// ── FTPUser ──

type FTPUserRepository struct{ db *gorm.DB }

func (r *FTPUserRepository) List() ([]models.FTPUser, error) {
	var items []models.FTPUser
	err := r.db.Order("id desc").Find(&items).Error
	return items, err
}

func (r *FTPUserRepository) ListByWebsite(websiteID uint) ([]models.FTPUser, error) {
	var items []models.FTPUser
	err := r.db.Where("website_id = ?", websiteID).Order("id desc").Find(&items).Error
	return items, err
}
func (r *FTPUserRepository) Find(id uint) (*models.FTPUser, error) {
	var item models.FTPUser
	if err := r.db.First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}
func (r *FTPUserRepository) FindByUsername(username string) (*models.FTPUser, error) {
	var item models.FTPUser
	if err := r.db.Where("LOWER(username) = LOWER(?)", username).First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}
func (r *FTPUserRepository) Create(item *models.FTPUser) error { return r.db.Create(item).Error }
func (r *FTPUserRepository) Update(item *models.FTPUser) error { return r.db.Save(item).Error }
func (r *FTPUserRepository) Delete(id uint) error {
	return r.db.Delete(&models.FTPUser{}, id).Error
}

func (r *FTPUserRepository) DeleteByWebsite(websiteID uint) error {
	return r.db.Where("website_id = ?", websiteID).Delete(&models.FTPUser{}).Error
}

type PanelFirewallRuleRepository struct{ db *gorm.DB }

func (r *PanelFirewallRuleRepository) List() ([]models.PanelFirewallRule, error) {
	var items []models.PanelFirewallRule
	err := r.db.Order("id desc").Find(&items).Error
	return items, err
}

func (r *PanelFirewallRuleRepository) Find(id uint) (*models.PanelFirewallRule, error) {
	var item models.PanelFirewallRule
	if err := r.db.First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *PanelFirewallRuleRepository) Create(item *models.PanelFirewallRule) error {
	// GORM substitutes the column default (true) for a false boolean on insert.
	enabled := item.Enabled
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(item).Error; err != nil || enabled {
			return err
		}
		return tx.Model(item).Update("enabled", false).Error
	})
}

func (r *PanelFirewallRuleRepository) Update(item *models.PanelFirewallRule) error {
	result := r.db.Model(item).Select("name", "protocol", "port", "source", "action", "description", "enabled").Updates(item)
	if result.Error == nil && result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return result.Error
}

func (r *PanelFirewallRuleRepository) Delete(id uint) error {
	result := r.db.Delete(&models.PanelFirewallRule{}, id)
	if result.Error == nil && result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return result.Error
}

func ParseID(v string) (uint, error) {
	id, err := strconv.ParseUint(v, 10, strconv.IntSize)
	if err != nil || id == 0 {
		return 0, fmt.Errorf("invalid id")
	}
	return uint(id), nil
}
