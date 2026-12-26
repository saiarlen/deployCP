package hostops

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

const runtimeRoot = "/var/lib/deploycp/runtimes"

type Package struct{ Kind, Version string }
type packagePlan struct {
	names                  []string
	binary, command, check string
}

var (
	nodePackage   = regexp.MustCompile("^node([1-9][0-9])([.][0-9]{1,3}){0,2}$")
	pythonPackage = regexp.MustCompile("^python3[.]([1-9][0-9]?)([.][0-9]{1,3})?$")
	goPackage     = regexp.MustCompile("^go1[.][1-9][0-9]([.][0-9]{1,3})?$")
)

// The controller sends only a catalog selector. Package names, locations and
// every command are computed here. Never invoke the legacy plugin installer.
func (p Package) plan() (packagePlan, error) {
	switch p.Kind {
	case "go":
		if goPackage.MatchString(p.Version) {
			base := "1." + strings.Split(p.Version, ".")[1]
			return packagePlan{[]string{"golang-" + base + "-go", "golang-" + base + "-src"}, "usr/lib/go-" + base + "/bin/go", "go", "version"}, nil
		}
	case "python":
		if m := pythonPackage.FindStringSubmatch(p.Version); m != nil {
			base := "python3." + m[1]
			return packagePlan{[]string{base + "-minimal", "lib" + base + "-minimal", "lib" + base + "-stdlib"}, "usr/bin/" + base, "python3", "--version"}, nil
		}
	case "node":
		if nodePackage.MatchString(p.Version) {
			return packagePlan{[]string{"nodejs"}, "usr/bin/node", "node", "--version"}, nil
		}
	case "php":
		if phpVersion.MatchString(p.Version) {
			base := "php" + p.Version
			return packagePlan{[]string{base + "-cli", base + "-fpm"}, "/usr/bin/" + base, "php", "-v"}, nil
		}
	}
	return packagePlan{}, denied
}

// RequiredPackages keeps read-only catalog discovery aligned with the worker.
// The worker always recomputes and validates the plan on receipt.
func (p Package) RequiredPackages() []string {
	plan, _ := p.plan()
	return plan.names
}

func (p Package) MatchesOrigin(data []byte) bool {
	return string(data) == p.v2Marker() || string(data) == p.legacyMarker()
}

func (p Package) validate(op string) error {
	switch op {
	case "runtime-refresh":
		if p.Kind == "php" && p.Version == "" {
			return nil
		}
		return denied
	case "runtime-default":
		if p.Kind != "go" && p.Kind != "php" && p.Kind != "node" {
			return denied
		}
		if p.Version == "" {
			return nil
		}
	case "runtime-install":
		// Legacy APT clients select series. An exact upstream release must
		// never fall back to a different build after its pin is retired.
		if (p.Kind == "node" || p.Kind == "go" || p.Kind == "python") && strings.Count(p.Version, ".") == 2 {
			if _, ok := p.official(); !ok {
				return denied
			}
		}
	case "runtime-remove":
	default:
		return denied
	}
	_, err := p.plan()
	return err
}

func (p Package) matches(output string) bool {
	prefix := map[string]string{"python": "Python ", "node": "v", "go": "go version go", "php": "PHP "}[p.Kind]
	version := strings.TrimPrefix(p.Version, p.Kind)
	if !strings.HasPrefix(output, prefix) {
		return false
	}
	fields := strings.Fields(strings.TrimPrefix(output, prefix))
	return len(fields) > 0 && (fields[0] == version || strings.HasPrefix(fields[0], version+"."))
}

func (p Package) referencedBy(s siteRecord) bool {
	if s.Kind != p.Kind {
		return false
	}
	if p.Kind == "php" {
		return s.PHP == p.Version
	}
	// Older manifests did not pin an unattached site's shell version.
	if s.Runtime == nil && s.Version == "" {
		return true
	}
	return s.Version == p.Version || s.Runtime != nil && s.Runtime.Version == p.Version
}

func defaultPointsInto(dest, command string) bool {
	for _, dir := range []string{"/usr/local/bin/", "/usr/bin/"} {
		if raw, e := os.Readlink(dir + command); e == nil && strings.HasPrefix(raw, dest+"/") {
			return true
		}
		target, err := filepath.EvalSymlinks(dir + command)
		if err == nil && strings.HasPrefix(target, dest+"/") {
			return true
		}
	}
	return false
}

func (p Package) inUse() bool {
	files, err := filepath.Glob(recordsDir + "/dcp-*.json")
	if err != nil {
		return true
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		var s siteRecord
		if err != nil || json.Unmarshal(data, &s) != nil {
			return true
		}
		if p.referencedBy(s) {
			return true
		}
	}
	return false
}

