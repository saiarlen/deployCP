package bootstrap

import (
	"deploycp/internal/config"
	"testing"
)

func TestServerIdentityPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, os, env, mode, listener string
		uid                           int
		separated, owner, allowed     bool
	}{
		{"root controller", "linux", "production", "auto", "deploycp-web", 0, true, true, false},
		{"root direct", "linux", "production", "auto", "", 0, false, true, false},
		{"old listener", "linux", "production", "auto", "deploycp-web", 101, false, true, false},
		{"linux direct", "linux", "development", "auto", "", 101, false, false, false},
		{"dryrun production", "linux", "production", "dryrun", "", 101, false, false, false},
		{"unsafe listener", "linux", "production", "auto", "root", 101, true, true, false},
		{"no owner", "linux", "production", "auto", "deploycp-web", 101, true, false, false},
		{"controller", "linux", "production", "auto", "deploycp-web", 101, true, true, true},
		{"dryrun", "linux", "development", "dryrun", "", 101, false, false, true},
		{"local development", "darwin", "development", "auto", "", 501, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Features.PlatformMode = tc.mode
			cfg.App.Env = tc.env
			cfg.App.Separated = tc.separated
			cfg.App.PanelRunAs = tc.listener
			cfg.Security.SiteRunAsOwner = tc.owner
			if err := validateServer(cfg, tc.os, tc.uid); (err == nil) != tc.allowed {
				t.Fatalf("unexpected startup decision: %v", err)
			}
		})
	}
}
