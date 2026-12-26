package services

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"deploycp/internal/config"
	"deploycp/internal/hostops"
	"deploycp/internal/jobs"
	"deploycp/internal/models"
	"deploycp/internal/platform"
	"deploycp/internal/repositories"
	"deploycp/internal/utils"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"golang.org/x/crypto/ssh"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	defaultDiskAlertPct       = 85
	defaultSSLExpiryAlertDays = 14
	maxDeployOutputBytes      = 24000
)

type PlatformOpsService struct {
	cfg      *config.Config
	repos    *repositories.Repositories
	adapter  platform.Adapter
	websites *WebsiteService
	apps     *AppService
	audit    *AuditService
}

type PlatformOpsView struct {
	HealthLatest   *models.PlatformHealthCheck
	HealthHistory  []models.PlatformHealthCheck
	Backups        []models.PlatformBackup
	DeployConfig   *models.PlatformDeployConfig
	OpenAlerts     []models.AlertEvent
	RecentAlerts   []models.AlertEvent
	RuntimeCommand string
	DeployCommand  string
}

type PlatformDeployInput struct {
	RepoURL            string
	Branch             string
	WorkDir            string
	DeployCommand      string
	DeployKeyPrivate   string
	GenerateDeployKey  bool
	RestartAfterDeploy bool
}

type PlatformDeployResult struct {
	PlatformID uint
	Status     string
	Output     string
	StartedAt  time.Time
	FinishedAt time.Time
}

func NewPlatformOpsService(cfg *config.Config, repos *repositories.Repositories, adapter platform.Adapter, websites *WebsiteService, apps *AppService, audit *AuditService) *PlatformOpsService {
	return &PlatformOpsService{cfg: cfg, repos: repos, adapter: adapter, websites: websites, apps: apps, audit: audit}
}

func (s *PlatformOpsService) View(ctx context.Context, websiteID uint) PlatformOpsView {
	view := PlatformOpsView{}
	if s == nil || s.repos == nil {
		return view
	}
	view.HealthLatest, _ = s.repos.HealthChecks.LatestByWebsite(websiteID)
	view.HealthHistory, _ = s.repos.HealthChecks.HistoryByWebsite(websiteID, 10)
	view.Backups, _ = s.repos.Backups.ListByWebsite(websiteID)
	view.DeployConfig, _ = s.repos.DeployConfigs.FindByWebsite(websiteID)
	view.OpenAlerts, _ = s.repos.Alerts.ListOpenByWebsite(websiteID)
	view.RecentAlerts, _ = s.repos.Alerts.ListRecentByWebsite(websiteID, 10)
	view.RuntimeCommand = fmt.Sprintf("deploycp runtime restart --platform %d", websiteID)
	view.DeployCommand = fmt.Sprintf("deploycp deploy --platform %d", websiteID)
	if view.DeployConfig != nil && strings.TrimSpace(view.DeployConfig.RepoURL) != "" {
		view.DeployCommand = fmt.Sprintf("deploycp deploy --platform %d --branch %s", websiteID, shellDisplayArg(view.DeployConfig.Branch))
	}
	_ = ctx
	return view
}

