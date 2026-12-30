package repositories

import (
	"errors"

	"gorm.io/gorm"
)

// Never clear an omitted preference. Only one service may change in a
// request, so a refused action cannot leave another service reconfigured.
func (r *SettingRepository) ManagedGeneral(domain, address, timezone *string, apply func(op, previous string) error) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		settings := &SettingRepository{db: tx}
		var op, previous string
		for _, field := range []struct {
			key, action string
			value       *string
		}{
			{"panel_custom_domain", "panel-domain", domain},
			{"proftpd_masquerade_address", "ftp-masquerade", address},
			{"panel_timezone", "", timezone},
		} {
			if field.value == nil {
				continue
			}
			current, err := settings.Get(field.key)
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			if current == *field.value {
				continue
			}
			if field.action != "" {
				if op != "" {
					return errors.New("save the panel hostname separately from the FTP address")
				}
				op, previous = field.action, current
			}
			if err := settings.Set(field.key, *field.value, false); err != nil {
				return err
			}
		}
		if op == "panel-domain" && *domain != "" {
			owner, err := (&WebsiteRepository{db: tx}).FindDomainOwner(*domain, 0)
			if err != nil {
				return err
			}
			if owner != nil {
				return errors.New("domain is already in use")
			}
		}
		if op != "" {
			return apply(op, previous)
		}
		if timezone != nil && address == nil && domain == nil {
			return apply("timezone", "")
		}
		if domain != nil && *domain != "" && timezone == nil && address == nil {
			return apply("panel-domain", *domain)
		}
		return nil
	})
}
