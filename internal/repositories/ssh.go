package repositories

import (
	"errors"
	"time"

	"deploycp/internal/models"
	"gorm.io/gorm"
)

func (r *SiteUserRepository) ManagedSSH(site *models.Website, item *models.SiteUser, op string, apply func() error) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if site.SiteUserID == nil || item.WebsiteID == nil || *item.WebsiteID != site.ID || item.ID == *site.SiteUserID {
			return errors.New("invalid site account link")
		}
		var count int64
		if err := tx.Model(&models.Website{}).Where("id=? AND root_path=? AND site_user_id=?", site.ID, site.RootPath, *site.SiteUserID).Count(&count).Error; err != nil {
			return err
		}
		if count != 1 {
			return errors.New("platform owner changed")
		}
		if op == "ssh-create" {
			if err := tx.Create(item).Error; err != nil {
				return err
			}
			if err := apply(); err != nil {
				return err
			}
			return tx.Model(item).Select("UID", "GID").Updates(item).Error
		}
		if err := tx.Model(&models.Website{}).Where("site_user_id=?", item.ID).Count(&count).Error; err != nil {
			return err
		}
		if count != 0 {
			return errors.New("a primary user cannot be modified here")
		}
		row := tx.Where("id=? AND website_id=? AND username=? AND updated_at=?", item.ID, site.ID, item.Username, item.UpdatedAt)
		var result *gorm.DB
		switch op {
		case "ssh-delete":
			result = row.Delete(&models.SiteUser{})
		case "ssh-password":
			result = row.Model(&models.SiteUser{}).Update("last_password_reset", time.Now())
		default:
			return errors.New("unknown account operation")
		}
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("site account changed")
		}
		return apply()
	})
}