func (s *PlatformOpsService) SaveDeployConfig(ctx context.Context, websiteID uint, in PlatformDeployInput, actor *uint, ip string) error {
	site, err := s.website(websiteID)
	if err != nil {
		return err
	}
	in.RepoURL = strings.TrimSpace(in.RepoURL)
	in.Branch = strings.TrimSpace(in.Branch)
	if in.Branch == "" {
		in.Branch = "main"
	}
	if err := validateGitRepoURL(in.RepoURL); err != nil {
		return err
	}
	if err := validateGitRefName(in.Branch); err != nil {
		return err
	}
	workDir, err := s.resolvePlatformWorkDir(site, in.WorkDir)
	if err != nil {
		return err
	}
	cfg := &models.PlatformDeployConfig{
		WebsiteID:          site.ID,
		RepoURL:            in.RepoURL,
		Branch:             in.Branch,
		WorkDir:            workDir,
		DeployCommand:      normalizeDeployCommand(in.DeployCommand),
		RestartAfterDeploy: in.RestartAfterDeploy,
	}
	if existing, err := s.repos.DeployConfigs.FindByWebsite(site.ID); err == nil && existing != nil {
		cfg.ID = existing.ID
		cfg.CreatedAt = existing.CreatedAt
		cfg.DeployKeyPrivateEnc = existing.DeployKeyPrivateEnc
		cfg.DeployKeyPublic = existing.DeployKeyPublic
		cfg.DeployKeyPath = existing.DeployKeyPath
	}
	if s.cfg.App.Separated {
		if in.GenerateDeployKey || in.DeployKeyPrivate != "" {
			key := strings.TrimSpace(in.DeployKeyPrivate)
			if in.GenerateDeployKey {
				key, _, err = generateDeploySSHKey(site.Name)
				if err != nil {
					return err
				}
			}
			if len(key) > 6144 {
				return fmt.Errorf("deploy key too large")
			}
			signer, err := ssh.ParsePrivateKey([]byte(key + "\n"))
			if err != nil {
				return fmt.Errorf("invalid deploy key")
			}
			cfg.DeployKeyPublic = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
			cfg.DeployKeyPrivateEnc, err = utils.EncryptString(s.cfg.Security.StorageKey(), key)
			if err != nil {
				return err
			}
		}
		if _, err := s.managedGit(ctx, "git-check", site, cfg, workDir, in.Branch); err != nil {
			return err
		}
		return s.saveManagedGit(cfg, actor, ip)
	}
	if in.GenerateDeployKey {
		privateKey, publicKey, err := generateDeploySSHKey(site.Name)
		if err != nil {
			return err
		}
		keyPath, pub, enc, err := s.writeDeployKey(site, privateKey, publicKey)
		if err != nil {
			return err
		}
		cfg.DeployKeyPath = keyPath
		cfg.DeployKeyPublic = pub
		cfg.DeployKeyPrivateEnc = enc
	} else if strings.TrimSpace(in.DeployKeyPrivate) != "" {
		keyPath, pub, enc, err := s.writeDeployKey(site, in.DeployKeyPrivate, "")
		if err != nil {
			return err
		}
		cfg.DeployKeyPath = keyPath
		cfg.DeployKeyPublic = pub
		cfg.DeployKeyPrivateEnc = enc
	}
	if err := s.repos.DeployConfigs.Upsert(cfg); err != nil {
		return err
	}
	s.audit.Record(actor, "platform.deploy_config.update", "website", strconv.FormatUint(uint64(site.ID), 10), ip, map[string]any{
		"repo":        in.RepoURL,
		"branch":      in.Branch,
		"work_dir":    workDir,
		"has_key":     cfg.DeployKeyPrivateEnc != "",
		"generated":   in.GenerateDeployKey,
		"restart":     in.RestartAfterDeploy,
		"has_command": strings.TrimSpace(in.DeployCommand) != "",
	})
	_ = ctx
	return nil
}

