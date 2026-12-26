package services

import (
	"context"
	"deploycp/internal/jobs"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"deploycp/internal/config"
	"deploycp/internal/system"
)

type SystemPackageService struct {
	cfg    *config.Config
	runner *system.Runner
}

func NewSystemPackageService(cfg *config.Config, runner *system.Runner) *SystemPackageService {
	return &SystemPackageService{cfg: cfg, runner: runner}
}

func (s *SystemPackageService) DetectManager() string {
	if s == nil || s.cfg == nil {
		return ""
	}
	candidates := []struct {
		name string
		bin  string
	}{
		{name: "apt", bin: "apt-get"},
		{name: "dnf", bin: "dnf"},
		{name: "yum", bin: "yum"},
		{name: "zypper", bin: "zypper"},
		{name: "pacman", bin: "pacman"},
	}
	for _, item := range candidates {
		if _, err := exec.LookPath(item.bin); err == nil {
			return item.name
		}
	}
	return ""
}

func (s *SystemPackageService) KnownService(name string) bool {
	_, ok := s.serviceSpec(name)
	return ok
}

func (s *SystemPackageService) EnsureInstalled(ctx context.Context, serviceName string, actor *uint, ip string) error {
	return jobs.Run(ctx, "package.install", func(ctx context.Context) error { return s.runEnsureInstalled(ctx, serviceName, actor, ip) })
}

func (s *SystemPackageService) runEnsureInstalled(ctx context.Context, serviceName string, actor *uint, ip string) error {
	if s == nil || s.cfg == nil || s.cfg.Features.PlatformMode == "dryrun" {
		return nil
	}
	spec, ok := s.serviceSpec(serviceName)
	if !ok {
		return nil
	}
	manager := s.DetectManager()
	if manager == "" {
		return fmt.Errorf("no supported linux package manager found")
	}
	pkg := spec.packageFor(manager)
	if pkg == "" {
		return nil
	}
	installed, err := s.packageInstalled(ctx, manager, pkg)
	if err == nil && installed {
		return nil
	}
	req := system.CommandRequest{
		Timeout:     10 * time.Minute,
		AuditAction: "package.install",
		ActorUserID: actor,
		IP:          ip,
	}
	switch manager {
	case "apt":
		if _, err := s.runner.Run(ctx, system.CommandRequest{
			Binary:      "apt-get",
			Args:        []string{"update", "-y"},
			Timeout:     10 * time.Minute,
			AuditAction: "package.install.update",
			ActorUserID: actor,
			IP:          ip,
		}); err != nil {
			return err
		}
		if aptVersionedPHPPackage.MatchString(pkg) {
			available, _ := s.packageAvailable(ctx, manager, pkg)
			if !available {
				if err := s.ensureAptPHPRepository(ctx, actor, ip); err != nil {
					return err
				}
			}
		}
		req.Binary = "apt-get"
		req.Args = []string{"install", "-y", pkg}
	case "dnf":
		req.Binary = "dnf"
		req.Args = []string{"install", "-y", pkg}
	case "yum":
		req.Binary = "yum"
		req.Args = []string{"install", "-y", pkg}
	case "zypper":
		req.Binary = "zypper"
		req.Args = []string{"--non-interactive", "install", pkg}
	case "pacman":
		req.Binary = "pacman"
		req.Args = []string{"-Sy", "--noconfirm", pkg}
	default:
		return fmt.Errorf("unsupported package manager")
	}
	_, err = s.runner.Run(ctx, req)
	return err
}

func (s *SystemPackageService) RemoveInstalled(ctx context.Context, serviceName string, actor *uint, ip string) error {
	return jobs.Run(ctx, "package.remove", func(ctx context.Context) error { return s.runRemoveInstalled(ctx, serviceName, actor, ip) })
}

