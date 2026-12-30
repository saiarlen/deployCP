package services

import (
	"context"
	"deploycp/internal/jobs"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"time"

	"deploycp/internal/hostops"
	"deploycp/internal/system"
)

type InstallationView struct {
	Profile, Target, Missing, Labels, Status, Review string
	Blocked                                          bool
	Available, Running                               bool
}

var componentLabels = map[string]string{"php": "PHP-FPM and database extensions", "mariadb": "MariaDB", "postgres": "PostgreSQL", "redis": "Redis", "ftp": "ProFTPD with TLS", "varnish": "Varnish"}
var profileNames = map[string]string{"minimal": "Minimal", "standard": "Standard", "full": "Full", "custom": "Custom"}

func (s *SettingsService) ProfileView(target string) InstallationView {
	key, _ := s.repo.Get("installed_profile")
	if key == "" {
		key = os.Getenv("DEPLOYCP_PROFILE")
	}
	v := InstallationView{Profile: profileNames[key]}
	if v.Profile == "" {
		v.Profile = "Custom"
	}
	state, _ := s.repo.Get("profile_operation")
	// After a process restart the old shell can still own the shared lock.
	// Never clear a live job, or leave an interrupted one stuck forever.
	if state == "running" && !s.profileActive.Load() && s.cfg.Database.SQLitePath != "" {
		if lock, err := system.LockOperations(s.cfg.Database.SQLitePath); err == nil {
			if latest, _ := s.repo.Get("profile_operation"); latest == "running" && !s.profileActive.Load() {
				state = "failed"
				_ = s.repo.Set("profile_operation", state, false)
			}
			lock.Close()
		}
	}
	switch state {
	case "running":
		v.Running = true
		v.Status = "Adding components. Refresh to check progress."
	case "failed":
		v.Status = "Installation did not finish. Review /var/log/deploycp/controller/profile-install.log and service status before retrying."
	case "complete":
		v.Status = "Components installed. Check service status below."
	}
	v.Available = runtime.GOOS == "linux" && s.cfg.Features.PlatformMode != "dryrun" && s.cfg.Features.EnableServiceManage && s.cfg.App.Separated
	if target != "standard" && target != "full" && componentLabels[target] == "" || v.Running {
		return v
	}
	v.Target = target
	if !v.Available {
		return v
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	data, err := hostops.Call(ctx, hostops.Request{Operation: "preview", Profile: target}, nil)
	if err != nil {
		v.Available = false
		v.Status = "Unable to read the system service inventory. Check systemd before adding components."
		return v
	}
	missing, review, _ := strings.Cut(data, "\n")
	v.Missing = strings.TrimSpace(missing)
	var notices []string
	for line := range strings.SplitSeq(strings.TrimSpace(review), "\n") {
		message, blocked := strings.CutPrefix(line, "BLOCK ")
		v.Blocked = v.Blocked || blocked
		notices = append(notices, message)
	}
	v.Review = strings.Join(notices, "\n")
	var labels []string
	for _, part := range strings.Fields(v.Missing) {
		labels = append(labels, componentLabels[part])
	}
	v.Labels = strings.Join(labels, ", ")
	return v
}

func (s *SettingsService) ExpandProfile(ctx context.Context, target, approved string, actor *uint, ip string, lock *os.File) error {
	if lock == nil || actor == nil || approved == "" || (target != "standard" && target != "full" && componentLabels[target] == "") {
		return fmt.Errorf("preview a supported profile first")
	}
	view := s.ProfileView(target)
	if !view.Available || view.Blocked || view.Running || view.Missing != approved {
		return fmt.Errorf("installation unavailable or plan changed. Refresh and review the components")
	}
	dir := filepath.Join(s.cfg.Paths.LogRoot, "controller")
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}
	logFile, err := os.CreateTemp(dir, ".profile-*")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "profile-install.log")
	if err := os.Rename(logFile.Name(), path); err != nil {
		logFile.Close()
		os.Remove(logFile.Name())
		return err
	}
	// Retain the same open file description when middleware closes its
	// handle on return. The helper passes the lock to the installer.
	held, err := system.RetainOperations(lock)
	if err != nil {
		logFile.Close()
		return err
	}

	request := hostops.Request{Operation: "expand", Profile: strings.Clone(target), Components: strings.Clone(approved)}
	if err := s.repo.Set("profile_operation", "running", false); err != nil {
		held.Close()
		logFile.Close()
		return err
	}
	s.profileActive.Store(true)

	userID, address, plan := *actor, strings.Clone(ip), strings.Clone(target)
	s.audit.Record(&userID, "profile.start", "installation", plan, address, strings.Fields(approved))
	_, err = jobs.Submit(ctx, "profile.expand", func(ctx context.Context) error {
		jobs.Stage(ctx, "install")
		output, e := hostops.Call(ctx, request, held)
		_, _ = logFile.WriteString(output)
		if e != nil {
			_, _ = fmt.Fprintln(logFile, e)
			return e
		}
		// New local database services may have initialized with packaged UTC defaults.
		if strings.Contains(request.Components, "postgres") || strings.Contains(request.Components, "mariadb") {
			s.StartTimezoneSync()
		}
		jobs.Stage(ctx, "save")
		if componentLabels[plan] != "" {
			return nil
		}
		return s.repo.Set("installed_profile", plan, false)
	}, func(e error) {
		defer held.Close()
		defer logFile.Close()
		defer s.profileActive.Store(false)
		state := "complete"
		if e != nil {
			state = "failed"
		}
		_ = s.repo.Set("profile_operation", state, false)
		s.audit.Record(&userID, "profile."+state, "installation", plan, address, nil)
	})
	return err
}
