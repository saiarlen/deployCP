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
		return c.Status(404).SendString("platform not found")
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
		b.Sessions.SetFlash(c, err.Error())
	} else {
		b.Sessions.SetFlash(c, "Certificate settings updated")
	}
	return c.Redirect(platformURLWithTab(kind, id, "ssl"))
}
