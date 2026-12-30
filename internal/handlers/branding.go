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
