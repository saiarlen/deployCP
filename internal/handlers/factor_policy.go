package handlers

import (
	"deploycp/internal/feedback"
	"github.com/gofiber/fiber/v2"
	"strings"
)

func (h *SettingsHandler) UpdateFactorPolicy(c *fiber.Ctx) error {
	message := "Two-factor policy saved"
	if err := h.service.SaveFactorPolicy(c.FormValue("policy"), currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, message)
	}
	return c.Redirect("/settings?tab=security#sign-in-policy")
}

// Apply policy to established sessions too. Only enrollment and profile
// inspection are available until the authenticator has been confirmed.
func (h *AuthHandler) RequireFactor(c *fiber.Ctx) error {
	policy, err := h.settings.FactorPolicy()
	if err != nil {
		return fiber.NewError(503, "Cannot load the sign-in policy. Try again.")
	}
	if policy == "optional" || policy == "admins" && authUserRole(c) != "admin" {
		return c.Next()
	}
	c.Locals("factor_required", true)
	path := strings.TrimRight(strings.ToLower(c.Path()), "/")
	if c.Method() == "GET" && path == "/profile" {
		return c.Next()
	}
	if c.Method() == "POST" && (path == "/profile/factor/start" || path == "/profile/factor/confirm") {
		return c.Next()
	}
	if path == "/profile/factor/disable" {
		return fiber.NewError(403, "Two-factor authentication is required for your account.")
	}
	uid := currentUserID(c)
	if uid == nil {
		return fiber.ErrUnauthorized
	}
	enabled, err := h.auth.FactorEnabled(*uid)
	if err != nil {
		return fiber.NewError(503, "Cannot verify two-factor enrollment. Try again.")
	}
	if enabled {
		return c.Next()
	}
	if c.Method() != "GET" || strings.Contains(c.Get("Accept"), "application/json") {
		return c.Status(403).JSON(publicError(c, feedback.Failure("ENROLLMENT_REQUIRED", "Set up two-factor authentication in your profile to continue.", "")))
	}
	return c.Redirect("/profile#two-factor")
}
