package linux

import (
	"os"
	"path/filepath"
	"testing"

	"deploycp/internal/config"
	"deploycp/internal/system"
)

func TestServiceStatusWithNonzeroExit(t *testing.T) {
	cfg := &config.Config{}
	cfg.Paths.SystemctlBinary = filepath.Join(t.TempDir(), "status-fixture")
	script := "#!/bin/sh\ncase $1 in\nis-active) echo inactive; exit 3;;\nis-enabled) echo disabled; exit 1;;\nesac\nexit 2\n"
	if err := os.WriteFile(cfg.Paths.SystemctlBinary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	status, err := New(cfg, system.NewRunner(nil)).Services().Status(t.Context(), "fixture")
	if err != nil || status.Active || status.Enabled || status.ActiveState != "inactive" || status.UnitFileState != "disabled" {
		t.Fatalf("unexpected service state %+v: %v", status, err)
	}
}

func TestServiceProperties(t *testing.T) {
	s := parseServiceStatus("example", "LoadState=loaded\nActiveState=active\nSubState=running\nFragmentPath=/etc/systemd/system/example.service\nUnitFileState=enabled")
	if !s.Active || !s.Enabled || s.SubState != "running" || s.LoadState != "loaded" || s.FragmentPath != "/etc/systemd/system/example.service" {
		t.Fatal(s)
	}
	missing := parseServiceStatus("gone", "ActiveState=inactive\nLoadState=not-found\nUnitFileState=disabled\n")
	if missing.Active || missing.Enabled || missing.LoadState != "not-found" {
		t.Fatal(missing)
	}
}
