package services

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"deploycp/internal/config"
	"deploycp/internal/models"
)

// Nil retains the command identity and environment on existing installations.
// In owner mode a missing or stale account is an error, never a root fallback.
type siteProcess struct {
	user, home string
	cred       syscall.Credential
}

func processForSite(cfg *config.Config, site *models.Website, dir string) (*siteProcess, error) {
	if !cfg.Security.SiteRunAsOwner {
		return nil, nil
	}
	if runtime.GOOS != "linux" || site == nil || site.SiteUser == nil || !site.SiteUser.IsActive || site.SiteUserID == nil || *site.SiteUserID != site.SiteUser.ID {
		return nil, errors.New("an active primary site user is required to run application commands")
	}
	owner := site.SiteUser
	home := platformHomeFromWebRoot(site.RootPath)
	if !filepath.IsAbs(home) || home == "/" || filepath.Clean(owner.HomeDirectory) != home || !filepath.IsAbs(dir) || !pathWithin(dir, home) {
		return nil, errors.New("application directory does not match the site user's home")
	}
	u, err := user.Lookup(owner.Username)
	if err != nil {
		return nil, err
	}
	uid, e1 := strconv.ParseUint(u.Uid, 10, 32)
	gid, e2 := strconv.ParseUint(u.Gid, 10, 32)
	if e1 != nil || e2 != nil || uid == 0 || gid == 0 || filepath.Clean(u.HomeDir) != home || u.Username != owner.Username ||
		(owner.UID != nil && int(uid) != *owner.UID) || (owner.GID != nil && int(gid) != *owner.GID) {
		return nil, errors.New("site user does not match the operating system account")
	}
	p := &siteProcess{user: u.Username, home: home, cred: syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}}
	// Only preserve membership in this site's shared group.
	if shared, err := user.LookupGroup(websiteSharedGroup(site.ID)); err == nil {
		groups, err := u.GroupIds()
		if err != nil {
			return nil, err
		}
		for _, group := range groups {
			if group == shared.Gid && group != u.Gid {
				g, err := strconv.ParseUint(group, 10, 32)
				if err != nil || g == 0 {
					return nil, errors.New("invalid shared site group")
				}
				p.cred.Groups = []uint32{uint32(g)}
			}
		}
	}
	return p, nil
}

func (p *siteProcess) command(ctx context.Context, dir string, env map[string]string, binary string, args ...string) *exec.Cmd {
	if p == nil {
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Dir = dir
		cmd.Env = appSetupCommandEnv(env)
		return cmd
	}
	// Go switches uid/gid and drops extra groups before chdir and exec.
	cmd := exec.CommandContext(ctx, "/usr/bin/setpriv", append([]string{"--no-new-privs", "--", binary}, args...)...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &p.cred}
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + p.home, "USER=" + p.user, "LOGNAME=" + p.user}
	for key, value := range env {
		if validEnvName(key) && key != "HOME" && key != "USER" && key != "LOGNAME" {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	return cmd
}

func (p *siteProcess) mkdir(ctx context.Context, path string) error {
	if p == nil {
		return os.MkdirAll(path, 0775)
	}
	if !pathWithin(path, p.home) {
		return errors.New("runtime directory outside site home")
	}
	cmd := p.command(ctx, p.home, nil, "/bin/mkdir", "-p", "--", path)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("create %s as %s: %w", path, p.user, err)
	}
	return nil
}

func (p *siteProcess) versionMarker(ctx context.Context, path, version string) error {
	if strings.TrimSpace(version) == "" {
		return nil
	}
	cmd := p.command(ctx, p.home, nil, "/usr/bin/tee", "--", path)
	cmd.Stdin = strings.NewReader(strings.TrimSpace(version) + "\n")
	return cmd.Run()
}

// The parent directory is root-owned, so a site cannot swap the key pathname.
func (p *siteProcess) temporaryKey(key string) (string, error) {
	f, err := os.CreateTemp("/run", "deploycp-key-")
	if err != nil {
		return "", err
	}
	name := f.Name()
	_, err = f.WriteString(strings.TrimSpace(key) + "\n")
	if err == nil {
		err = f.Chown(int(p.cred.Uid), int(p.cred.Gid))
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

func (p *siteProcess) removeRuntime(path string, cfg *config.Config) error {
	if p == nil {
		return removeTreeSafe(path, cfg.Paths.DefaultSiteRoot, cfg.Paths.StorageRoot)
	}
	rel, err := filepath.Rel(p.home, path)
	if err != nil || (rel != ".deploycp/python-venv" && rel != ".deploycp/node-tools") {
		return errors.New("unexpected site runtime directory")
	}
	root, err := os.OpenRoot(p.home)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll(rel)
}
