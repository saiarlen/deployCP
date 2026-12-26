package services

import (
	"context"
	"deploycp/internal/jobs"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"deploycp/internal/config"
	"deploycp/internal/hostops"
	"deploycp/internal/models"
	"deploycp/internal/system"
	"deploycp/internal/utils"
)

type RuntimeService struct {
	cfg    *config.Config
	runner *system.Runner
	audit  *AuditService
}

type RuntimeDefaultStatus struct {
	Runtime string
	Version string
	Binary  string
	Managed bool
	Broken  bool
}

type RuntimeActionResult struct {
	Stdout string
	Stderr string
}

type RuntimeInspection struct {
	Applicable      bool
	Runtime         string
	SelectedVersion string
	SSHVersion      string
	SSHBinary       string
	ServiceVersion  string
	ServiceBinary   string
	Healthy         bool
	Issues          []string
}

var (
	goVersionOutRe     = regexp.MustCompile(`go([0-9]+\.[0-9]+(?:\.[0-9]+)?)`)
	nodeVersionOutRe   = regexp.MustCompile(`v([0-9]+(?:\.[0-9]+){0,2})`)
	pythonVersionOutRe = regexp.MustCompile(`Python\s+([0-9]+\.[0-9]+(?:\.[0-9]+)?)`)
	phpVersionOutRe    = regexp.MustCompile(`PHP\s+([0-9]+\.[0-9]+(?:\.[0-9]+)?)`)
)

func NewRuntimeService(cfg *config.Config, runner *system.Runner, audit *AuditService) *RuntimeService {
	return &RuntimeService{cfg: cfg, runner: runner, audit: audit}
}

func (s *RuntimeService) InstallVersion(ctx context.Context, runtime, version string, actor *uint, ip string, held ...*os.File) (RuntimeActionResult, error) {
	return jobs.Value(ctx, "runtime.install", func(ctx context.Context) (RuntimeActionResult, error) {
		return s.runInstallVersion(ctx, runtime, version, actor, ip, held...)
	})
}

func (s *RuntimeService) runInstallVersion(ctx context.Context, runtime, version string, actor *uint, ip string, held ...*os.File) (RuntimeActionResult, error) {
	runtime = strings.ToLower(strings.TrimSpace(runtime))
	version = strings.TrimSpace(version)
	if runtime == "" || version == "" {
		return RuntimeActionResult{}, fmt.Errorf("runtime and version are required")
	}
	if !isValidRuntimeVersion(runtime, version) {
		return RuntimeActionResult{}, fmt.Errorf("invalid runtime or version")
	}
	if s.cfg.App.Separated {
		if len(held) != 1 || held[0] == nil {
			return RuntimeActionResult{}, fmt.Errorf("invalid or unlocked runtime operation")
		}
		req := hostops.Request{Operation: "runtime-install", Package: &hostops.Package{Kind: runtime, Version: version}}
		if _, err := hostops.Call(ctx, req, held[0]); err != nil {
			return RuntimeActionResult{}, fmt.Errorf("installation failed. Check download access or cached archives, repository packages, pending system updates and version ownership: %w", err)
		}
		s.audit.Record(actor, "runtime-install", "runtime_version", runtime+":"+version, ip, nil)
		return RuntimeActionResult{Stdout: "Managed runtime " + version + " updated"}, nil
	}
	if s.cfg.Features.PlatformMode == "dryrun" {
		return RuntimeActionResult{}, s.ensureRuntimeBinDir(runtime, version)
	}
	if runtime == "php" {
		previousDefault := s.currentPHPDefault()
		previousPackages := s.phpPackageState(ctx, version)
		if err := s.ensurePHPRuntimePackages(ctx, version, actor, ip); err != nil {
			s.rollbackPHPInstall(ctx, version, previousPackages, actor, ip)
			return RuntimeActionResult{}, err
		}
		if err := s.restorePHPDefault(ctx, previousDefault, actor, ip); err != nil {
			s.rollbackPHPInstall(ctx, version, previousPackages, actor, ip)
			return RuntimeActionResult{}, err
		}
		binary := s.findSystemPHPBinary(version)
		if binary == "" {
			packages := NewSystemPackageService(s.cfg, s.runner)
			_ = packages.ReinstallPHPCLI(ctx, phpFPMRuntimeVersion(version), actor, ip)
			binary = s.findSystemPHPBinary(version)
		}
		if binary == "" {
			s.rollbackPHPInstall(ctx, version, previousPackages, actor, ip)
			return RuntimeActionResult{}, fmt.Errorf("PHP CLI %s was installed but no matching php%s binary was found after package repair", phpFPMRuntimeVersion(version), phpFPMRuntimeVersion(version))
		}
		actual := detectRuntimeVersion("php", binary)
		if actual == "" || !runtimeVersionMatches("php", version, actual) {
			s.rollbackPHPInstall(ctx, version, previousPackages, actor, ip)
			return RuntimeActionResult{}, fmt.Errorf("PHP CLI binary %s resolves %s, expected %s", binary, actual, version)
		}
		if err := s.importPackageRuntimeBinary("php", version, binary); err != nil {
			s.rollbackPHPInstall(ctx, version, previousPackages, actor, ip)
			return RuntimeActionResult{}, err
		}
		s.audit.Record(actor, "runtime.install", "runtime_version", runtime+":"+version, ip, nil)
		return RuntimeActionResult{Stdout: fmt.Sprintf("Installed PHP-FPM and registered PHP CLI wrapper for %s at %s", version, binary)}, nil
	}
	result, err := s.runRuntimeAction(ctx, "install", runtime, version, 15*time.Minute, "runtime.install", actor, ip)
	if err != nil {
		_ = os.RemoveAll(s.runtimeVersionDir(runtime, version))
		return result, err
	}
	s.audit.Record(actor, "runtime.install", "runtime_version", runtime+":"+version, ip, nil)
	return result, nil
}

func (s *RuntimeService) RemoveVersion(ctx context.Context, runtime, version string, actor *uint, ip string, held ...*os.File) (RuntimeActionResult, error) {
	return jobs.Value(ctx, "runtime.remove", func(ctx context.Context) (RuntimeActionResult, error) {
		return s.runRemoveVersion(ctx, runtime, version, actor, ip, held...)
	})
}