func (s *PlatformOpsService) CheckHealth(ctx context.Context, websiteID uint, actor *uint, ip string) (*models.PlatformHealthCheck, error) {
	site, err := s.website(websiteID)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	status := "ok"
	messages := []string{}
	serviceStatus := "not_applicable"
	httpStatus := 0
	sslStatus := "not_configured"
	probedHTTP := false

	if app := runtimeFromWebsite(site); app != nil && strings.TrimSpace(app.ServiceName) != "" && s.adapter != nil {
		svcStatus, err := s.adapter.Services().Status(ctx, app.ServiceName)
		if err != nil {
			serviceStatus = "unknown"
			status = worseStatus(status, "warning")
			messages = append(messages, "service status unavailable: "+err.Error())
		} else if svcStatus.Active {
			serviceStatus = "running"
		} else {
			serviceStatus = "stopped"
			status = worseStatus(status, "critical")
			messages = append(messages, "runtime service is stopped")
		}
		if strings.TrimSpace(app.HealthPath) != "" && strings.TrimSpace(app.Host) != "" && app.Port > 0 {
			probedHTTP = true
			code, err := probeRuntime(ctx, app.Host, app.Port, normalizedHealthPath(app.HealthPath))
			httpStatus = code
			if err != nil {
				status = worseStatus(status, "critical")
				messages = append(messages, "runtime health check failed: "+err.Error())
			} else if code < 200 || code >= 400 {
				status = worseStatus(status, "critical")
				messages = append(messages, fmt.Sprintf("runtime health check returned HTTP %d", code))
			}
		}
	}
	if !probedHTTP {
		if domain := primaryDomainForHealth(site); domain != "" {
			probedHTTP = true
			scheme := s.websiteDomainScheme(site, domain)
			code, err := probeHTTP(ctx, scheme+"://"+domain+"/")
			httpStatus = code
			if err != nil {
				status = worseStatus(status, "warning")
				messages = append(messages, "domain health check failed: "+err.Error())
			} else if code < 200 || code >= 500 {
				status = worseStatus(status, "warning")
				messages = append(messages, fmt.Sprintf("domain health check returned HTTP %d", code))
			}
		}
	}

	if cert, days := s.sslExpiry(site); cert != nil {
		switch {
		case cert.NotAfter == nil:
			sslStatus = "unknown"
			status = worseStatus(status, "warning")
			messages = append(messages, "certificate expiry is unknown")
		case days < 0:
			sslStatus = "expired"
			status = worseStatus(status, "critical")
			messages = append(messages, "SSL certificate has expired")
		case days <= defaultSSLExpiryAlertDays:
			sslStatus = "expiring"
			status = worseStatus(status, "warning")
			messages = append(messages, fmt.Sprintf("SSL certificate expires in %d day(s)", days))
		default:
			sslStatus = "valid"
		}
	}

	diskPct, err := diskUsedPct(platformHomeFromWebRoot(site.RootPath))
	if err != nil {
		status = worseStatus(status, "warning")
		messages = append(messages, "disk usage unavailable: "+err.Error())
	} else if diskPct >= defaultDiskAlertPct {
		status = worseStatus(status, "critical")
		messages = append(messages, fmt.Sprintf("disk usage is %.1f%%", diskPct))
	}
	if len(messages) == 0 {
		messages = append(messages, "all checks passed")
	}
	check := &models.PlatformHealthCheck{
		WebsiteID:      site.ID,
		Status:         status,
		ServiceStatus:  serviceStatus,
		HTTPStatusCode: httpStatus,
		SSLStatus:      sslStatus,
		DiskUsedPct:    diskPct,
		Message:        strings.Join(messages, "; "),
		CheckedAt:      now,
	}
	if err := s.repos.HealthChecks.Create(check); err != nil {
		return nil, err
	}
	s.syncAlerts(site.ID, serviceStatus, sslStatus, diskPct, check.Message, now)
	s.audit.Record(actor, "platform.health.check", "website", strconv.FormatUint(uint64(site.ID), 10), ip, map[string]any{"status": status})
	return check, nil
}

func (s *PlatformOpsService) websiteDomainScheme(site *models.Website, domain string) string {
	if s.repos.SSL == nil || site == nil {
		return "http"
	}
	items, err := s.repos.SSL.List()
	if err != nil {
		return "http"
	}
	certs := activeWebsiteCertificates(site, items)
	if certs[strings.ToLower(strings.TrimSpace(domain))] != nil {
		return "https"
	}
	return "http"
}

func (s *PlatformOpsService) Deploy(ctx context.Context, websiteID uint, branchOverride string, actor *uint, ip string) (*PlatformDeployResult, error) {
	return jobs.Value(ctx, "git.deploy", func(ctx context.Context) (*PlatformDeployResult, error) {
		return s.runDeploy(ctx, websiteID, branchOverride, actor, ip)
	})
}

