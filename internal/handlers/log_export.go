package handlers

import (
	"compress/gzip"
	"context"
	"deploycp/internal/feedback"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"deploycp/internal/models"
	"deploycp/internal/services"
	"deploycp/internal/utils"
	"github.com/gofiber/fiber/v2"
)

// Advance calendar dates separately from local times. At a midnight clock
// change, time.Date can normalize to 23:00 on the preceding calendar day.
func logDayStart(day time.Time, loc *time.Location) time.Time {
	year, month, date := day.Date()
	start := time.Date(year, month, date, 0, 0, 0, 0, loc)
	if start.Day() != date {
		_, next := start.ZoneBounds()
		if !next.IsZero() {
			return next
		}
	}
	return start
}

func logPeriod(now time.Time, period, from, to string) (int64, int64, error) {
	loc := utils.PanelLocation()
	t := now.In(loc)
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	if period != "custom" && (from != "" || to != "") {
		return 0, 0, fiber.ErrBadRequest
	}
	switch period {
	case "", "all":
		return 0, 0, nil
	case "1h":
		return now.Add(-time.Hour).Unix(), 0, nil
	case "24h":
		return now.Add(-24 * time.Hour).Unix(), 0, nil
	case "7d":
		return now.Add(-7 * 24 * time.Hour).Unix(), 0, nil
	case "today", "yesterday":
		if period == "yesterday" {
			day = day.AddDate(0, 0, -1)
		}
		return logDayStart(day, loc).Unix(), logDayStart(day.AddDate(0, 0, 1), loc).Unix(), nil
	case "custom":
		a, e1 := time.Parse(time.DateOnly, from)
		b, e2 := time.Parse(time.DateOnly, to)
		if e1 == nil && e2 == nil && !b.Before(a) {
			start := logDayStart(a, loc).Unix()
			end := logDayStart(b.AddDate(0, 0, 1), loc).Unix()
			if start > 0 && end > start {
				return start, end, nil
			}
		}
	}
	return 0, 0, fiber.ErrBadRequest
}

type logWriterFunc func(context.Context, utils.LogWindow, io.Writer) error

type logBudget struct {
	w        io.Writer
	left     int
	exceeded bool
}

func (b *logBudget) Write(p []byte) (int, error) {
	if len(p) > b.left {
		b.exceeded = true
		return 0, utils.ErrLogSize
	}
	b.left -= len(p)
	return b.w.Write(p)
}

var attachmentName = regexp.MustCompile(`[^a-zA-Z0-9._-]`)

// Complete the checked transfer before sending headers. Never serve a partial
// archive as a successful download on rotation, cancellation or size failure.
func logArchive(c *fiber.Ctx, name string, write logWriterFunc) error {
	c.Set("Cache-Control", "private, no-store")
	since, until, e := logPeriod(time.Now(), c.Query("period"), c.Query("from"), c.Query("to"))
	if e != nil {
		return fiber.ErrBadRequest
	}
	window := utils.LogWindow{Since: since, Until: until, Zone: utils.PanelLocation().String()}
	if !window.Valid() {
		return fiber.ErrBadRequest
	}
	ctx, cancel := context.WithTimeout(c.Context(), 100*time.Second)
	defer cancel()
	f, e := os.CreateTemp("", "dcp-logs-*")
	if e != nil {
		return fiber.ErrServiceUnavailable
	}
	defer func() {
		if f != nil {
			f.Close()
		}
	}()
	if os.Remove(f.Name()) != nil {
		return fiber.ErrServiceUnavailable
	}
	z := gzip.NewWriter(f)
	budget := logBudget{w: z, left: utils.MaxLogExport}
	err := write(ctx, window, &budget)
	closed := z.Close()
	if budget.exceeded || errors.Is(err, utils.ErrLogSize) {
		return c.Status(422).JSON(publicError(c, feedback.Failure("LOG_EXPORT", utils.ErrLogSize.Error(), "")))
	}
	if err != nil {
		for _, reason := range []error{utils.ErrLogDates, utils.ErrLogChanged} {
			if errors.Is(err, reason) {
				return c.Status(422).JSON(publicError(c, feedback.Failure("LOG_EXPORT", reason.Error(), "")))
			}
		}
		if n, ok := feedback.Known(err); ok {
			return c.Status(422).JSON(publicError(c, n))
		}
		return c.Status(422).JSON(publicError(c, feedback.Failure("LOG_EXPORT", "The log export could not be completed. Check the source or choose a shorter range.", "")))
	}
	if closed != nil || ctx.Err() != nil {
		return fiber.ErrServiceUnavailable
	}
	if budget.left == utils.MaxLogExport {
		return c.Status(422).JSON(publicError(c, feedback.Failure("LOG_EXPORT", "No log entries found for this period. Try another range or All retained.", "")))
	}
	info, e := f.Stat()
	if e != nil {
		return fiber.ErrInternalServerError
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return fiber.ErrInternalServerError
	}
	safe := attachmentName.ReplaceAllString(filepath.Base(name), "_")
	c.Attachment(safe + ".gz")
	c.Set("Content-Type", "application/gzip")
	stream := f
	f = nil
	return c.SendStream(stream, int(info.Size()))
}

type logSource interface {
	ExportLog(context.Context, uint, string, utils.LogWindow, io.Writer) error
}

func platformLogDownload(c *fiber.Ctx, s logSource, id uint, name string) error {
	return logArchive(c, name, func(ctx context.Context, window utils.LogWindow, dst io.Writer) error {
		return s.ExportLog(ctx, id, name, window, dst)
	})
}

func (h *SettingsHandler) downloadActivity(c *fiber.Ctx) error {
	return logArchive(c, "activity.log", func(ctx context.Context, p utils.LogWindow, w io.Writer) error {
		filter := services.LogAuditFilter(p)
		filter.Event, filter.Actor = strings.TrimSpace(c.Query("event")), c.Query("actor")
		return h.auditRepo.ExportActivity(ctx, filter, 0, 0, func(event models.AuditLog) error {
			_, e := io.WriteString(w, prettyEventDetails(event)+"\n")
			return e
		})
	})
}

func panelLogDownload(c *fiber.Ctx, name, path string) error {
	return logArchive(c, name+".log", func(ctx context.Context, p utils.LogWindow, w io.Writer) error { return p.Files(ctx, w, path, -1) })
}

func serviceLogDownload(c *fiber.Ctx, s *services.ServiceService, ref string) error {
	return logArchive(c, "service-"+ref+".log", func(ctx context.Context, p utils.LogWindow, w io.Writer) error { return s.ExportLog(ctx, ref, p, w) })
}