func (s *RuntimeService) runRemoveVersion(ctx context.Context, runtime, version string, actor *uint, ip string, held ...*os.File) (RuntimeActionResult, error) {
	runtime = strings.ToLower(strings.TrimSpace(runtime))
	version = strings.TrimSpace(version)
	if runtime == "" || version == "" {
		return RuntimeActionResult{}, fmt.Errorf("runtime and version are required")
	}
	if !isValidRuntimeVersion(runtime, version) {
		return RuntimeActionResult{}, fmt.Errorf("invalid runtime or version")
	}
	if s.cfg.App.Separated {
		if len(held) != 1 || held[0] == nil {
			return RuntimeActionResult{}, fmt.Errorf("invalid or unlocked runtime operation")
		}
		req := hostops.Request{Operation: "runtime-remove", Package: &hostops.Package{Kind: runtime, Version: version}}
		if _, err := hostops.Call(ctx, req, held[0]); err != nil {
			return RuntimeActionResult{}, fmt.Errorf("runtime operation refused. Check package availability, active platforms and version ownership: %w", err)
		}
		s.audit.Record(actor, "runtime-remove", "runtime_version", runtime+":"+version, ip, nil)
		return RuntimeActionResult{Stdout: "Managed runtime " + version + " updated"}, nil
	}
	if s.cfg.Features.PlatformMode == "dryrun" {
		return RuntimeActionResult{}, os.RemoveAll(s.runtimeVersionDir(runtime, version))
	}
	if runtime == "php" {
		if err := s.removePHPRuntimePackages(ctx, version, actor, ip); err != nil {
			return RuntimeActionResult{}, err
		}
		if err := os.RemoveAll(s.runtimeVersionDir(runtime, version)); err != nil {
			return RuntimeActionResult{}, err
		}
		s.audit.Record(actor, "runtime.remove", "runtime_version", runtime+":"+version, ip, nil)
		return RuntimeActionResult{Stdout: fmt.Sprintf("Removed PHP runtime wrapper and matching PHP-FPM packages for %s", version)}, nil
	}
	result, err := s.runRuntimeAction(ctx, "remove", runtime, version, 10*time.Minute, "runtime.remove", actor, ip)
	if err != nil {
		return result, err
	}
	s.audit.Record(actor, "runtime.remove", "runtime_version", runtime+":"+version, ip, nil)
	return result, nil
}

type phpPackageState struct {
	FPMInstalled bool
	CLIInstalled bool
}

func (s *RuntimeService) ensurePHPRuntimePackages(ctx context.Context, version string, actor *uint, ip string) error {
	if s == nil || s.cfg == nil || s.cfg.Features.PlatformMode == "dryrun" {
		return nil
	}
	serviceVersion := phpFPMRuntimeVersion(version)
	serviceName := "php" + serviceVersion + "-fpm"
	packages := NewSystemPackageService(s.cfg, s.runner)
	if err := packages.EnsureInstalled(ctx, serviceName, actor, ip); err != nil {
		return err
	}
	if err := packages.EnsurePHPCLIInstalled(ctx, serviceVersion, actor, ip); err != nil {
		return err
	}
	unitName := packages.ResolveServiceUnit(ctx, serviceName)
	if unitName == "" {
		unitName = serviceName
	}
	if _, err := s.runner.Run(ctx, system.CommandRequest{
		Binary:      s.cfg.Paths.SystemctlBinary,
		Args:        []string{"enable", unitName},
		Timeout:     30 * time.Second,
		AuditAction: "service.enable",
		ActorUserID: actor,
		IP:          ip,
	}); err != nil {
		return fmt.Errorf("failed to enable PHP-FPM service %s: %w", unitName, err)
	}
	if _, err := s.runner.Run(ctx, system.CommandRequest{
		Binary:      s.cfg.Paths.SystemctlBinary,
		Args:        []string{"start", unitName},
		Timeout:     30 * time.Second,
		AuditAction: "service.start",
		ActorUserID: actor,
		IP:          ip,
	}); err != nil {
		return fmt.Errorf("failed to start PHP-FPM service %s: %w", unitName, err)
	}
	if _, err := s.runner.Run(ctx, system.CommandRequest{
		Binary:  s.cfg.Paths.SystemctlBinary,
		Args:    []string{"is-active", "--quiet", unitName},
		Timeout: 10 * time.Second,
	}); err != nil {
		return fmt.Errorf("PHP-FPM service %s is not active after install: %w", unitName, err)
	}
	return nil
}

func (s *RuntimeService) phpPackageState(ctx context.Context, version string) phpPackageState {
	if s == nil || s.cfg == nil || s.cfg.Features.PlatformMode == "dryrun" {
		return phpPackageState{}
	}
	serviceVersion := phpFPMRuntimeVersion(version)
	serviceName := "php" + serviceVersion + "-fpm"
	packages := NewSystemPackageService(s.cfg, s.runner)
	return phpPackageState{
		FPMInstalled: packages.IsInstalled(ctx, serviceName),
		CLIInstalled: packages.IsPHPCLIInstalled(ctx, serviceVersion),
	}
}

func (s *RuntimeService) rollbackPHPInstall(ctx context.Context, version string, previous phpPackageState, actor *uint, ip string) {
	if s == nil || s.cfg == nil || s.cfg.Features.PlatformMode == "dryrun" {
		return
	}
	serviceVersion := phpFPMRuntimeVersion(version)
	serviceName := "php" + serviceVersion + "-fpm"
	packages := NewSystemPackageService(s.cfg, s.runner)
	if !previous.FPMInstalled {
		_ = packages.RemoveInstalled(ctx, serviceName, actor, ip)
	}
	if !previous.CLIInstalled {
		_ = packages.RemovePHPCLIInstalled(ctx, serviceVersion, actor, ip)
	}
	_ = os.RemoveAll(s.runtimeVersionDir("php", version))
}