func (s *PlatformOpsService) runDeploy(ctx context.Context, websiteID uint, branchOverride string, actor *uint, ip string) (*PlatformDeployResult, error) {
	jobs.Resource(ctx, websiteID)
	site, err := s.website(websiteID)
	if err != nil {
		return nil, err
	}
	cfg, err := s.repos.DeployConfigs.FindByWebsite(site.ID)
	if err != nil {
		return nil, fmt.Errorf("deploy config is not set for this platform")
	}
	branch := strings.TrimSpace(branchOverride)
	if branch == "" {
		branch = strings.TrimSpace(cfg.Branch)
	}
	if branch == "" {
		branch = "main"
	}
	if err := validateGitRefName(branch); err != nil {
		return nil, err
	}
	if err := validateGitRepoURL(cfg.RepoURL); err != nil {
		return nil, err
	}
	workDir, err := s.resolvePlatformWorkDir(site, cfg.WorkDir)
	if err != nil {
		return nil, err
	}
	started := time.Now()
	output := &strings.Builder{}
	var process *siteProcess
	if s.cfg.App.Separated {
		var result string
		jobs.Stage(ctx, "sync")
		result, err = s.managedGit(ctx, "site-git", site, cfg, workDir, branch)
		output.WriteString(result)
	} else {
		process, err = processForSite(s.cfg, site, workDir)
		if err != nil {
			return nil, err
		}
		err = s.gitSync(ctx, cfg, workDir, branch, output, process)
	}
	if err != nil {
		finished := time.Now()
		msg := trimDeployOutput(output.String() + "\n" + err.Error())
		_ = s.repos.DeployConfigs.UpdateDeployResult(site.ID, "failed", msg, finished)
		return &PlatformDeployResult{PlatformID: site.ID, Status: "failed", Output: msg, StartedAt: started, FinishedAt: finished}, err
	}
	if !s.cfg.App.Separated && strings.TrimSpace(cfg.DeployCommand) != "" {
		if err := process.runDeployCommand(ctx, cfg.DeployCommand, workDir, output); err != nil {
			finished := time.Now()
			msg := trimDeployOutput(output.String() + "\n" + err.Error())
			_ = s.repos.DeployConfigs.UpdateDeployResult(site.ID, "failed", msg, finished)
			return &PlatformDeployResult{PlatformID: site.ID, Status: "failed", Output: msg, StartedAt: started, FinishedAt: finished}, err
		}
	}
	if !s.cfg.App.Separated && cfg.RestartAfterDeploy {
		if err := s.RestartRuntime(ctx, site.ID, actor, ip); err != nil {
			finished := time.Now()
			msg := trimDeployOutput(output.String() + "\nrestart failed: " + err.Error())
			_ = s.repos.DeployConfigs.UpdateDeployResult(site.ID, "failed", msg, finished)
			return &PlatformDeployResult{PlatformID: site.ID, Status: "failed", Output: msg, StartedAt: started, FinishedAt: finished}, err
		}
		output.WriteString("\nruntime restarted\n")
	}
	finished := time.Now()
	msg := trimDeployOutput(output.String())
	if err := s.repos.DeployConfigs.UpdateDeployResult(site.ID, "success", msg, finished); err != nil {
		return nil, err
	}
	s.audit.Record(actor, "platform.deploy", "website", strconv.FormatUint(uint64(site.ID), 10), ip, map[string]any{"branch": branch, "work_dir": workDir})
	return &PlatformDeployResult{PlatformID: site.ID, Status: "success", Output: msg, StartedAt: started, FinishedAt: finished}, nil
}

func (s *PlatformOpsService) RestartRuntime(ctx context.Context, websiteID uint, actor *uint, ip string) error {
	site, err := s.website(websiteID)
	if err != nil {
		return err
	}
	if app := runtimeFromWebsite(site); app != nil && strings.TrimSpace(app.ServiceName) != "" {
		if err := s.adapter.Services().Restart(ctx, app.ServiceName); err != nil {
			return err
		}
		s.audit.Record(actor, "platform.runtime.restart", "website", strconv.FormatUint(uint64(site.ID), 10), ip, map[string]string{"service": app.ServiceName})
		return nil
	}
	if strings.EqualFold(strings.TrimSpace(site.Type), "php") {
		version := phpFPMRuntimeVersion(site.PHPVersion)
		if version == "" {
			return fmt.Errorf("PHP-FPM version is not configured")
		}
		serviceName := "php" + version + "-fpm"
		if s.cfg.App.Separated {
			serviceName = hostops.PHPUnit(version)
		}
		if err := s.adapter.Services().Restart(ctx, serviceName); err != nil {
			return err
		}
		s.audit.Record(actor, "platform.runtime.restart", "website", strconv.FormatUint(uint64(site.ID), 10), ip, map[string]string{"service": serviceName})
		return nil
	}
	return fmt.Errorf("platform does not have a managed runtime service")
}

