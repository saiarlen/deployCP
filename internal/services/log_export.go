package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"deploycp/internal/hostops"
	"deploycp/internal/models"
	"deploycp/internal/repositories"
	"deploycp/internal/utils"
)

// The control socket carries only a verified source and time window. Log
// bytes go through a separate pipe, independent of the bounded preview.
func hostLogExport(ctx context.Context, dst io.Writer, req hostops.Request) error {
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	stop := context.AfterFunc(ctx, func() { reader.Close() })
	defer stop()
	go func() {
		defer reader.Close()
		_, err := io.Copy(dst, reader)
		done <- err
	}()
	message, err := hostops.Call(ctx, req, writer)
	writer.Close()
	if copyErr := <-done; copyErr != nil {
		return copyErr
	}
	if err != nil {
		switch message {
		case utils.ErrLogDates.Error():
			return utils.ErrLogDates
		case utils.ErrLogChanged.Error():
			return utils.ErrLogChanged
		}
	}
	return err
}

func (s *ServiceService) ExportLog(ctx context.Context, ref string, period utils.LogWindow, w io.Writer) error {
	item, err := s.findByRef(ref)
	if err != nil {
		return err
	}
	unit := strings.TrimSuffix(s.resolvedServiceName(ctx, item.Name), ".service")
	if s.cfg.Features.PlatformMode == "dryrun" {
		return os.ErrNotExist
	}
	if s.cfg.App.Separated {
		return hostLogExport(ctx, w, hostops.Request{Operation: "logs", Unit: unit, LogExport: &period})
	}
	return legacyJournal(ctx, w, period, unit)
}

func legacyJournal(ctx context.Context, w io.Writer, period utils.LogWindow, unit string) error {
	unit = strings.TrimSuffix(unit, ".service")
	if !serviceNamePattern.MatchString(unit) {
		return os.ErrInvalid
	}
	return hostops.ExportJournal(ctx, w, period, "-u", unit+".service")
}

func exportListedFile(ctx context.Context, w io.Writer, period utils.LogWindow, file string, files []LogFileInfo) error {
	for _, item := range files {
		if item.Name != file || item.Path == "" || filepath.Base(file) != file || !filepath.IsAbs(item.Path) {
			continue
		}
		switch item.Type {
		case "access", "error", "runtime", "stdout", "stderr", "other":
			return period.Files(ctx, w, item.Path, -1)
		}
	}
	return os.ErrInvalid
}

func (s *AppService) ExportLog(ctx context.Context, id uint, file string, period utils.LogWindow, w io.Writer) error {
	if s.cfg != nil && s.cfg.App.Separated {
		app, e := s.repo.Find(id)
		if e != nil || app.WebsiteID == nil || *app.WebsiteID != id {
			return errors.New("linked platform required")
		}
		return s.websites.ExportLog(ctx, id, file, period, w)
	}
	list, e := s.ListLogFiles(id)
	if e != nil {
		return e
	}
	return exportListedFile(ctx, w, period, file, list)
}

func (s *WebsiteService) ExportLog(ctx context.Context, id uint, file string, period utils.LogWindow, w io.Writer) error {
	site, e := s.repo.Find(id)
	if e != nil {
		return e
	}
	var ref hostops.SiteRef
	managed := s.cfg != nil && s.cfg.App.Separated
	if managed {
		ref, e = managedRef(site)
		if e != nil {
			return e
		}
	}
	if file == "deploycp-panel-filtered.log" {
		if site.ID == 0 || s.audit == nil || s.audit.repo == nil {
			return os.ErrInvalid
		}
		var appID uint
		if app := s.logRuntimeApp(site); app != nil && app.WebsiteID != nil && *app.WebsiteID == site.ID {
			appID = app.ID
		}
		filter := LogAuditFilter(period)
		return s.audit.repo.ExportActivity(ctx, filter, site.ID, appID, func(a models.AuditLog) error {
			_, err := fmt.Fprintf(w, "%s %s\n", a.CreatedAt.UTC().Format(time.RFC3339), a.Action)
			return err
		})
	}
	if !managed {
		if file == "runtime-journal.log" {
			if s.cfg == nil || s.cfg.Features.PlatformMode == "dryrun" {
				return os.ErrNotExist
			}
			app := s.logRuntimeApp(site)
			if app == nil {
				return os.ErrInvalid
			}
			return legacyJournal(ctx, w, period, app.ServiceName)
		}
		list, err := s.ListLogFiles(id)
		if err != nil {
			return err
		}
		return exportListedFile(ctx, w, period, file, list)
	}
	req := hostops.Request{Log: &ref, LogExport: &period}
	switch file {
	case "access.log":
		req.Operation = "site-access"
	case "error.log":
		req.Operation = "site-error"
	case "runtime-journal.log":
		req.Operation = "site-journal"
	case "runtime-errors-priority-0-3.log":
		req.Operation = "site-journal-errors"
	case "runtime-other-priority-4-7.log":
		req.Operation = "site-journal-other"
	default:
		if !strings.HasPrefix(file, "logs/") {
			return os.ErrInvalid
		}
		req.Operation = "site-custom-log"
		req.LogName = strings.TrimPrefix(file, "logs/")
	}
	if strings.HasPrefix(req.Operation, "site-journal") {
		app := s.logRuntimeApp(site)
		if app == nil || app.ServiceName != appSystemdServiceName(ref.Domain) {
			return os.ErrInvalid
		}
	}
	return hostLogExport(ctx, w, req)
}

func LogAuditFilter(period utils.LogWindow) repositories.AuditFilter {
	var filter repositories.AuditFilter
	if period.Since != 0 {
		filter.Start = time.Unix(period.Since, 0)
		filter.End = time.Now().Add(time.Second)
		if period.Until != 0 {
			filter.End = time.Unix(period.Until, 0)
		}
	}
	return filter
}
