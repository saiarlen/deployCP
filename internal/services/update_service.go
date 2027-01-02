package services

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"deploycp/internal/config"
	"deploycp/internal/hostops"
	rc "deploycp/internal/releasechannel"
	"deploycp/internal/repositories"
	"deploycp/internal/utils"
)

const (
	updateInstalledVersionKey = "deploycp_update_installed_version"
	updateLatestVersionKey    = "deploycp_update_latest_version"
	updateLatestURLKey        = "deploycp_update_latest_url"
	updateCheckedAtKey        = "deploycp_update_checked_at"
	updateAvailableKey        = "deploycp_update_available"
)

type UpdateService struct {
	cfg       *config.Config
	settings  *repositories.SettingRepository
	audit     *AuditService
	checkMu   sync.Mutex
	installMu sync.Mutex
}

type UpdateView struct {
	CurrentVersion  string `json:"current_version"`
	DisplayVersion  string `json:"display_version"`
	LatestVersion   string `json:"latest_version"`
	LatestURL       string `json:"latest_url"`
	UpdateAvailable bool   `json:"update_available"`
	IsDev           bool   `json:"is_dev"`
	LastCheckedAt   string `json:"last_checked_at"`
	CheckEnabled    bool   `json:"check_enabled"`
	State           string `json:"state"`
	QueueExpired    bool   `json:"queue_expired"`
	Message         string `json:"message"`
	TargetVersion   string `json:"target_version"`
	StartedAt       string `json:"started_at"`
	FinishedAt      string `json:"finished_at"`
	LogPath         string `json:"log_path"`
	Log             string `json:"log"`
	HasLog          bool   `json:"has_log"`
	UnitName        string `json:"unit_name"`
	Phase           string `json:"phase"`
	Progress        int    `json:"progress"`
}

type githubRelease struct {
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
}

type updateJobState struct {
	State         string
	Message       string
	Current       string
	Target        string
	StartedAt     string
	FinishedAt    string
	LogPath       string
	UnitName      string
	LatestVersion string
}

func NewUpdateService(cfg *config.Config, settings *repositories.SettingRepository, audit *AuditService) *UpdateService {
	return &UpdateService{cfg: cfg, settings: settings, audit: audit}
}

func (s *UpdateService) Start() {
	s.syncInstalledVersion()
}

func (s *UpdateService) CheckEnabled() bool {
	return !s.isDevVersion() && (s.cfg.App.Separated || strings.TrimSpace(s.cfg.App.ReleaseRepo) != "")
}

func (s *UpdateService) CurrentVersion() string {
	return strings.TrimSpace(s.cfg.App.Version)
}

func (s *UpdateService) DisplayVersion() string {
	if s.isDevVersion() {
		return "dev"
	}
	if v := s.CurrentVersion(); v != "" {
		return v
	}
	return "dev"
}

func (s *UpdateService) FooterView() UpdateView {
	return s.readView(false)
}

func (s *UpdateService) FullView() UpdateView {
	return s.readView(true)
}