func (s *SystemPackageService) runRemoveInstalled(ctx context.Context, serviceName string, actor *uint, ip string) error {
	if s == nil || s.cfg == nil || s.cfg.Features.PlatformMode == "dryrun" {
		return nil
	}
	spec, ok := s.serviceSpec(serviceName)
	if !ok {
		return nil
	}
	manager := s.DetectManager()
	if manager == "" {
		return fmt.Errorf("no supported linux package manager found")
	}
	pkg := spec.packageFor(manager)
	if pkg == "" || !safePackageRemoval(manager, pkg) {
		return nil
	}
	installed, err := s.packageInstalled(ctx, manager, pkg)
	if err == nil && !installed {
		return nil
	}
	if err := s.removePackage(ctx, manager, pkg, actor, ip); err != nil {
		return err
	}
	s.cleanupRemovedPackage(ctx, manager, pkg, actor, ip)
	return nil
}

func (s *SystemPackageService) IsInstalled(ctx context.Context, serviceName string) bool {
	if s == nil || s.cfg == nil || s.cfg.Features.PlatformMode == "dryrun" {
		return true
	}
	spec, ok := s.serviceSpec(serviceName)
	if !ok {
		return true
	}
	manager := s.DetectManager()
	if manager == "" {
		return false
	}
	pkg := spec.packageFor(manager)
	if pkg == "" {
		return false
	}
	installed, err := s.packageInstalled(ctx, manager, pkg)
	return err == nil && installed
}

func (s *SystemPackageService) EnsurePHPCLIInstalled(ctx context.Context, version string, actor *uint, ip string) error {
	if s == nil || s.cfg == nil || s.cfg.Features.PlatformMode == "dryrun" {
		return nil
	}
	version = strings.TrimSpace(version)
	if version == "" {
		return nil
	}
	manager := s.DetectManager()
	if manager == "" {
		return fmt.Errorf("no supported linux package manager found")
	}
	packages := phpCLIPackagesForManager(manager, version)
	if len(packages) == 0 {
		return nil
	}
	for _, pkg := range packages {
		if pkg == "" {
			continue
		}
		installed, err := s.packageInstalled(ctx, manager, pkg)
		if err == nil && installed {
			return nil
		}
		if err := s.installPackage(ctx, manager, pkg, actor, ip); err == nil {
			return nil
		}
	}
	return fmt.Errorf("unable to install PHP CLI %s", version)
}

func (s *SystemPackageService) IsPHPCLIInstalled(ctx context.Context, version string) bool {
	if s == nil || s.cfg == nil || s.cfg.Features.PlatformMode == "dryrun" {
		return true
	}
	version = strings.TrimSpace(version)
	if version == "" {
		return false
	}
	manager := s.DetectManager()
	if manager == "" {
		return false
	}
	for _, pkg := range phpCLIPackagesForManager(manager, version) {
		if pkg == "" {
			continue
		}
		installed, err := s.packageInstalled(ctx, manager, pkg)
		if err == nil && installed {
			return true
		}
	}
	return false
}

func (s *SystemPackageService) ReinstallPHPCLI(ctx context.Context, version string, actor *uint, ip string) error {
	if s == nil || s.cfg == nil || s.cfg.Features.PlatformMode == "dryrun" {
		return nil
	}
	version = strings.TrimSpace(version)
	if version == "" {
		return nil
	}
	manager := s.DetectManager()
	if manager == "" {
		return fmt.Errorf("no supported linux package manager found")
	}
	for _, pkg := range phpCLIPackagesForManager(manager, version) {
		if pkg == "" {
			continue
		}
		if err := s.reinstallPackage(ctx, manager, pkg, actor, ip); err == nil {
			return nil
		}
	}
	return fmt.Errorf("unable to reinstall PHP CLI %s", version)
}

func (s *SystemPackageService) RemovePHPCLIInstalled(ctx context.Context, version string, actor *uint, ip string) error {
	if s == nil || s.cfg == nil || s.cfg.Features.PlatformMode == "dryrun" {
		return nil
	}
	version = strings.TrimSpace(version)
	if version == "" {
		return nil
	}
	manager := s.DetectManager()
	if manager == "" {
		return fmt.Errorf("no supported linux package manager found")
	}
	for _, pkg := range phpCLIPackagesForManager(manager, version) {
		if pkg == "" || !safePackageRemoval(manager, pkg) {
			continue
		}
		installed, err := s.packageInstalled(ctx, manager, pkg)
		if err == nil && !installed {
			continue
		}
		if err := s.removePackage(ctx, manager, pkg, actor, ip); err != nil {
			return err
		}
		s.cleanupRemovedPackage(ctx, manager, pkg, actor, ip)
	}
	return nil
}

