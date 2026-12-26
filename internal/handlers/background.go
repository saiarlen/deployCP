package handlers

import (
	"context"
	"os"
	"strings"

	"deploycp/internal/jobs"
	"deploycp/internal/system"
	"github.com/gofiber/fiber/v2"
)

// These operations retain their synchronous response for ordinary form posts.
// Only users who can read the job history can opt into a detached response.
func prefersJob(c *fiber.Ctx) bool {
	return c.Get("Prefer") == "respond-async" && authUserRole(c) == "admin"
}

type backgroundTask struct {
	actor *uint
	ip    string
	lock  *os.File
}

// Never hold a Fiber context, form slice or header beyond the request.
// The worker keeps the same flock until the terminal state is recorded.
func submitJob(c *fiber.Ctx, kind string, work func(context.Context, backgroundTask) error) error {
	if !prefersJob(c) {
		return fiber.ErrForbidden
	}
	lock, _ := c.Locals("operation_lock").(*os.File)
	held, err := system.RetainOperations(lock)
	if err != nil {
		return fiber.ErrServiceUnavailable
	}
	task := backgroundTask{actor: currentUserID(c), ip: strings.Clone(c.IP()), lock: held}
	id, err := jobs.Submit(c.Context(), kind, func(ctx context.Context) error {
		return work(ctx, task)
	}, func(error) { held.Close() })
	if err != nil {
		return fiber.ErrServiceUnavailable
	}
	c.Set("Preference-Applied", "respond-async")
	return c.Status(202).JSON(fiber.Map{"job": id})
}

func (h *AppHandler) provisionJob(c *fiber.Ctx) error {
	// A generated password must be returned through the signed-in session.
	// Do not detach requests that need a one-time secret in the response.
	field := func(name string) string { return strings.Clone(c.FormValue(name)) }
	username, password := strings.TrimSpace(field("site_username")), field("site_password")
	if username != "" && password == "" {
		return fiber.ErrBadRequest
	}
	plan := h.platformPlan(c)
	return submitJob(c, "site.provision", func(ctx context.Context, task backgroundTask) error {
		jobs.Stage(ctx, "validate")
		in, err := h.platformInput(plan)
		if err != nil {
			return err
		}
		jobs.Stage(ctx, "provision")
		_, _, err = h.websiteService.Provision(ctx, in, username, password, task.actor, task.ip)
		return err
	})
}