func (p Package) apply(ctx context.Context, op string) response {
	if op == "runtime-default" {
		return response{Failed: p.selectDefault(ctx) != nil}
	}
	if op == "runtime-refresh" {
		catalogErr := RefreshCatalogs(ctx)
		if rpmHost() {
			return response{Failed: command(ctx, "/usr/bin/dnf", "-q", "--refresh", "makecache").Run() != nil || catalogErr != nil}
		}
		// Host administrators own sources and trust configuration.
		cmd := command(ctx, "/usr/bin/apt-get", "-o", "Acquire::AllowInsecureRepositories=false", "-o", "APT::Update::Error-Mode=any", "update")
		return response{Failed: cmd.Run() != nil || catalogErr != nil}
	}
	plan, err := p.plan()
	if err != nil {
		return response{Failed: true}
	}
	root := runtimeRoot + "/" + p.Kind
	dest := root + "/" + p.Version
	if trustedParent(root) != nil {
		return response{Failed: true}
	}
	if err = os.Mkdir(root, 0755); err != nil && !os.IsExist(err) {
		return response{Failed: true}
	}
	if rootDir(root) != nil {
		return response{Failed: true}
	}
	marker := p.marker()
	// Check before staging and again under the host lock at publication.
	check := func() error {
		_, err := os.Lstat(dest)
		if os.IsNotExist(err) && op == "runtime-install" {
			return nil
		}
		if p.Kind == "php" {
			// Never replace an active service tree or orphan its systemd unit
			// when a marker or the site registry is incomplete.
			if PrivatePHP(p.Version) {
				if op != "runtime-remove" || !emptyPHPPools(dest+"/etc/pool.d") {
					return denied
				}
			} else {
				for _, path := range []string{dest + "/.deploycp-fpm", privateUnitFile(p.Version)} {
					if _, e := os.Lstat(path); !os.IsNotExist(e) {
						return denied
					}
				}
			}
		}
		if rootDir(dest) != nil || !p.ownsSlot(dest) || p.inUse() || defaultPointsInto(dest, plan.command) {
			return denied
		}
		return nil
	}
	if withRegistry(check) != nil {
		return response{Failed: true}
	}
	if op == "runtime-remove" {
		err = withRegistry(func() error {
			if check() != nil {
				return denied
			}
			if p.Kind == "php" && PrivatePHP(p.Version) {
				if err := stopPrivatePHP(ctx, p.Version); err != nil {
					return err
				}
			}
			return os.RemoveAll(dest)
		})
		return response{Failed: err != nil}
	}
	stage, err := os.MkdirTemp(root, ".install-")
	if err != nil {
		return response{Failed: true}
	}
	defer os.RemoveAll(stage)
	if err = p.stage(ctx, plan, stage); err != nil {
		fmt.Fprintf(os.Stderr, "staging %s %s failed: %v\n", p.Kind, p.Version, err)
		return response{Failed: true}
	}
	if p.Kind == "php" && matchesConfig(stage+"/.deploycp-fpm", p.Version+"\n", false) {
		marker = p.v2Marker()
	}
	if publish(stage+"/.deploycp-origin", marker, 0644, 0) != nil {
		return response{Failed: true}
	}
	err = withRegistry(func() error {
		if check() != nil {
			return denied
		}
		if _, e := os.Lstat(dest); os.IsNotExist(e) {
			if err := os.Rename(stage, dest); err != nil {
				return err
			}
			if p.Kind == "php" && PrivatePHP(p.Version) {
				if err := startPrivatePHP(ctx, p.Version); err != nil {
					rollback(func(c context.Context) { _ = stopPrivatePHP(c, p.Version) })
					_ = os.Rename(dest, stage)
					return err
				}
			}
			return nil
		}
		if p.Kind == "php" && (PrivatePHP(p.Version) || matchesConfig(stage+"/.deploycp-fpm", p.Version+"\n", false)) {
			return denied
		}
		return exchangeDirs(stage, dest)
	})
	return response{Failed: err != nil}
}

