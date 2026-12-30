package repositories

import (
	"errors"
	"strconv"

	"deploycp/internal/models"
	"gorm.io/gorm"
)

// Reserve the domain, platform and username before touching the host. A
// failed host operation rolls all three reservations back together.
func (r *WebsiteRepository) Provision(site *models.Website, domain string, owner *models.SiteUser, create func() error) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := (&WebsiteRepository{db: tx}).Create(site, []string{domain}); err != nil {
			return err
		}
		if owner.Username == "" {
			owner.Username = "dcp" + strconv.FormatUint(uint64(site.ID), 10)
		}
		owner.WebsiteID = &site.ID
		ssh := owner.SSHEnabled
		if err := tx.Create(owner).Error; err != nil {
			return err
		}
		site.SiteUserID = &owner.ID
		if err := tx.Model(site).Update("site_user_id", owner.ID).Error; err != nil {
			return err
		}
		owner.SSHEnabled = ssh
		if err := create(); err != nil {
			return err
		}
		return tx.Model(owner).Select("UID", "GID", "SSHEnabled").Updates(owner).Error
	})
}

func (r *GoAppRepository) AttachAt(site *models.Website, app *models.GoApp, env map[string]string, attach func() error) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&models.Website{}).Where("id = ? AND type = 'static' AND COALESCE(app_runtime,'') = '' AND shell_runtime = ? AND root_path = ? AND updated_at = ?", *app.WebsiteID, app.Runtime, site.RootPath, site.UpdatedAt).Update("type", "proxy")
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("platform already linked or unavailable")
		}
		// A linked app shares the website row. Starting its unit must not
		// change the site's display name or take it out of maintenance.
		app.Name, app.Enabled = site.Name, site.Enabled
		if err := (&GoAppRepository{db: tx, secret: r.secret}).Create(app, env); err != nil {
			return err
		}
		return attach()
	})
}

// Explicitly preserve an unchecked restart box even on the first insert.
func (r *PlatformDeployConfigRepository) SaveManaged(cfg *models.PlatformDeployConfig) error {
	restart := cfg.RestartAfterDeploy
	return r.db.Transaction(func(tx *gorm.DB) error {
		var current models.PlatformDeployConfig
		err := tx.Where("website_id = ?", cfg.WebsiteID).First(&current).Error
		if err == nil && current.DeployKeyPrivateEnc != "" && cfg.DeployKeyPrivateEnc != "" && cfg.DeployKeyPrivateEnc != current.DeployKeyPrivateEnc {
			return errors.New("deploy key changed, refresh before saving")
		}
		if err != nil && err != gorm.ErrRecordNotFound {
			return err
		}
		if err := (&PlatformDeployConfigRepository{db: tx}).Upsert(cfg); err != nil {
			return err
		}
		return tx.Model(cfg).Update("restart_after_deploy", restart).Error
	})
}

func (r *FTPUserRepository) CreateVirtual(item *models.FTPUser, create func() error) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(item).Error; err != nil {
			return err
		}
		return create()
	})
}

// Persist only the editable fields. Keep domain IDs and owner associations intact.
func (r *WebsiteRepository) EditManaged(site *models.Website, change func() error) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&models.Website{}).Where("id = ? AND site_user_id = ? AND root_path = ? AND updated_at = ?", site.ID, site.SiteUser.ID, site.RootPath, site.UpdatedAt).Select("Name", "Enabled", "MaintenanceBypassIPs", "MaintenanceMessage", "PublicSubpath", "PHPVersion", "PhpSettings", "CustomDirectives", "ClientMaxBodySize", "ShellRuntimeVersion").Updates(site)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("platform changed during edit")
		}
		return change()
	})
}

func (r *GoAppRepository) EditManaged(app *models.GoApp, env map[string]string, change func() error) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&models.Website{}).Where("id = ? AND type='proxy' AND app_runtime=? AND service_name=? AND updated_at=?", app.ID, app.Runtime, app.ServiceName, app.UpdatedAt).Update("shell_runtime_version", env["RUNTIME_VERSION"])
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("linked runtime changed during edit")
		}
		if err := (&GoAppRepository{db: tx, secret: r.secret}).Update(app, env); err != nil {
			return err
		}
		return change()
	})
}

