package services

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"deploycp/internal/hostops"
	"deploycp/internal/models"
)

func (s *WebsiteService) managedLogFiles(site *models.Website) []LogFileInfo {
	files := []LogFileInfo{{Name: "access.log", Type: "access"}, {Name: "error.log", Type: "error"}}
	if app := s.logRuntimeApp(site); app != nil && app.ServiceName != "" {
		files = append(files, LogFileInfo{Name: "runtime-journal.log", Type: "journal"}, LogFileInfo{Name: "runtime-errors-priority-0-3.log", Type: "journal"}, LogFileInfo{Name: "runtime-other-priority-4-7.log", Type: "journal"}, LogFileInfo{Name: "runtime-service-status.txt", Type: "status"}, LogFileInfo{Name: "runtime-systemd-unit.conf", Type: "unit"})
	}
	if s.audit != nil && s.audit.repo != nil {
		files = append(files, LogFileInfo{Name: "deploycp-panel-filtered.log", Type: "panel"})
	}
	if ref, e := managedRef(site); e == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		data, err := hostops.Call(ctx, hostops.Request{Operation: "site-custom-logs", Log: &ref, Lines: 1}, nil)
		var names []string
		if err == nil && json.Unmarshal([]byte(data), &names) == nil {
			for _, n := range names {
				files = append(files, LogFileInfo{Name: "logs/" + n, Type: "custom"})
			}
		}
	}
	return append(files, LogFileInfo{Name: "runtime-info.json", Type: "runtime"}, LogFileInfo{Name: "nginx-vhost.conf", Type: "config"}, LogFileInfo{Name: "platform-debug.txt", Type: "debug"})
}

// The controller never resolves a user-supplied file path or executes a
// tenant's Python or Node binary to produce a diagnostic.
func (s *WebsiteService) managedLog(site *models.Website, filename string, lines int) (string, error) {
	ref, err := managedRef(site)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var op, logName string
	lines = min(2000, normalizedLogLines(lines))
	switch filename {
	case "runtime-info.json":
		op = "site-runtime-info"
	case "access.log":
		op = "site-access"
	case "error.log":
		op = "site-error"
	case "nginx-vhost.conf":
		op = "site-vhost"
	case "platform-debug.txt":
		return s.platformDebugSnapshot(site, s.logRuntimeApp(site)), nil
	case "deploycp-panel-filtered.log":
		if s.audit == nil || s.audit.repo == nil {
			return "", fmt.Errorf("site activity unavailable")
		}
		var appID uint
		if app := s.logRuntimeApp(site); app != nil && app.WebsiteID != nil && *app.WebsiteID == site.ID {
			appID = app.ID
		}
		rows, e := s.audit.repo.SiteActivity(site.ID, appID, lines)
		if e != nil {
			return "", e
		}
		var b strings.Builder
		for i := len(rows) - 1; i >= 0; i-- {
			fmt.Fprintf(&b, "%s %s\n", rows[i].CreatedAt.UTC().Format(time.RFC3339), rows[i].Action)
		}
		return b.String(), nil
	case "runtime-errors-priority-0-3.log", "runtime-other-priority-4-7.log", "runtime-journal.log", "runtime-service-status.txt", "runtime-systemd-unit.conf":
		app := s.logRuntimeApp(site)
		if app == nil || app.ServiceName != appSystemdServiceName(ref.Domain) {
			return "", fmt.Errorf("runtime is not configured")
		}
		switch filename {
		case "runtime-errors-priority-0-3.log":
			op = "site-journal-errors"
		case "runtime-other-priority-4-7.log":
			op = "site-journal-other"
		case "runtime-service-status.txt":
			status, err := s.adapter.Services().Status(ctx, app.ServiceName)
			if err != nil {
				return "", err
			}
			return formatRuntimeServiceStatus(app, status), nil
		case "runtime-systemd-unit.conf":
			op = "site-unit"
		default:
			op = "site-journal"
		}
	default:
		if !strings.HasPrefix(filename, "logs/") {
			return "", fmt.Errorf("unknown platform log")
		}
		op = "site-custom-log"
		logName = strings.TrimPrefix(filename, "logs/")
	}
	return hostops.Call(ctx, hostops.Request{Operation: op, Log: &ref, Lines: lines, LogName: logName}, nil)
}

func (s *WebsiteService) ManagedRuntimeInfo(ctx context.Context, site *models.Website) *hostops.RuntimeInfo {
	ref, err := managedRef(site)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	data, err := hostops.Call(ctx, hostops.Request{Operation: "site-runtime-info", Log: &ref, Lines: 1}, nil)
	var info hostops.RuntimeInfo
	if err != nil || json.Unmarshal([]byte(data), &info) != nil {
		return nil
	}
	return &info
}