func (s *RuntimeService) removePHPRuntimePackages(ctx context.Context, version string, actor *uint, ip string) error {
	if s == nil || s.cfg == nil || s.cfg.Features.PlatformMode == "dryrun" {
		return nil
	}
	serviceVersion := phpFPMRuntimeVersion(version)
	serviceName := "php" + serviceVersion + "-fpm"
	packages := NewSystemPackageService(s.cfg, s.runner)
	unitName := packages.ResolveServiceUnit(ctx, serviceName)
	if unitName == "" {
		unitName = serviceName
	}
	_, _ = s.runner.Run(ctx, system.CommandRequest{
		Binary:      s.cfg.Paths.SystemctlBinary,
		Args:        []string{"stop", unitName},
		Timeout:     30 * time.Second,
		AuditAction: "service.stop",
		ActorUserID: actor,
		IP:          ip,
	})
	_, _ = s.runner.Run(ctx, system.CommandRequest{
		Binary:      s.cfg.Paths.SystemctlBinary,
		Args:        []string{"disable", unitName},
		Timeout:     30 * time.Second,
		AuditAction: "service.disable",
		ActorUserID: actor,
		IP:          ip,
	})
	if err := packages.RemoveInstalled(ctx, serviceName, actor, ip); err != nil {
		return err
	}
	return packages.RemovePHPCLIInstalled(ctx, serviceVersion, actor, ip)
}

type phpDefaultSnapshot struct {
	Binary   string
	Resolved string
	Version  string
}

func (s *RuntimeService) currentPHPDefault() phpDefaultSnapshot {
	binary, err := exec.LookPath("php")
	if err != nil || strings.TrimSpace(binary) == "" {
		return phpDefaultSnapshot{}
	}
	resolved := binary
	if target, err := filepath.EvalSymlinks(binary); err == nil && strings.TrimSpace(target) != "" {
		resolved = target
	}
	return phpDefaultSnapshot{
		Binary:   binary,
		Resolved: resolved,
		Version:  detectRuntimeVersion("php", binary),
	}
}

func (s *RuntimeService) restorePHPDefault(ctx context.Context, previous phpDefaultSnapshot, actor *uint, ip string) error {
	if strings.TrimSpace(previous.Version) == "" || strings.TrimSpace(previous.Resolved) == "" {
		return nil
	}
	current := s.currentPHPDefault()
	if runtimeVersionMatches("php", previous.Version, current.Version) {
		return nil
	}
	if st, err := os.Stat(previous.Resolved); err != nil || st.IsDir() {
		return fmt.Errorf("PHP install changed the system default to %s and previous default %s is no longer available", current.Version, previous.Resolved)
	}
	if _, err := s.runner.Run(ctx, system.CommandRequest{
		Binary:      "update-alternatives",
		Args:        []string{"--set", "php", previous.Resolved},
		Timeout:     30 * time.Second,
		AuditAction: "runtime.php.default.restore",
		ActorUserID: actor,
		IP:          ip,
	}); err != nil {
		return fmt.Errorf("PHP install changed the system default to %s and DeployCP could not restore %s: %w", current.Version, previous.Version, err)
	}
	restored := s.currentPHPDefault()
	if !runtimeVersionMatches("php", previous.Version, restored.Version) {
		return fmt.Errorf("PHP install changed the system default to %s and restore still resolves %s instead of %s", current.Version, restored.Version, previous.Version)
	}
	return nil
}

func (s *RuntimeService) runtimeHostChange(ctx context.Context, p hostops.Package, op string, actor *uint, ip string, held []*os.File) (RuntimeActionResult, error) {
	if len(held) != 1 || held[0] == nil {
		return RuntimeActionResult{}, fmt.Errorf("runtime operation requires the host lock")
	}
	if _, err := hostops.Call(ctx, hostops.Request{Operation: op, Package: &p}, held[0]); err != nil {
		if op == "runtime-refresh" {
			return RuntimeActionResult{}, fmt.Errorf("Some catalogs could not refresh. Check the package repositories and upstream connections. Previously verified versions remain available.")
		}
		return RuntimeActionResult{}, fmt.Errorf("runtime change refused. Check the managed version, existing command and configured package repositories: %w", err)
	}
	s.audit.Record(actor, op, "runtime_version", p.Kind+":"+p.Version, ip, nil)
	return RuntimeActionResult{}, nil
}

func (s *RuntimeService) RefreshPHPPackageRepository(ctx context.Context, actor *uint, ip string, held ...*os.File) (RuntimeActionResult, error) {
	return jobs.Value(ctx, "runtime.repository", func(ctx context.Context) (RuntimeActionResult, error) {
		return s.runRefreshPHPPackageRepository(ctx, actor, ip, held...)
	})
}

func (s *RuntimeService) runRefreshPHPPackageRepository(ctx context.Context, actor *uint, ip string, held ...*os.File) (RuntimeActionResult, error) {
	if s == nil || s.cfg == nil {
		return RuntimeActionResult{}, fmt.Errorf("runtime service not available")
	}
	if s.cfg.App.Separated {
		return s.runtimeHostChange(ctx, hostops.Package{Kind: "php"}, "runtime-refresh", actor, ip, held)
	}
	if s.cfg.Features.PlatformMode == "dryrun" {
		return RuntimeActionResult{Stdout: "Dry run mode: PHP package repository refresh skipped."}, nil
	}
	packages := NewSystemPackageService(s.cfg, s.runner)
	if err := packages.EnsurePHPPackageRepository(ctx, actor, ip); err != nil {
		return RuntimeActionResult{}, err
	}
	return RuntimeActionResult{Stdout: "PHP package repository refreshed. Reload Settings to see discovered PHP-FPM versions."}, nil
}

func (s *RuntimeService) SetSystemDefaultVersion(ctx context.Context, runtime, version string, actor *uint, ip string, held ...*os.File) (RuntimeActionResult, error) {
	return jobs.Value(ctx, "runtime.default", func(ctx context.Context) (RuntimeActionResult, error) {
		return s.runSetSystemDefaultVersion(ctx, runtime, version, actor, ip, held...)
	})
}

