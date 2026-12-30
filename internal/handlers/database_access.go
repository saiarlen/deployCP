package handlers

import (
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"deploycp/internal/middleware"
	"deploycp/internal/repositories"
	"deploycp/internal/services"
)

func (h *SettingsHandler) UpdateDatabaseAccess(c *fiber.Ctx) error {
	policy := services.DatabaseAccess{
		MariaDB:   c.FormValue("mariadb"),
		Postgres:  c.FormValue("postgres"),
		Redis:     c.FormValue("redis"),
		Reconfirm: boolFromForm(c, "reconfirm"),
		AutoLogin: boolFromForm(c, "auto_login"),
	}
	message := "Database tool permissions saved"
	if err := h.service.SaveDatabaseAccess(policy, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, message)
	}
	return c.Redirect("/settings?tab=security#database-access")
}

func databaseToolVisibility(c *fiber.Ctx, s *services.SettingsService) fiber.Map {
	p, _ := s.DatabaseAccess() // Unavailable policy returns the deny-all zero value.
	role := authUserRole(c)
	return fiber.Map{"MariaDB": p.Allows("mariadb", role), "Postgres": p.Allows("postgres", role), "Redis": p.Allows("redis", role)}
}

// RequireDatabaseTool runs for every request, including forwarded requests from
// tabs that were already open when an administrator changed the policy.
func RequireDatabaseTool(s *services.SettingsService, sm *middleware.SessionManager, tool string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		p, err := s.DatabaseAccess()
		if err != nil {
			return fiber.NewError(fiber.StatusServiceUnavailable, err.Error())
		}
		allowed := p.Allows(tool, authUserRole(c))
		id := c.Params("dbid")
		if tool == "redis" {
			id = c.Params("rid")
		}
		if c.Params("service") != "" {
			id = c.Params("id") + "/" + c.Params("service")
		}
		if allowed && p.Reconfirm {
			sess, err := sm.Store.Get(c)
			if err != nil {
				return fiber.ErrServiceUnavailable
			}
			validUntil, _ := sess.Get("db_approved_until").(int64)
			if validUntil <= time.Now().Unix() || sess.Get("db_approved_session") != repositories.SessionFingerprint(sess.ID()) {
				if c.Method() != fiber.MethodGet {
					return fiber.NewError(403, "Confirm your identity before submitting changes. Reopen the database tool.")
				}
				path := strings.TrimSuffix(c.Path(), "/")
				if !databaseTarget.MatchString(path) {
					return fiber.ErrForbidden
				}
				return c.Redirect("/profile/database-approval?target=" + url.QueryEscape(path))
			}
		}
		if !allowed || (c.Method() == fiber.MethodGet && len(c.Context().QueryArgs().QueryString()) == 0 && (tool == "redis" || c.Params("service") != "" || strings.HasSuffix(c.Path(), "/"))) {
			s.AuditDatabaseTool(tool, id, allowed, currentUserID(c), c.IP())
		}
		if !allowed {
			return fiber.NewError(fiber.StatusForbidden, "Access to this database tool is restricted by the panel administrator.")
		}
		if tool != "redis" {
			c.Locals("database_tool", tool)
			c.Locals("adminer_sign", s.AdminerProof)
		}
		c.Locals("database_auto_login", p.AutoLogin)
		return c.Next()
	}
}

var databaseTarget = regexp.MustCompile("^/((apps|websites)/[0-9]+/manage/(database/[0-9]+/(postgres-)?adminer|redis/[0-9]+/info)|websites/[1-9][0-9]*/docker/(postgres|mysql|mariadb|redis)/[a-z0-9][a-z0-9_-]{0,47}/[0-9]{10,20})$")

func RequireDockerDatabase(s *services.SettingsService, sm *middleware.SessionManager) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if !databaseTarget.MatchString(c.Path()) {
			return fiber.ErrBadRequest
		}
		tool := c.Params("engine")
		if tool == "mysql" {
			tool = "mariadb"
		}
		return RequireDatabaseTool(s, sm, tool)(c)
	}
}

func (h *AuthHandler) DatabaseApproval(c *fiber.Ctx) error {
	target := c.Query("target")
	if c.Method() == fiber.MethodPost {
		target = c.FormValue("target")
	}
	if !databaseTarget.MatchString(target) {
		return fiber.ErrBadRequest
	}
	uid := currentUserID(c)
	if uid == nil {
		return fiber.ErrUnauthorized
	}
	enabled, err := h.auth.FactorEnabled(*uid)
	if err != nil {
		return fiber.ErrServiceUnavailable
	}
	message := ""
	if c.Method() == fiber.MethodPost {
		if h.auth.ConfirmIdentity(*uid, c.FormValue("password"), c.FormValue("code"), c.IP()) {
			sess, err := h.base.Sessions.Store.Get(c)
			if err != nil {
				return fiber.ErrServiceUnavailable
			}
			sess.Set("db_approved_session", repositories.SessionFingerprint(sess.ID()))
			sess.Set("db_approved_until", time.Now().Add(10*time.Minute).Unix())
			if err := sess.Save(); err != nil {
				return fiber.ErrServiceUnavailable
			}
			return c.Redirect(target, fiber.StatusSeeOther)
		}
		c.Status(fiber.StatusForbidden)
		message = "Verification failed. Check your credentials and try again."
	}
	protectFactorPage(c)
	return c.Render("auth_factor", fiber.Map{"AssetVersion": AssetVersion(), "Approval": true, "Target": target, "Accent": c.Locals("ui_accent"), "Theme": c.Locals("ui_theme"), "FactorEnabled": enabled, "Message": message, "CSRFToken": csrfTokenFromContext(c)})
}