func (s *SystemPackageService) ResolveServiceUnit(ctx context.Context, serviceName string) string {
	if s == nil || s.cfg == nil || s.cfg.Features.PlatformMode == "dryrun" {
		return serviceName
	}
	spec, ok := s.serviceSpec(serviceName)
	if !ok {
		return serviceName
	}
	for _, candidate := range spec.unitCandidates(s.DetectManager()) {
		if candidate == "" {
			continue
		}
		res, err := s.runner.Run(ctx, system.CommandRequest{
			Binary:  s.cfg.Paths.SystemctlBinary,
			Args:    []string{"list-unit-files", candidate + ".service", "--no-legend"},
			Timeout: 8 * time.Second,
		})
		if err == nil && strings.Contains(res.Stdout, candidate+".service") {
			return candidate
		}
	}
	return serviceName
}

func (s *SystemPackageService) UnitExists(ctx context.Context, serviceName, unitPath string) bool {
	if s == nil || s.cfg == nil || s.cfg.Features.PlatformMode == "dryrun" {
		return true
	}
	if path := strings.TrimSpace(unitPath); path != "" {
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			return true
		}
	}
	name := strings.TrimSpace(serviceName)
	if name == "" {
		return false
	}
	candidates := []string{name}
	if !strings.HasSuffix(name, ".service") {
		candidates = append(candidates, name+".service")
	}
	for _, candidate := range candidates {
		res, err := s.runner.Run(ctx, system.CommandRequest{
			Binary:  s.cfg.Paths.SystemctlBinary,
			Args:    []string{"list-unit-files", candidate, "--no-legend"},
			Timeout: 8 * time.Second,
		})
		if err == nil && strings.Contains(res.Stdout, candidate) {
			return true
		}
		res, err = s.runner.Run(ctx, system.CommandRequest{
			Binary:  s.cfg.Paths.SystemctlBinary,
			Args:    []string{"list-units", "--all", candidate, "--no-legend"},
			Timeout: 8 * time.Second,
		})
		if err == nil && strings.Contains(res.Stdout, candidate) {
			return true
		}
	}
	return false
}

func (s *SystemPackageService) packageInstalled(ctx context.Context, manager, pkg string) (bool, error) {
	req := system.CommandRequest{Timeout: 15 * time.Second}
	switch manager {
	case "apt":
		req.Binary = "dpkg"
		req.Args = []string{"-s", pkg}
	case "dnf", "yum", "zypper":
		req.Binary = "rpm"
		req.Args = []string{"-q", pkg}
	case "pacman":
		req.Binary = "pacman"
		req.Args = []string{"-Q", pkg}
	default:
		return false, fmt.Errorf("unsupported package manager")
	}
	_, err := s.runner.Run(ctx, req)
	return err == nil, nil
}

func (s *SystemPackageService) packageAvailable(ctx context.Context, manager, pkg string) (bool, error) {
	req := system.CommandRequest{Timeout: 30 * time.Second}
	switch manager {
	case "apt":
		req.Binary = "apt-cache"
		req.Args = []string{"show", pkg}
	case "dnf":
		req.Binary = "dnf"
		req.Args = []string{"list", "--available", pkg}
	case "yum":
		req.Binary = "yum"
		req.Args = []string{"list", "available", pkg}
	case "zypper":
		req.Binary = "zypper"
		req.Args = []string{"--non-interactive", "search", "--match-exact", pkg}
	case "pacman":
		req.Binary = "pacman"
		req.Args = []string{"-Si", pkg}
	default:
		return false, fmt.Errorf("unsupported package manager")
	}
	_, err := s.runner.Run(ctx, req)
	return err == nil, nil
}

func (s *SystemPackageService) EnsurePHPPackageRepository(ctx context.Context, actor *uint, ip string) error {
	if s == nil || s.cfg == nil || s.cfg.Features.PlatformMode == "dryrun" {
		return nil
	}
	switch s.DetectManager() {
	case "apt":
		return s.ensureAptPHPRepository(ctx, actor, ip)
	default:
		return nil
	}
}

