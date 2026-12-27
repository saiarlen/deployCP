package hostops

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const cronScripts = "/var/lib/deploycp/cron"

func (s siteRecord) pythonEnvironment() string {
	if a := s.Runtime; s.Kind == "python" && a != nil && (a.Manager != "" || a.Requirements != "") {
		return a.tools()
	}
	return ""
}

// The scheduler executes this wrapper as the site account. Never copy
// service secrets into it, or silently substitute the system interpreter.
func (s siteRecord) cronHeader() (string, error) {
	pin, err := s.shellRuntime()
	if err != nil || !s.SiteRef.valid() {
		return "", denied
	}
	header := "#!/bin/bash\nset -euo pipefail\ncd -- " + s.Home() + "\n# DeployCP managed runtime\n"
	if pin.Binary != "" {
		bin := filepath.Dir(pin.Binary)
		if env := s.pythonEnvironment(); env != "" {
			if s.Runtime.SiteRef != s.SiteRef || s.Runtime.validate("site-runtime") != nil {
				return "", denied
			}
			header += "export VIRTUAL_ENV=" + env + "\n"
			bin = env + "/bin:" + bin
			header += "test -x " + env + "/bin/python3\n"
		}
		if pin.Kind == "php" && !rpmHost() {
			header += "if [ ! -x " + pin.Binary + " ]; then\n  test -x /usr/bin/php" + pin.Version + "\n  php() { /usr/bin/php" + pin.Version + " \"$@\"; }\n  export -f php\nfi\n"
		} else {
			header += "test -x " + pin.Binary + "\n"
		}
		header += "export PATH=" + bin + ":/usr/local/bin:/usr/bin:/bin\n"
	}
	return header + "# DeployCP job command\n", nil
}

func replaceCron(path, text string, gid int) error {
	f, err := os.CreateTemp(cronScripts, ".job-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.WriteString(text); err != nil {
		return err
	}
	if err = f.Chown(0, gid); err != nil {
		return err
	}
	if err = f.Chmod(0640); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Change only the known, generated prologue. Keep the job body byte for
// byte and roll back all earlier replacements if publication fails.
func (s siteRecord) syncCron(next siteRecord, upgrade bool) (func(), error) {
	originals := map[string]string{}
	undo := func() {
		for path, data := range originals {
			_ = replaceCron(path, data, s.GID)
		}
	}
	if _, err := os.Lstat(cronScripts); os.IsNotExist(err) {
		return undo, nil
	}
	if trustedParent(cronScripts) != nil || rootDir(cronScripts) != nil {
		return nil, denied
	}
	prefix := fmt.Sprintf("%s/deploycp-website-%d-", cronScripts, s.ID)
	paths, err := filepath.Glob(prefix + "*.sh")
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return undo, nil
	}
	old, e := s.cronHeader()
	fresh, err := next.cronHeader()
	if e != nil || err != nil {
		return nil, denied
	}
	if !upgrade && old == fresh {
		return undo, nil
	}
	legacy := "#!/bin/bash\nset -euo pipefail\ncd -- " + s.Home() + "\nif [ -f .deploycp/runtime.env ]; then . .deploycp/runtime.env; fi\n"
	for _, path := range paths {
		suffix := strings.TrimSuffix(strings.TrimPrefix(path, prefix), ".sh")
		id, e := strconv.ParseUint(suffix, 10, 64)
		if e != nil || id == 0 || strconv.FormatUint(id, 10) != suffix {
			continue
		}
		st, e := os.Lstat(path)
		if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0640 || st.Size() > 8192 || st.Sys().(*syscall.Stat_t).Gid != uint32(s.GID) || st.Sys().(*syscall.Stat_t).Uid != 0 || st.Sys().(*syscall.Stat_t).Nlink != 1 {
			undo()
			return nil, denied
		}
		raw, e := os.ReadFile(path)
		if e != nil {
			undo()
			return nil, e
		}
		text := string(raw)
		updated, e := rewriteCron(text, legacy, old, fresh, upgrade)
		if e != nil {
			undo()
			return nil, e
		}
		if updated == text {
			continue
		}
		if e = replaceCron(path, updated, next.GID); e != nil {
			undo()
			return nil, e
		}
		originals[path] = text
	}
	return undo, nil
}

func rewriteCron(text, legacy, old, fresh string, upgrade bool) (string, error) {
	if strings.HasPrefix(text, fresh) {
		return text, nil
	}
	body, ok := strings.CutPrefix(text, legacy)
	if !ok && !upgrade {
		body, ok = strings.CutPrefix(text, old)
	}
	if !ok || len(body) > 4097 || !strings.HasSuffix(body, "\n") || strings.TrimSpace(body) == "" || strings.ContainsRune(body, 0) {
		return "", denied
	}
	return fresh + body, nil
}
