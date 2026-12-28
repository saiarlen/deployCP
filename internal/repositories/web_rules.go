package repositories

import (
	"errors"

	"deploycp/internal/models"
	"deploycp/internal/webpolicy"
	"gorm.io/gorm"
)

// Apply the host rule only after the scoped mutation succeeds. A host refusal
// rolls back the requested row and keeps the original web policy in place.
func (r *WebsiteRepository) WebRule(id, ruleID uint, op, value string, auth *models.BasicAuth, cloud *models.CloudflareConfig, apply func(string) error) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var err error
		switch op {
		case "web-ip-add":
			err = tx.Create(&models.IPBlock{WebsiteID: id, IP: value}).Error
		case "web-bot-add":
			err = tx.Create(&models.BotBlock{WebsiteID: id, BotName: value}).Error
		case "web-ip-delete":
			var row models.IPBlock
			if err = tx.Where("website_id=? AND id=?", id, ruleID).First(&row).Error; err != nil {
				return err
			}
			value = row.IP
			err = tx.Delete(&row).Error
		case "web-bot-delete":
			var row models.BotBlock
			if err = tx.Where("website_id=? AND id=?", id, ruleID).First(&row).Error; err != nil {
				return err
			}
			value = row.BotName
			err = tx.Delete(&row).Error
		case "web-auth":
			if auth == nil || auth.WebsiteID != id {
				return errors.New("invalid auth link")
			}
			err = (&BasicAuthRepository{db: tx}).Upsert(auth)
		case "web-cloudflare":
			if cloud == nil || cloud.WebsiteID != id {
				return errors.New("invalid proxy link")
			}
			err = (&CloudflareConfigRepository{db: tx}).Upsert(cloud)
		default:
			return errors.New("unknown website rule")
		}
		if err != nil {
			return err
		}
		return apply(value)
	})
}

func (r *WebsiteRepository) ManagedCache(item *models.VarnishConfig, apply func() error) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		// Disabling keeps the last validated settings. Ignore any other
		// posted values while the policy is off.
		if !item.Enabled {
			if err := tx.Model(&models.VarnishConfig{}).Where("website_id = ?", item.WebsiteID).Update("enabled", false).Error; err != nil {
				return err
			}
		} else if err := (&VarnishConfigRepository{db: tx}).Upsert(item); err != nil {
			return err
		}
		return apply()
	})
}

// Rows are in insertion order, matching the managed site record. Existing
// rows migrate to block mode without rewriting their addresses or the vhost.
func SiteIPAccess(rows []models.IPBlock) (webpolicy.IPAccess, error) {
	var policy webpolicy.IPAccess
	for i, row := range rows {
		if i > 0 && row.AllowOnly != policy.AllowOnly {
			return policy, errors.New("mixed site IP access modes")
		}
		policy.AllowOnly = row.AllowOnly
		policy.IPs = append(policy.IPs, row.IP)
	}
	return policy, nil
}

func (r *WebsiteRepository) ReplaceIPAccess(id uint, revision string, next webpolicy.IPAccess, apply func() error) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		rows, err := (&IPBlockRepository{tx}).ListByWebsite(id)
		if err != nil {
			return err
		}
		current, err := SiteIPAccess(rows)
		if err != nil || current.Revision() != revision {
			return errors.New("IP access changed. Reload this site before saving again")
		}
		if err = tx.Where("website_id = ?", id).Delete(&models.IPBlock{}).Error; err != nil {
			return err
		}
		if len(next.IPs) > 0 {
			entries := make([]models.IPBlock, 0, len(next.IPs))
			for _, ip := range next.IPs {
				entries = append(entries, models.IPBlock{WebsiteID: id, IP: ip, AllowOnly: next.AllowOnly})
			}
			if err = tx.Create(&entries).Error; err != nil {
				return err
			}
		}
		return apply()
	})
}
