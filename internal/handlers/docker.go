package handlers

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"deploycp/internal/containers"
	"deploycp/internal/jobs"
	"deploycp/internal/models"
	"deploycp/internal/repositories"
	"deploycp/internal/services"
	"deploycp/internal/utils"
	"github.com/gofiber/fiber/v2"
)

func dockerFailure(c *fiber.Ctx, err error) error {
	return c.Status(422).JSON(fiber.Map{"error": err.Error()})
}
func (h *WebsiteHandler) dockerSite(c *fiber.Ctx) (*models.Website, error) {
	if !h.base.Config.App.Separated {
		return nil, fiber.ErrNotFound
	}
	id, e := repositories.ParseID(c.Params("id"))
	if e != nil {
		return nil, fiber.ErrNotFound
	}
	site, e := h.service.Find(id)
	if e != nil || site == nil || site.Type != "docker" {
		return nil, fiber.ErrNotFound
	}
	return site, nil
}
func (h *WebsiteHandler) DockerView(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	if !h.base.Config.App.Separated {
		return fiber.ErrNotFound
	}
	role := authUserRole(c)
	ctx, cancel := context.WithTimeout(c.Context(), 25*time.Second)
	defer cancel()
	if c.Params("id") == "" {
		if role != "admin" {
			return fiber.ErrForbidden
		}
		if c.Query("view") == "engine" {
			out, e := h.service.Docker(ctx, nil, containers.Request{Action: "engine"}, nil, "")
			if e != nil {
				return dockerFailure(c, e)
			}
			return c.JSON(out)
		}
		sites, e := h.service.List()
		if e != nil {
			return fiber.ErrServiceUnavailable
		}
		latest, e := h.ops.DockerHistory(0)
		if e != nil {
			return fiber.ErrServiceUnavailable
		}
		samples := map[uint]models.DockerMetric{}
		for _, m := range latest {
			samples[m.WebsiteID] = m
		}
		rows := []fiber.Map{}
		for _, site := range sites {
			if site.Type == "docker" {
				rows = append(rows, fiber.Map{"ID": site.ID, "Name": site.ManagedDomain(), "URL": utils.PlatformShowURLWithAnchor("website", site.ID, "docker"), "Sample": samples[site.ID]})
			}
		}
		return c.JSON(rows)
	}
	site, e := h.dockerSite(c)
	if e != nil {
		return e
	}
	req := containers.Request{Action: c.Query("view", "status"), ID: site.ID}
	switch req.Action {
	case "relays":
		if role != "admin" {
			return fiber.ErrForbidden
		}
		rows, e := services.DockerRelays(ctx, site)
		if e != nil {
			return dockerFailure(c, e)
		}
		return c.JSON(rows)
	case "sources":
		if role != "admin" {
			return fiber.ErrForbidden
		}
	case "status", "check", "storage":
	case "history":
		data, e := h.ops.DockerHistory(site.ID)
		if e != nil {
			return fiber.ErrServiceUnavailable
		}
		return c.JSON(data)
	case "logs":
		if role != "admin" && role != "site_manager" {
			return fiber.ErrForbidden
		}
		req.Service = c.Query("service")
		req.Lines, _ = strconv.Atoi(c.Query("lines", "100"))
	default:
		return fiber.ErrBadRequest
	}
	out, e := h.service.Docker(ctx, site, req, nil, "")
	if e != nil {
		return dockerFailure(c, e)
	}
	if role != "admin" {
		out.Options = containers.Options{}
		out.EnvKeys, out.VarKeys, out.PendingKeys = nil, nil, nil
		out.History = nil
		out.Backups = nil
		out.Exported = ""
		out.Restoring, out.RestoreSafety = "", ""
		out.Services = nil
		out.Pending = ""
		out.Source = ""
		out.Events = nil
		for i := range out.Rows {
			out.Rows[i].TCPPorts = nil
		}
	}
	return c.JSON(out)
}

