package handlers

import (
	"github.com/gofiber/fiber/v2"

	"deploycp/internal/branding"
	"deploycp/internal/feedback"
)

func (h *SettingsHandler) UpdateBranding(c *fiber.Ctx) error {
	const back = "/settings?tab=general#panel-branding"
	args := c.Request().PostArgs()
	for _, key := range []string{"logo_name", "logo", "favicon"} {
		if len(args.PeekMulti(key)) != 1 {
			h.base.Sessions.Failure(c, feedback.Failure("CHECK_INPUT", "Incomplete branding settings.", "Refresh Settings and try again."))
			return c.Redirect(back)
		}
	}
	b := branding.Choice{Name: string(args.Peek("logo_name")), Logo: string(args.Peek("logo")), Favicon: string(args.Peek("favicon"))}
	if err := h.service.SaveBranding(b, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, "Panel branding updated.")
	}
	return c.Redirect(back)
}

func accentResponse(c *fiber.Ctx, b branding.Choice, accent string) error {
	return c.JSON(fiber.Map{"ok": true, "accent": accent, "color": branding.AccentColor(accent), "shades": branding.CustomAccent(accent), "favicon": branding.FaviconURL(b, accent)})
}

func (h *SettingsHandler) UpdateAccent(c *fiber.Ctx) error {
	values := c.Request().PostArgs().PeekMulti("accent")
	if len(values) != 1 || !branding.ValidAccent(string(values[0])) {
		return fiber.ErrBadRequest
	}
	accent := string(values[0])
	if err := h.service.SetPanelAccent(currentUserID(c), c.IP(), accent); err != nil {
		return fiber.ErrInternalServerError
	}
	return accentResponse(c, h.service.Branding(), accent)
}
