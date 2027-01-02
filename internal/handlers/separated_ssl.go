package handlers

import (
	"context"
	"deploycp/internal/services"
	"github.com/gofiber/fiber/v2"
	"strings"
)

func (b *BaseHandler) siteCertificate(c *fiber.Ctx, websites *services.WebsiteService, ssl *services.SSLService, kind, op string, id, cid uint) error {
	site, err := websites.Find(id)
	if err != nil {
		return fiber.NewError(404, "platform not found")
	}
	domain, key, chain := strings.TrimSpace(c.FormValue("domain")), c.FormValue("private_key"), c.FormValue("certificate")+"\n"+c.FormValue("certificate_chain")
	if prefersJob(c) {
		name, private, operation := strings.Clone(domain), strings.Clone(key), strings.Clone(op)
		return submitJob(c, "certificate", func(ctx context.Context, t backgroundTask) error {
			return ssl.SiteCertificate(ctx, site, operation, cid, name, private, chain, t.actor, t.ip)
		})
	}
	err = ssl.SiteCertificate(c.Context(), site, op, cid, domain, key, chain, currentUserID(c), c.IP())
	if err != nil {
		b.Sessions.Failure(c, err)
	} else {
		title := map[string]string{"tls-issue": "Certificate issued", "tls-import": "Certificate imported", "tls-self": "Self-signed certificate created", "tls-renew": "Certificate renewed", "tls-delete": "Certificate deleted"}[op]
		if title == "" {
			title = "Certificate settings updated"
		}
		b.Sessions.Success(c, title+" for "+site.ManagedDomain())
	}
	return c.Redirect(platformURLWithTab(kind, id, "ssl"))
}
