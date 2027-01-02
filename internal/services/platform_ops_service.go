package services

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"deploycp/internal/config"
	"deploycp/internal/containers"
	"deploycp/internal/feedback"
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
	"gorm.io/gorm"
	"io"
	"math"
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
	Unavailable    bool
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
	RepoURL                  string
	Branch                   string
	WorkDir                  string
	BuildPreset, BuildSubdir string
	DeployCommand            string
	DeployKeyPrivate         string
	GenerateDeployKey        bool
	RestartAfterDeploy       bool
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
	var health, backups, deploy, alerts, recent error
	view.HealthHistory, health = s.repos.HealthChecks.HistoryByWebsite(websiteID, 10)
	if len(view.HealthHistory) > 0 {
		view.HealthLatest = &view.HealthHistory[0]
	}
	view.Backups, backups = s.repos.Backups.ListByWebsite(websiteID)
	view.DeployConfig, deploy = s.repos.DeployConfigs.FindByWebsite(websiteID)
	view.OpenAlerts, alerts = s.repos.Alerts.ListOpenByWebsite(websiteID)
	view.RecentAlerts, recent = s.repos.Alerts.ListRecentByWebsite(websiteID, 10)
	view.Unavailable = health != nil || backups != nil || alerts != nil || recent != nil || (deploy != nil && !errors.Is(deploy, gorm.ErrRecordNotFound))
	view.RuntimeCommand = fmt.Sprintf("deploycp runtime restart --platform %d", websiteID)
	view.DeployCommand = fmt.Sprintf("deploycp deploy --platform %d", websiteID)
	if view.DeployConfig != nil && strings.TrimSpace(view.DeployConfig.RepoURL) != "" {
		view.DeployCommand = fmt.Sprintf("deploycp deploy --platform %d --branch %s", websiteID, shellDisplayArg(view.DeployConfig.Branch))
	}
	_ = ctx
	return view
}

// Key rotation is independent of repository, build and restart settings.
func (s *PlatformOpsService) ChangeDeployKey(id uint, action, raw, expected string, actor *uint, ip string) error {
	site, err := s.website(id)
	if err != nil {
		return err
	}
	switch action {
	case "generate":
		if strings.TrimSpace(raw) != "" {
			return fmt.Errorf("clear the private key field before generating a key")
		}
		raw, _, err = generateDeploySSHKey(site.Name)
		if err != nil {
			return err
		}
	case "import":
	default:
		return fmt.Errorf("select generate or import")
	}
	raw = strings.TrimSpace(raw)
	if len(raw) == 0 || len(raw) > 6144 {
		return fmt.Errorf("enter a private key up to 6144 bytes")
	}
	signer, err := ssh.ParsePrivateKey([]byte(raw + "\n"))
	if err != nil {
		return fmt.Errorf("invalid deploy key")
	}
	pub := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	enc, err := utils.EncryptString(s.cfg.Security.StorageKey(), raw)
	if err != nil {
		return err
	}
	if err = s.repos.DeployConfigs.ReplaceKey(id, expected, pub, enc); err != nil {
		return err
	}
	s.audit.Record(actor, "deploy.key.update", "website", fmt.Sprint(id), ip, nil)
	return nil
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
		if (in.GenerateDeployKey || in.DeployKeyPrivate != "") && existing.DeployKeyPrivateEnc != "" {
			return fmt.Errorf("replace the existing key from Deploy Key")
		}
		cfg.DeployKeyPrivateEnc = existing.DeployKeyPrivateEnc
		cfg.DeployKeyPublic = existing.DeployKeyPublic
		cfg.DeployKeyPath = existing.DeployKeyPath
	}
	if s.cfg.App.Separated {
		cfg.BuildPreset = in.BuildPreset
		cfg.BuildSubdir = in.BuildSubdir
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
	return s.checkHealth(ctx, websiteID, actor, ip, externalClient, diskUsedPct)
}

