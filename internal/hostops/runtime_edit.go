package hostops

import (
	"context"
	"fmt"
	"net"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Store values in a root-only environment file, never the public unit text.
var envKey = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]{0,63}$")

func (a Runtime) ValidEnvironment() bool { _, err := a.envData(); return err == nil }
func (a Runtime) envData() (string, error) {
	keys := make([]string, 0, len(a.Vars))
	for k, v := range a.Vars {
		if !envKey.MatchString(k) || k == "HOST" || k == "PORT" || k == "RUNTIME_VERSION" || strings.HasPrefix(k, "LD_") || strings.ContainsAny(v, "\x00\r\n'") {
			return "", denied
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&out, "%s='%s'\n", k, a.Vars[k])
	}
	if out.Len() > 4096 {
		return "", denied
	}
	return out.String(), nil
}
func (s siteRecord) envFile() string  { return recordsDir + "/" + s.name() + ".env" }
func (s siteRecord) unitFile() string { return "/etc/systemd/system/" + s.unit() + ".service" }
func (s siteRecord) ownsUnit(ctx context.Context) bool {
	a := s.Runtime
	if a == nil || a.SiteRef != s.SiteRef || a.Port != s.Port || a.Kind != s.Kind || a.validate("site-runtime") != nil || !managedApp(ctx, s.unit()) || !matchesConfig(s.unitFile(), a.service(s.User), false) {
		return false
	}
	return s.ownsEnvironment()
}

func (s siteRecord) ownsEnvironment() bool {
	data, err := s.Runtime.envData()
	if err != nil {
		return false
	}
	if data == "" {
		_, e := os.Lstat(s.envFile())
		return os.IsNotExist(e)
	}
	st, err := os.Lstat(s.envFile())
	return err == nil && st.Mode().Perm() == 0600 && matchesConfig(s.envFile(), data, false)
}

func (s siteRecord) writeRuntime(a Runtime) error {
	data, err := a.envData()
	if err != nil {
		return err
	}
	if data == "" {
		err = removeKnown(s.envFile())
	} else {
		err = replaceFile(s.envFile(), data, 0600)
	}
	if err != nil {
		return err
	}
	return replaceFile(s.unitFile(), a.service(s.User), 0644)
}

func (s siteRecord) restartAs(ctx context.Context, a Runtime) error {
	return s.activateAs(ctx, a, "restart")
}
func (s siteRecord) activateAs(ctx context.Context, a Runtime, action string) error {
	if system(ctx, "daemon-reload") != nil || !managedApp(ctx, s.unit()) {
		return denied
	}
	_ = system(ctx, "reset-failed", s.unit())
	if system(ctx, action, s.unit()) != nil || !a.listening(ctx, s.UID) {
		return denied
	}
	return nil
}

// Verify the old service before touching any file. Only publish the replacement
// proxy after a listener owned by this site's account has appeared.
func (a Runtime) replace(ctx context.Context, reset bool) response {
	err := withRegistry(func() (err error) {
		if relayReserved(a.Port) {
			return denied
		}
		s, err := a.SiteRef.load()
		if err != nil || !s.ownsUnit(ctx) || s.Kind != a.Kind {
			return denied
		}
		if !a.validWorkingDirectory() || a.Kind != "binary" && !installedSelector(a.Kind, a.Version) {
			return denied
		}
		if a.Port != s.Port {
			ln, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(a.Port))
			if err != nil {
				return err
			}
			ln.Close()
		}
		// Never start a service that the operator has deliberately stopped.
		if system(ctx, "is-active", "--quiet", s.unit()) != nil {
			return denied
		}
		defer func() {
			if err != nil {
				rollback(func(c context.Context) {
					_ = s.writeRuntime(*s.Runtime)
					_ = s.restartAs(c, *s.Runtime)
				})
			}
		}()
		action := "restart"
		if reset {
			if err = system(ctx, "stop", s.unit()); err != nil {
				return err
			}
			action = "start"
		}
		a.PinPath = a.Kind != "binary"
		if err = s.writeRuntime(a); err != nil {
			return err
		}
		if err = s.activateAs(ctx, a, action); err != nil {
			return err
		}
		next := s
		next.Runtime = &a
		next.Port = a.Port
		next.Version = a.Version
		return s.change(ctx, next)
	})
	return response{Failed: err != nil}
}
