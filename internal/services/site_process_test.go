package services

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deploycp/internal/config"
	"deploycp/internal/models"
	"deploycp/internal/platform"
	platformlinux "deploycp/internal/platform/linux"
	"deploycp/internal/system"
	"deploycp/internal/utils"
)

func TestOwnerModeRequiresSiteAccount(t *testing.T) {
	cfg := &config.Config{}
	if p, err := processForSite(cfg, nil, ""); p != nil || err != nil {
		t.Fatal("missing opt-in changed legacy identity")
	}
	cfg.Security.SiteRunAsOwner = true
	id := uint(7)
	site := &models.Website{ID: 1, RootPath: "/root/htdocs", SiteUserID: &id, SiteUser: &models.SiteUser{ID: id, IsActive: true, Username: "root", HomeDirectory: "/root"}}
	for _, s := range []*models.Website{nil, {}, site} {
		if p, err := processForSite(cfg, s, "/root/htdocs"); p != nil || err == nil {
			t.Fatal("allowed invalid identity")
		}
	}
}

func TestOwnerModeKeepsKeyOutOfSiteTree(t *testing.T) {
	cfg := &config.Config{}
	cfg.Security.SiteRunAsOwner = true
	cfg.Security.SessionSecret = "test-only"
	site := &models.Website{RootPath: filepath.Join(t.TempDir(), "htdocs")}
	key, _, err := generateDeploySSHKey("fixture")
	if err != nil {
		t.Fatal(err)
	}
	s := &PlatformOpsService{cfg: cfg}
	path, pub, encrypted, err := s.writeDeployKey(site, key, "")
	if err != nil || path != "" || !strings.HasPrefix(pub, "ssh-ed25519 ") {
		t.Fatal("could not persist site key", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(site.RootPath), ".deploycp")); !os.IsNotExist(err) {
		t.Fatal("key written under site")
	}
	if clear, err := utils.DecryptString(cfg.Security.SessionSecret, encrypted); err != nil || clear != strings.TrimSpace(key) {
		t.Fatal("key did not round trip")
	}
}

func TestRuntimeCleanupConfinedToHome(t *testing.T) {
	home, elsewhere := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(elsewhere, "python-venv"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(home, ".deploycp")); err != nil {
		t.Fatal(err)
	}
	p := &siteProcess{home: home}
	if err := p.removeRuntime(filepath.Join(home, ".deploycp", "python-venv"), nil); err == nil {
		t.Fatal("accepted symlink out of home")
	}
	if _, err := os.Stat(filepath.Join(elsewhere, "python-venv")); err != nil {
		t.Fatal(err)
	}
}

// Only run with the site fixture in tests/site-process-linux.sh.
func TestSiteProcessLinux(t *testing.T) {
	if os.Getenv("DEPLOYCP_DISPOSABLE_OWNER_TEST") != "1" {
		t.Skip("requires isolated site fixture")
	}
	if _, err := os.Stat("/.dockerenv"); err != nil || os.Geteuid() != 0 {
		t.Fatal("disposable container required")
	}
	ctx := context.Background()
	const home = "/home/dcpfixture"
	id := uint(42)
	site := &models.Website{ID: 42, RootPath: home + "/htdocs", SiteUserID: &id, SiteUser: &models.SiteUser{ID: id, IsActive: true, Username: "dcpfixture", HomeDirectory: home}}
	cfg := &config.Config{}
	cfg.Security.SiteRunAsOwner = true
	cfg.Security.SessionSecret = "isolated-key"
	cfg.Paths.RestrictedShellPath = "/usr/sbin/nologin"
	manager := platformlinux.New(cfg, system.NewRunner(nil)).Users()
	spec := platform.SiteUserSpec{Username: "dcptestnew", Password: "Fixture-Disposable-9342!", HomeDir: "/home/dcptestnew", AllowedRoot: "/home/dcptestnew", ShellPath: cfg.Paths.RestrictedShellPath}
	uid, gid, err := manager.Create(ctx, spec)
	if err != nil || uid <= 0 || gid <= 0 {
		t.Fatalf("create dedicated account: %d %d %v", uid, gid, err)
	}
	if _, _, err := manager.Create(ctx, spec); err == nil || !strings.Contains(err.Error(), "already an operating system account") {
		t.Fatalf("account reuse was not refused: %v", err)
	}
	p, err := processForSite(cfg, site, site.RootPath)
	if err != nil {
		t.Fatal(err)
	}
	bad := 0
	site.SiteUser.UID = &bad
	if _, err := processForSite(cfg, site, site.RootPath); err == nil {
		t.Fatal("stale UID accepted")
	}
	site.SiteUser.UID = nil
	if _, err := processForSite(cfg, site, "/tmp"); err == nil {
		t.Fatal("outside directory accepted")
	}
	t.Setenv("SESSION_SECRET", "must-not-inherit")
	s := &PlatformOpsService{cfg: cfg}
	key, pub, err := generateDeploySSHKey("local")
	if err != nil {
		t.Fatal(err)
	}
	_, _, enc, err := s.writeDeployKey(site, key, pub)
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	deploy := &models.PlatformDeployConfig{RepoURL: "file:///tmp/dcp-origin", DeployKeyPrivateEnc: enc}
	for i := 0; i < 2; i++ {
		if err := s.gitSync(ctx, deploy, site.RootPath, "main", &log, p); err != nil {
			t.Fatalf("%v %s", err, log.String())
		}
	}
	if keys, err := filepath.Glob("/run/deploycp-key-*"); err != nil || len(keys) != 0 {
		t.Fatal("key left on disk")
	}
	check := "set -eu; test $(id -un) = dcpfixture; test \"$HOME\" = /home/dcpfixture; test -z \"${SESSION_SECRET-}\"; test ! -r /root/panel-env; grep -Eq '^NoNewPrivs:[[:space:]]+1$' /proc/self/status; test $(id -G | wc -w) = 2; test -w .git; test -f fixture"
	if err := p.runDeployCommand(ctx, check, site.RootPath, &log); err != nil {
		t.Fatalf("%v %s", err, log.String())
	}
	if err := p.runAppSetupCommand(ctx, "/bin/bash", []string{"-c", check + "; test \"$APP_VALUE\" = works; touch owned"}, site.RootPath, map[string]string{"APP_VALUE": "works", "HOME": "/root"}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := p.mkdir(ctx, home+"/.deploycp/python-venv"); err != nil {
		t.Fatal(err)
	}
	if err := p.versionMarker(ctx, home+"/.deploycp/python-venv/version", "3.12"); err != nil {
		t.Fatal(err)
	}
	if err := p.runDeployCommand(ctx, "exit 9", site.RootPath, &log); err == nil {
		t.Fatal("hook failure ignored")
	}
}