func (s *SystemPackageService) ensureAptPHPRepository(ctx context.Context, actor *uint, ip string) error {
	osInfo := readLinuxOSRelease()
	if strings.ToLower(osInfo["ID"]) != "ubuntu" {
		return nil
	}
	if _, err := s.runner.Run(ctx, system.CommandRequest{
		Binary:      "apt-get",
		Args:        []string{"install", "-y", "software-properties-common", "ca-certificates", "lsb-release", "gnupg"},
		Timeout:     10 * time.Minute,
		AuditAction: "package.install.php-repo-prereqs",
		ActorUserID: actor,
		IP:          ip,
	}); err != nil {
		return err
	}
	if _, err := s.runner.Run(ctx, system.CommandRequest{
		Binary:      "add-apt-repository",
		Args:        []string{"-y", "ppa:ondrej/php"},
		Timeout:     10 * time.Minute,
		AuditAction: "package.repo.php",
		ActorUserID: actor,
		IP:          ip,
	}); err != nil {
		return err
	}
	_, err := s.runner.Run(ctx, system.CommandRequest{
		Binary:      "apt-get",
		Args:        []string{"update", "-y"},
		Timeout:     10 * time.Minute,
		AuditAction: "package.install.update",
		ActorUserID: actor,
		IP:          ip,
	})
	return err
}

func readLinuxOSRelease() map[string]string {
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return map[string]string{}
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || !strings.Contains(line, "=") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		key := strings.TrimSpace(parts[0])
		value := strings.Trim(strings.TrimSpace(parts[1]), `"`)
		out[key] = value
	}
	return out
}

func (s *SystemPackageService) installPackage(ctx context.Context, manager, pkg string, actor *uint, ip string) error {
	req := system.CommandRequest{
		Timeout:     10 * time.Minute,
		AuditAction: "package.install",
		ActorUserID: actor,
		IP:          ip,
	}
	switch manager {
	case "apt":
		if _, err := s.runner.Run(ctx, system.CommandRequest{
			Binary:      "apt-get",
			Args:        []string{"update", "-y"},
			Timeout:     10 * time.Minute,
			AuditAction: "package.install.update",
			ActorUserID: actor,
			IP:          ip,
		}); err != nil {
			return err
		}
		req.Binary = "apt-get"
		req.Args = []string{"install", "-y", pkg}
	case "dnf":
		req.Binary = "dnf"
		req.Args = []string{"install", "-y", pkg}
	case "yum":
		req.Binary = "yum"
		req.Args = []string{"install", "-y", pkg}
	case "zypper":
		req.Binary = "zypper"
		req.Args = []string{"--non-interactive", "install", pkg}
	case "pacman":
		req.Binary = "pacman"
		req.Args = []string{"-Sy", "--noconfirm", pkg}
	default:
		return fmt.Errorf("unsupported package manager")
	}
	_, err := s.runner.Run(ctx, req)
	return err
}

func (s *SystemPackageService) removePackage(ctx context.Context, manager, pkg string, actor *uint, ip string) error {
	req := system.CommandRequest{
		Timeout:     10 * time.Minute,
		AuditAction: "package.remove",
		ActorUserID: actor,
		IP:          ip,
	}
	switch manager {
	case "apt":
		req.Binary = "apt-get"
		req.Args = []string{"purge", "-y", pkg}
	case "dnf":
		req.Binary = "dnf"
		req.Args = []string{"remove", "-y", pkg}
	case "yum":
		req.Binary = "yum"
		req.Args = []string{"remove", "-y", pkg}
	case "zypper":
		req.Binary = "zypper"
		req.Args = []string{"--non-interactive", "remove", pkg}
	case "pacman":
		req.Binary = "pacman"
		req.Args = []string{"-Rns", "--noconfirm", pkg}
	default:
		return fmt.Errorf("unsupported package manager")
	}
	_, err := s.runner.Run(ctx, req)
	return err
}

