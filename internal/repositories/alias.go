package repositories

import (
	"errors"
	"strings"

	"deploycp/internal/models"
	"gorm.io/gorm"
)

// Reserve one row without recreating the primary or any other alias.
func (r *WebsiteRepository) ChangeAlias(site *models.Website, alias models.WebsiteDomain, remove bool, apply func() error) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var current models.Website
		if err := tx.Preload("Domains").Where("id=? AND updated_at=? AND root_path=?", site.ID, site.UpdatedAt, site.RootPath).First(&current).Error; err != nil {
			return err
		}
		if current.ManagedDomain() == "" || current.ManagedDomain() != site.ManagedDomain() || alias.WebsiteID != current.ID || alias.Primary || strings.EqualFold(current.ManagedDomain(), alias.Domain) {
			return errors.New("domain ownership changed")
		}
		if remove {
			res := tx.Where("id=? AND website_id=? AND domain=? AND \"primary\"=?", alias.ID, site.ID, alias.Domain, false).Delete(&models.WebsiteDomain{})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return errors.New("alias not found")
			}
		} else {
			existing, err := (&WebsiteRepository{db: tx}).FindDomainOwner(alias.Domain, 0)
			if err != nil {
				return err
			}
			if existing != nil || alias.ID != 0 {
				return errors.New("domain is already in use")
			}
			if err := tx.Create(&alias).Error; err != nil {
				return err
			}
		}
		return apply()
	})
}