func (s *RuntimeService) runSetSystemDefaultVersion(ctx context.Context, runtime, version string, actor *uint, ip string, held ...*os.File) (RuntimeActionResult, error) {
	runtime = strings.ToLower(strings.TrimSpace(runtime))
	version = strings.TrimSpace(version)
	if runtime == "" || version == "" {
		return RuntimeActionResult{}, fmt.Errorf("runtime and version are required")
	}
	if !isValidRuntimeVersion(runtime, version) && !(s.cfg.App.Separated && version == "system" && (runtime == "node" || runtime == "go" || runtime == "php")) {
		return RuntimeActionResult{}, fmt.Errorf("invalid runtime or version")
	}
	if s.cfg.App.Separated {
		if version == "system" {
			version = ""
		}
		return s.runtimeHostChange(ctx, hostops.Package{Kind: runtime, Version: version}, "runtime-default", actor, ip, held)
	}
	if s.cfg.Features.PlatformMode == "dryrun" {
		return RuntimeActionResult{}, nil
	}
	if err := s.setSystemDefaultRuntime(runtime, version); err != nil {
		return RuntimeActionResult{}, err
	}
	result := RuntimeActionResult{
		Stdout: fmt.Sprintf("Set system default %s to %s", runtime, version),
	}
	s.audit.Record(actor, "runtime.default.set", "runtime_default", runtime+":"+version, ip, nil)
	return result, nil
}

func (s *RuntimeService) SystemDefaultVersion(runtime string) RuntimeDefaultStatus {
	runtime = strings.ToLower(strings.TrimSpace(runtime))
	command := defaultRuntimeCommand(runtime)
	if command == "" {
		return RuntimeDefaultStatus{Runtime: runtime}
	}
	// LookPath skips dangling links and can silently fall through to a
	// distribution binary. Keep the override visible so an administrator
	// can restore the system default. Only the worker can verify ownership.
	if s.cfg.App.Separated && runtime != "python" {
		if status, ok := s.defaultOverride(runtime, "/usr/local/bin/"+command); ok {
			return status
		}
	}
	binary, err := exec.LookPath(command)
	if err != nil {
		return RuntimeDefaultStatus{Runtime: runtime}
	}
	resolvedBinary := binary
	if resolved, err := filepath.EvalSymlinks(binary); err == nil && strings.TrimSpace(resolved) != "" {
		resolvedBinary = resolved
	}
	version := detectRuntimeVersion(runtime, binary)
	status := RuntimeDefaultStatus{
		Runtime: runtime,
		Version: version,
		Binary:  binary,
	}
	runtimeRoot := filepath.Clean(strings.TrimSpace(s.cfg.Paths.RuntimeRoot))
	if runtimeRoot != "" && strings.HasPrefix(filepath.Clean(resolvedBinary), runtimeRoot+string(filepath.Separator)) {
		status.Managed = true
		if managedVersion := s.managedRuntimeVersionFromBinary(runtime, resolvedBinary); managedVersion != "" {
			status.Version = managedVersion
		}
	}
	return status
}

func (s *RuntimeService) defaultOverride(kind, binary string) (RuntimeDefaultStatus, bool) {
	link, err := os.Readlink(binary)
	if err != nil {
		return RuntimeDefaultStatus{}, false
	}
	v := s.managedRuntimeVersionFromBinary(kind, link)
	if v == "" || link != filepath.Join(s.runtimeVersionDir(kind, v), "bin", defaultRuntimeCommand(kind)) {
		return RuntimeDefaultStatus{}, false
	}
	_, err = exec.LookPath(binary)
	return RuntimeDefaultStatus{Runtime: kind, Version: v, Binary: binary, Managed: true, Broken: err != nil}, true
}

func (s *RuntimeService) ImportSystemDefaultRuntime(runtime string) (string, error) {
	runtime = strings.ToLower(strings.TrimSpace(runtime))
	status := s.SystemDefaultVersion(runtime)
	if status.Version == "" || status.Binary == "" || status.Managed {
		return status.Version, nil
	}
	if managed := s.runtimeManagedBinary(runtime, status.Version); managed != "" {
		return status.Version, nil
	}
	if runtime == "php" {
		canonical := phpFPMRuntimeVersion(status.Version)
		if managed := s.runtimeManagedBinary(runtime, canonical); managed != "" {
			return canonical, nil
		}
	}
	return status.Version, s.importHostRuntimeBinary(runtime, status.Version, status.Binary)
}