// Only the root worker can persist a change. It verifies the signed bytes
// again under the same lock used by the command-line updater.
func refreshChannel(ctx context.Context, client *http.Client) (rc.Policy, error) {
	current, err := rc.Current()
	if err != nil {
		return rc.Policy{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, current.URL(), nil)
	if err != nil {
		return rc.Policy{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return rc.Policy{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return rc.Policy{}, fmt.Errorf("release channel download: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, rc.MaxSize+1))
	if err != nil {
		return rc.Policy{}, err
	}
	next, err := rc.Candidate(data)
	if err != nil {
		return rc.Policy{}, err
	}
	if next != current {
		req := hostops.Request{Operation: "panel-channel", Update: &hostops.Release{Channel: data}}
		if _, err = hostops.Call(ctx, req, nil); err != nil {
			return rc.Policy{}, fmt.Errorf("saving release channel: %w", err)
		}
	}
	return next, nil
}

func (s *UpdateService) CheckNow(ctx context.Context) error {
	if !s.CheckEnabled() {
		return nil
	}
	s.checkMu.Lock()
	defer s.checkMu.Unlock()

	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) >= 8 {
			return fmt.Errorf("unsafe release redirect")
		}
		return nil
	}}
	repo := s.cfg.App.ReleaseRepo
	var policy rc.Policy
	if s.cfg.App.Separated {
		var err error
		policy, err = refreshChannel(ctx, client)
		if err != nil {
			return err
		}
		repo = policy.Repository
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", repo), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "deploycp/"+s.DisplayVersion())

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("github latest release check failed: %s %s", resp.Status, strings.TrimSpace(string(body)))
	}
	var release githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&release); err != nil {
		return err
	}
	latest := strings.TrimSpace(release.TagName)
	current := strings.TrimSpace(s.CurrentVersion())
	available := rc.Newer(latest, current)
	if !rc.Stable(latest) {
		return fmt.Errorf("the release response did not include a valid stable version")
	}
	if s.cfg.App.Separated {
		if rc.Newer(policy.Minimum, latest) {
			return fmt.Errorf("release below the signed minimum")
		}
		release.HTMLURL = "https://github.com/" + repo + "/releases/tag/" + latest
	}

	if err := s.settings.SaveReleaseCheck(map[string]string{
		updateInstalledVersionKey: current,
		updateLatestVersionKey:    latest,
		updateLatestURLKey:        strings.TrimSpace(release.HTMLURL),
		updateCheckedAtKey:        time.Now().UTC().Format(time.RFC3339),
		updateAvailableKey:        boolString(available),
	}); err != nil {
		return fmt.Errorf("could not save the release check. Check panel storage and retry")
	}
	return nil
}

func (s *UpdateService) StartInstall(actor *uint, ip, expected string) error {
	s.installMu.Lock()
	defer s.installMu.Unlock()

	if !s.CheckEnabled() {
		return fmt.Errorf("updates are unavailable in development mode")
	}
	view := s.FullView()
	job := s.readJobState()
	if updateIsActive(job.State) && !isStaleQueuedUpdate(job, time.Now().UTC()) {
		return fmt.Errorf("an update is already running")
	}
	target := strings.TrimSpace(view.LatestVersion)
	if target == "" {
		if err := s.CheckNow(context.Background()); err != nil {
			return err
		}
		view = s.FullView()
		target = strings.TrimSpace(view.LatestVersion)
	}
	if target == "" {
		return fmt.Errorf("unable to resolve latest release version")
	}
	// A check in another tab can change the cached target during confirmation.
	// Older clients omit expected and continue to use the latest release.
	if expected != "" && target != expected {
		return fmt.Errorf("the available version changed. Check for updates and confirm the new version")
	}
	if !rc.Newer(target, s.CurrentVersion()) {
		return fmt.Errorf("already on the latest version")
	}

	if s.cfg.App.Separated {
		req := hostops.Request{Operation: "panel-update", Update: &hostops.Release{Version: target}}
		if _, err := hostops.Call(context.Background(), req, nil); err != nil {
			return fmt.Errorf("update refused. Check the pinned release key, stable version and installed files: %w", err)
		}
		if s.audit != nil {
			s.audit.Record(actor, "system.update.start", "deploycp_update", target, ip, map[string]any{"current_version": s.CurrentVersion()})
		}
		return nil
	}
	systemdRun, err := exec.LookPath("systemd-run")
	if err != nil {
		return fmt.Errorf("systemd-run not available on this host")
	}
	coreDir := s.coreDir()
	scriptPath := filepath.Join(coreDir, "scripts", "linux", "self-update.sh")
	if _, err := os.Stat(scriptPath); err != nil {
		return fmt.Errorf("update script not found at %s", scriptPath)
	}
	unitName := fmt.Sprintf("deploycp-self-update-%d", time.Now().Unix())
	statusPath := s.statusFilePath()
	logPath := s.logFilePath()
	if err := os.MkdirAll(filepath.Dir(statusPath), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(logPath, []byte{}, 0o644); err != nil {
		return err
	}
	state := updateJobState{
		State:         "queued",
		Message:       "Waiting for updater to start",
		Current:       s.CurrentVersion(),
		Target:        target,
		StartedAt:     time.Now().UTC().Format(time.RFC3339),
		LogPath:       logPath,
		UnitName:      unitName,
		LatestVersion: target,
	}
	if err := s.writeJobState(state); err != nil {
		return err
	}

	cmd := exec.Command(
		systemdRun,
		"--unit", unitName,
		"--property=Type=oneshot",
		"--collect",
		"/bin/bash",
		scriptPath,
		statusPath,
		logPath,
		s.CurrentVersion(),
		target,
		s.cfg.App.ReleaseRepo,
		coreDir,
		unitName,
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		state.State = "failed"
		state.Message = "Failed to launch updater"
		state.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		_ = s.writeJobState(state)
		return fmt.Errorf("failed to launch updater: %w: %s", err, strings.TrimSpace(string(output)))
	}
	if s.audit != nil {
		s.audit.Record(actor, "system.update.start", "deploycp_update", target, ip, map[string]any{"current_version": s.CurrentVersion(), "unit": unitName})
	}
	return nil
}

func (s *UpdateService) readView(includeLog bool) UpdateView {
	current := s.CurrentVersion()
	latest := s.getSetting(updateLatestVersionKey)
	latestURL := s.getSetting(updateLatestURLKey)
	checkedAt := formatUpdateTimestamp(s.getSetting(updateCheckedAtKey))
	available := s.CheckEnabled() && rc.Newer(latest, current)
	state := s.readJobState()

	view := UpdateView{
		CurrentVersion:  current,
		DisplayVersion:  s.DisplayVersion(),
		LatestVersion:   latest,
		LatestURL:       latestURL,
		UpdateAvailable: available,
		IsDev:           s.isDevVersion(),
		LastCheckedAt:   checkedAt,
		CheckEnabled:    s.CheckEnabled(),
		State:           strings.ToLower(state.State),
		QueueExpired:    isStaleQueuedUpdate(state, time.Now().UTC()),
		Message:         state.Message,
		TargetVersion:   state.Target,
		StartedAt:       formatUpdateTimestamp(state.StartedAt),
		FinishedAt:      formatUpdateTimestamp(state.FinishedAt),
		LogPath:         state.LogPath,
		UnitName:        state.UnitName,
	}
	if includeLog {
		view.Log = s.readLogTail(65536)
		view.HasLog = view.Log != ""
	}
	if view.State == "" {
		view.State = "idle"
	}
	view.Phase, view.Progress = updateProgress(view.State, view.Log)
	return view
}

func updateProgress(state, log string) (string, int) {
	state = strings.ToLower(strings.TrimSpace(state))
	content := strings.ToLower(log)
	switch state {
	case "queued":
		return "Queued", 5
	case "success":
		return "Complete", 100
	case "failed":
		if strings.Contains(content, "update completed successfully") {
			// A recovered status can outlive the original command output.
			return "Update stopped", 0
		}
		phase, progress := updateRunningProgress(content)
		return "Stopped during " + strings.ToLower(phase), progress
	case "running":
		return updateRunningProgress(content)
	default:
		return "Ready", 0
	}
}

func updateRunningProgress(content string) (string, int) {
	switch {
	case strings.Contains(content, "update completed successfully"):
		return "Complete", 100
	case strings.Contains(content, "verify-host") || strings.Contains(content, "[ok] platform_mode") ||
		strings.Contains(content, "[fail] platform_mode") || strings.Contains(content, "http readiness check failed"):
		return "Verifying host health", 90
	case strings.Contains(content, "fail2ban protects ssh on tcp") || strings.Contains(content, "check ssh protection in settings"):
		return "Configuring managed services", 76
	case strings.Contains(content, "restricted ssh bridge refreshed"):
		return "Refreshing restricted SSH access", 60
	case strings.Contains(content, "creating consistent sqlite rollback snapshot") || strings.Contains(content, "database migrations") || strings.Contains(content, "restricted shell prepared"):
		return "Preparing the new release", 52
	case strings.Contains(content, "verifying deploycp-"):
		return "Verifying package integrity", 32
	case strings.Contains(content, "downloading deploycp-"):
		return "Downloading release package", 16
	default:
		return "Starting update", 8
	}
}

func (s *UpdateService) syncInstalledVersion() {
	_ = s.settings.Set(updateInstalledVersionKey, s.CurrentVersion(), false)
}

func (s *UpdateService) isDevVersion() bool {
	if strings.EqualFold(strings.TrimSpace(s.cfg.Features.PlatformMode), "dryrun") {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(s.cfg.App.Env), "development") {
		return true
	}
	v := strings.TrimSpace(s.cfg.App.Version)
	return v == "" || strings.EqualFold(v, "dev")
}

func (s *UpdateService) coreDir() string {
	storageRoot := filepath.Clean(strings.TrimSpace(s.cfg.Paths.StorageRoot))
	if filepath.Base(storageRoot) == "storage" {
		return filepath.Dir(storageRoot)
	}
	return filepath.Dir(filepath.Dir(s.cfg.Database.SQLitePath))
}

func (s *UpdateService) statusFilePath() string {
	if s.cfg.App.Separated {
		return filepath.Join(hostops.UpdateState, "self-update.status")
	}
	return filepath.Join(s.cfg.Paths.StorageRoot, "logs", "self-update.status")
}

func (s *UpdateService) logFilePath() string {
	if s.cfg.App.Separated {
		return filepath.Join(hostops.UpdateState, "self-update.log")
	}
	return filepath.Join(s.cfg.Paths.StorageRoot, "logs", "self-update.log")
}

func (s *UpdateService) getSetting(key string) string {
	if s.settings == nil {
		return ""
	}
	value, err := s.settings.Get(key)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(value)
}

func (s *UpdateService) readJobState() updateJobState {
	path := s.statusFilePath()
	file, err := os.Open(path)
	if err != nil {
		return updateJobState{}
	}
	defer file.Close()

	state := updateJobState{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(key) {
		case "STATE":
			state.State = strings.TrimSpace(value)
		case "MESSAGE":
			state.Message = strings.TrimSpace(value)
		case "CURRENT_VERSION":
			state.Current = strings.TrimSpace(value)
		case "TARGET_VERSION":
			state.Target = strings.TrimSpace(value)
		case "STARTED_AT":
			state.StartedAt = strings.TrimSpace(value)
		case "FINISHED_AT":
			state.FinishedAt = strings.TrimSpace(value)
		case "LOG_PATH":
			state.LogPath = strings.TrimSpace(value)
		case "UNIT_NAME":
			state.UnitName = strings.TrimSpace(value)
		case "LATEST_VERSION":
			state.LatestVersion = strings.TrimSpace(value)
		}
	}
	if state.LogPath == "" {
		state.LogPath = s.logFilePath()
	}
	return state
}

func (s *UpdateService) writeJobState(state updateJobState) error {
	content := strings.Join([]string{
		"STATE=" + strings.TrimSpace(state.State),
		"MESSAGE=" + strings.TrimSpace(state.Message),
		"CURRENT_VERSION=" + strings.TrimSpace(state.Current),
		"TARGET_VERSION=" + strings.TrimSpace(state.Target),
		"STARTED_AT=" + strings.TrimSpace(state.StartedAt),
		"FINISHED_AT=" + strings.TrimSpace(state.FinishedAt),
		"LOG_PATH=" + strings.TrimSpace(state.LogPath),
		"UNIT_NAME=" + strings.TrimSpace(state.UnitName),
		"LATEST_VERSION=" + strings.TrimSpace(state.LatestVersion),
		"",
	}, "\n")
	return utils.WriteFileAtomic(s.statusFilePath(), []byte(content), 0o644)
}

func updateIsActive(state string) bool {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "queued", "running":
		return true
	default:
		return false
	}
}

// A systemd job normally changes queued to running within seconds. If the host
// rebooted or the panel crashed before systemd-run launched it, allow a new
// update after the queue record has clearly expired instead of blocking forever.
func isStaleQueuedUpdate(state updateJobState, now time.Time) bool {
	if !strings.EqualFold(strings.TrimSpace(state.State), "queued") {
		return false
	}
	startedAt, err := time.Parse(time.RFC3339, strings.TrimSpace(state.StartedAt))
	if err != nil {
		return false
	}
	return now.Sub(startedAt) > 2*time.Minute
}

// Always use the updater's configured file. The path in the status report
// is display metadata and is never used to select a download.
func (s *UpdateService) ExportLog(ctx context.Context, window utils.LogWindow, dst io.Writer) error {
	return window.Files(ctx, dst, s.logFilePath(), -1)
}

func (s *UpdateService) readLogTail(maxBytes int64) string {
	path := s.logFilePath()
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return ""
	}
	size := info.Size()
	offset := int64(0)
	if size > maxBytes {
		offset = size - maxBytes
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(file, maxBytes))
	if err != nil {
		return ""
	}
	return string(data)
}

func boolString(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func formatUpdateTimestamp(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return value
	}
	return t.In(utils.PanelLocation()).Format("2006-01-02T15:04:05Z07:00")
}
