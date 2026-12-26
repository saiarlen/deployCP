package services

import (
	"context"
	"fmt"
	"time"

	"deploycp/internal/hostops"
	"deploycp/internal/models"
)

func (s *WebsiteService) managedLogFiles(site *models.Website) []LogFileInfo {
	files := []LogFileInfo{{Name: "access.log", Type: "access"}, {Name: "error.log", Type: "error"}}
	if app := s.logRuntimeApp(site); app != nil && app.ServiceName != "" {
		files = append(files, LogFileInfo{Name: "runtime-journal.log", Type: "journal"}, LogFileInfo{Name: "runtime-service-status.txt", Type: "status"}, LogFileInfo{Name: "runtime-systemd-unit.conf", Type: "unit"})
	}
	return append(files, LogFileInfo{Name: "nginx-vhost.conf", Type: "config"}, LogFileInfo{Name: "platform-debug.txt", Type: "debug"})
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
	var op string
	switch filename {
	case "access.log":
		op = "site-access"
	case "error.log":
		op = "site-error"
	case "nginx-vhost.conf":
		op = "site-vhost"
	case "platform-debug.txt":
		return s.platformDebugSnapshot(site, s.logRuntimeApp(site)), nil
	case "runtime-journal.log", "runtime-service-status.txt", "runtime-systemd-unit.conf":
		app := s.logRuntimeApp(site)
		if app == nil || app.ServiceName != appSystemdServiceName(ref.Domain) {
			return "", fmt.Errorf("runtime is not configured")
		}
		switch filename {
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
		return "", fmt.Errorf("unknown platform log")
	}
	return hostops.Call(ctx, hostops.Request{Operation: op, Log: &ref, Lines: min(1000, normalizedLogLines(lines))}, nil)
}