func (s *RuntimeService) ApplyPlatformRuntime(rootPath, runtime, version string, actor *uint, ip string) error {
	rootPath = filepath.Clean(strings.TrimSpace(rootPath))
	runtime = strings.ToLower(strings.TrimSpace(runtime))
	version = strings.TrimSpace(version)
	if rootPath == "" || rootPath == "." {
		return nil
	}
	runtimeEnvPath := filepath.Join(rootPath, ".deploycp", "runtime.env")
	if runtime == "" || version == "" {
		if err := os.Remove(runtimeEnvPath); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	binDir := filepath.Join(s.runtimeVersionDir(runtime, version), "bin")
	lines := []string{
		"# DeployCP runtime selection",
		fmt.Sprintf("export DEPLOYCP_RUNTIME=%q", runtime),
		fmt.Sprintf("export DEPLOYCP_RUNTIME_VERSION=%q", version),
	}
	lines = append(lines, fmt.Sprintf("export PATH=%q:$PATH", binDir))
	if err := utils.WriteFileAtomic(runtimeEnvPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		return err
	}
	s.audit.Record(actor, "runtime.apply", "runtime_env", rootPath, ip, map[string]string{"runtime": runtime, "version": version})
	return nil
}

func (s *RuntimeService) ApplyPHPWebsiteRuntime(rootPath, version string, actor *uint, ip string) error {
	rootPath = filepath.Clean(strings.TrimSpace(rootPath))
	version = strings.TrimSpace(version)
	if rootPath == "" || rootPath == "." {
		return nil
	}
	if version == "" {
		return s.ApplyPlatformRuntime(rootPath, "", "", actor, ip)
	}
	if binary := s.findSystemPHPBinary(version); binary != "" {
		return s.applyDirectBinaryRuntime(rootPath, "php", version, "php", binary, actor, ip)
	}
	return s.ApplyPlatformRuntime(rootPath, "php", version, actor, ip)
}

func (s *RuntimeService) VerifyInstalledVersion(runtime, version string) bool {
	runtime = strings.ToLower(strings.TrimSpace(runtime))
	version = strings.TrimSpace(version)
	if runtime == "" || version == "" {
		return false
	}
	binary := s.runtimeManagedBinary(runtime, version)
	if binary == "" {
		return false
	}
	actual := detectRuntimeVersion(runtime, binary)
	return runtimeVersionMatches(runtime, version, actual)
}

func (s *RuntimeService) InspectAppRuntime(app *models.GoApp) RuntimeInspection {
	if app == nil {
		return RuntimeInspection{}
	}
	runtimeName := strings.ToLower(strings.TrimSpace(app.Runtime))
	inspection := RuntimeInspection{
		Runtime:    runtimeName,
		Applicable: runtimeName != "" && runtimeName != "binary",
	}
	if !inspection.Applicable {
		inspection.Healthy = true
		return inspection
	}
	selected := appEnvValue(app.EnvVars, "RUNTIME_VERSION")
	inspection.SelectedVersion = selected
	if selected == "" {
		inspection.Issues = append(inspection.Issues, "No runtime version is selected for this platform.")
		return inspection
	}
	root := platformRuntimeRootForApp(app)
	inspection.SSHBinary = s.PlatformShellBinaryPath(root, runtimeName, selected)
	inspection.SSHVersion = s.PlatformShellVersion(root, runtimeName, selected)
	if inspection.SSHVersion == "" {
		inspection.Issues = append(inspection.Issues, "SSH/runtime shell could not resolve the selected version.")
	} else if !runtimeVersionMatches(runtimeName, selected, inspection.SSHVersion) {
		inspection.Issues = append(inspection.Issues, fmt.Sprintf("SSH resolves %s instead of %s.", inspection.SSHVersion, selected))
	}

	serviceBinary, serviceVersion, serviceIssue := s.inspectAppServiceRuntime(app, selected)
	inspection.ServiceBinary = serviceBinary
	inspection.ServiceVersion = serviceVersion
	if serviceIssue != "" {
		inspection.Issues = append(inspection.Issues, serviceIssue)
	} else if serviceVersion == "" {
		inspection.Issues = append(inspection.Issues, "Service runtime version could not be resolved.")
	} else if !runtimeVersionMatches(runtimeName, selected, serviceVersion) {
		inspection.Issues = append(inspection.Issues, fmt.Sprintf("Service resolves %s instead of %s.", serviceVersion, selected))
	}

	inspection.Healthy = len(inspection.Issues) == 0
	return inspection
}

func (s *RuntimeService) PlatformShellVersion(rootPath, runtime, version string) string {
	rootPath = filepath.Clean(strings.TrimSpace(rootPath))
	runtime = strings.ToLower(strings.TrimSpace(runtime))
	version = strings.TrimSpace(version)
	if rootPath == "" || rootPath == "." || runtime == "" {
		return ""
	}
	if binary := s.platformShellBinary(rootPath, runtime, version); binary != "" {
		return detectRuntimeVersion(runtime, binary)
	}
	return ""
}

func (s *RuntimeService) PlatformShellBinaryPath(rootPath, runtime, version string) string {
	rootPath = filepath.Clean(strings.TrimSpace(rootPath))
	runtime = strings.ToLower(strings.TrimSpace(runtime))
	version = strings.TrimSpace(version)
	if rootPath == "" || rootPath == "." || runtime == "" {
		return ""
	}
	return s.platformShellBinary(rootPath, runtime, version)
}

func (s *RuntimeService) UsesManagedPlatformRuntime(rootPath, runtime, version string) bool {
	binary := s.PlatformShellBinaryPath(rootPath, runtime, version)
	if binary == "" {
		return false
	}
	expectedRoot := filepath.Clean(s.runtimeVersionDir(runtime, version))
	return strings.HasPrefix(filepath.Clean(binary), expectedRoot+string(filepath.Separator))
}

func (s *RuntimeService) ResolveBinary(runtime, version, requestedBinary string) (string, error) {
	binary := strings.TrimSpace(requestedBinary)
	if binary == "" {
		return "", fmt.Errorf("binary path is required")
	}
	version = strings.TrimSpace(version)
	runtime = strings.ToLower(strings.TrimSpace(runtime))
	if version != "" {
		if preferred := s.preferredRuntimeBinary(runtime, binary); preferred != "" {
			candidate := filepath.Join(s.runtimeVersionDir(runtime, version), "bin", preferred)
			if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
				return candidate, nil
			}
		}
	}
	if filepath.IsAbs(binary) {
		return binary, nil
	}
	if version != "" {
		candidate := filepath.Join(s.runtimeVersionDir(runtime, version), "bin", filepath.Base(binary))
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return candidate, nil
		}
	}
	lookedUp, err := exec.LookPath(binary)
	if err == nil {
		return lookedUp, nil
	}
	return binary, nil
}

func (s *RuntimeService) preferredRuntimeBinary(runtime, requestedBinary string) string {
	switch strings.TrimSpace(requestedBinary) {
	case "env", "/usr/bin/env", "/bin/env":
		switch runtime {
		case "go":
			return "go"
		case "node":
			return "node"
		case "python":
			return "python3"
		case "php":
			return "php"
		}
	}
	return ""
}