func (s *PlatformOpsService) checkHealth(ctx context.Context, websiteID uint, actor *uint, ip string, client *http.Client, diskUsage func(string) (float64, error)) (*models.PlatformHealthCheck, error) {
	site, err := s.website(websiteID)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	status := "ok"
	messages := []string{}
	serviceStatus := "not_applicable"
	httpStatus := 0
	var certs []models.SSLCertificate
	var certErr error
	if s.repos.SSL != nil {
		certs, certErr = s.repos.SSL.List()
	} else {
		certErr = errors.New("certificate repository unavailable")
	}
	active := activeWebsiteCertificates(site, certs)
	sslStatus, tlsMessage := certificateHealth(active, certErr, now)
	if tlsMessage != "" {
		messages = append(messages, tlsMessage)
		status = "warning"
		if sslStatus == "expired" {
			status = "critical"
		}
	}
	var httpErr error
	runtimeProbe := false

	if app := runtimeFromWebsite(site); app != nil && strings.TrimSpace(app.ServiceName) != "" && s.adapter != nil {
		svcStatus, err := s.adapter.Services().Status(ctx, app.ServiceName)
		stopped := svcStatus.ActiveState == "failed" || svcStatus.ActiveState == "inactive"
		if err != nil || (s.cfg.App.Separated && !svcStatus.Active && !stopped) {
			serviceStatus = "unknown"
			status = worseStatus(status, "warning")
			messages = append(messages, "runtime service status unavailable")
		} else if svcStatus.Active {
			serviceStatus = "running"
		} else {
			serviceStatus = "stopped"
			status = worseStatus(status, "critical")
			messages = append(messages, "runtime service is stopped")
		}
		if strings.TrimSpace(app.HealthPath) != "" && strings.TrimSpace(app.Host) != "" && app.Port > 0 {
			runtimeProbe = true
			httpStatus, httpErr = probeRuntime(ctx, app.Host, app.Port, normalizedHealthPath(app.HealthPath))
		}
	}
	if site.Type == "docker" {
		summary, e := s.websites.Docker(ctx, site, containers.Request{ID: site.ID, Action: "check"}, nil, "")
		serviceStatus = strings.ToLower(summary.Status)
		if e != nil {
			serviceStatus = "unknown"
		}
		if serviceStatus != "healthy" && serviceStatus != "running" {
			level := "warning"
			if serviceStatus == "unhealthy" {
				level = "critical"
			}
			status = worseStatus(status, level)
			messages = append(messages, "Docker "+serviceStatus)
		}
	}
	httpState := "unknown"
	if !runtimeProbe {
		domain := primaryDomainForHealth(site)
		switch {
		case domain == "":
			httpErr = errors.New("no domain configured")
		case certErr != nil:
			httpErr = errors.New("cannot verify the domain scheme")
		default:
			scheme := "http"
			if active[strings.ToLower(domain)] != nil {
				scheme = "https"
			}
			httpStatus, httpErr = checkHTTP(ctx, client, scheme+"://"+domain+"/")
		}
	}
	switch {
	case httpErr != nil:
		status = worseStatus(status, "warning")
		if runtimeProbe {
			status = "critical"
		}
		messages = append(messages, "HTTP check unavailable: "+httpErr.Error())
	case !runtimeProbe && (httpStatus == http.StatusUnauthorized || httpStatus == http.StatusForbidden):
		status = worseStatus(status, "warning")
		messages = append(messages, fmt.Sprintf("HTTP %d: access restricted, application health unverified", httpStatus))
	case httpStatus >= 300 && httpStatus < 400:
		messages = append(messages, fmt.Sprintf("HTTP %d: redirect destination was not checked", httpStatus))
	case httpStatus < 200 || httpStatus >= 400:
		httpState = "failed"
		status = "critical"
		messages = append(messages, fmt.Sprintf("HTTP health check returned %d", httpStatus))
	default:
		httpState = "ok"
	}

	diskPct, err := diskUsage(platformHomeFromWebRoot(site.RootPath))
	if err != nil {
		status = worseStatus(status, "warning")
		diskPct = -1 // Distinguish an unavailable measurement from an empty filesystem.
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
	s.syncAlerts(check, httpState)
	s.audit.Record(actor, "platform.health.check", "website", strconv.FormatUint(uint64(site.ID), 10), ip, map[string]any{"status": status})
	return check, nil
}

func certificateHealth(active map[string]*models.SSLCertificate, lookupErr error, now time.Time) (string, string) {
	if lookupErr != nil {
		return "unknown", "certificate status unavailable"
	}
	var earliest *time.Time
	unknown := false
	for _, cert := range active {
		if cert.NotAfter == nil {
			unknown = true
		} else if earliest == nil || cert.NotAfter.Before(*earliest) {
			earliest = cert.NotAfter
		}
	}
	switch {
	case earliest != nil && !earliest.After(now):
		return "expired", "SSL certificate has expired"
	case earliest != nil && earliest.Sub(now) <= defaultSSLExpiryAlertDays*24*time.Hour:
		days := int(math.Ceil(earliest.Sub(now).Hours() / 24))
		if days == 1 {
			return "expiring", "SSL certificate expires within 24 hours"
		}
		return "expiring", fmt.Sprintf("SSL certificate expires within %d days", days)
	case unknown:
		return "unknown", "certificate expiry is unknown"
	case earliest == nil:
		return "not_configured", ""
	default:
		return "valid", ""
	}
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
		if _, err = hostops.Call(ctx, hostops.Request{Operation: "site-repair-files", Repair: &ref}, nil); err != nil {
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

// Only a confirmed recovery can close an alert. Missing measurements leave it open.
func (s *PlatformOpsService) syncAlerts(h *models.PlatformHealthCheck, httpState string) {
	update := func(failed bool, typ, severity, message string) {
		if !failed {
			_ = s.repos.Alerts.Resolve(h.WebsiteID, typ, h.CheckedAt)
			return
		}
		item, isNew, err := s.repos.Alerts.OpenOrUpdate(h.WebsiteID, typ, severity, message, h.CheckedAt)
		if err == nil && isNew {
			s.sendAlertWebhook(item)
		}
	}
	if h.ServiceStatus == "stopped" || h.ServiceStatus == "running" {
		update(h.ServiceStatus == "stopped", "service_down", "critical", "Runtime service is stopped.")
	}
	if h.SSLStatus == "expired" || h.SSLStatus == "expiring" || h.SSLStatus == "valid" {
		update(h.SSLStatus != "valid", "ssl_expiring", "warning", "SSL certificate is "+h.SSLStatus+".")
	}
	if h.DiskUsedPct >= 0 {
		update(h.DiskUsedPct >= defaultDiskAlertPct, "disk_high", "critical", fmt.Sprintf("Platform disk usage is %.1f%%.", h.DiskUsedPct))
	}
	if httpState == "ok" || httpState == "failed" {
		update(httpState == "failed", "http_failure", "critical", fmt.Sprintf("HTTP health check returned %d.", h.HTTPStatusCode))
	}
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
		return 0, errors.New("filesystem size is unknown")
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
	req.BuildPreset = cfg.BuildPreset
	req.BuildSubdir = cfg.BuildSubdir
	if !req.ValidBuild(site.ShellRuntime) {
		return "", fmt.Errorf("choose a build for the selected runtime and an optional relative subfolder inside htdocs")
	}
	if op == "site-git" && req.Restart {
		if site.ServiceName != appSystemdServiceName(ref.Domain) {
			return "", fmt.Errorf("attach a service or clear Restart runtime after deploy")
		}
		status, err := s.adapter.Services().Status(ctx, site.ServiceName)
		if err != nil || !status.Active {
			return "", fmt.Errorf("start the service or clear Restart runtime after deploy")
		}
	}
	if !strings.HasPrefix(cfg.RepoURL, "https://") && cfg.DeployKeyPrivateEnc != "" {
		key, err := utils.DecryptString(s.cfg.Security.StorageKey(), cfg.DeployKeyPrivateEnc)
		if err != nil {
			return "", fmt.Errorf("cannot open deploy key")
		}
		req.Key = key
	}
	result, err := hostops.Call(ctx, hostops.Request{Operation: op, Git: req}, nil)
	if err != nil {
		switch result {
		case "toolchain":
			return "", fmt.Errorf("check that the selected build runtime and its tools are installed")
		case "stopped":
			return "", fmt.Errorf("start the linked service or disable restart after deployment")
		case "busy":
			return "", fmt.Errorf("another deployment is running for this site")
		case "checkout":
			return "", fmt.Errorf("checkout failed. Check repository access, branch, SSH host key and the working tree")
		case "build":
			return "", fmt.Errorf("preset %s failed before publication. Check the build folder, dependencies and scripts", req.BuildPreset)
		case "publish":
			return "", fmt.Errorf("could not confirm publication. Inspect the site files before retrying")
		case "dependencies":
			return "", fmt.Errorf("runtime setup failed. Check the dependency files and verify the previous checkout")
		case "restart":
			return "", fmt.Errorf("runtime did not start or listen on its assigned port. Review the service journal and verify the previous checkout")
		}
		return "", feedback.Failure("GIT_DEPLOY", "Git operation refused.", "Check the managed platform, remote, SSH host key, branch, clean working tree, build prerequisites and optional linked runtime")
	}
	return result, nil
}

func (s *PlatformOpsService) saveManagedGit(cfg *models.PlatformDeployConfig, actor *uint, ip string) error {
	if err := s.repos.DeployConfigs.SaveManaged(cfg); err != nil {
		return err
	}
	s.audit.Record(actor, "platform.deploy_config.update", "website", fmt.Sprint(cfg.WebsiteID), ip, map[string]string{"repo": cfg.RepoURL, "branch": cfg.Branch, "build": cfg.BuildPreset, "subdir": cfg.BuildSubdir})
	return nil
}
