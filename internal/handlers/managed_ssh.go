package handlers

import (
	"fmt"
	"slices"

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
	msg := map[string]string{"ssh-create": "SSH user created", "ssh-password": "Password updated", "ssh-delete": "SSH login removed. The username is available again."}[op]
	if err != nil {
		b.Sessions.Failure(c, err)
	} else {
		b.Sessions.Credential(c, msg, generated)
	}
	return c.Redirect(platformURLWithTab(kind, id, "ssh"))
}

func (h *WebsiteHandler) SSHForwarding(c *fiber.Ctx) error {
	if authUserRole(c) != "admin" || !h.base.Config.App.Separated {
		return fiber.ErrForbidden
	}
	id, e := repositories.ParseID(c.Params("id"))
	uid, err := repositories.ParseID(c.Params("uid"))
	if e != nil || err != nil || id == 0 || uid == 0 {
		return fiber.ErrBadRequest
	}
	site, e := h.service.Find(id)
	user, err := h.siteUsers.Find(uid)
	if e != nil || err != nil {
		return fiber.ErrNotFound
	}
	dbs, e := h.databases.List()
	caches, err := h.databaseService.ListRedis()
	inventoryUnavailable := e != nil || err != nil
	q, choices, e := h.service.ForwardOptions(c.Context(), site, user, dbs, caches)
	if inventoryUnavailable {
		if len(q.Targets) == 0 {
			return fiber.ErrServiceUnavailable
		}
		choices = []services.ForwardChoice{}
	}
	revision := fmt.Sprintf("%s-%d", q.Revision(), user.UpdatedAt.UnixNano())
	if c.Method() != fiber.MethodPost {
		c.Set("Cache-Control", "no-store")
		if e != nil {
			return c.Status(422).JSON(publicError(c, e))
		}
		// A missing destination may still be present in the SSH policy.
		// Make that visible even if other services remain selectable.
		var unavailable []int
		for _, target := range q.Targets {
			if !slices.ContainsFunc(choices, func(c services.ForwardChoice) bool { return c.Port == target.Port && c.Selected }) {
				unavailable = append(unavailable, target.Port)
			}
		}
		return c.JSON(fiber.Map{"enabled": len(q.Targets) > 0, "choices": choices, "revision": revision, "unavailable": unavailable})
	}
	if e == nil && string(c.Request().PostArgs().Peek("revision")) != revision {
		e = fmt.Errorf("SSH access changed. Review the current permissions and try again")
	}
	if e == nil {
		var keys []string
		for _, key := range c.Request().PostArgs().PeekMulti("destination") {
			keys = append(keys, string(key))
		}
		enabled := string(c.Request().PostArgs().Peek("enabled"))
		if enabled != "" && enabled != "on" || enabled == "" && len(keys) != 0 {
			return fiber.ErrBadRequest
		}
		e = h.service.SaveForwarding(c.Context(), q, choices, enabled == "on", keys, currentUserID(c), c.IP())
	}
	msg := "SSH forwarding updated. Reconnect to apply the new permissions."
	if e != nil {
		h.base.Sessions.Failure(c, e)
	} else {
		h.base.Sessions.Success(c, msg)
	}
	return c.Redirect(platformURLWithTab("website", id, "ssh"))
}