func (s *RuntimeService) MergeRuntimeEnv(runtime, version string, env map[string]string) map[string]string {
	out := make(map[string]string, len(env)+4)
	for k, v := range env {
		out[k] = v
	}
	version = strings.TrimSpace(version)
	runtime = strings.ToLower(strings.TrimSpace(runtime))
	if runtime == "" || version == "" {
		return out
	}
	binDir := filepath.Join(s.runtimeVersionDir(runtime, version), "bin")
	if existing := strings.TrimSpace(out["PATH"]); existing != "" {
		out["PATH"] = binDir + ":" + existing
	} else {
		out["PATH"] = binDir + ":/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	}
	out["DEPLOYCP_RUNTIME"] = runtime
	out["DEPLOYCP_RUNTIME_VERSION"] = version
	return out
}

func (s *RuntimeService) applyDirectBinaryRuntime(rootPath, runtime, version, commandName, binaryPath string, actor *uint, ip string) error {
	rootPath = filepath.Clean(strings.TrimSpace(rootPath))
	runtime = strings.ToLower(strings.TrimSpace(runtime))
	version = strings.TrimSpace(version)
	commandName = strings.TrimSpace(commandName)
	binaryPath = strings.TrimSpace(binaryPath)
	if rootPath == "" || rootPath == "." || runtime == "" || version == "" || commandName == "" || binaryPath == "" {
		return nil
	}
	bridgeDir := filepath.Join(rootPath, ".deploycp", "runtime-bin")
	if err := os.MkdirAll(bridgeDir, 0o755); err != nil {
		return err
	}
	wrapper := filepath.Join(bridgeDir, commandName)
	script := fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", binaryPath)
	if err := utils.WriteFileAtomic(wrapper, []byte(script), 0o755); err != nil {
		return err
	}
	runtimeEnvPath := filepath.Join(rootPath, ".deploycp", "runtime.env")
	lines := []string{
		"# DeployCP runtime selection",
		fmt.Sprintf("export DEPLOYCP_RUNTIME=%q", runtime),
		fmt.Sprintf("export DEPLOYCP_RUNTIME_VERSION=%q", version),
		fmt.Sprintf("export DEPLOYCP_RUNTIME_BINARY=%q", binaryPath),
		fmt.Sprintf("export PATH=%q:$PATH", bridgeDir),
	}
	if err := utils.WriteFileAtomic(runtimeEnvPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		return err
	}
	s.audit.Record(actor, "runtime.apply", "runtime_env", rootPath, ip, map[string]string{
		"runtime": runtime,
		"version": version,
		"binary":  binaryPath,
		"mode":    "direct",
	})
	return nil
}

func (s *RuntimeService) findSystemPHPBinary(version string) string {
	version = phpFPMRuntimeVersion(version)
	if version == "" {
		return ""
	}
	seen := map[string]struct{}{}
	candidates := []string{
		"php" + version,
		"php" + strings.ReplaceAll(version, ".", ""),
		filepath.Join("/usr/bin", "php"+version),
		filepath.Join("/usr/local/bin", "php"+version),
		filepath.Join("/bin", "php"+version),
	}
	candidates = append(candidates, s.phpPackageBinaryCandidates(version)...)
	if php, err := exec.LookPath("php"); err == nil && php != "" && runtimeVersionMatches("php", version, detectRuntimeVersion("php", php)) {
		candidates = append(candidates, php)
	}
	for _, name := range candidates {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		path := name
		if !filepath.IsAbs(path) {
			resolved, err := exec.LookPath(path)
			if err != nil || resolved == "" {
				continue
			}
			path = resolved
		}
		if st, err := os.Stat(path); err != nil || st.IsDir() || st.Mode()&0o111 == 0 {
			continue
		}
		actual := detectRuntimeVersion("php", path)
		if actual == "" || !runtimeVersionMatches("php", version, actual) {
			continue
		}
		return path
	}
	return ""
}

func (s *RuntimeService) phpPackageBinaryCandidates(version string) []string {
	if version == "" {
		return nil
	}
	out, err := exec.Command("dpkg-query", "-L", "php"+version+"-cli").Output()
	if err != nil {
		return nil
	}
	candidates := make([]string, 0, 4)
	for _, line := range strings.Split(string(out), "\n") {
		path := strings.TrimSpace(line)
		if path == "" {
			continue
		}
		base := filepath.Base(path)
		if base == "php"+version || base == "php"+strings.ReplaceAll(version, ".", "") {
			candidates = append(candidates, path)
		}
	}
	return candidates
}

func (s *RuntimeService) helperScriptPath() (string, error) {
	candidates := []string{
		filepath.Join(".", "scripts", "linux", "runtime-manager.sh"),
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "scripts", "linux", "runtime-manager.sh"))
	}
	for _, candidate := range candidates {
		clean := filepath.Clean(candidate)
		if st, err := os.Stat(clean); err == nil && !st.IsDir() {
			return clean, nil
		}
	}
	return "", fmt.Errorf("runtime helper script not found")
}

func (s *RuntimeService) inspectAppServiceRuntime(app *models.GoApp, selected string) (string, string, string) {
	if app == nil {
		return "", "", ""
	}
	runtimeName := strings.ToLower(strings.TrimSpace(app.Runtime))
	processManager := normalizeProcessManager(app.ProcessManager)
	if processManager == "pm2" {
		if binary, version, ok := s.inspectLiveProcessRuntime(app, selected); ok {
			return binary, version, ""
		}
		return "", "", "PM2-managed services could not be live-verified from the current process list."
	}
	if processManager == "gunicorn" || processManager == "uwsgi" {
		if binary, version, ok := s.inspectLiveProcessRuntime(app, selected); ok {
			return binary, version, ""
		}
		return "", "", "Gunicorn/uWSGI services could not be live-verified from the current process list."
	}
	binary, err := s.ResolveBinary(runtimeName, selected, app.BinaryPath)
	if err != nil {
		return "", "", err.Error()
	}
	if !s.canInspectRuntimeBinary(runtimeName, selected, binary) {
		return binary, selected, ""
	}
	return binary, detectRuntimeVersion(runtimeName, binary), ""
}

func (s *RuntimeService) canInspectRuntimeBinary(runtime, version, binary string) bool {
	switch strings.ToLower(strings.TrimSpace(runtime)) {
	case "go", "node", "python", "php":
	default:
		return false
	}
	if s.isManagedRuntimeBinary(runtime, version, binary) {
		return true
	}
	if s.cfg.App.Separated {
		return false
	}
	name := filepath.Base(strings.TrimSpace(binary))
	return name != "" && name == defaultRuntimeCommand(runtime)
}

func (s *RuntimeService) isManagedRuntimeBinary(runtime, version, binary string) bool {
	runtime = strings.ToLower(strings.TrimSpace(runtime))
	version = strings.TrimSpace(version)
	binary = strings.TrimSpace(binary)
	if runtime == "" || version == "" || binary == "" {
		return false
	}
	managed := strings.TrimSpace(s.runtimeManagedBinary(runtime, version))
	if managed == "" {
		return false
	}
	return binary == managed
}