func dockerOptions(c *fiber.Ctx) containers.Options {
	field := func(k string) string { return strings.Clone(c.FormValue(k)) }
	number := func(k string) int {
		n, e := strconv.Atoi(field(k))
		if e != nil {
			return -1
		}
		return n
	}
	cpu, _ := strconv.ParseFloat(field("CPU"), 64)
	return containers.Options{Directory: field("Directory"), File: field("File"), Image: field("Image"), Primary: field("Primary"), Port: number("Port"), Env: field("Env"), Vars: field("Vars"), ClearEnv: field("ClearEnv") == "on", Path: field("Path"), Restart: field("Restart"), Optional: field("Optional"), Jobs: field("Jobs"), Storage: field("Storage"), Memory: number("Memory"), CPU: cpu, Pids: number("Pids"), Interval: number("Interval"), Timeout: number("Timeout"), Grace: number("Grace"), Failures: number("Failures"), Successes: number("Successes"), Recover: field("Recover") == "on"}
}
func (h *WebsiteHandler) DockerAction(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	if !h.base.Config.App.Separated {
		return fiber.ErrNotFound
	}
	if len(c.Context().QueryArgs().QueryString()) != 0 {
		return fiber.ErrBadRequest
	}
	admin := authUserRole(c) == "admin"
	field := func(k string) string { return strings.Clone(c.FormValue(k)) }
	action := field("action")
	routine := action == "start" || action == "stop" || action == "restart"
	if !admin && (!routine || authUserRole(c) != "site_manager") {
		return fiber.ErrForbidden
	}
	req := containers.Request{Action: action, Revision: field("revision"), Service: field("service")}
	var sites []*models.Website
	if c.Params("id") == "" {
		if !admin {
			return fiber.ErrForbidden
		}
		if action == "install" {
			if field("confirm") != "INSTALL" {
				return fiber.ErrBadRequest
			}
			sites = append(sites, nil)
		} else {
			if !routine || field("confirm") != "BULK" || req.Service != "" {
				return fiber.ErrBadRequest
			}
			ids := strings.Split(field("ids"), ",")
			if len(ids) > 50 {
				return fiber.ErrBadRequest
			}
			seen := map[uint]bool{}
			for _, v := range ids {
				id, e := repositories.ParseID(v)
				if e != nil || seen[id] {
					return fiber.ErrBadRequest
				}
				site, e := h.service.Find(id)
				if e != nil || site.Type != "docker" {
					return fiber.ErrNotFound
				}
				seen[id] = true
				sites = append(sites, site)
			}
		}
	} else {
		site, e := h.dockerSite(c)
		if e != nil {
			return e
		}
		if admin && strings.HasPrefix(action, "relay-") {
			return h.relayAction(c, site, action)
		}
		sites = append(sites, site)
		switch action {
		case "validate":
			req.Options = dockerOptions(c)
		case "start", "stop", "restart", "recreate":
			if field("override") == "yes" {
				if !admin || action != "stop" || req.Service == "" {
					return fiber.ErrForbidden
				}
				req.Confirm = true
			}
		case "purge", "remove", "restore", "forget":
			if field("confirm") != strings.ToUpper(action) {
				return dockerFailure(c, errors.New("confirmation required"))
			}
		case "deploy", "redeploy", "rebuild", "pull", "rollback", "resume", "backup":
		default:
			return fiber.ErrBadRequest
		}
	}
	for _, site := range sites {
		if site != nil {
			req.ID = site.ID
		}
		if e := req.Check(); e != nil {
			return dockerFailure(c, e)
		}
	}
	kind := "docker." + action
	work := func(ctx context.Context, t backgroundTask) error {
		var failures []string
		for _, site := range sites {
			job := req
			if site != nil {
				job.ID = site.ID
			}
			if action == "install" {
				jobs.Stage(ctx, "Installing and checking rootless Docker")
			} else {
				jobs.Stage(ctx, fmt.Sprintf("%s %d", action, job.ID))
			}
			if _, e := h.service.Docker(ctx, site, job, t.actor, t.ip); e != nil {
				if action == "install" || action == "validate" {
					return e
				}
				failures = append(failures, fmt.Sprintf("#%d %s", job.ID, e))
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
		if len(failures) > 0 {
			return errors.New(strings.Join(failures, " · "))
		}
		return nil
	}
	if prefersJob(c) {
		return submitJob(c, kind, work)
	}
	if e := jobs.Run(c.Context(), kind, func(ctx context.Context) error { return work(ctx, backgroundTask{actor: currentUserID(c), ip: c.IP()}) }); e != nil {
		return dockerFailure(c, e)
	}
	return c.JSON(fiber.Map{"ok": true})
}