// Reserve the database mutation first. Host refusal rolls back all related rows.
func (r *WebsiteRepository) RetireManaged(site *models.Website, whole bool, change func() error) error {
	if site == nil || site.SiteUser == nil || change == nil {
		return errors.New("missing managed site or owner")
	}
	return r.db.Transaction(func(tx *gorm.DB) error {
		var current models.Website
		if err := tx.Where("id=? AND updated_at=? AND site_user_id=? AND root_path=?", site.ID, site.UpdatedAt, site.SiteUser.ID, site.RootPath).First(&current).Error; err != nil {
			return err
		}
		if !whole {
			if site.AppRuntime == "" {
				return errors.New("no linked runtime")
			}
			if err := (&GoAppRepository{db: tx}).ClearRuntime(site.ID); err != nil {
				return err
			}
			return change()
		}
		if err := (&WebsiteRepository{db: tx}).CheckRetirement(site); err != nil {
			return err
		}
		if err := tx.Where("domain = ? AND cert_path LIKE ?", site.ManagedDomain(), "/var/lib/deploycp/registry/dcp-"+strconv.FormatUint(uint64(site.ID), 10)+"-%").Delete(&models.SSLCertificate{}).Error; err != nil {
			return err
		}
		if err := (&WebsiteRepository{db: tx}).Delete(site.ID); err != nil {
			return err
		}
		result := tx.Where("id = ? AND website_id = ?", site.SiteUser.ID, site.ID).Delete(&models.SiteUser{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("site owner association changed")
		}
		return change()
	})
}

// Repeat the batch preflight inside the deletion transaction.
func (r *WebsiteRepository) CheckRetirement(site *models.Website) error {
	if site == nil || site.SiteUser == nil || site.SiteUser.WebsiteID == nil || *site.SiteUser.WebsiteID != site.ID {
		return errors.New("site owner association changed")
	}
	tx := r.db
	var count int64
	owner := site.SiteUser
	if err := tx.Model(&models.SiteUser{}).Where("id = ? AND website_id = ? AND username = ? AND updated_at = ?", owner.ID, site.ID, owner.Username, owner.UpdatedAt).Count(&count).Error; err != nil {
		return err
	}
	if count != 1 {
		return errors.New("site owner changed, refresh before deleting")
	}
	for _, model := range []any{&models.DatabaseConnection{}, &models.RedisConnection{}, &models.FTPUser{}, &models.CronJob{}, &models.SiteUser{}} {
		query := tx.Model(model).Where("website_id = ?", site.ID)
		switch model.(type) {
		case *models.DatabaseConnection, *models.RedisConnection:
			query = query.Or("go_app_id = ?", site.ID)
		case *models.SiteUser:
			query = query.Where("id <> ?", site.SiteUser.ID)
		}
		if err := query.Count(&count).Error; err != nil {
			return err
		}
		if count != 0 {
			return errors.New("remove linked databases, Redis, FTP, cron jobs and additional accounts before deleting the platform")
		}
	}
	if err := tx.Model(&models.Website{}).Where("site_user_id = ? AND id <> ?", site.SiteUser.ID, site.ID).Count(&count).Error; err != nil {
		return err
	}
	if count != 0 {
		return errors.New("shared site owner requires review")
	}
	return nil
}

func (r *PlatformDeployConfigRepository) ReplaceKey(id uint, expected, pub, enc string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var cfg models.PlatformDeployConfig
		err := tx.Where("website_id = ?", id).First(&cfg).Error
		if errors.Is(err, gorm.ErrRecordNotFound) && expected == "" {
			cfg = models.PlatformDeployConfig{WebsiteID: id, Branch: "main", DeployKeyPublic: pub, DeployKeyPrivateEnc: enc}
			return (&PlatformDeployConfigRepository{db: tx}).SaveManaged(&cfg)
		}
		if err != nil {
			return err
		}
		if cfg.DeployKeyPublic != expected || cfg.DeployKeyPath != "" {
			return errors.New("deployment key changed or requires review. Refresh the page")
		}
		return tx.Model(&cfg).Updates(map[string]any{"deploy_key_public": pub, "deploy_key_private_enc": enc}).Error
	})
}