func (s *PlatformOpsService) RepairPlatform(ctx context.Context, websiteID uint, actor *uint, ip string) error {
	site, err := s.website(websiteID)
	if err != nil {
		return err
	}
	if s.cfg.App.Separated {
		if site.ManagedDomain() == "" {
			return fmt.Errorf("a managed platform is required")
		}
		ref := hostops.SiteRef{ID: site.ID, Domain: site.ManagedDomain()}
		if site.RootPath != ref.Home()+"/htdocs" {
			return fmt.Errorf("unexpected platform root")
		}
		if _, err = hostops.Call(ctx, hostops.Request{Operation: "site-repair", Repair: &ref}, nil); err != nil {
			return err
		}
		s.audit.Record(actor, "platform.repair", "website", strconv.FormatUint(uint64(site.ID), 10), ip, nil)
		return nil
	}
	if s.websites != nil {
		if err := s.websites.RefreshConfig(ctx, site.ID); err != nil {
			return err
		}
	}
	if app := runtimeFromWebsite(site); app != nil && s.apps != nil {
		if err := s.apps.Reconcile(ctx, app.ID, actor, ip); err != nil {
			return err
		}
	}
	s.audit.Record(actor, "platform.repair", "website", strconv.FormatUint(uint64(site.ID), 10), ip, nil)
	return nil
}

func (s *PlatformOpsService) ResolvePlatformID(ref, cwd string) (uint, error) {
	ref = strings.TrimSpace(ref)
	if ref != "" {
		if n, err := strconv.ParseUint(ref, 10, 64); err == nil && n > 0 {
			return uint(n), nil
		}
		items, err := s.repos.Websites.List()
		if err != nil {
			return 0, err
		}
		for _, item := range items {
			if strings.EqualFold(strings.TrimSpace(item.Name), ref) {
				return item.ID, nil
			}
			for _, domain := range item.Domains {
				if strings.EqualFold(strings.TrimSpace(domain.Domain), ref) {
					return item.ID, nil
				}
			}
		}
		return 0, fmt.Errorf("platform %q not found", ref)
	}
	if cwd == "" {
		if wd, err := os.Getwd(); err == nil {
			cwd = wd
		}
	}
	cwdAbs, _ := filepath.Abs(cwd)
	items, err := s.repos.Websites.List()
	if err != nil {
		return 0, err
	}
	for _, item := range items {
		root := platformHomeFromWebRoot(item.RootPath)
		rootAbs, _ := filepath.Abs(root)
		if cwdAbs == rootAbs || strings.HasPrefix(cwdAbs, rootAbs+string(filepath.Separator)) {
			return item.ID, nil
		}
	}
	return 0, fmt.Errorf("platform not resolved; pass --platform <id|domain>")
}

func (s *PlatformOpsService) website(id uint) (*models.Website, error) {
	if s == nil || s.repos == nil || s.repos.Websites == nil {
		return nil, fmt.Errorf("platform repository unavailable")
	}
	return s.repos.Websites.Find(id)
}

func (s *PlatformOpsService) resolvePlatformWorkDir(site *models.Website, raw string) (string, error) {
	home := platformHomeFromWebRoot(site.RootPath)
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = site.RootPath
	}
	if !filepath.IsAbs(raw) {
		raw = filepath.Join(home, raw)
	}
	clean := filepath.Clean(raw)
	if !pathWithin(clean, home) {
		return "", fmt.Errorf("deploy workdir must be inside platform home")
	}
	return clean, nil
}

func (s *PlatformOpsService) writeDeployKey(site *models.Website, privateKey, publicKey string) (string, string, string, error) {
	privateKey = strings.TrimSpace(privateKey)
	if privateKey == "" {
		return "", "", "", fmt.Errorf("private key is empty")
	}
	keyHash := sha256.Sum256([]byte(privateKey))
	var keyPath string
	if s.cfg.Security.SiteRunAsOwner {
		// The encrypted database entry is sufficient for site-owned Git.
		if strings.TrimSpace(publicKey) == "" {
			if signer, err := ssh.ParsePrivateKey([]byte(privateKey + "\n")); err == nil {
				publicKey = string(ssh.MarshalAuthorizedKey(signer.PublicKey()))
			}
		}
	} else {
		keyDir := filepath.Join(platformHomeFromWebRoot(site.RootPath), ".deploycp", "deploy")
		if err := os.MkdirAll(keyDir, 0o700); err != nil {
			return "", "", "", err
		}
		keyPath = filepath.Join(keyDir, "id_deploy")
		if err := utils.WriteFileAtomic(keyPath, []byte(privateKey+"\n"), 0o600); err != nil {
			return "", "", "", err
		}
	}
	pub := strings.TrimSpace(publicKey)
	if pub == "" && keyPath != "" {
		pub = strings.TrimSpace(s.sshKeygenPublic(keyPath))
	}
	enc, err := utils.EncryptString(s.cfg.Security.StorageKey(), privateKey)
	if err != nil {
		return "", "", "", err
	}
	if pub == "" {
		pub = "sha256:" + hex.EncodeToString(keyHash[:])[:24]
	}
	return keyPath, pub, enc, nil
}

