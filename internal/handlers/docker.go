package handlers

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"deploycp/internal/containers"
	"deploycp/internal/feedback"
	"deploycp/internal/jobs"
	"deploycp/internal/models"
	"deploycp/internal/repositories"
	"deploycp/internal/services"
	"deploycp/internal/utils"
	"github.com/gofiber/fiber/v2"
)

// Only fixed messages are persisted by the background job runner. The
// underlying Docker output remains in the project-scoped log viewer.
func dockerJobFailure(err error) error {
	msg := err.Error()
	// The host also returns dependency errors here. Only carry known panel
	// instructions across the boundary into the public job history.
	switch msg {
	case "volume restore incomplete. Keep traffic paused and restore the safety backup":
		return feedback.Failure("DOCKER_RESTORE_INCOMPLETE", "Volume restore incomplete.", "Keep traffic paused and restore the safety backup.")
	case "retry the interrupted restore or select its safety backup",
		"restore was interrupted. Select a backup and repeat the restore",
		"roll back to the last release first so existing volumes can be backed up",
		"resume the interrupted deployment before restoring",
		"restore includes a detached volume. Roll back to its release first to protect its current data",
		"project key missing. Recover the key from the server backup":
		return feedback.Failure("DOCKER_RECOVERY", msg, "")
	case "backup integrity check failed", "backup service state is missing or invalid":
		return feedback.Failure("DOCKER_BACKUP_INVALID", "The backup could not be verified.", "Choose a different backup and check its integrity before restoring.")
	case "volume is missing or not owned by this project", "volume is in use":
		return feedback.Failure("DOCKER_VOLUME", msg, "Check project storage and volume ownership before retrying.")
	case "backup limit reached. Remove an older manual backup first", "backup requires the BusyBox 1.37.0 helper image",
		"check the backup and resume the application", "resolve interrupted Docker deployment before backup":
		return feedback.Failure("DOCKER_BACKUP", msg, "")
	case "deployment changed or unavailable. Reopen the database from the Docker tab",
		"database client failed. Check credentials, permissions and the client version in the container",
		"SQL transfer failed. Exports are limited to 256 MiB":
		return feedback.Failure("DOCKER_DATABASE", msg, "")
	case "log export exceeds 256 MiB or failed. Choose a shorter range":
		return feedback.Failure("LOG_EXPORT", msg, "")
	case "no deployment output available", "no active deployment to download logs from",
		"no retained container for the selected log source", "container logs unavailable. Check the service or choose a shorter time range":
		return feedback.Failure("DOCKER_LOGS", msg, "Refresh the log sources and verify the selected deployment.")
	case "the live release changed. Refresh the log sources":
		return feedback.Failure("DOCKER_STALE", "The live release changed.", "Refresh the log sources and select the service again.")
	case "the HTTP service changed. Replace or explicitly clear its saved environment",
		"the reviewed variables changed. Reload before editing", "no active variables to edit. Refresh the deployment",
		"Remove the top-level name: field from the Compose file and validate again. DeployCP assigns the project name.",
		"no Compose file or Dockerfile found in the selected project directory", "multiple Compose files found. Choose a file under Source",
		"Too many Docker files. Enter the project directory manually.", "specify the HTTP container port", "declare named storage in Compose",
		"service limits exceed the configured maximum or use unsupported memory units", "edit or remove each variable only once",
		"the project directory or image repository changed. Replace or explicitly clear saved variables before validating":
		return feedback.Failure("DOCKER_CONFIG", msg, "")
	}
	switch {
	case strings.HasPrefix(msg, "duplicate environment variable "), strings.HasPrefix(msg, "duplicate variable "):
		return feedback.Failure("DOCKER_CONFIG", "Duplicate environment variable.", "Define each variable only once.")
	case strings.HasPrefix(msg, "required by ") && strings.HasSuffix(msg, ". Stop dependents first or confirm the override"):
		return feedback.Failure("DOCKER_DEPENDENCY", msg, "")
	case strings.HasPrefix(msg, "Compose build failed"):
		return feedback.Failure("DOCKER_BUILD", "Image build failed.", "Open Deployment logs to check the Dockerfile and build dependencies.")
	case strings.HasPrefix(msg, "Compose up failed"):
		return feedback.Failure("DOCKER_START", "A service could not start.", "Check the deployment logs, required services and available memory.")
	case strings.HasPrefix(msg, "could not pull the image"):
		return feedback.Failure("DOCKER_PULL", "The image could not be downloaded.", "Check the image name, tag and registry access.")
	case strings.Contains(msg, "readiness checks"):
		return feedback.Failure("DOCKER_HEALTH", "The application failed its health check.", "Verify the HTTP service, container port, health path and startup grace period.")
	case strings.Contains(msg, "interrupted operation") || strings.Contains(msg, "deployment and recovery failed"):
		return feedback.Failure("DOCKER_RECOVERY", "Deployment recovery needs attention.", "Open Recovery and check persistent data before resuming.")
	case strings.Contains(msg, "live release changed") || strings.Contains(msg, "validate this revision"):
		return feedback.Failure("DOCKER_STALE", "The deployment changed.", "Review the latest files before confirming again.")
	case strings.Contains(msg, "project busy"):
		return feedback.Failure("DOCKER_BUSY", "A deployment is in progress.", "Wait for it to finish and refresh.")
	case strings.HasPrefix(msg, "declare a named volume"):
		return feedback.Failure("DOCKER_VOLUME", "An image requires persistent storage.", "Declare a named volume for each data directory before deploying.")
	case strings.HasPrefix(msg, "Container action completed."):
		return feedback.Failure("DOCKER_ROUTE", "The release changed but routing needs attention.", "Verify Nginx, relays and firewall rules in Networking before running Repair routing.")
	}
	return err
}
func dockerFailure(c *fiber.Ctx, err error) error {
	if errors.Is(err, utils.ErrLogDates) {
		return c.Status(422).JSON(publicError(c, feedback.Field("from", utils.ErrLogDates.Error())))
	}
	return c.Status(422).JSON(publicError(c, dockerJobFailure(err)))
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
	case "changes":
		if role != "admin" {
			return fiber.ErrForbidden
		}
		req.Options.Directory = c.Query("directory")
		req.Revision = c.Query("release")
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
		req.All = c.Query("all") == "1"
		req.Deployment = c.Query("deployment") == "1"
		req.Release = c.Query("release")
		if c.Query("download") == "1" {
			req.Download = true
			if req.Check() != nil {
				return fiber.ErrBadRequest
			}
			return h.downloadDockerLogs(c, site, req)
		}
		var err error
		req.Since, req.Until, err = logPeriod(time.Now(), c.Query("period"), c.Query("from"), c.Query("to"))
		if err != nil || req.Check() != nil {
			return fiber.ErrBadRequest
		}
	default:
		return fiber.ErrBadRequest
	}
	out, e := h.service.Docker(ctx, site, req, nil, "")
	if e != nil {
		return dockerFailure(c, e)
	}
	if role != "admin" {
		out.Options = containers.Options{}
		out.Review = nil
		if out.Stage != "" {
			out.Logs = ""
		}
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
	optional := func(k string) int {
		if !submittedField(c, k) {
			return 0
		}
		// Legacy clients omit these controls. Blank and duplicate values are invalid.
		if len(c.Request().PostArgs().PeekMulti(k)) > 1 {
			return -1
		}
		if value := number(k); value > 0 {
			return value
		}
		return -1
	}
	return containers.Options{MergeFrom: field("MergeFrom"), LogSize: optional("LogSize"), LogFiles: optional("LogFiles"), MergeEnv: field("MergeEnv") == "on", RemoveEnv: field("RemoveEnv"), RemoveVars: field("RemoveVars"), Directory: field("Directory"), File: field("File"), Image: field("Image"), Primary: field("Primary"), Port: number("Port"), Env: field("Env"), Vars: field("Vars"), ClearEnv: field("ClearEnv") == "on", Path: field("Path"), Restart: field("Restart"), Optional: field("Optional"), Jobs: field("Jobs"), Storage: field("Storage"), Memory: number("Memory"), CPU: cpu, Pids: number("Pids"), Interval: number("Interval"), Timeout: number("Timeout"), Grace: number("Grace"), Failures: number("Failures"), Successes: number("Successes"), Recover: field("Recover") == "on"}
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
	var reviewed string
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
			result, e := h.service.Docker(ctx, site, job, t.actor, t.ip)
			if action == "validate" && e == nil {
				reviewed = result.Pending
				if reviewed == "" {
					return feedback.Failure("DOCKER_REVIEW", "The review could not be confirmed.", "Check the project files and review again before deploying.")
				}
			}
			if e != nil {
				if len(sites) == 1 {
					return dockerJobFailure(e)
				}
				failures = append(failures, fmt.Sprintf("#%d", job.ID))
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
		if len(failures) > 0 {
			n := feedback.Failure("DOCKER_BULK", fmt.Sprintf("%s failed for %d of %d applications.", action, len(failures), len(sites)), "Check status and logs before retrying failed applications.")
			if len(failures) < len(sites) {
				n.Kind = "warning"
				n.Code = "DOCKER_PARTIAL"
			}
			n.Resource = strings.Join(failures[:min(12, len(failures))], ", ")
			if len(failures) > 12 {
				n.Resource += fmt.Sprintf(" and %d more", len(failures)-12)
			}
			return n
		}
		return nil
	}
	if prefersJob(c) {
		return submitJob(c, kind, work)
	}
	if e := jobs.Run(c.Context(), kind, func(ctx context.Context) error { return work(ctx, backgroundTask{actor: currentUserID(c), ip: c.IP()}) }); e != nil {
		return dockerFailure(c, e)
	}
	return c.JSON(fiber.Map{"ok": true, "reviewed": reviewed})
}
