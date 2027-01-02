package handlers

import (
	"context"
	"io"

	"deploycp/internal/containers"
	"deploycp/internal/models"
	"deploycp/internal/utils"
	"github.com/gofiber/fiber/v2"
)

func (h *WebsiteHandler) downloadDockerLogs(c *fiber.Ctx, site *models.Website, req containers.Request) error {
	name := req.Service
	if req.All {
		name = "all-services"
	} else if name == "" {
		name = "deployment"
	}
	return logArchive(c, name+".log", func(ctx context.Context, period utils.LogWindow, dst io.Writer) error {
		req.Since, req.Until = period.Since, period.Until
		if err := h.service.DockerLogs(ctx, site, req, currentUserID(c), c.IP(), dst); err != nil {
			return dockerJobFailure(err)
		}
		return nil
	})
}
