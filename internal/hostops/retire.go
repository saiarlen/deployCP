package hostops

import (
	"context"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
)

type Retire struct {
	SiteRef
	User     string
	UID, GID int
}

func (r Retire) validate(op string) error {
	if (op != "site-delete" && op != "site-delete-check" && op != "runtime-detach") || !r.valid() || r.UID < 1000 || r.GID < 1000 || !siteUserName.MatchString(r.User) || r.User == "root" || strings.HasPrefix(r.User, "deploycp") {
		return denied
	}
	return nil
}

func (r Retire) apply(ctx context.Context, op string) response {
	err := withRegistry(func() error {
		s, err := r.SiteRef.load()
		if err != nil || s.User != r.User || s.UID != r.UID || s.GID != r.GID {
			return denied
		}
		if s.Kind == "docker" {
			if _, e := os.Lstat("/var/lib/deploycp-docker/projects/" + s.name()); s.ContainerProxy || !os.IsNotExist(e) {
				return denied
			}
		}
		if s.Port != 0 && !s.ownsUnit(ctx) || (s.Runtime == nil) != (s.Port == 0) {
			return denied
		}
		if op == "site-delete-check" {
			if !s.canRetire() {
				return denied
			}
			for _, path := range []string{s.record() + ".retired", "/home/deploycp-sites/.retired/" + s.name()} {
				if _, e := os.Lstat(path); !os.IsNotExist(e) {
					return denied
				}
			}
			return nil
		}
		if op == "runtime-detach" && s.Runtime == nil {
			return denied
		}
		if err := revokeForwards(ctx, func(g ForwardRequest, t ForwardTarget) bool {
			return g.SiteRef == s.SiteRef && (op == "site-delete" || t.Kind == "runtime")
		}); err != nil {
			return err
		}
		if s.Kind == "docker" && op == "site-delete" {
			if err := changeSiteRelays(ctx, s.SiteRef, true, ""); err != nil {
				return err
			}
		}
		return s.retire(ctx, op == "site-delete")
	})
	return response{Failed: err != nil}
}

// Never retire a system login whose role has changed since provisioning.
func (s siteRecord) canRetire() bool {
	if s.Cache != nil || len(s.Logins) > 0 || s.Kind == "php" && !s.ownsPool() {
		return false
	}
	jobs, err := filepath.Glob(fmt.Sprintf("/etc/cron.d/deploycp-website-%d-*", s.ID))
	if err != nil || len(jobs) > 0 {
		return false
	}
	ftp, err := os.ReadFile(ftpUsers)
	if err != nil && !os.IsNotExist(err) || strings.Contains(string(ftp), ":"+s.name()+":") {
		return false
	}
	u, err := user.Lookup(s.User)
	if err != nil {
		return false
	}
	groups, err := u.GroupIds()
	if err != nil {
		return false
	}
	for _, g := range groups {
		if g == u.Gid {
			continue
		}
		group, err := user.LookupGroupId(g)
		if err != nil || group.Name != "deploycp-site-users" {
			return false
		}
	}
	buf, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(buf), "\n") {
		f := strings.Split(line, ":")
		if len(f) == 7 && f[0] == s.User && f[2] == u.Uid && f[3] == u.Gid && f[5] == s.Home() {
			return f[6] == restricted || f[6] == "/usr/sbin/nologin"
		}
	}
	return false
}

func (s siteRecord) retire(ctx context.Context, whole bool) (err error) {
	var undo []func(context.Context)
	defer func() {
		if err != nil {
			rollback(func(c context.Context) {
				for i := len(undo) - 1; i >= 0; i-- {
					undo[i](c)
				}
			})
		}
	}()
	next := s
	next.Runtime = nil
	next.Port = 0
	if whole {
		if !s.canRetire() {
			return denied
		}
		if err = os.Remove(s.config()); err != nil {
			return err
		}
	} else {
		if err = replaceFile(s.config(), next.nginx(), 0644); err != nil {
			return err
		}
	}
	undo = append(undo, func(c context.Context) { _ = replaceFile(s.config(), s.nginx(), 0644); _ = reloadWeb(c) })
	if err = reloadWeb(ctx); err != nil {
		return err
	}
	if s.Runtime != nil {
		active := system(ctx, "is-active", "--quiet", s.unit()) == nil
		enabled := system(ctx, "is-enabled", "--quiet", s.unit()) == nil
		undo = append(undo, func(c context.Context) {
			_ = s.writeRuntime(*s.Runtime)
			_ = system(c, "daemon-reload")
			if enabled {
				_ = system(c, "enable", s.unit())
			}
			if active {
				_ = system(c, "start", s.unit())
			}
		})
		if system(ctx, "disable", "--now", s.unit()) != nil || os.Remove(s.unitFile()) != nil || removeKnown(s.envFile()) != nil || system(ctx, "daemon-reload") != nil {
			return denied
		}
	}
	if !whole {
		restore, e := s.syncCron(next, false)
		if e != nil {
			return e
		}
		undo = append(undo, func(context.Context) { restore() })
		return replaceFile(s.record(), next.encode(), 0600)
	}
	if s.Kind == "php" {
		if err = os.Remove(s.poolFile()); err != nil {
			return err
		}
		undo = append(undo, func(c context.Context) { _ = publish(s.poolFile(), s.poolText(), 0644, 0); _ = s.reloadPool(c) })
		if err = s.reloadPool(ctx); err != nil {
			return err
		}
	}
	// A same-filesystem rename neither traverses tenant links nor erases
	// content. Retain the locked UID to avoid reassigning archived ownership.
	const archive = "/home/deploycp-sites/.retired"
	if e := os.Mkdir(archive, 0700); e != nil && !os.IsExist(e) {
		return denied
	}
	st, e := os.Lstat(archive)
	if e != nil || rootDir(archive) != nil || st.Mode().Perm() != 0700 {
		return denied
	}
	path := archive + "/" + s.name()
	if _, e = os.Lstat(path); !os.IsNotExist(e) {
		return denied
	}
	if err = os.Rename(s.Home(), path); err != nil {
		return err
	}
	undo = append(undo, func(context.Context) { _ = os.Rename(path, s.Home()) })
	retired := s.record() + ".retired"
	if _, e = os.Lstat(retired); !os.IsNotExist(e) {
		return denied
	}
	if err = os.Rename(s.record(), retired); err != nil {
		return err
	}
	undo = append(undo, func(context.Context) { _ = os.Rename(retired, s.record()) })
	err = command(ctx, "/usr/sbin/usermod", "-L", "-e", "1", "-d", path, "-s", "/usr/sbin/nologin", "--", s.User).Run()
	if err == nil && s.Rules.AuthFile != "" {
		_ = os.Remove(s.Rules.AuthFile)
	}
	return err
}
