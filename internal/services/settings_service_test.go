package services

import (
	"deploycp/internal/utils"
	"os"
	"path/filepath"
	"testing"
	"time"

	"deploycp/internal/config"
	"deploycp/internal/feedback"
	"deploycp/internal/models"
	"deploycp/internal/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func testSettingsService(t *testing.T) (*SettingsService, *repositories.Repositories) {
	t.Helper()
	tmp := t.TempDir()
	cfg := &config.Config{
		Security: config.SecurityConfig{
			SessionSecret: "test-secret",
		},
		Paths: config.PathsConfig{
			RuntimeRoot: filepath.Join(tmp, "runtimes"),
		},
	}
	db, err := gorm.Open(sqlite.Open(filepath.Join(tmp, "deploycp.sqlite")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Setting{}, &models.UserPreference{}, &models.AuditLog{}, &models.ActivityLog{}); err != nil {
		t.Fatalf("migrate db: %v", err)
	}
	repos := repositories.New(db, "isolated-test-secret")
	audit := NewAuditService(repos.Audit, repos.Activity)
	return NewSettingsService(cfg, repos.Settings, repos.UserPrefs, audit), repos
}

func writeRuntimeWrapper(t *testing.T, root, runtime, version, body string) {
	t.Helper()
	command := defaultRuntimeCommand(runtime)
	if command == "" {
		t.Fatalf("no command for runtime %s", runtime)
	}
	path := filepath.Join(root, runtime, version, "bin", command)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	script := "#!/bin/sh\n" + body + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write wrapper: %v", err)
	}
}

func TestInstalledRuntimeVersionsIgnoresIncompleteDirs(t *testing.T) {
	service, _ := testSettingsService(t)

	writeRuntimeWrapper(t, service.cfg.Paths.RuntimeRoot, "go", "go1.26.2", `echo "go version go1.26.2 linux/amd64"`)
	incompleteDir := filepath.Join(service.cfg.Paths.RuntimeRoot, "go", "go1.25.1", "bin")
	if err := os.MkdirAll(incompleteDir, 0o755); err != nil {
		t.Fatalf("mkdir incomplete dir: %v", err)
	}

	got := service.installedRuntimeVersions("go")
	if len(got) != 1 || got[0] != "go1.26.2" {
		t.Fatalf("unexpected installed versions: %#v", got)
	}
}

func TestSiteRuntimeVersionsRequireUsableBinaries(t *testing.T) {
	service, repos := testSettingsService(t)
	service.cfg.Features.PlatformMode = "dryrun"
	if err := repos.Settings.Set("node_versions", "node24", false); err != nil {
		t.Fatal(err)
	}
	if len(service.RuntimeVersions("node")) != 1 || len(service.SiteRuntimeVersions("node")) != 0 {
		t.Fatal("catalog-only version should not be offered for site creation")
	}
	writeRuntimeWrapper(t, service.cfg.Paths.RuntimeRoot, "node", "node24", "echo v22.1.0")
	writeRuntimeWrapper(t, service.cfg.Paths.RuntimeRoot, "node", "node22", "echo v22.1.0")
	for _, separated := range []bool{false, true} {
		service.cfg.App.Separated = separated
		if got := service.SiteRuntimeVersions("node"); len(got) != 1 || got[0] != "node22" {
			t.Fatalf("separated=%t: usable versions %v", separated, got)
		}
	}
}

func TestSyncInstalledRuntimeCatalogClearsStaleConfiguredVersions(t *testing.T) {
	service, repos := testSettingsService(t)
	if err := repos.Settings.Set("go_versions", "go1.26.2", false); err != nil {
		t.Fatalf("seed setting: %v", err)
	}

	if err := service.syncInstalledRuntimeCatalog("go"); err != nil {
		t.Fatalf("sync installed runtime catalog: %v", err)
	}

	value, err := repos.Settings.Get("go_versions")
	if err != nil {
		t.Fatalf("get setting: %v", err)
	}
	if value != "" {
		t.Fatalf("expected stale runtime catalog to be cleared, got %q", value)
	}
}

func TestRuntimeVersionStatesMarkVerifiedWrappersReady(t *testing.T) {
	service, _ := testSettingsService(t)

	writeRuntimeWrapper(t, service.cfg.Paths.RuntimeRoot, "node", "node24.3.0", `echo "v24.3.0"`)
	states := service.RuntimeVersionStates("node")
	if len(states) != 1 {
		t.Fatalf("expected one runtime state, got %d", len(states))
	}
	if states[0].Version != "node24.3.0" || !states[0].Verified {
		t.Fatalf("unexpected runtime state: %+v", states[0])
	}
}

func TestAddRuntimeVersionAcceptsFreshVerifiedInstall(t *testing.T) {
	service, repos := testSettingsService(t)

	writeRuntimeWrapper(t, service.cfg.Paths.RuntimeRoot, "go", "go1.26.2", `echo "go version go1.26.2 linux/amd64"`)

	if err := service.AddRuntimeVersion("go", "go1.26.2", nil, ""); err != nil {
		t.Fatalf("add runtime version: %v", err)
	}

	value, err := repos.Settings.Get("go_versions")
	if err != nil {
		t.Fatalf("get setting: %v", err)
	}
	if value != "go1.26.2" {
		t.Fatalf("expected persisted runtime version, got %q", value)
	}
}