func (s *SystemPackageService) cleanupRemovedPackage(ctx context.Context, manager, pkg string, actor *uint, ip string) {
	if s == nil || s.cfg == nil || s.runner == nil {
		return
	}
	manager = strings.ToLower(strings.TrimSpace(manager))
	pkg = strings.ToLower(strings.TrimSpace(pkg))
	if manager != "apt" || !aptVersionedPHPPackage.MatchString(pkg) {
		return
	}
	for _, args := range [][]string{{"daemon-reload"}, {"reset-failed"}} {
		_, _ = s.runner.Run(ctx, system.CommandRequest{
			Binary:      s.cfg.Paths.SystemctlBinary,
			Args:        args,
			Timeout:     30 * time.Second,
			AuditAction: "systemd.cleanup_removed_package",
			ActorUserID: actor,
			IP:          ip,
		})
	}
}

func (s *SystemPackageService) reinstallPackage(ctx context.Context, manager, pkg string, actor *uint, ip string) error {
	req := system.CommandRequest{
		Timeout:     10 * time.Minute,
		AuditAction: "package.reinstall",
		ActorUserID: actor,
		IP:          ip,
	}
	switch manager {
	case "apt":
		if _, err := s.runner.Run(ctx, system.CommandRequest{
			Binary:      "apt-get",
			Args:        []string{"update", "-y"},
			Timeout:     10 * time.Minute,
			AuditAction: "package.install.update",
			ActorUserID: actor,
			IP:          ip,
		}); err != nil {
			return err
		}
		req.Binary = "apt-get"
		req.Args = []string{"install", "--reinstall", "-y", pkg}
	case "dnf":
		req.Binary = "dnf"
		req.Args = []string{"reinstall", "-y", pkg}
	case "yum":
		req.Binary = "yum"
		req.Args = []string{"reinstall", "-y", pkg}
	case "zypper":
		req.Binary = "zypper"
		req.Args = []string{"--non-interactive", "install", "--force", pkg}
	case "pacman":
		req.Binary = "pacman"
		req.Args = []string{"-S", "--noconfirm", pkg}
	default:
		return fmt.Errorf("unsupported package manager")
	}
	_, err := s.runner.Run(ctx, req)
	return err
}

type servicePackageSpec struct {
	basePackages map[string]string
	baseUnits    map[string][]string
}

func (s servicePackageSpec) packageFor(manager string) string {
	return strings.TrimSpace(s.basePackages[manager])
}

func (s servicePackageSpec) unitCandidates(manager string) []string {
	out := append([]string{}, s.baseUnits[manager]...)
	seen := map[string]struct{}{}
	filtered := make([]string, 0, len(out))
	for _, item := range out {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		filtered = append(filtered, item)
	}
	return filtered
}

func phpCLIPackagesForManager(manager, version string) []string {
	version = phpSystemPackageVersion(version)
	switch manager {
	case "apt":
		return []string{"php" + version + "-cli"}
	case "dnf", "yum":
		squeezed := strings.ReplaceAll(version, ".", "")
		return []string{"php-cli", "php" + squeezed + "-php-cli"}
	case "zypper", "pacman":
		return []string{"php-cli", "php"}
	default:
		return nil
	}
}

func phpSystemPackageVersion(version string) string {
	parts := strings.Split(strings.TrimSpace(version), ".")
	if len(parts) >= 2 {
		return parts[0] + "." + parts[1]
	}
	return strings.TrimSpace(version)
}

var (
	phpFPMServicePattern   = regexp.MustCompile(`^php([0-9]+(?:\.[0-9]+){1,2})-fpm$`)
	aptVersionedPHPPackage = regexp.MustCompile(`^php[0-9]+\.[0-9]+-(?:cli|fpm)$`)
	rpmVersionedPHPPackage = regexp.MustCompile(`^php[0-9]+-php-(?:cli|fpm)$`)
)

func safePackageRemoval(manager, pkg string) bool {
	manager = strings.ToLower(strings.TrimSpace(manager))
	pkg = strings.ToLower(strings.TrimSpace(pkg))
	switch manager {
	case "apt":
		return aptVersionedPHPPackage.MatchString(pkg)
	case "dnf", "yum":
		return rpmVersionedPHPPackage.MatchString(pkg)
	default:
		return false
	}
}

