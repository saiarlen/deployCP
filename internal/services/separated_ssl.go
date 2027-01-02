package services

import (
	"context"
	"deploycp/internal/feedback"
	"deploycp/internal/jobs"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"deploycp/internal/hostops"
	"deploycp/internal/models"
)

// Only the host worker handles the live files. No legacy hooks or config
// refresh run in the controller, including on an error or retry.
func (s *SSLService) SiteCertificate(ctx context.Context, site *models.Website, op string, id uint, domain, key, chain string, actor *uint, ip string) error {
	return jobs.Run(ctx, "certificate", func(ctx context.Context) error {
		return s.runSiteCertificate(ctx, site, op, id, domain, key, chain, actor, ip)
	})
}

func (s *SSLService) runSiteCertificate(ctx context.Context, site *models.Website, op string, id uint, domain, key, chain string, actor *uint, ip string) error {
	if !s.cfg.App.Separated || site == nil || site.ManagedDomain() == "" {
		return fmt.Errorf("a platform with a managed primary domain is required")
	}
	name := site.ManagedDomain()
	// A selection identifies the site. The worker always issues a single
	// bundle for the primary and all aliases in its own registry.
	if domain != "" && !slices.ContainsFunc(site.Domains, func(d models.WebsiteDomain) bool {
		return strings.EqualFold(domain, d.Domain)
	}) {
		return fmt.Errorf("certificate domain does not match the platform")
	}
	ref := hostops.SiteRef{ID: site.ID, Domain: name}
	if site.RootPath != ref.Home()+"/htdocs" {
		return fmt.Errorf("platform root is not managed")
	}
	items, err := s.repo.List()
	if err != nil {
		return err
	}
	item := models.SSLCertificate{Domain: name}
	for _, existing := range items {
		if strings.EqualFold(existing.Domain, name) {
			if item.ID != 0 || !strings.HasPrefix(existing.CertPath, "/var/lib/deploycp/registry/dcp-"+fmt.Sprint(site.ID)+"-") {
				return fmt.Errorf("existing certificate requires review")
			}
			item = existing
		}
	}
	if (op == "tls-delete" || op == "tls-renew") && (id == 0 || id != item.ID) {
		return fmt.Errorf("certificate does not belong to this platform")
	}
	if op == "tls-renew" && (item.Issuer != "Let's Encrypt" || item.Status != "active") {
		return fmt.Errorf("only active Let's Encrypt certificates can be renewed. Replace this certificate instead")
	}
	req := &hostops.Certificate{SiteRef: ref}
	if op == "tls-import" {
		req.Key = key
		req.PEM = chain
	}
	result, err := hostops.Call(ctx, hostops.Request{Operation: op, TLS: req}, nil)
	if err != nil {
		hint := "Check Nginx, the host service and the current certificate before retrying."
		switch op {
		case "tls-issue", "tls-renew":
			hint = "Check DNS for all domains and verify that port 80 is reachable. Review the ACME log before retrying."
		case "tls-import":
			hint = "Check the certificate chain, matching private key and domain names."
		}
		return feedback.Failure("CERTIFICATE_CHANGE", "Certificate change failed for "+name+".", hint)
	}
	unconfirmed := feedback.Failure("CERTIFICATE_SYNC", "The server applied the certificate change but the panel could not confirm it.", "Check the active certificate and refresh Domains & SSL before retrying.")
	if op == "tls-delete" {
		err = s.repo.Delete(item.ID)
	} else {
		var info hostops.CertificateInfo
		if err = json.Unmarshal([]byte(result), &info); err != nil {
			return unconfirmed
		}
		now := time.Now()
		item.Status = "active"
		item.Issuer = info.Issuer
		item.NotBefore = &info.Before
		item.NotAfter = &info.After
		item.RenewalLastAt = &now
		managed := info.Issuer == "Let's Encrypt"
		item.AutoRenew = managed
		item.RenewalNextAt = nil
		if managed {
			next := info.After.Add(-30 * 24 * time.Hour)
			item.RenewalNextAt = &next
		}
		item.CertPath = info.Dir + "/fullchain.pem"
		item.KeyPath = info.Dir + "/privkey.pem"
		if item.ID == 0 {
			if err = s.repo.Create(&item); err != nil {
				return unconfirmed
			}
		}
		// GORM applies a true default on insert, even to imported certificates.
		item.AutoRenew = managed
		err = s.repo.Update(&item)
	}
	if err != nil {
		return unconfirmed
	}
	s.audit.Record(actor, op, "ssl_certificate", fmt.Sprint(item.ID), ip, ref)
	return nil
}
