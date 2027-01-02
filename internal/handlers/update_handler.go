package handlers

import (
	"context"
	"strings"

	"github.com/gofiber/fiber/v2"

	"deploycp/internal/config"
	"deploycp/internal/feedback"
	"deploycp/internal/middleware"
	"deploycp/internal/services"
)

type UpdateHandler struct {
	base    *BaseHandler
	updates *services.UpdateService
}

func NewUpdateHandler(cfg *config.Config, sessions *middleware.SessionManager, updates *services.UpdateService) *UpdateHandler {
	return &UpdateHandler{
		base:    &BaseHandler{Config: cfg, Sessions: sessions},
		updates: updates,
	}
}

func (h *UpdateHandler) Index(c *fiber.Ctx) error {
	view := h.updates.FooterView()
	return h.base.Render(c, "updates_index", fiber.Map{
		"Title":      "Updates",
		"UpdateView": view,
	})
}

func (h *UpdateHandler) Status(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	if c.Method() == fiber.MethodGet && c.Query("download") == "1" {
		return logArchive(c, "self-update.log", h.updates.ExportLog)
	}
	view := h.updates.FullView()
	// Progress is derived from the private log. Only send the tail on demand.
	if c.Query("compact") == "1" {
		view.Log = ""
	}
	return c.JSON(view)
}

func (h *UpdateHandler) Check(c *fiber.Ctx) error {
	if err := h.updates.CheckNow(context.Background()); err != nil {
		if feedback.Public(err).Code == "OPERATION_FAILED" {
			err = feedback.Failure("UPDATE_CHECK", "Could not check for updates.", "Verify the release channel and network connection before retrying.")
		}
		return c.Status(fiber.StatusBadRequest).JSON(publicError(c, err))
	}
	return h.Status(c)
}

func (h *UpdateHandler) Install(c *fiber.Ctx) error {
	if err := h.updates.StartInstall(currentUserID(c), c.IP(), c.FormValue("target")); err != nil {
		if feedback.Public(err).Code == "OPERATION_FAILED" {
			err = feedback.Failure("UPDATE_START", "Could not confirm the update started.", "Check the release version, signing configuration and installation log before trying again.")
		}
		if strings.Contains(strings.ToLower(c.Get("Accept")), "application/json") {
			return c.Status(fiber.StatusBadRequest).JSON(publicError(c, err))
		}
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/updates")
	}
	if strings.Contains(strings.ToLower(c.Get("Accept")), "application/json") {
		return c.JSON(fiber.Map{"ok": true})
	}
	h.base.Sessions.Success(c, "update started")
	return c.Redirect("/updates")
}