func (s *SystemPackageService) serviceSpec(serviceName string) (servicePackageSpec, bool) {
	name := strings.ToLower(strings.TrimSpace(serviceName))
	switch name {
	case "nginx":
		return servicePackageSpec{
			basePackages: map[string]string{"apt": "nginx", "dnf": "nginx", "yum": "nginx", "zypper": "nginx", "pacman": "nginx"},
			baseUnits:    map[string][]string{"apt": {"nginx"}, "dnf": {"nginx"}, "yum": {"nginx"}, "zypper": {"nginx"}, "pacman": {"nginx"}},
		}, true
	case "mariadb", "mysql", "mysqld":
		return servicePackageSpec{
			basePackages: map[string]string{"apt": "mariadb-server", "dnf": "mariadb-server", "yum": "mariadb-server", "zypper": "mariadb", "pacman": "mariadb"},
			baseUnits:    map[string][]string{"apt": {"mariadb", "mysql"}, "dnf": {"mariadb", "mysqld"}, "yum": {"mariadb", "mysqld"}, "zypper": {"mariadb"}, "pacman": {"mariadb"}},
		}, true
	case "postgresql":
		return servicePackageSpec{
			basePackages: map[string]string{"apt": "postgresql", "dnf": "postgresql-server", "yum": "postgresql-server", "zypper": "postgresql-server", "pacman": "postgresql"},
			baseUnits:    map[string][]string{"apt": {"postgresql"}, "dnf": {"postgresql"}, "yum": {"postgresql"}, "zypper": {"postgresql"}, "pacman": {"postgresql"}},
		}, true
	case "redis-server", "redis":
		return servicePackageSpec{
			basePackages: map[string]string{"apt": "redis-server", "dnf": "redis", "yum": "redis", "zypper": "redis", "pacman": "redis"},
			baseUnits:    map[string][]string{"apt": {"redis-server"}, "dnf": {"redis", "redis-server"}, "yum": {"redis", "redis-server"}, "zypper": {"redis"}, "pacman": {"redis"}},
		}, true
	case "varnish":
		return servicePackageSpec{
			basePackages: map[string]string{"apt": "varnish", "dnf": "varnish", "yum": "varnish", "zypper": "varnish", "pacman": "varnish"},
			baseUnits:    map[string][]string{"apt": {"varnish"}, "dnf": {"varnish"}, "yum": {"varnish"}, "zypper": {"varnish"}, "pacman": {"varnish"}},
		}, true
	case "rabbitmq-server", "rabbitmq":
		return servicePackageSpec{
			basePackages: map[string]string{"apt": "rabbitmq-server", "dnf": "rabbitmq-server", "yum": "rabbitmq-server", "zypper": "rabbitmq-server", "pacman": "rabbitmq"},
			baseUnits:    map[string][]string{"apt": {"rabbitmq-server"}, "dnf": {"rabbitmq-server"}, "yum": {"rabbitmq-server"}, "zypper": {"rabbitmq-server"}, "pacman": {"rabbitmq"}},
		}, true
	case "docker":
		return servicePackageSpec{
			basePackages: map[string]string{"apt": "docker.io", "dnf": "docker", "yum": "docker", "zypper": "docker", "pacman": "docker"},
			baseUnits:    map[string][]string{"apt": {"docker"}, "dnf": {"docker"}, "yum": {"docker"}, "zypper": {"docker"}, "pacman": {"docker"}},
		}, true
	}
	if matches := phpFPMServicePattern.FindStringSubmatch(name); len(matches) == 2 {
		version := matches[1]
		return servicePackageSpec{
			basePackages: map[string]string{
				"apt":    "php" + version + "-fpm",
				"dnf":    "php-fpm",
				"yum":    "php-fpm",
				"zypper": "php-fpm",
				"pacman": "php-fpm",
			},
			baseUnits: map[string][]string{
				"apt":    {name},
				"dnf":    {name, "php-fpm"},
				"yum":    {name, "php-fpm"},
				"zypper": {name, "php-fpm"},
				"pacman": {name, "php-fpm"},
			},
		}, true
	}
	return servicePackageSpec{}, false
}