func generateDeploySSHKey(label string) (string, string, error) {
	pubKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	comment := "deploycp"
	label = strings.TrimSpace(label)
	if label != "" {
		comment += "-" + label
	}
	privateBlock, err := ssh.MarshalPrivateKey(privateKey, comment)
	if err != nil {
		return "", "", err
	}
	sshPub, err := ssh.NewPublicKey(pubKey)
	if err != nil {
		return "", "", err
	}
	privatePEM := strings.TrimSpace(string(pem.EncodeToMemory(privateBlock)))
	publicAuthorizedKey := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))
	return privatePEM, publicAuthorizedKey, nil
}

func (s *PlatformOpsService) sshKeygenPublic(keyPath string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh-keygen", "-y", "-f", keyPath)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return string(out)
}

func (s *PlatformOpsService) gitSync(ctx context.Context, cfg *models.PlatformDeployConfig, workDir, branch string, output *strings.Builder, process *siteProcess) error {
	if err := process.mkdir(ctx, workDir); err != nil {
		return err
	}
	gitDir := filepath.Join(workDir, ".git")
	if _, err := os.Stat(gitDir); err != nil {
		entries, readErr := os.ReadDir(workDir)
		if readErr != nil {
			return readErr
		}
		nonHidden := 0
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			nonHidden++
		}
		if nonHidden > 0 {
			return fmt.Errorf("deploy workdir is not a git repository and is not empty: %s", workDir)
		}
		if err := s.runGit(ctx, cfg, workDir, output, process, "clone", "--branch", branch, "--single-branch", cfg.RepoURL, "."); err != nil {
			return err
		}
		return nil
	}
	if err := s.runGit(ctx, cfg, workDir, output, process, "remote", "set-url", "origin", cfg.RepoURL); err != nil {
		return err
	}
	if err := s.runGit(ctx, cfg, workDir, output, process, "fetch", "--prune", "origin", branch); err != nil {
		return err
	}
	if err := s.runGit(ctx, cfg, workDir, output, process, "checkout", "-B", branch, "origin/"+branch); err != nil {
		return err
	}
	return s.runGit(ctx, cfg, workDir, output, process, "reset", "--hard", "origin/"+branch)
}

func (s *PlatformOpsService) runGit(ctx context.Context, cfg *models.PlatformDeployConfig, workDir string, output *strings.Builder, process *siteProcess, args ...string) error {
	key := cfg.DeployKeyPath
	if process != nil {
		key = ""
		// The site account sees only its own key, only for remote operations.
		// Never follow a key path supplied by a tenant as root.
		if args[0] == "fetch" || args[0] == "clone" {
			if cfg.DeployKeyPrivateEnc != "" {
				private, err := utils.DecryptString(s.cfg.Security.StorageKey(), cfg.DeployKeyPrivateEnc)
				if err != nil {
					return fmt.Errorf("read site deploy key: %w", err)
				}
				key, err = process.temporaryKey(private)
				if err != nil {
					return err
				}
				defer os.Remove(key)
			} else if cfg.DeployKeyPath != "" {
				return errors.New("re-save the deploy key before deploying as site owner")
			}
		}
	}
	cmd := process.command(ctx, workDir, nil, "git", gitCommandArgs(workDir, args...)...)
	if key != "" {
		cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND=ssh -i '"+strings.ReplaceAll(key, "'", "'\\''")+"' -o IdentitiesOnly=yes -o StrictHostKeyChecking=accept-new")
	}
	out, err := cmd.CombinedOutput()
	output.WriteString("$ git " + strings.Join(args, " ") + "\n")
	output.Write(out)
	if err != nil {
		return fmt.Errorf("git %s failed: %w", args[0], err)
	}
	return nil
}

func gitCommandArgs(workDir string, args ...string) []string {
	workDir = filepath.Clean(strings.TrimSpace(workDir))
	if workDir == "" || workDir == "." {
		return args
	}
	out := []string{"-c", "safe.directory=" + workDir}
	return append(out, args...)
}

