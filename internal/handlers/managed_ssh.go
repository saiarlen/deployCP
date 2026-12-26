package handlers

import (
	"deploycp/internal/repositories"
	"deploycp/internal/services"
	"github.com/gofiber/fiber/v2"
)

// Both app and website forms must bind the account ID to this site before
// any host action. Password changes for existing owners keep the old path.
func (b *BaseHandler) manageSSH(c *fiber.Ctx, sites *services.WebsiteService, users *services.SiteUserService, apps *services.AppService, kind, op string) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil || id == 0 {
		return fiber.ErrBadRequest
	}
	if kind == "app" {
		app, err := apps.Find(id)
		if err != nil || app.WebsiteID == nil || *app.WebsiteID != id {
			return fiber.ErrNotFound
		}
	}
	var uid uint
	var generated string
	legacy := false
	if op != "ssh-create" {
		uid, err = repositories.ParseID(c.Params("uid"))
		if err != nil || uid == 0 {
			return fiber.ErrBadRequest
		}
		site, err := sites.Find(id)
		if err != nil {
			return fiber.ErrNotFound
		}
		account, err := users.Find(uid)
		primary := site.SiteUserID != nil && *site.SiteUserID == uid
		if err != nil || !primary && (account.WebsiteID == nil || *account.WebsiteID != id) {
			return fiber.ErrNotFound
		}
		if primary && op == "ssh-delete" {
			return fiber.ErrForbidden
		}
		legacy = op == "ssh-password" && account.RestrictedPolicy != services.DelegatedSSH
	}
	if legacy {
		generated, err = users.ResetPassword(c.Context(), uid, c.FormValue("password"), currentUserID(c), c.IP())
	} else {
		generated, err = sites.ManageSSH(c.Context(), id, uid, op, c.FormValue("username"), c.FormValue("password"), currentUserID(c), c.IP())
	}
	msg := map[string]string{"ssh-create": "SSH user created", "ssh-password": "Password updated", "ssh-delete": "SSH login retired"}[op]
	if err != nil {
		msg = err.Error()
	} else if generated != "" {
		msg += ". Generated password: " + generated
	}
	b.Sessions.SetFlash(c, msg)
	return c.Redirect(platformURLWithTab(kind, id, "ssh"))
}