func (s *RuntimeService) inspectLiveProcessRuntime(app *models.GoApp, selected string) (string, string, bool) {
	if app == nil || s.runner == nil {
		return "", "", false
	}
	patterns := []string{
		strings.TrimSpace(app.EntryPoint),
		filepath.Base(strings.TrimSpace(app.EntryPoint)),
		strings.TrimSpace(app.ServiceName),
	}
	seen := map[string]struct{}{}
	for _, pattern := range patterns {
		pattern = strings.TrimSpace(pattern)
		if pattern == "" {
			continue
		}
		if _, ok := seen[pattern]; ok {
			continue
		}
		seen[pattern] = struct{}{}
		res, err := s.runner.Run(context.Background(), system.CommandRequest{
			Binary:  "pgrep",
			Args:    []string{"-af", pattern},
			Timeout: 5 * time.Second,
		})
		if err != nil {
			continue
		}
		for _, line := range strings.Split(strings.TrimSpace(res.Stdout), "\n") {
			fields := strings.Fields(strings.TrimSpace(line))
			if len(fields) < 2 {
				continue
			}
			cmd := fields[1:]
			for _, candidate := range cmd {
				candidate = strings.TrimSpace(candidate)
				if candidate == "" {
					continue
				}
				if candidate == strings.TrimSpace(app.EntryPoint) || filepath.Base(candidate) == filepath.Base(strings.TrimSpace(app.EntryPoint)) {
					continue
				}
				if !s.canInspectRuntimeBinary(app.Runtime, selected, candidate) {
					continue
				}
				version := detectRuntimeVersion(app.Runtime, candidate)
				if version == "" {
					continue
				}
				if selected == "" || runtimeVersionMatches(app.Runtime, selected, version) {
					return candidate, version, true
				}
			}
		}
	}
	return "", "", false
}

func (s *RuntimeService) platformShellBinary(rootPath, runtime, version string) string {
	// Separated sites select a host-managed slot. Never run a command
	// from a site's legacy environment or wrapper as the controller.
	if runtime == "php" && !s.cfg.App.Separated {
		if binary := parseRuntimeEnvBinary(filepath.Join(rootPath, ".deploycp", "runtime.env")); binary != "" {
			return binary
		}
		wrapper := filepath.Join(rootPath, ".deploycp", "runtime-bin", defaultRuntimeCommand(runtime))
		if st, err := os.Stat(wrapper); err == nil && !st.IsDir() {
			return wrapper
		}
	}
	return s.runtimeManagedBinary(runtime, version)
}

func (s *RuntimeService) runtimeManagedBinary(runtime, version string) string {
	command := defaultRuntimeCommand(runtime)
	if command == "" || !isValidRuntimeVersion(runtime, version) {
		return ""
	}
	candidate := filepath.Join(s.runtimeVersionDir(runtime, version), "bin", command)
	if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
		return candidate
	}
	return ""
}

func (s *RuntimeService) managedRuntimeVersionFromBinary(runtime, binary string) string {
	runtime = strings.ToLower(strings.TrimSpace(runtime))
	binary = filepath.Clean(strings.TrimSpace(binary))
	root := filepath.Clean(strings.TrimSpace(s.cfg.Paths.RuntimeRoot))
	if runtime == "" || binary == "" || root == "" {
		return ""
	}
	rel, err := filepath.Rel(root, binary)
	if err != nil || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." {
		return ""
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) < 4 || parts[0] != runtime || parts[2] != "bin" {
		return ""
	}
	version := strings.TrimSpace(parts[1])
	if !isValidRuntimeVersion(runtime, version) {
		return ""
	}
	return version
}

func (s *RuntimeService) importPackageRuntimeBinary(runtime, version, binary string) error {
	return s.importRuntimeBinary(runtime, version, binary, "package")
}

func (s *RuntimeService) importHostRuntimeBinary(runtime, version, binary string) error {
	return s.importRuntimeBinary(runtime, version, binary, "host-import")
}