// Resolve pinned archives before the distro-specific paths. Legacy APT
// series and Debian Python use private extraction without changing alternatives.
func (p Package) stage(ctx context.Context, plan packagePlan, stage string) error {
	if p.Kind == "php" {
		if p.privatePHP(ctx) {
			d, ok := p.official()
			if !ok {
				return denied
			}
			return p.buildPHP(ctx, stage, d)
		}
	} else if d, ok := p.official(); ok {
		return p.stageOfficial(ctx, plan, stage, d)
	} else if strings.Count(p.Version, ".") == 2 {
		return denied
	}
	if rpmHost() {
		return p.stageRPM(ctx, plan, stage)
	}
	if err := os.Mkdir(stage+"/bin", 0755); err != nil {
		return err
	}
	if p.Kind == "php" {
		if p.installPHP(ctx, plan) != nil {
			return denied
		}
	} else {
		tmp, err := os.MkdirTemp("", "dcp-apt-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		names := plan.names
		if p.Kind == "python" {
			// Debian splits ensurepip and its bootstrap wheels out of the
			// standard library. Keep direct interpreters usable on mirrors
			// that only provide the base packages.
			for _, pkg := range []string{filepath.Base(plan.binary) + "-venv", "python3-pip-whl", "python3-setuptools-whl", "python3-distutils", "python3-lib2to3"} {
				out, e := command(ctx, "/usr/bin/apt-cache", "show", "--no-all-versions", pkg).Output()
				if e == nil && strings.Contains(string(out), "\nFilename: ") {
					names = append(names, pkg)
				}
			}
		}
		if p.Kind == "node" {
			// Debian splits the Node runtime between an executable and a versioned library.
			out, err := command(ctx, "/usr/bin/apt-cache", "depends", "nodejs").Output()
			if err != nil {
				return denied
			}
			lib := regexp.MustCompile("(?m)^ +Depends: (libnode[0-9]{1,4})$").FindSubmatch(out)
			if len(lib) == 2 {
				names = append(names, string(lib[1]))
			}
		}
		cmd := command(ctx, "/usr/bin/apt-get", append([]string{"-o", "Acquire::AllowInsecureRepositories=false", "download"}, names...)...)
		cmd.Dir = tmp
		if err = cmd.Run(); err != nil {
			return err
		}
		packages, err := filepath.Glob(tmp + "/*.deb")
		if err != nil || len(packages) != len(names) {
			return denied
		}
		for _, file := range packages {
			if err = command(ctx, "/usr/bin/dpkg-deb", "--extract", file, stage).Run(); err != nil {
				return err
			}
		}
	}
	entry := stage + "/bin/" + plan.command
	if p.Kind == "node" {
		// The path is derived by the wrapper, so moving the staged tree is safe.
		text := "#!/bin/sh\nset -eu\nbase=$(dirname \"$(dirname \"$(readlink -f \"$0\")\")\")\nfor lib in \"$base\"/usr/lib/*-linux-gnu; do export LD_LIBRARY_PATH=\"$lib\"; done\nexec \"$base/usr/bin/node\" \"$@\"\n"
		if publish(entry, text, 0755, 0) != nil {
			return denied
		}
	} else {
		target := plan.binary
		if !filepath.IsAbs(target) {
			target = "../" + target
		}
		if os.Symlink(target, entry) != nil {
			return denied
		}
	}
	if os.Chmod(stage, 0755) != nil {
		return denied
	}
	return p.verifyAsNobody(ctx, entry, plan.check)
}

func (p Package) verifyAsNobody(ctx context.Context, entry, check string) error {
	args := []string{check}
	if p.Kind == "node" {
		args = []string{"-e", "require('http'); console.log(process.version)"}
	}
	out, err := runRuntimeTool(ctx, entry, args...)
	if err != nil || !p.matches(string(out)) {
		return denied
	}
	return nil
}

func (p Package) verifyTool(ctx context.Context, entry string, args ...string) error {
	_, err := runRuntimeTool(ctx, entry, args...)
	return err
}

func runRuntimeTool(ctx context.Context, entry string, args ...string) ([]byte, error) {
	nobody, err := user.Lookup("nobody")
	if err != nil {
		return nil, err
	}
	uid, e := strconv.ParseUint(nobody.Uid, 10, 32)
	gid, g := strconv.ParseUint(nobody.Gid, 10, 32)
	if e != nil || g != nil || uid == 0 || gid == 0 {
		return nil, denied
	}
	cmd := command(ctx, entry, args...)
	cmd.Env = append(cmd.Env, "HOME=/nonexistent", "NPM_CONFIG_UPDATE_NOTIFIER=false", "GOTOOLCHAIN=local")
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: []uint32{}}}
	return cmd.Output()
}

func (p Package) installPHP(ctx context.Context, plan packagePlan) error {
	unit := "php" + p.Version + "-fpm"
	_, cliErr := os.Stat(plan.binary)
	active := cliErr == nil && system(ctx, "is-active", "--quiet", unit) == nil
	before, _ := filepath.EvalSymlinks("/usr/bin/php")
	if before != "" && before != plan.binary {
		// A preconfigured secondary CLI/FPM pair may be registered as is.
		// Installing packages here could change the host alternatives.
		if cliErr == nil && (active || system(ctx, "enable", "--now", unit) == nil) {
			return system(ctx, "is-active", "--quiet", unit)
		}
		return denied
	}
	names := plan.names
	for _, ext := range []string{"mysql", "pgsql", "sqlite3", "curl", "gd", "mbstring", "xml", "zip", "intl", "bcmath"} {
		names = append(names, "php"+p.Version+"-"+ext)
	}
	if err := installAPT(ctx, names); err != nil {
		return err
	}
	if !active && system(ctx, "enable", "--now", unit) != nil {
		return denied
	}
	return system(ctx, "is-active", "--quiet", unit)
}

// APT prints an old version immediately after the package name on
// replacement. The architecture in brackets at the end is also present on
// fresh installs. Only accept install lines starting with a new candidate.
func newPackagesOnly(output string) bool {
	installed := make(map[string]bool)
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "Remv", "Purg":
			return false
		case "Conf":
			// Pending packages from interrupted host maintenance must be
			// repaired separately before a runtime install is allowed.
			if len(fields) < 2 || !installed[fields[1]] {
				return false
			}
		case "Inst":
			if len(fields) < 3 || !strings.HasPrefix(fields[2], "(") {
				return false
			}
			installed[fields[1]] = true
		}
	}
	return len(installed) > 0
}
