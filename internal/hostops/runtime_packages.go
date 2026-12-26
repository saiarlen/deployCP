package hostops

import (
	"context"
	"debug/elf"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

func rpmHost() bool {
	_, err := os.Stat("/etc/redhat-release")
	return err == nil
}

// Only packages derived from a validated selector or an approved binary
// reach these functions. Never change distribution streams or repositories.
func ensureNodeLibraries(ctx context.Context, entry string) error {
	file, err := elf.Open(entry)
	if err != nil {
		return err
	}
	defer file.Close()
	libs, err := file.ImportedLibraries()
	if err != nil {
		return err
	}
	var packages []string
	if rpmHost() {
		packages = []string{"libstdc++", "libgcc"}
		if slices.Contains(libs, "libatomic.so.1") {
			packages = append(packages, "libatomic")
		}
		return installRPM(ctx, packages)
	}
	packages = []string{"libstdc++6", "libgcc-s1"}
	if slices.Contains(libs, "libatomic.so.1") {
		packages = append(packages, "libatomic1")
	}
	return installAPT(ctx, packages)
}

func installAPT(ctx context.Context, names []string) error {
	var missing []string
	for _, name := range names {
		out, err := command(ctx, "/usr/bin/dpkg-query", "-W", "-f=${db:Status-Status}", name).Output()
		if err != nil || string(out) != "installed" {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	args := append([]string{"--no-remove", "--no-upgrade", "--no-install-recommends", "-y", "install"}, missing...)
	// Ubuntu can publish a newer libatomic1 tied to a newer GCC base.
	// Prefer the candidate, then try the exact installed toolchain build
	// from the same authenticated indexes. Never upgrade the host for Node.
	if !aptInstallSafe(ctx, args) {
		if len(missing) != 1 || missing[0] != "libatomic1" {
			return denied
		}
		v, err := command(ctx, "/usr/bin/dpkg-query", "-W", "-f=${Version}", "libgcc-s1").Output()
		if err != nil || len(v) == 0 {
			return denied
		}
		args[len(args)-1] += "=" + string(v)
		if !aptInstallSafe(ctx, args) {
			return denied
		}
	}
	cmd := command(ctx, "/usr/bin/apt-get", args...)
	cmd.Env = append(cmd.Env, "DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_MODE=l")
	return cmd.Run()
}

func aptInstallSafe(ctx context.Context, args []string) bool {
	out, err := command(ctx, "/usr/bin/apt-get", append([]string{"-s"}, args...)...).Output()
	return err == nil && newPackagesOnly(string(out))
}

// DNF 4 resolves and verifies the same transaction it installs. Using the
// distro's own API avoids parsing a localized preview or re-resolving it
// between checks. Never import a new repository key from a panel request.
const dnfInstall = `
import dnf, sys
with dnf.Base() as base:
    base.conf.read()
    # Match DNF CLI repo URLs and cache keys, including EPEL variables.
    base.conf.substitutions.update_from_etc(base.conf.installroot, varsdir=base.conf.varsdir)
    base.conf.install_weak_deps = False
    base.read_all_repos()
    base.fill_sack()
    installed = base.sack.query().installed()
    for name in sys.argv[1:]:
        if not installed.filter(name=name):
            base.install(name, strict=True)
    if base.resolve():
        tx = base.transaction
        if tx.remove_set or any(installed.filter(name=p.name) or not p.repo.gpgcheck for p in tx.install_set):
            sys.exit(1)
        base.download_packages(list(tx.install_set))
        if any(base.package_signature_check(p)[0] for p in tx.install_set):
            sys.exit(1)
        base.do_transaction()
`

func installRPM(ctx context.Context, names []string) error {
	if command(ctx, "/usr/bin/rpm", append([]string{"-q"}, names...)...).Run() == nil {
		return nil
	}
	return command(ctx, "/usr/bin/python3", append([]string{"-I", "-c", dnfInstall}, names...)...).Run()
}

// Query the system cache as the panel account. A missing cache must be
// refreshed by the worker, never by a privileged command during page load.
func RPMVersions(ctx context.Context) (map[string][]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	out, err := command(ctx, "/usr/bin/dnf", "-C", "-q", "repoquery", "--latest-limit", "1", "--qf", "%{name} %{version}", "php-cli", "php-fpm", "python3.[0-9]*").Output()
	if err != nil {
		return nil, err
	}
	return rpmVersions(string(out)), nil
}

var rpmPHPSeries = regexp.MustCompile(`^([0-9]+[.][0-9]+)[.]`)

func rpmVersions(output string) map[string][]string {
	versions := map[string]string{}
	for line := range strings.Lines(output) {
		fields := strings.Fields(line)
		if len(fields) == 2 {
			versions[fields[0]] = fields[1]
		}
	}
	result := map[string][]string{}
	for name, v := range versions {
		if m := pythonPackage.FindStringSubmatch(name); m != nil && m[2] == "" && strings.HasPrefix(v, strings.TrimPrefix(name, "python")+".") && versions[name+"-pip"] != "" {
			result["python"] = append(result["python"], name)
		}
	}
	if v := versions["php-cli"]; v == versions["php-fpm"] {
		if m := rpmPHPSeries.FindStringSubmatch(v); m != nil && phpVersion.MatchString(m[1]) {
			result["php"] = []string{m[1]}
		}
	}
	return result
}

func rpmFPMMatches(ctx context.Context, version string) bool {
	out, err := command(ctx, "/usr/bin/rpm", "-q", "--qf", "%{VERSION}", "php-fpm").Output()
	return err == nil && strings.HasPrefix(string(out), version+".")
}

func (p Package) stageRPM(ctx context.Context, plan packagePlan, stage string) error {
	versions, err := RPMVersions(ctx)
	if err != nil || !slices.Contains(versions[p.Kind], p.Version) {
		return denied
	}
	var names []string
	var target string
	switch p.Kind {
	case "python":
		names = []string{p.Version, p.Version + "-pip"}
		target = "/usr/bin/" + p.Version
	case "php":
		names = []string{"php-cli", "php-fpm", "php-mysqlnd", "php-pgsql", "php-xml", "php-mbstring", "php-gd", "php-intl", "php-bcmath"}
		target = "/usr/bin/php"
	default:
		return denied
	}
	// Do not take over an administrator-installed interpreter.
	if _, err := os.Lstat(target); !os.IsNotExist(err) && command(ctx, "/usr/bin/rpm", "-qf", target).Run() != nil {
		return denied
	}
	if err = installRPM(ctx, names); err != nil {
		return err
	}
	if p.Kind == "php" {
		if !rpmFPMMatches(ctx, p.Version) || command(ctx, "/usr/sbin/php-fpm", "-t").Run() != nil || system(ctx, "enable", "--now", "php-fpm") != nil || system(ctx, "is-active", "--quiet", "php-fpm") != nil {
			return denied
		}
	}
	if os.Mkdir(stage+"/bin", 0755) != nil || os.Symlink(target, stage+"/bin/"+plan.command) != nil || os.Chmod(stage, 0755) != nil {
		return denied
	}
	if p.Kind == "python" && p.verifyTool(ctx, target, "-I", "-c", "import ssl,sqlite3,venv,pip") != nil {
		return denied
	}
	return p.verifyAsNobody(ctx, stage+"/bin/"+plan.command, plan.check)
}