func TestProtectedRuntimeVersionCannotBeRemoved(t *testing.T) {
	service, _ := testSettingsService(t)

	writeRuntimeWrapper(t, service.cfg.Paths.RuntimeRoot, "python", "python3.12.3", `echo "Python 3.12.3"`)
	metaPath := filepath.Join(service.cfg.Paths.RuntimeRoot, "python", "python3.12.3", ".deploycp-origin")
	if err := os.WriteFile(metaPath, []byte("mode=host-import\n"), 0o644); err != nil {
		t.Fatalf("write meta: %v", err)
	}

	if !service.ProtectedRuntimeVersion("python", "python3.12.3") {
		t.Fatalf("expected runtime version to be protected")
	}
	if err := service.RemoveRuntimeVersion("python", "python3.12.3", nil, ""); err == nil {
		t.Fatalf("expected protected runtime removal to be blocked")
	} else if n := feedback.Public(err); n.Code != "RUNTIME_PROTECTED" || n.Hint == "" {
		t.Fatalf("missing protection message: %+v", n)
	}
	states := service.RuntimeVersionStates("python")
	if len(states) != 1 || !states[0].Protected || !states[0].Imported || !states[0].Verified {
		t.Fatalf("unexpected runtime state: %+v", states)
	}
}

func TestPHPFPMVersionChoicesOnlyUsesInstalledFPMOnLiveMode(t *testing.T) {
	service, repos := testSettingsService(t)
	if err := repos.Settings.Set("php_versions", "99.9", false); err != nil {
		t.Fatalf("seed php versions: %v", err)
	}

	for _, version := range service.PHPFPMVersionChoices() {
		if version == "99.9" {
			t.Fatalf("configured PHP CLI/runtime version should not be offered as PHP-FPM choice: %#v", service.PHPFPMVersionChoices())
		}
	}
}

func TestFilterOutFullyInstalledPHPVersionsKeepsHostImportWithoutFPM(t *testing.T) {
	candidates := []string{"8.3", "8.4", "8.5"}
	installedRuntime := []string{"8.3", "8.4.2"}
	installedFPM := []string{"8.4"}

	got := filterOutFullyInstalledPHPVersions(candidates, installedRuntime, installedFPM)
	want := []string{"8.3", "8.5"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestAptPHPFPMVersionFromPackage(t *testing.T) {
	cases := []struct {
		pkg  string
		want string
	}{
		{pkg: "php8.3-fpm", want: "8.3"},
		{pkg: "php8.4-fpm:amd64", want: "8.4"},
		{pkg: "php8.4-cli", want: ""},
		{pkg: "php-fpm", want: ""},
		{pkg: "nginx", want: ""},
	}
	for _, tc := range cases {
		if got := aptPHPFPMVersionFromPackage(tc.pkg); got != tc.want {
			t.Fatalf("aptPHPFPMVersionFromPackage(%q) = %q, want %q", tc.pkg, got, tc.want)
		}
	}
}

func TestAptInstalledPHPFPMVersionFromDpkgLine(t *testing.T) {
	cases := []struct {
		line string
		want string
	}{
		{line: "php8.3-fpm ii", want: "8.3"},
		{line: "php8.4-fpm:amd64 ii", want: "8.4"},
		{line: "php8.4-fpm rc", want: ""},
		{line: "php8.4-fpm deinstall", want: ""},
	}
	for _, tc := range cases {
		if got := aptInstalledPHPFPMVersionFromDpkgLine(tc.line); got != tc.want {
			t.Fatalf("aptInstalledPHPFPMVersionFromDpkgLine(%q) = %q, want %q", tc.line, got, tc.want)
		}
	}
}

func TestPanelTimezoneIsolatedFromServerClock(t *testing.T) {
	s, _ := testSettingsService(t)
	t.Setenv("TZ", "UTC")
	old := time.Local
	defer utils.SetPanelLocation(utils.PanelLocation())
	if err := s.ApplyTimezone("Asia/Kolkata"); err != nil {
		t.Fatal(err)
	}
	if time.Local != old || time.Unix(0, 0).In(utils.PanelLocation()).Format("15:04") != "05:30" {
		t.Fatal("timezone preference changed server clock or failed to apply")
	}
	if err := s.ApplyTimezone("not/valid"); err == nil || utils.PanelLocation().String() != "Asia/Kolkata" {
		t.Fatal("failed edit changed timezone")
	}
}

func TestPHPVersionBoundaries(t *testing.T) {
	versions := []string{"8.1", "8.9", "8.10", "8.2", "9.0", "8.10.1"}
	sortPHPVersions(versions)
	for i, want := range []string{"9.0", "8.10.1", "8.10", "8.9", "8.2", "8.1"} {
		if versions[i] != want {
			t.Fatalf("unexpected version ordering %v", versions)
		}
	}
	if runtimeVersionMatches("php", "8.1", "8.10.1") || !runtimeVersionMatches("php", "8.1", "8.1.17") {
		t.Fatal("PHP major and minor must match exactly")
	}
}

func TestTimezoneFormScope(t *testing.T) {
	s, r := testSettingsService(t)
	s.cfg.App.Separated = true
	s.cfg.Features.PlatformMode = "dryrun"
	defer utils.SetPanelLocation(utils.PanelLocation())
	zone, ip := "Asia/Kolkata", "192.0.2.123"
	if err := s.ManagedGeneral(t.Context(), nil, &ip, &zone, nil, ""); err == nil {
		t.Fatal("combined changes accepted")
	}
	if err := s.ManagedGeneral(t.Context(), nil, nil, &zone, nil, ""); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"Local", "../Europe/Paris", "", "unknown"} {
		if err := s.ManagedGeneral(t.Context(), nil, nil, &bad, nil, ""); err == nil {
			t.Errorf("accepted invalid zone %q", bad)
		}
	}
	if saved, err := r.Settings.Get("panel_timezone"); err != nil || saved != zone || utils.PanelLocation().String() != zone {
		t.Fatal("invalid request overwrote zone")
	}
}
