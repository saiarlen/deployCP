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
	switch op {
	case "site-purge", "site-purge-check", "site-purge-ack", "site-delete", "site-delete-check", "runtime-detach":
	default:
		return denied
	}
	if !r.valid() || !r.login().validName() || r.UID < 1000 || r.GID < 1000 {
		return denied
	}
	return nil
}

func (r Retire) apply(ctx context.Context, op string) response {
	purge := op == "site-purge" || op == "site-purge-check"
	check := op == "site-purge-check" || op == "site-delete-check"
	whole := op != "runtime-detach"
	output := ""
	err := withRegistry(func() error {
		if r.validate(op) != nil {
			return denied
		}
		if op == "site-purge-ack" {
			if !r.pending() || !missing(r.record()) || !missing(r.record()+".retired") || !missing(r.stagedHome()) {
				return denied
			}
			return removeKnown(r.receipt())
		}
		if purge && r.pending() && (missing(r.record()) || !missing(r.stagedHome())) {
			if !missing(r.stagedHome()) {
				if err := r.resumeStage(ctx, check); err != nil {
					return err
				}
			}
			output = "resume"
			if check {
				return nil
			}
			return r.finish(ctx, false)
		}
		s, err := r.SiteRef.load()
		if err != nil || !r.matches(s) || s.Port != 0 && !s.ownsUnit(ctx) || (s.Runtime == nil) != (s.Port == 0) {
			return denied
		}
		if whole {
			if !s.canRetire() || !missing(s.record()+".retired") || !missing(r.stagedHome()) {
				return denied
			}
			if purge && (!r.login().exclusive(s.Home()) || !unmounted(s.Home()) || !missing(r.receipt()) && !r.pending()) {
				return denied
			}
		} else if s.Runtime == nil {
			return denied
		}
		if s.Kind == "docker" && (s.ContainerProxy || !missing("/var/lib/deploycp-docker/projects/"+s.name())) {
			if op != "site-purge-check" {
				return denied
			}
			output = "docker"
		}
		if check {
			return nil
		}
		if err := revokeForwards(ctx, func(g ForwardRequest, t ForwardTarget) bool {
			return g.SiteRef == s.SiteRef && (whole || t.Kind == "runtime")
		}); err != nil {
			return err
		}
		if s.Kind == "docker" && whole {
			if err := changeSiteRelays(ctx, s.SiteRef, true, ""); err != nil {
				return err
			}
		}
		if purge && !r.pending() {
			if err = r.begin(false); err != nil {
				return err
			}
		}
		if err = s.retire(ctx, whole, purge); err != nil {
			if purge && !missing(s.record()) {
				_ = removeKnown(r.receipt())
			}
			return err
		}
		if purge {
			output = "resume"
			return r.finish(ctx, false)
		}
		return nil
	})
	return response{Output: output, Failed: err != nil}
}

// Never retire a system login whose role has changed since provisioning.
func (s siteRecord) canRetire() bool {
	if s.Cache != nil || len(s.Logins) > 0 || s.Kind == "php" && !s.ownsPool() {
		return false
	}
	for _, dir := range []string{"/etc/cron.d", cronScripts} {
		jobs, err := filepath.Glob(fmt.Sprintf("%s/deploycp-website-%d-*", dir, s.ID))
		if err != nil || len(jobs) > 0 {
			return false
		}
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
	found := false
	for _, line := range strings.Split(string(buf), "\n") {
		f := strings.Split(line, ":")
		if len(f) == 7 && f[5] == s.Home() {
			if f[0] != s.User || f[2] != u.Uid || f[3] != u.Gid || f[6] != restricted && f[6] != "/usr/sbin/nologin" {
				return false
			}
			found = true
		}
	}
	return found
}

func (s siteRecord) retire(ctx context.Context, whole, purge bool) (err error) {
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
		if system(ctx, "disable", "--now", s.unit()) != nil || purge && !stopped(ctx, s.unit()) || os.Remove(s.unitFile()) != nil || removeKnown(s.envFile()) != nil || system(ctx, "daemon-reload") != nil {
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
	// Stage under a root-only parent for both recoverable teardown and purge.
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
	if purge {
		if err = (Login{s.User, s.UID, s.GID}).drain(ctx, s.Home()); err != nil {
			return err
		}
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
	if err == nil && !purge && s.Rules.AuthFile != "" {
		_ = os.Remove(s.Rules.AuthFile)
	}
	return err
}

func stopped(ctx context.Context, unit string) bool {
	data, e := command(ctx, "/usr/bin/systemctl", "show", "--property=ActiveState", "--value", unit).Output()
	return e == nil && strings.TrimSpace(string(data)) == "inactive"
}
