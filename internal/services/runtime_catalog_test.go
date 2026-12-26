package services

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestAPTCandidateSets(t *testing.T) {
	var index strings.Builder
	for _, pkg := range []string{"php8.4-cli", "php8.5-fpm", "php8.3-cli", "php8.3-fpm", "php8.3-fpm", "php8.10-cli", "php8.10-fpm", "php8.03-cli", "php8.03-fpm", "golang-1.26-go", "golang-1.25-go", "golang-1.25-src", "python3.14-minimal", "libpython3.14-minimal", "libpython3.14-stdlib", "python3.13-minimal", "libpython3.13-stdlib"} {
		index.WriteString("Package: " + pkg + "\nVersion: 1.0\nFilename: pool/" + pkg + ".deb\n\n")
	}
	index.WriteString("Package: php8.5-cli\nVersion: 8.5.4\nStatus: install ok installed\n\nPackage: nodejs\nVersion: 2:22.22.1+dfsg-1ubuntu1\nDepends: libc6, libnode127 (>= 22), node-corepack\nFilename: pool/nodejs.deb\n")
	want := map[string][]string{"php": {"8.10", "8.3"}, "go": {"go1.25"}, "python": {"python3.14"}, "node": {"node22"}}
	if got := parseAPTRuntimeCandidates(index.String()); !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog = %v, want %v", got, want)
	}
}

func TestSeparatedCatalogDoesNotImportHostOrOfferUnownedDefaults(t *testing.T) {
	s, _ := testSettingsService(t)
	s.cfg.App.Separated = true
	root := s.cfg.Paths.RuntimeRoot
	writeRuntimeWrapper(t, root, "node", "node22", `echo v220.3.0`)
	state := s.RuntimeVersionStates("node")[0]
	if state.Manageable || state.Verified {
		t.Fatalf("unowned or mismatched wrapper %+v", state)
	}
	writeRuntimeWrapper(t, root, "node", "node22", `echo v22.3.0`)
	if err := os.WriteFile(filepath.Join(root, "node", "node22", ".deploycp-origin"), []byte("deploycp-managed-debian-v1 node node22\n"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	catalog := s.RuntimeCatalogs("node")["node"]
	if catalog.Unavailable || len(catalog.Choices) == 0 || catalog.Source != "Official releases" || !catalog.Entries[0].Manageable || !catalog.Entries[0].Verified {
		t.Fatalf("unexpected offline catalog: %+v", catalog)
	}
}

func TestSeparatedCatalogIncludesIndependentRuntimes(t *testing.T) {
	s, _ := testSettingsService(t)
	s.cfg.App.Separated = true
	t.Setenv("PATH", t.TempDir())
	c := s.RuntimeCatalogs("php", "python")
	if len(c["php"].Choices) < 2 || !c["php"].Builds["8.4"] || c["php"].Unavailable {
		t.Fatal(c["php"])
	}
	if (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64") && (len(c["python"].Choices) < 2 || c["python"].Unavailable) {
		t.Fatal(c["python"])
	}
}

func TestPHPChoicesExcludeUnavailableBuilds(t *testing.T) {
	c := RuntimeCatalog{Choices: []string{"8.5", "8.4", "8.2"}}
	c.filterPHPBuilds([]string{"8.5", "8.4"}, func(v string) bool { return v != "8.5" })
	if !reflect.DeepEqual(c.Choices, []string{"8.5", "8.4"}) || !c.Builds["8.4"] || len(c.Builds) != 1 {
		t.Fatalf("unexpected choices %+v", c)
	}
}

func TestSeparatedInspectionUsesOnlyManagedRuntime(t *testing.T) {
	s, _ := testSettingsService(t)
	s.cfg.App.Separated = true
	r := NewRuntimeService(s.cfg, nil, nil)
	home := t.TempDir()
	legacy := filepath.Join(home, ".deploycp")
	if err := os.MkdirAll(filepath.Join(legacy, "runtime-bin"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "runtime.env"), []byte("export DEPLOYCP_RUNTIME_BINARY=/usr/bin/php\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "runtime-bin", "php"), []byte("legacy"), 0644); err != nil {
		t.Fatal(err)
	}
	if r.PlatformShellBinaryPath(home, "php", "8.4") != "" {
		t.Fatal("site files substituted for a missing runtime")
	}
	writeRuntimeWrapper(t, s.cfg.Paths.RuntimeRoot, "php", "8.4", "echo PHP 8.4.29")
	if got := r.PlatformShellVersion(home, "php", "8.4"); got != "8.4.29" {
		t.Fatal("wrong PHP version", got)
	}
	if r.canInspectRuntimeBinary("php", "8.4", "/usr/bin/php") ||
		r.PlatformShellBinaryPath(home, "php", "../php/8.4") != "" {
		t.Fatal("inspection accepted a non-managed path or invalid selector")
	}
}

func TestDisposableRPMCatalog(t *testing.T) {
	if os.Getenv("DEPLOYCP_RPM_LAB") != "1" {
		t.Skip("requires disposable AlmaLinux")
	}
	s, _ := testSettingsService(t)
	s.cfg.App.Separated = true
	c := s.RuntimeCatalogs("node", "go", "php", "python")
	for kind, n := range map[string]int{"node": 3, "go": 2, "php": 1, "python": 2} {
		t.Log(kind, c[kind].Source, c[kind].Choices)
		if c[kind].Unavailable || len(c[kind].Choices) < n {
			t.Fatal(kind, c[kind])
		}
	}
}

func TestSeparatedCatalogMatchesInstalledSeries(t *testing.T) {
	s, repos := testSettingsService(t)
	s.cfg.App.Separated = true
	if err := repos.Settings.Set("python_versions", "python3.8,python3.9", false); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"python3.9", "python3.12"} {
		writeRuntimeWrapper(t, s.cfg.Paths.RuntimeRoot, "python", v, "echo 'Python "+strings.TrimPrefix(v, "python")+".2'")
	}
	if err := s.syncInstalledRuntimeCatalog("python"); err != nil {
		t.Fatal(err)
	}
	if got, err := repos.Settings.Get("python_versions"); err != nil || got != "python3.12,python3.9" {
		t.Fatalf("stored catalog %q, %v", got, err)
	}
	if err := s.AddRuntimeVersion("node", "node99", nil, ""); err == nil {
		t.Fatal("registered missing binary")
	}
}

func TestManagedDefaultSurvivesMissingTarget(t *testing.T) {
	s, _ := testSettingsService(t)
	r := NewRuntimeService(s.cfg, nil, nil)
	link := filepath.Join(t.TempDir(), "node")
	target := filepath.Join(s.cfg.Paths.RuntimeRoot, "node", "node24.24.0", "bin", "node")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if def, ok := r.defaultOverride("node", link); !ok || !def.Managed || !def.Broken || def.Version != "node24.24.0" {
		t.Fatal(def)
	}
	writeRuntimeWrapper(t, s.cfg.Paths.RuntimeRoot, "node", "node24.24.0", "echo v24.24.0")
	if def, ok := r.defaultOverride("node", link); !ok || def.Broken {
		t.Fatal(def)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target+"-other", link); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.defaultOverride("node", link); ok {
		t.Fatal("unrelated link treated as a managed command")
	}
}
