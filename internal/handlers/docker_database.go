package handlers

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"deploycp/internal/containers"
	"github.com/gofiber/fiber/v2"
)

func (h *WebsiteHandler) DockerDatabase(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	site, e := h.dockerSite(c)
	if e != nil {
		return e
	}
	engine, service, revision := c.Params("engine"), c.Params("service"), c.Params("revision")
	if c.Method() == fiber.MethodGet || c.Method() == fiber.MethodHead {
		return h.base.Render(c, "docker_database", fiber.Map{
			"Title": "Container database", "Engine": engine, "Service": service, "Domain": site.ManagedDomain(),
			"BackURL": platformURLWithTab("website", site.ID, "docker"),
		})
	}
	// Credentials, database names and queries must never come from URL parameters.
	if len(c.Context().QueryArgs().QueryString()) != 0 {
		return fiber.ErrBadRequest
	}
	form, e := c.MultipartForm()
	if e != nil {
		return fiber.ErrBadRequest
	}
	field := func(k string) string {
		if len(form.Value[k]) == 1 {
			return form.Value[k][0]
		}
		return ""
	}
	db := containers.Database{Engine: engine, Mode: field("mode"), User: field("user"), Password: field("password"), Name: field("database"), Table: field("table")}
	req := containers.Request{ID: site.ID, Service: service, Revision: revision, Action: "database", DB: db}
	if req.Check() != nil {
		return dockerFailure(c, errors.New("check the database, account and action"))
	}
	var sql []byte
	var dump *os.File
	switch db.Mode {
	case "query":
		if field("confirm") != "RUN" {
			return fiber.ErrBadRequest
		}
		sql = []byte(field("sql"))
	case "import":
		if field("confirm") != "IMPORT" || len(form.File["dump"]) != 1 {
			return fiber.ErrBadRequest
		}
		f, err := form.File["dump"][0].Open()
		if err != nil {
			return fiber.ErrBadRequest
		}
		defer f.Close()
		sql, e = io.ReadAll(io.LimitReader(f, containers.MaxSQL+1))
		if e != nil {
			return fiber.ErrBadRequest
		}
	case "export":
		dump, e = os.CreateTemp("", "dcp-sql-*")
		if e != nil {
			return fiber.ErrServiceUnavailable
		}
		defer func() {
			if dump != nil {
				dump.Close()
			}
		}()
		if os.Remove(dump.Name()) != nil {
			return fiber.ErrServiceUnavailable
		}
	}
	if len(sql) > containers.MaxSQL {
		return dockerFailure(c, errors.New("SQL input exceeds 3 MiB"))
	}
	ctx, cancel := context.WithTimeout(c.Context(), 100*time.Second)
	defer cancel()
	result, e := h.service.DockerDatabase(ctx, site, req, currentUserID(c), c.IP(), sql, dump)
	if e != nil {
		return dockerFailure(c, e)
	}
	if db.Mode == "export" {
		if _, e = dump.Seek(0, io.SeekStart); e != nil {
			return fiber.ErrInternalServerError
		}
		// SendStream owns and closes the descriptor after Fiber returns.
		c.Attachment(service + ".sql")
		c.Set("Content-Type", "application/octet-stream")
		stream := dump
		dump = nil
		return c.SendStream(stream)
	}
	return c.JSON(fiber.Map{"result": result.Result, "truncated": result.Truncated})
}