func (p *siteProcess) runDeployCommand(ctx context.Context, command, workDir string, output *strings.Builder) error {
	if runtime.GOOS == "windows" {
		return fmt.Errorf("deploy command execution is not supported on windows")
	}
	command = normalizeDeployCommand(command)
	if command == "" {
		return nil
	}
	flag := "-lc"
	if p != nil {
		flag = "-c"
	}
	cmd := p.command(ctx, workDir, nil, "/bin/bash", flag, command)
	out, err := cmd.CombinedOutput()
	output.WriteString("$ " + command + "\n")
	output.Write(out)
	if err != nil {
		return fmt.Errorf("deploy command failed: %w", err)
	}
	return nil
}

func normalizeDeployCommand(command string) string {
	command = strings.ReplaceAll(command, "\r\n", "\n")
	command = strings.ReplaceAll(command, "\r", "\n")
	return strings.TrimSpace(command)
}

func (s *PlatformOpsService) sslExpiry(site *models.Website) (*models.SSLCertificate, int) {
	if s.repos.SSL == nil || site == nil {
		return nil, 0
	}
	items, err := s.repos.SSL.List()
	if err != nil {
		return nil, 0
	}
	domains := map[string]struct{}{}
	for _, d := range site.Domains {
		domains[strings.ToLower(strings.TrimSpace(d.Domain))] = struct{}{}
	}
	for i := range items {
		if _, ok := domains[strings.ToLower(strings.TrimSpace(items[i].Domain))]; !ok {
			continue
		}
		if items[i].NotAfter == nil {
			return &items[i], 0
		}
		return &items[i], int(time.Until(*items[i].NotAfter).Hours() / 24)
	}
	return nil, 0
}

func (s *PlatformOpsService) syncAlerts(websiteID uint, serviceStatus, sslStatus string, diskPct float64, summary string, at time.Time) {
	check := func(active bool, typ, severity, message string) {
		if active {
			item, isNew, err := s.repos.Alerts.OpenOrUpdate(websiteID, typ, severity, message, at)
			if err == nil && isNew {
				s.sendAlertWebhook(item)
			}
			return
		}
		_ = s.repos.Alerts.Resolve(websiteID, typ, at)
	}
	check(serviceStatus == "stopped", "service_down", "critical", "Runtime service is stopped. "+summary)
	check(sslStatus == "expired" || sslStatus == "expiring", "ssl_expiring", "warning", "SSL certificate needs attention. "+summary)
	check(diskPct >= defaultDiskAlertPct, "disk_high", "critical", fmt.Sprintf("Platform disk usage is %.1f%%.", diskPct))
}

func (s *PlatformOpsService) sendAlertWebhook(item *models.AlertEvent) {
	if s == nil || s.cfg == nil || strings.TrimSpace(s.cfg.Integrations.AlertWebhookURL) == "" || item == nil {
		return
	}
	body, _ := json.Marshal(map[string]any{
		"website_id": item.WebsiteID,
		"type":       item.Type,
		"severity":   item.Severity,
		"message":    item.Message,
		"opened_at":  item.OpenedAt,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.Integrations.AlertWebhookURL, strings.NewReader(string(body)))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if req.URL.Scheme != "https" || req.URL.User != nil {
		return
	}
	resp, err := externalClient.Do(req)
	if err == nil && resp != nil {
		_ = resp.Body.Close()
	}
}

func validateGitRepoURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if strings.HasPrefix(raw, "git@") {
		if strings.ContainsAny(raw, "\x00\r\n") || !strings.Contains(raw, ":") {
			return fmt.Errorf("invalid SSH git URL")
		}
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid git repository URL")
	}
	switch u.Scheme {
	case "https", "ssh":
		return nil
	default:
		return fmt.Errorf("git repository URL must use https or ssh")
	}
}

func validateGitRefName(ref string) error {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return fmt.Errorf("branch is required")
	}
	if strings.HasPrefix(ref, "-") || strings.Contains(ref, "..") || strings.ContainsAny(ref, " ~^:?*[\\;&|$`<>(){}\x00\r\n") {
		return fmt.Errorf("invalid branch name")
	}
	return nil
}

func probeHTTP(ctx context.Context, target string) (int, error) {
	return checkHTTP(ctx, externalClient, target)
}
func checkHTTP(ctx context.Context, client *http.Client, target string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	return resp.StatusCode, nil
}

func normalizedHealthPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return "/"
	}
	if !strings.HasPrefix(path, "/") {
		return "/" + path
	}
	return path
}

func primaryDomainForHealth(site *models.Website) string {
	if site == nil {
		return ""
	}
	for _, domain := range site.Domains {
		name := strings.TrimSpace(domain.Domain)
		if domain.Primary && name != "" && !strings.Contains(name, "*") {
			return name
		}
	}
	for _, domain := range site.Domains {
		name := strings.TrimSpace(domain.Domain)
		if name != "" && !strings.Contains(name, "*") {
			return name
		}
	}
	return ""
}

func diskUsedPct(path string) (float64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, err
	}
	total := float64(stat.Blocks) * float64(stat.Bsize)
	available := float64(stat.Bavail) * float64(stat.Bsize)
	if total <= 0 {
		return 0, nil
	}
	return (total - available) / total * 100, nil
}

func pathWithin(path, root string) bool {
	path = filepath.Clean(path)
	root = filepath.Clean(root)
	if abs, err := filepath.Abs(path); err == nil {
		path = filepath.Clean(abs)
	}
	if abs, err := filepath.Abs(root); err == nil {
		root = filepath.Clean(abs)
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		resolvedRoot := filepath.Clean(resolved)
		if rel, relErr := filepath.Rel(root, path); relErr == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			path = filepath.Join(resolvedRoot, rel)
		}
		root = resolvedRoot
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = filepath.Clean(resolved)
	}
	return path == root || strings.HasPrefix(path, root+string(filepath.Separator))
}

func sanitizeName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	replacer := strings.NewReplacer("/", "-", "\\", "-", " ", "-", ":", "-", "\x00", "")
	name = replacer.Replace(name)
	if name == "" {
		return "platform"
	}
	return name
}

func shellDisplayArg(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "main"
	}
	if strings.ContainsAny(value, " \t'\"") {
		return strconv.Quote(value)
	}
	return value
}

func trimDeployOutput(out string) string {
	out = strings.TrimSpace(out)
	if len(out) <= maxDeployOutputBytes {
		return out
	}
	return out[len(out)-maxDeployOutputBytes:]
}

func worseStatus(current, next string) string {
	rank := map[string]int{"ok": 0, "warning": 1, "critical": 2}
	if rank[next] > rank[current] {
		return next
	}
	return current
}

func (s *PlatformOpsService) managedGit(ctx context.Context, op string, site *models.Website, cfg *models.PlatformDeployConfig, dir, branch string) (string, error) {
	if site.ManagedDomain() == "" || cfg.DeployKeyPath != "" || cfg.DeployCommand != "" || dir != site.RootPath {
		return "", fmt.Errorf("use a managed site with its default work directory, HTTPS or SSH repository and no deploy hooks")
	}
	ref := hostops.SiteRef{ID: site.ID, Domain: site.ManagedDomain()}
	if dir != ref.Home()+"/htdocs" {
		return "", fmt.Errorf("unsupported checkout directory")
	}
	req := &hostops.Git{SiteRef: ref, Remote: cfg.RepoURL, Branch: branch, Restart: cfg.RestartAfterDeploy}
	if !strings.HasPrefix(cfg.RepoURL, "https://") && cfg.DeployKeyPrivateEnc != "" {
		key, err := utils.DecryptString(s.cfg.Security.StorageKey(), cfg.DeployKeyPrivateEnc)
		if err != nil {
			return "", fmt.Errorf("cannot open deploy key")
		}
		req.Key = key
	}
	result, err := hostops.Call(ctx, hostops.Request{Operation: op, Git: req}, nil)
	if err != nil {
		return "", fmt.Errorf("Git operation refused. Check the managed platform, remote, SSH host key, branch, clean working tree and optional linked runtime")
	}
	return result, nil
}

func (s *PlatformOpsService) saveManagedGit(cfg *models.PlatformDeployConfig, actor *uint, ip string) error {
	if err := s.repos.DeployConfigs.SaveManaged(cfg); err != nil {
		return err
	}
	s.audit.Record(actor, "platform.deploy_config.update", "website", fmt.Sprint(cfg.WebsiteID), ip, map[string]string{"repo": cfg.RepoURL, "branch": cfg.Branch})
	return nil
}
