package hostops

import (
	"context"
	"os"
	"strings"
	"syscall"
)

func matchesConfig(path, expected string, allowMissing bool) bool {
	st, err := os.Lstat(path)
	if err != nil {
		return allowMissing && os.IsNotExist(err)
	}
	if !st.Mode().IsRegular() || st.Sys().(*syscall.Stat_t).Uid != 0 || st.Mode().Perm()&0022 != 0 || st.Size() != int64(len(expected)) {
		return false
	}
	data, err := os.ReadFile(path)
	return err == nil && string(data) == expected
}
func (ref SiteRef) validate(op string) error {
	if (op == "site-repair" || op == "site-repair-files" || op == "site-repair-check") && ref.valid() {
		return nil
	}
	return denied
}

// A preview must not create a registry, publish a file or start a unit.
// Repeat the same checks under the registry lock when applying a repair.
func (ref SiteRef) repairRecord() (siteRecord, error) {
	if rootDir(recordsDir) != nil {
		return siteRecord{}, denied
	}
	s, err := ref.read(true)
	if err == nil && s.Kind == "php" {
		if !phpVersion.MatchString(s.PHP) || s.Settings != nil && !s.Settings.valid() || !siteUserName.MatchString(s.User) || trustedParent(s.poolFile()) != nil || !matchesConfig(s.poolFile(), s.poolText(), true) {
			return siteRecord{}, denied
		}
	}
	if err != nil || s.Port == 0 {
		return s, err
	}
	a := s.Runtime
	if a == nil || a.SiteRef != ref || a.Port != s.Port || a.Kind != s.Kind || a.validate("site-runtime") != nil || !s.ownsEnvironment() {
		return siteRecord{}, denied
	}
	file := "/etc/systemd/system/" + s.unit() + ".service"
	if trustedParent(file) != nil || !matchesConfig(file, a.service(s.User), true) {
		return siteRecord{}, denied
	}
	return s, nil
}

// Recover missing files from the helper's own record. Do not overwrite
// operator edits, adopt legacy units or restart a healthy application.
func (ref SiteRef) repair(ctx context.Context, recoverService bool) response {
	err := withRegistry(func() (err error) {
		s, err := ref.repairRecord()
		if err != nil {
			return err
		}
		if s.Kind == "php" {
			if _, e := os.Lstat(s.poolFile()); os.IsNotExist(e) {
				if err = publish(s.poolFile(), s.poolText(), 0644, 0); err != nil {
					return err
				}
				defer func() {
					if err != nil {
						_ = os.Remove(s.poolFile())
						rollback(func(c context.Context) { _ = s.reloadPool(c) })
					}
				}()
				if err = s.reloadPool(ctx); err != nil {
					return err
				}
			}
		}
		if s.Port != 0 {
			a := s.Runtime
			name := s.unit() + ".service"
			file := "/etc/systemd/system/" + name
			data := a.service(s.User)
			if _, e := os.Lstat(file); os.IsNotExist(e) {
				if system(ctx, "daemon-reload") != nil {
					return denied
				}
				state, e := command(ctx, "/usr/bin/systemctl", "show", "--property=LoadState", "--value", name).Output()
				if e != nil || strings.TrimSpace(string(state)) != "not-found" {
					return denied
				}
				if err = publish(file, data, 0644, 0); err != nil {
					return err
				}
				defer func() {
					if err != nil {
						_ = os.Remove(file)
						rollback(func(c context.Context) { _ = system(c, "daemon-reload") })
					}
				}()
				if system(ctx, "daemon-reload") != nil {
					return denied
				}
			}
			if !managedApp(ctx, s.unit()) || recoverService && (system(ctx, "start", name) != nil || !a.listening(ctx, s.UID)) {
				return denied
			}
		}
		if _, e := os.Lstat(ref.config()); os.IsNotExist(e) {
			if err = publish(ref.config(), s.nginx(), 0644, 0); err != nil {
				return err
			}
			defer func() {
				if err != nil {
					_ = os.Remove(ref.config())
				}
			}()
		}
		return reloadWeb(ctx)
	})
	return response{Failed: err != nil}
}
