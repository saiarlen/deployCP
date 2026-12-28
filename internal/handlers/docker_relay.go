package handlers

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"deploycp/internal/containers"
	"deploycp/internal/hostops"
	"deploycp/internal/jobs"
	"deploycp/internal/models"

	"github.com/gofiber/fiber/v2"
)

func (h *WebsiteHandler) relayAction(c *fiber.Ctx, site *models.Website, op string) error {
	port, e := strconv.Atoi(c.FormValue("port"))
	if e != nil {
		return dockerFailure(c, errors.New("enter a server TCP port"))
	}
	mode := c.FormValue("local")
	if mode != "" && mode != "on" && mode != "off" {
		return fiber.ErrBadRequest
	}
	q := hostops.RelayRequest{Local: mode == "on", Port: port, Revision: strings.Clone(c.FormValue("revision")), Active: strings.Clone(c.FormValue("active"))}
	switch op {
	case "relay-check", "relay-enable", "relay-disable", "relay-remove":
	case "relay-add", "relay-edit":
		q.Service = strings.Clone(c.FormValue("service"))
		q.Target, _ = strconv.Atoi(c.FormValue("target"))
		raw := strings.Clone(c.FormValue("sources"))
		if len(raw) > 1024 {
			return fiber.ErrBadRequest
		}
		if q.Local {
			if raw != "" {
				return fiber.ErrBadRequest
			}
			break
		}
		q.Sources, e = containers.RelaySources(strings.Fields(strings.ReplaceAll(raw, ",", " ")))
		if e != nil {
			return dockerFailure(c, e)
		}
	default:
		return fiber.ErrBadRequest
	}
	work := func(ctx context.Context) error {
		return h.service.ChangeRelay(ctx, site, op, q, currentUserID(c), c.IP())
	}
	if op == "relay-check" {
		e = work(c.Context())
	} else {
		e = jobs.Run(c.Context(), "docker."+op, work)
	}
	if e != nil {
		return dockerFailure(c, e)
	}
	return c.JSON(fiber.Map{"ok": true})
}
