package hostops

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// ShellRuntime is the public part of the site's runtime selection. Never pass
// the registry record (which may contain service secrets) into the sandbox.
type ShellRuntime struct {
	Package
	Binary string
}

const PythonWheels = "/usr/share/python-wheels"

// Debian's ensurepip looks here even for a relocated interpreter. Bubblewrap
// cannot create the mount point after /usr has been mounted read-only.
// Leave existing distro files and permissions untouched.
func PreparePythonWheels() error {
	if _, err := os.Stat("/etc/debian_version"); os.IsNotExist(err) {
		return nil
	}
	if trustedParent(PythonWheels) != nil {
		return denied
	}
	if err := os.Mkdir(PythonWheels, 0755); err == nil {
		return os.Chmod(PythonWheels, 0755)
	} else if !os.IsExist(err) {
		return err
	}
	return rootDir(PythonWheels)
}

func (s siteRecord) ownsLogin(login Login) bool {
	st, err := os.Lstat(s.Home())
	if err != nil || !st.IsDir() || trustedParent(s.Home()) != nil || s.UID < 1000 || st.Sys().(*syscall.Stat_t).Uid != uint32(s.UID) {
		return false
	}
	return login == (Login{s.User, s.UID, s.GID}) || slices.Contains(s.Logins, login) && s.loginMatches(login)
}

func (s siteRecord) shellRuntime() (ShellRuntime, error) {
	p := Package{Kind: s.Kind, Version: s.Version}
	switch s.Kind {
	case "static", "binary", "docker":
		return ShellRuntime{}, nil
	case "php":
		p.Version = s.PHP
	case "go", "node", "python":
		// Older attached sites stored the pin only on the service.
		if s.Runtime != nil {
			if s.Runtime.Kind != s.Kind || s.Version != "" && s.Runtime.Version != s.Version {
				return ShellRuntime{}, denied
			}
			p.Version = s.Runtime.Version
		}
		if p.Version == "" {
			return ShellRuntime{}, nil
		}
	}
	plan, err := p.plan()
	if err != nil {
		return ShellRuntime{}, err
	}
	return ShellRuntime{Package: p, Binary: filepath.Join(runtimeRoot, p.Kind, p.Version, "bin", plan.command)}, nil
}

// Resolve the pin on each login so an upgrade, restore or version switch
// requires no writes to user-controlled homes or changes to system defaults.
func restrictedSite(home string, login Login) (siteRecord, error) {
	var site siteRecord
	if rootDir(recordsDir) != nil || trustedParent(recordsDir) != nil {
		return siteRecord{}, denied
	}
	ok := recordsAllow(func(s siteRecord) bool {
		if s.Home() != home {
			return true
		}
		if site.ID != 0 || !s.valid() {
			return false
		}
		site = s
		return true
	})
	if !ok || site.ID == 0 || !site.ownsLogin(login) {
		return siteRecord{}, fmt.Errorf("restricted shell site identity could not be verified")
	}
	return site, nil
}
func RestrictedRuntime(home string, login Login) (ShellRuntime, error) {
	site, err := restrictedSite(home, login)
	if err != nil {
		return ShellRuntime{}, err
	}
	pin, err := site.shellRuntime()
	if err != nil || pin.Binary == "" {
		return pin, err
	}
	// Earlier FPM installs may have the versioned CLI but no registered slot.
	if _, err := os.Lstat(pin.Binary); os.IsNotExist(err) && pin.Kind == "php" && !rpmHost() {
		pin.Binary = "/usr/bin/php" + pin.Version
	}
	if !pin.executable(pin.Binary) {
		return ShellRuntime{}, fmt.Errorf("selected %s %s executable is unavailable", pin.Kind, pin.Version)
	}
	if pin.Kind == "node" && strings.Count(pin.Version, ".") == 2 && !pin.executable(filepath.Join(filepath.Dir(pin.Binary), "npm")) {
		return ShellRuntime{}, fmt.Errorf("selected %s is missing its bundled npm", pin.Version)
	}
	return pin, nil
}

// Follow only the selected distribution's links or a native CLI registered
// by the package manager. An invalid pin must never select another default.
func (pin ShellRuntime) executable(entry string) bool {
	if trustedParent(entry) != nil {
		return false
	}
	actual, err := filepath.EvalSymlinks(entry)
	if err != nil || !trustedReleaseFile(actual) {
		return false
	}
	st, err := os.Stat(actual)
	if err != nil || st.Mode().Perm()&0111 == 0 {
		return false
	}
	return pin.allowedTarget(actual, rpmHost())
}

func (pin ShellRuntime) allowedTarget(actual string, rpm bool) bool {
	if strings.HasPrefix(actual, filepath.Join(runtimeRoot, pin.Kind, pin.Version)+"/") {
		return true
	}
	switch pin.Kind {
	case "php":
		if rpm {
			return actual == "/usr/bin/php"
		}
		return actual == "/usr/bin/php"+pin.Version
	case "python":
		return rpm && actual == "/usr/bin/"+pin.Version
	}
	return false
}
