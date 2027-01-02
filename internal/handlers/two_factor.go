package handlers

import (
	"bytes"
	"encoding/base64"
	"image/png"

	"deploycp/internal/feedback"

	"github.com/gofiber/fiber/v2"
)

// The enrollment and recovery pages have no third-party scripts or remote assets.
func (h *AuthHandler) Factor(c *fiber.Ctx) error {
	uid := currentUserID(c)
	if uid == nil {
		return c.Redirect("/login")
	}
	current, _ := c.Locals("verified_login").(string)
	protectFactorPage(c)
	data := fiber.Map{"AssetVersion": AssetVersion(), "Approval": false, "EnrollmentRequired": false, "CSRFToken": csrfTokenFromContext(c), "Accent": c.Locals("ui_accent"), "Theme": c.Locals("ui_theme"), "Codes": []string{}}
	fail := func(err error) error {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/profile#two-factor")
	}
	switch c.Params("action") {
	case "start":
		key, ticket, err := h.auth.BeginFactor(*uid, current, c.FormValue("password"))
		if err != nil {
			return fail(err)
		}
		img, err := key.Image(224, 224)
		if err != nil {
			return fail(feedback.Failure("FACTOR_QR", "Could not generate the authenticator QR code.", "Restart enrollment from your profile."))
		}
		var buf bytes.Buffer
		if png.Encode(&buf, img) != nil {
			return fail(feedback.Failure("FACTOR_QR", "Could not encode the authenticator QR code.", "Restart enrollment from your profile."))
		}
		data["QR"] = base64.StdEncoding.EncodeToString(buf.Bytes())
		data["Ticket"] = ticket
		data["Secret"] = key.Secret()
	case "confirm":
		codes, err := h.auth.ConfirmFactor(*uid, current, c.FormValue("ticket"), c.FormValue("code"), c.IP())
		if err != nil {
			return fail(err)
		}
		data["Codes"] = codes
	case "disable":
		if err := h.auth.DisableFactor(*uid, current, c.FormValue("password"), c.FormValue("code"), c.IP()); err != nil {
			return fail(err)
		}
		h.base.Sessions.Success(c, "Two-factor authentication disabled. Other devices were signed out.")
		return c.Redirect("/profile#two-factor")
	default:
		return fiber.ErrNotFound
	}
	return c.Render("auth_factor", data)
}

func protectFactorPage(c *fiber.Ctx) {
	c.Set("Cache-Control", "no-store")
	// Fiber verifies the Referer on HTTPS form submissions. Keep it on
	// this origin only, including for database reauthentication.
	c.Set("Referrer-Policy", "same-origin")
	c.Set("Content-Security-Policy", "default-src 'none'; style-src 'self' 'unsafe-inline'; img-src data:; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
}