func (s *RuntimeService) importRuntimeBinary(runtime, version, binary, mode string) error {
	runtime = strings.ToLower(strings.TrimSpace(runtime))
	version = strings.TrimSpace(version)
	binary = strings.TrimSpace(binary)
	mode = strings.TrimSpace(mode)
	if mode == "" {
		mode = "host-import"
	}
	command := defaultRuntimeCommand(runtime)
	if runtime == "" || version == "" || binary == "" || command == "" {
		return nil
	}
	versionDir := s.runtimeVersionDir(runtime, version)
	binDir := filepath.Join(versionDir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return err
	}
	writeWrapper := func(name string) error {
		path := filepath.Join(binDir, name)
		script := fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", binary)
		return utils.WriteFileAtomic(path, []byte(script), 0o755)
	}
	switch runtime {
	case "go":
		if err := writeWrapper("go"); err != nil {
			return err
		}
		if sibling := filepath.Join(filepath.Dir(binary), "gofmt"); sibling != "" {
			if st, err := os.Stat(sibling); err == nil && !st.IsDir() {
				if err := utils.WriteFileAtomic(filepath.Join(binDir, "gofmt"), []byte(fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", sibling)), 0o755); err != nil {
					return err
				}
			}
		}
	case "node":
		if err := writeWrapper("node"); err != nil {
			return err
		}
		_ = writeWrapper("nodejs")
	case "python":
		if err := writeWrapper("python3"); err != nil {
			return err
		}
		_ = writeWrapper("python")
	case "php":
		if err := writeWrapper("php"); err != nil {
			return err
		}
	}
	meta := strings.Join([]string{
		"mode=" + mode,
		"binary=" + binary,
		"runtime=" + runtime,
		"version=" + version,
	}, "\n") + "\n"
	if err := utils.WriteFileAtomic(filepath.Join(versionDir, ".deploycp-origin"), []byte(meta), 0o644); err != nil {
		return err
	}
	return nil
}

func (s *RuntimeService) setSystemDefaultRuntime(runtime, version string) error {
	globalBinDir := "/usr/local/bin"
	versionDir := s.runtimeVersionDir(runtime, version)
	switch runtime {
	case "go":
		if err := s.linkDefaultBinary(globalBinDir, filepath.Join(versionDir, "bin", "go"), "go"); err != nil {
			return err
		}
		_ = s.linkDefaultBinary(globalBinDir, filepath.Join(versionDir, "bin", "gofmt"), "gofmt")
	case "node":
		if err := s.linkDefaultBinary(globalBinDir, filepath.Join(versionDir, "bin", "node"), "node"); err != nil {
			return err
		}
		_ = s.linkDefaultBinary(globalBinDir, filepath.Join(versionDir, "bin", "nodejs"), "nodejs")
		_ = s.linkDefaultBinary(globalBinDir, filepath.Join(versionDir, "bin", "npm"), "npm")
		_ = s.linkDefaultBinary(globalBinDir, filepath.Join(versionDir, "bin", "npx"), "npx")
		_ = s.linkDefaultBinary(globalBinDir, filepath.Join(versionDir, "bin", "pm2"), "pm2")
	case "python":
		if err := s.linkDefaultBinary(globalBinDir, filepath.Join(versionDir, "bin", "python3"), "python3"); err != nil {
			return err
		}
		_ = s.linkDefaultBinary(globalBinDir, filepath.Join(versionDir, "bin", "python"), "python")
		_ = s.linkDefaultBinary(globalBinDir, filepath.Join(versionDir, "bin", "pip3"), "pip3")
		_ = s.linkDefaultBinary(globalBinDir, filepath.Join(versionDir, "bin", "pip"), "pip")
	case "php":
		if err := s.linkDefaultBinary(globalBinDir, filepath.Join(versionDir, "bin", "php"), "php"); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported runtime %s", runtime)
	}
	return nil
}

func (s *RuntimeService) linkDefaultBinary(globalBinDir, source, name string) error {
	source = filepath.Clean(strings.TrimSpace(source))
	name = strings.TrimSpace(name)
	if source == "" || name == "" {
		return fmt.Errorf("invalid default runtime link target")
	}
	st, err := os.Stat(source)
	if err != nil || st.IsDir() {
		return fmt.Errorf("runtime wrapper %s is not prepared; reinstall or repair it first", source)
	}
	if err := os.MkdirAll(globalBinDir, 0o755); err != nil {
		return err
	}
	target := filepath.Join(globalBinDir, name)
	_ = os.Remove(target)
	return os.Symlink(source, target)
}

func parseRuntimeEnvBinary(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "export DEPLOYCP_RUNTIME_BINARY=") {
			continue
		}
		value := strings.TrimPrefix(line, "export DEPLOYCP_RUNTIME_BINARY=")
		value = strings.Trim(value, `"`)
		return strings.TrimSpace(value)
	}
	return ""
}

func (s *RuntimeService) runRuntimeAction(ctx context.Context, action, runtime, version string, timeout time.Duration, auditAction string, actor *uint, ip string) (RuntimeActionResult, error) {
	script, err := s.helperScriptPath()
	if err != nil {
		return RuntimeActionResult{}, err
	}
	res, runErr := s.runner.Run(ctx, system.CommandRequest{
		Binary:      "/bin/bash",
		Args:        []string{script, action, runtime, version, s.cfg.Paths.RuntimeRoot},
		Timeout:     timeout,
		AuditAction: auditAction,
		ActorUserID: actor,
		IP:          ip,
	})
	result := RuntimeActionResult{
		Stdout: strings.TrimSpace(res.Stdout),
		Stderr: strings.TrimSpace(res.Stderr),
	}
	if runErr != nil {
		return result, runErr
	}
	return result, nil
}

func (s *RuntimeService) ensureRuntimeBinDir(runtime, version string) error {
	return os.MkdirAll(filepath.Join(s.runtimeVersionDir(runtime, version), "bin"), 0o755)
}

func (s *RuntimeService) runtimeVersionDir(runtime, version string) string {
	return filepath.Join(s.cfg.Paths.RuntimeRoot, strings.ToLower(strings.TrimSpace(runtime)), strings.TrimSpace(version))
}

func defaultRuntimeCommand(runtime string) string {
	switch runtime {
	case "go":
		return "go"
	case "node":
		return "node"
	case "python":
		return "python3"
	case "php":
		return "php"
	default:
		return ""
	}
}

func detectRuntimeVersion(runtime, binary string) string {
	binary = strings.TrimSpace(binary)
	if binary == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	switch runtime {
	case "go":
		cmd = exec.CommandContext(ctx, binary, "version")
	case "node":
		cmd = exec.CommandContext(ctx, binary, "--version")
	case "python":
		cmd = exec.CommandContext(ctx, binary, "--version")
	case "php":
		cmd = exec.CommandContext(ctx, binary, "-v")
	default:
		return ""
	}
	output, err := cmd.CombinedOutput()
	if err != nil {
		return ""
	}
	text := strings.TrimSpace(string(output))
	switch runtime {
	case "go":
		if m := goVersionOutRe.FindStringSubmatch(text); len(m) == 2 {
			return "go" + m[1]
		}
	case "node":
		if m := nodeVersionOutRe.FindStringSubmatch(text); len(m) == 2 {
			return "node" + m[1]
		}
	case "python":
		if m := pythonVersionOutRe.FindStringSubmatch(text); len(m) == 2 {
			return "python" + m[1]
		}
	case "php":
		if m := phpVersionOutRe.FindStringSubmatch(text); len(m) == 2 {
			return m[1]
		}
	}
	return ""
}

func runtimeVersionMatches(runtime, selected, actual string) bool {
	runtime = strings.ToLower(strings.TrimSpace(runtime))
	selected = strings.TrimSpace(selected)
	actual = strings.TrimSpace(actual)
	if selected == "" || actual == "" {
		return false
	}
	switch runtime {
	case "go", "node", "python", "php":
		return actual == selected || strings.HasPrefix(actual, selected+".")
	default:
		return strings.EqualFold(actual, selected)
	}
}
