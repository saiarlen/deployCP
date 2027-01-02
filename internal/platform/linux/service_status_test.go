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

func TestServiceStatusUnavailable(t *testing.T) {
	for _, tc := range []struct{ name, script string }{
		{"missing command", ""},
		{"empty response", "exit 0"},
		{"failed probe", "echo private-diagnostic >&2; exit 1"},
		{"failed boot probe", "if [ \"$1\" = is-active ]; then echo active; exit 0; fi; exit 1"},
		{"empty boot probe", "if [ \"$1\" = is-active ]; then echo active; fi; exit 0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Paths.SystemctlBinary = filepath.Join(t.TempDir(), "status-fixture")
			if tc.script != "" {
				if err := os.WriteFile(cfg.Paths.SystemctlBinary, []byte("#!/bin/sh\n"+tc.script+"\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			status, err := New(cfg, system.NewRunner(nil)).Services().Status(t.Context(), "fixture")
			if err == nil || status.RawOutput != "" || status.ActiveState != "" || status.UnitFileState != "" {
				t.Fatalf("unavailable probe returned %+v: %v", status, err)
			}
		})
	}
}

func TestServiceStatusMissingUnit(t *testing.T) {
	cfg := &config.Config{}
	cfg.Paths.SystemctlBinary = filepath.Join(t.TempDir(), "status-fixture")
	script := "#!/bin/sh\nif [ \"$1\" = is-active ]; then echo inactive; exit 4; fi\nexit 1\n"
	if err := os.WriteFile(cfg.Paths.SystemctlBinary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	status, err := New(cfg, system.NewRunner(nil)).Services().Status(t.Context(), "fixture")
	if err != nil || status.LoadState != "not-found" || status.Active || status.Enabled {
		t.Fatalf("missing unit returned %+v: %v", status, err)
	}
}
