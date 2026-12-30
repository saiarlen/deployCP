package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"deploycp/internal/hostops"
	"deploycp/internal/models"
	"deploycp/internal/system"
	"gorm.io/gorm"
)

// Only the installed controller schedules renewals. Never invoke certbot
// directly in the controller or change a manually imported certificate.
func (a *Application) RenewCertificates(ctx context.Context) {
	timer := time.NewTimer(5 * time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-timer.C:
			err := a.renewDue(ctx, now.UTC())
			interval := 12 * time.Hour
			if err != nil {
				interval = time.Hour
				if !errors.Is(err, system.ErrOperationBusy) {
					log.Print("Automatic certificate renewal incomplete. Check managed domains, DNS and TLS status.")
				}
			}
			timer.Reset(interval)
		}
	}
}
func (a *Application) renewDue(ctx context.Context, now time.Time) error {
	lock, err := system.LockExistingOperations(a.Config.Database.SQLitePath)
	if err != nil {
		return err
	}
	defer lock.Close()
	var items []models.SSLCertificate
	if err = a.DB.Where("auto_renew = ? AND issuer = ? AND status = ? AND not_after <= ?", true, "Let's Encrypt", "active", now.Add(30*24*time.Hour)).Find(&items).Error; err != nil {
		return err
	}
	var result error
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		var domain models.WebsiteDomain
		e := a.DB.Where("domain = ? AND `primary` = ?", item.Domain, true).First(&domain).Error
		var site *models.Website
		if e == nil {
			site, e = a.Repos.Websites.Find(domain.WebsiteID)
		}
		if e == nil {
			e = a.Certificates.SiteCertificate(ctx, site, "tls-renew", item.ID, item.Domain, "", "", nil, "")
		}
		if e != nil {
			_ = a.DB.Create(&models.AuditLog{Action: "tls.renew.failed", Resource: "ssl_certificate", ResourceID: fmt.Sprint(item.ID)}).Error
			log.Printf("Could not renew managed certificate %d", item.ID)
			result = errors.Join(result, e)
		}
	}
	if a.Config.App.Separated {
		if _, err := hostops.Call(ctx, hostops.Request{Operation: "panel-ip-renew", Access: &hostops.PanelAccess{}}, nil); err != nil {
			_ = a.DB.Create(&models.AuditLog{Action: "panel.ip.renew.failed", Resource: "panel"}).Error
			result = errors.Join(result, err)
		}
	}
	name, e := a.Repos.Settings.Get("panel_custom_domain")
	if errors.Is(e, gorm.ErrRecordNotFound) {
		return result
	}
	if e != nil {
		return errors.Join(result, e)
	}
	if name != "" {
		_, e = hostops.Call(ctx, hostops.Request{Operation: "panel-domain", Panel: &hostops.PanelDomain{Previous: name, Domain: name}}, nil)
		result = errors.Join(result, e)
	}
	return result
}
