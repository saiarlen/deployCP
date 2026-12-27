package linux

import "testing"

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
