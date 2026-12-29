package services

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUpdateProgressTracksDurableUpdaterStages(t *testing.T) {
	tests := []struct {
		state string
		log   string
		phase string
		want  int
	}{
		{state: "queued", phase: "Queued", want: 5},
		{state: "running", log: "Downloading deploycp-v1.2.0-linux-amd64.tar.gz", phase: "Downloading release package", want: 16},
		{state: "running", log: "Verifying deploycp-v1.2.0-linux-amd64.tar.gz", phase: "Verifying package integrity", want: 32},
		{state: "running", log: "restricted SSH bridge refreshed", phase: "Refreshing restricted SSH access", want: 60},
		{state: "running", log: "Verifying deploycp-v1.4.0\nCreating consistent SQLite rollback snapshot", phase: "Preparing the new release", want: 52},
		{state: "running", log: "restricted SSH bridge refreshed\nFail2ban protects SSH on TCP 7722", phase: "Configuring managed services", want: 76},
		{state: "running", log: "[OK] platform_mode: linux production mode", phase: "Verifying host health", want: 90},
		{state: "success", phase: "Complete", want: 100},
		{state: "failed", log: "DeployCP HTTP readiness check failed on 127.0.0.1", phase: "Stopped during verifying host health", want: 90},
		{state: "failed", log: "DeployCP update completed successfully", phase: "Update stopped", want: 0},
		{state: "failed", log: "Downloading deploycp-v1.2.0-linux-amd64.tar.gz", phase: "Stopped during downloading release package", want: 16},
	}
	for _, test := range tests {
		t.Run(test.state+"/"+test.phase, func(t *testing.T) {
			phase, got := updateProgress(test.state, test.log)
			if phase != test.phase || got != test.want {
				t.Fatalf("updateProgress(%q, %q) = (%q, %d), want (%q, %d)", test.state, test.log, phase, got, test.phase, test.want)
			}
		})
	}
}

func TestUpdateIsActive(t *testing.T) {
	for _, state := range []string{"queued", "running", " QUEUED "} {
		if !updateIsActive(state) {
			t.Fatalf("updateIsActive(%q) = false, want true", state)
		}
	}
	for _, state := range []string{"", "idle", "success", "failed"} {
		if updateIsActive(state) {
			t.Fatalf("updateIsActive(%q) = true, want false", state)
		}
	}
}

func TestIsStaleQueuedUpdate(t *testing.T) {
	now := time.Date(2026, time.August, 18, 12, 0, 0, 0, time.UTC)
	if !isStaleQueuedUpdate(updateJobState{State: "queued", StartedAt: now.Add(-3 * time.Minute).Format(time.RFC3339)}, now) {
		t.Fatal("expired queued update should be stale")
	}
	if isStaleQueuedUpdate(updateJobState{State: "queued", StartedAt: now.Add(-time.Minute).Format(time.RFC3339)}, now) {
		t.Fatal("recent queued update must remain active")
	}
	if isStaleQueuedUpdate(updateJobState{State: "running", StartedAt: now.Add(-time.Hour).Format(time.RFC3339)}, now) {
		t.Fatal("running update must not be treated as a stale queue")
	}
}

func TestUpdateConfirmedVersionAndQueue(t *testing.T) {
	s, repos := testSettingsService(t)
	s.cfg.App.Version = "v1.3.2"
	s.cfg.App.ReleaseRepo = "example/deploycp"
	s.cfg.Paths.StorageRoot = t.TempDir()
	u := NewUpdateService(s.cfg, repos.Settings, nil)
	if err := repos.Settings.Set(updateLatestVersionKey, "v1.4.1", false); err != nil {
		t.Fatal(err)
	}
	if err := u.StartInstall(nil, "", "v1.4.0"); err == nil || !strings.Contains(err.Error(), "version changed") {
		t.Fatalf("stale confirmation was not rejected: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(u.statusFilePath()), 0700); err != nil {
		t.Fatal(err)
	}
	for _, age := range []time.Duration{time.Second, 3 * time.Minute} {
		if err := u.writeJobState(updateJobState{State: "queued", StartedAt: time.Now().Add(-age).UTC().Format(time.RFC3339)}); err != nil {
			t.Fatal(err)
		}
		if view := u.FullView(); view.QueueExpired != (age > 2*time.Minute) || !view.UpdateAvailable {
			t.Fatalf("incorrect queued view: %+v", view)
		}
		if age == time.Second {
			if err := u.StartInstall(nil, "", "v1.4.1"); err == nil || !strings.Contains(err.Error(), "already running") {
				t.Fatalf("duplicate install: %v", err)
			}
		}
	}
}
