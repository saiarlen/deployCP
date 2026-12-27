package hostops

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestWebsiteRuntimeAndCron(t *testing.T) {
	ref := SiteRef{ID: 12, Domain: "studio.test"}
	a := Runtime{SiteRef: ref, Kind: "node", Version: "node24.24.0", Entry: "index.js", Manager: "pm2", Port: 18080}
	for _, tc := range []struct {
		mode    string
		workers int
		flag    string
		valid   bool
	}{
		{"", 2, " -i 2", true}, {"fork", 0, "", true}, {"fork", 3, "", false}, {"cluster", 0, " -i 1", true}, {"cluster", 4, " -i 4", true}, {"cluster", 257, "", false}, {"unknown", 0, "", false},
	} {
		a.ExecMode, a.Workers = tc.mode, tc.workers
		for _, op := range []string{"site-runtime", "runtime-prepare", "runtime-edit", "runtime-reset"} {
			if ((Request{Operation: op, Runtime: &a}).validate() == nil) != tc.valid {
				t.Fatalf("%s %+v", op, tc)
			}
		}
		unit := a.service("studio")
		if tc.valid && (!strings.Contains(unit, tc.flag) || tc.flag == "" && strings.Contains(unit, " -i ") || strings.Contains(unit, "--exec-mode")) {
			t.Fatal(unit)
		}
	}
	py := Runtime{SiteRef: ref, Kind: "python", Version: "python3.14", Entry: "app.py", Port: 18080, Requirements: strings.Repeat("a", 64), Vars: map[string]string{"TOKEN": "private"}, Args: "private"}
	s := siteRecord{SiteRef: ref, Kind: "python", Runtime: &py, Version: py.Version, Port: py.Port}
	info, err := s.runtimeInfo()
	if err != nil || info.PythonEnv != py.tools() {
		t.Fatal(info, err)
	}
	data, _ := json.Marshal(info)
	if strings.Contains(string(data), "private") {
		t.Fatal("credentials in diagnostic")
	}
	if (Request{Operation: "site-runtime-info", Log: &ref, Lines: 1}).validate() != nil {
		t.Fatal("missing metadata operation")
	}
	for _, tc := range []struct {
		s    siteRecord
		path string
	}{
		{s, py.tools() + "/bin:"},
		{siteRecord{SiteRef: ref, Kind: "php", PHP: "8.5"}, "/php/8.5/bin"},
		{siteRecord{SiteRef: ref, Kind: "go", Version: "go1.26.1"}, "/go/go1.26.1/bin"},
		{siteRecord{SiteRef: ref, Kind: "node", Version: a.Version}, "/node/node24.24.0/bin"},
		{siteRecord{SiteRef: ref, Kind: "static"}, "cd -- " + ref.Home()},
	} {
		header, e := tc.s.cronHeader()
		if e != nil || !strings.Contains(header, tc.path) || strings.Contains(header, "private") || strings.Contains(header, "runtime.env") {
			t.Fatal(header, e)
		}
		cmd := exec.Command("bash", "-n")
		cmd.Stdin = strings.NewReader(header + "printf '%s' test\n")
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatal(string(out), e)
		}
	}
	py.Requirements = ""
	if s.pythonEnvironment() != "" {
		t.Fatal("direct interpreter reported a venv")
	}
	py.Version = "python3.10"
	if _, e := s.cronHeader(); e == nil {
		t.Fatal("mismatched runtime")
	}
}

func TestWebsiteCacheScope(t *testing.T) {
	c := CacheChange{SiteRef: SiteRef{12, "studio.test"}}
	for _, path := range []string{"*", "/", "/news/v1.0"} {
		c.Purge = path
		if c.validate("site-cache-purge") != nil || c.validate("site-cache") == nil {
			t.Fatal(path)
		}
		args := banArgs(c.Domain, path)
		host := regexp.MustCompile(args[3])
		if host.MatchString("other.studio.test") || !host.MatchString("STUDIO.TEST:443") {
			t.Fatal(args)
		}
		if path == "/news/v1.0" {
			match := regexp.MustCompile(args[7])
			if !match.MatchString(path+"?v=2") || match.MatchString(path+"/foo") || match.MatchString("/news/v110") {
				t.Fatal(args)
			}
		}
	}
	for _, path := range []string{"", "//other.test", "https://other.test", "/a?x", "/a b", "/.*", "/../other", "/a\n"} {
		c.Purge = path
		if c.validate("site-cache-purge") == nil {
			t.Fatal(path)
		}
	}
	c.Purge = "*"
	c.Policy = &CachePolicy{Seconds: 60}
	if c.validate("site-cache-purge") == nil {
		t.Fatal("mixed policy and purge")
	}
}

func TestWebsiteBuildPresets(t *testing.T) {
	g := Git{SiteRef: SiteRef{12, "studio.test"}, Remote: "https://git.test/org/repo.git", Branch: "main"}
	for _, preset := range []string{"go-build", "npm-build", "npm-ci-build"} {
		g.BuildPreset = preset
		g.BuildSubdir = "services/api"
		if g.validate("site-git") != nil || g.ValidBuild("node") == (preset == "go-build") || g.ValidBuild("python") {
			t.Fatal(preset)
		}
		for _, dir := range []string{"../src", "/tmp", ".git", "x//y", "$HOME", "a; df"} {
			g.BuildSubdir = dir
			if g.validate("git-check") == nil {
				t.Fatal(dir)
			}
		}
	}
	g.BuildPreset = "npm run build"
	g.BuildSubdir = ""
	if g.validate("site-git") == nil {
		t.Fatal("arbitrary hook")
	}
	dir := t.TempDir()
	if err := os.Mkdir(dir+"/.git", 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("app", "build")
	first, err := buildDigest(dir)
	if err != nil {
		t.Fatal(err)
	}
	write(".git/deploycp-build", first)
	if after, e := buildDigest(dir); e != nil || after != first {
		t.Fatal("metadata changed baseline")
	}
	write(".ignored", "test")
	if after, e := buildDigest(dir); e != nil || after == first {
		t.Fatal("untracked changes lost")
	}
	if err := os.Symlink("app", dir+"/link"); err != nil {
		t.Fatal(err)
	}
	if _, err := buildDigest(dir); err == nil {
		t.Fatal("link allowed")
	}
}

func TestWebsiteRoutingRules(t *testing.T) {
	s := siteRecord{SiteRef: SiteRef{12, "studio.test"}, Kind: "static", Directives: "spa_fallback on;\nasset_cache 7d;\nadd_header X-Frame-Options DENY;\nredirect /old /new;\nrewrite /help /guide;"}
	cfg := s.nginx()
	for _, want := range []string{"try_files $uri $uri/ /index.html =404", "expires 7d;", "add_header X-Frame-Options DENY always;", "location = /old { return 301 /new; }", "location = /help { rewrite ^ /guide last; }"} {
		if !strings.Contains(cfg, want) {
			t.Fatal(want)
		}
	}
	s.Disabled = true
	if strings.Contains(s.nginx(), "location = /old") {
		t.Fatal("redirect overrides maintenance")
	}
	s.MaintenanceIPs = "192.0.2.1"
	if !strings.Contains(s.nginx(), "location = /old { if ($dcp_maintenance_12) { return 503; }") {
		t.Fatal("missing maintenance guard")
	}
	s.Disabled = false
	s.Kind = "node"
	s.Directives = "websocket on;\nproxy_read_timeout 30s;"
	if strings.Contains(s.nginx(), "proxy_pass") {
		t.Fatal("unattached service")
	}
	s.Port = 18080
	for _, want := range []string{"proxy_set_header Host $host", "proxy_set_header Connection $dcp_upgrade_12", "map $http_upgrade $dcp_upgrade_12", "proxy_read_timeout 30s;"} {
		if !strings.Contains(s.nginx(), want) {
			t.Fatal(want)
		}
	}
}

func TestCronMigrationAndSwitch(t *testing.T) {
	legacy := "old wrapper\n"
	body := "printf '%s' value\ncd htdocs && node job.js\n"
	s := siteRecord{SiteRef: SiteRef{12, "studio.test"}, Kind: "node", Version: "node24.24.0"}
	first, err := s.cronHeader()
	if err != nil {
		t.Fatal(err)
	}
	s.Version = "node22.14.0"
	next, err := s.cronHeader()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		before, after string
		upgrade       bool
	}{
		{legacy + body, first + body, true}, {first + body, first + body, true}, {first + body, next + body, false}, {next + body, next + body, false},
	} {
		current := next
		if tc.upgrade {
			current = first
		}
		if got, e := rewriteCron(tc.before, legacy, first, current, tc.upgrade); e != nil || got != tc.after {
			t.Fatalf("%q %v", got, e)
		}
	}
	for _, raw := range []string{"changed\n" + body, legacy, first + "no newline", first + strings.Repeat("x", 4097) + "\n"} {
		if _, e := rewriteCron(raw, legacy, first, next, false); e == nil {
			t.Fatal("accepted unexpected wrapper")
		}
	}
}

func TestBuildSandboxCommand(t *testing.T) {
	s := siteRecord{SiteRef: SiteRef{12, "studio.test"}, UID: 1200, GID: 1201, Kind: "node", Version: "node24.24.0"}
	pin, err := s.shellRuntime()
	if err != nil {
		t.Fatal(err)
	}
	g := Git{SiteRef: s.SiteRef, BuildPreset: "npm-ci-build", BuildSubdir: "client", Key: "do-not-forward", Remote: "https://git.test/org/repo"}
	for _, network := range []bool{false, true} {
		cmd := g.buildCommand(context.Background(), s, pin, network, "npm", "run", "build")
		text := strings.Join(append(cmd.Args, cmd.Env...), " ")
		if cmd.Stdin != nil || cmd.SysProcAttr.Credential.Uid != 1200 || cmd.SysProcAttr.Credential.Gid != 1201 || strings.Contains(text, "--share-net") != network {
			t.Fatal("bad sandbox scope")
		}
		for _, token := range []string{"--unshare-all", "--cap-drop ALL", "--chdir /src/client", "--remount-ro /src/.git", "--cpu=180", "/node/node24.24.0/bin", "/.deploycp-checkout /src"} {
			if !strings.Contains(text, token) {
				t.Fatal(token)
			}
		}
		for _, token := range []string{g.Key, g.Remote, "/htdocs", "/worker", "/known_hosts"} {
			if strings.Contains(text, token) {
				t.Fatal(token)
			}
		}
	}
}

func TestBuiltCheckoutPreservesIndex(t *testing.T) {
	bin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("requires local Git")
	}
	dir := t.TempDir()
	git := func(root string, args ...string) (string, error) {
		cmd := exec.Command(bin, args...)
		cmd.Dir = root
		cmd.Env = []string{"HOME=" + dir, "PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
		out, e := cmd.CombinedOutput()
		return string(out), e
	}
	run := func(args ...string) {
		if out, e := git(dir, args...); e != nil {
			t.Fatalf("git %v: %s %v", args, out, e)
		}
	}
	write := func(data string) {
		if e := os.WriteFile(filepath.Join(dir, "source"), []byte(data), 0644); e != nil {
			t.Fatal(e)
		}
	}
	run("init", "-q")
	write("original")
	run("add", "source")
	run("-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "-qm", "baseline")
	write("generated")
	digest, err := buildDigest(dir)
	if err != nil || !cleanBuild(dir, digest, git) {
		t.Fatalf("clean build failed: %v", err)
	}
	write("staged only")
	run("add", "source")
	write("generated")
	if cleanBuild(dir, digest, git) {
		t.Fatal("staged changes would be discarded")
	}
}

func TestGitFollowupIsolation(t *testing.T) {
	g := Git{Key: "private-fixture"}
	for _, mode := range []string{"site-git", "site-git-publish", "site-git-clean", "site-git-revert"} {
		cmd := g.workerCommand(context.Background(), siteRecord{}, mode)
		data, err := io.ReadAll(cmd.Stdin)
		if err != nil || strings.Contains(string(data), g.Key) != (mode == "site-git") || strings.Contains(strings.Join(cmd.Args, " "), "--share-net") != (mode == "site-git") {
			t.Errorf("unexpected worker privileges: %s", mode)
		}
	}
}

func TestManagedSiteControls(t *testing.T) {
	if (Request{Operation: "reload", Unit: "nginx"}).validate() != nil || (Request{Operation: "reload", Unit: "nginx", Lines: 1}).validate() == nil || (Request{Operation: "reload", Unit: "../unit"}).validate() == nil {
		t.Fatal("reload validation")
	}
	ref := SiteRef{ID: 12, Domain: "studio.test"}
	for _, state := range []string{"inactive", "failed", "activating", "deactivating", "unknown", "active"} {
		if cacheActionAllowed(state, CacheChange{}) != (state == "inactive" || state == "failed" || state == "active") || cacheActionAllowed(state, CacheChange{Purge: "*"}) != (state == "active") || cacheActionAllowed(state, CacheChange{Policy: &CachePolicy{}}) != (state == "active") {
			t.Fatal(state)
		}
	}
	for _, path := range []string{"/htdocs", "/htdocs/media/uploads"} {
		f, e := FTPForHome(12, "uploader", "long-password", ref.Home()+path)
		if e != nil || f.SiteRef != ref || f.directory() != ref.Home()+path || f.validate("ftp-create") != nil {
			t.Fatal(path, e)
		}
	}
	for _, path := range []string{"/htdocs/", "/logs", "/htdocs/.private", "/htdocs/../logs", "/htdocs/a:b", "/htdocs//x"} {
		if _, e := FTPForHome(12, "uploader", "long-password", ref.Home()+path); e == nil {
			t.Fatal(path)
		}
	}
	for kind, preset := range map[string]string{"go": "go-test-build", "node": "npm-ci-test-build"} {
		g := Git{BuildPreset: preset}
		if !g.ValidBuild(kind) || g.ValidBuild("php") || g.installsModules() != (kind == "node") {
			t.Fatal(preset)
		}
	}
	if (Request{Operation: "site-repair-files", Repair: &ref}).validate() != nil {
		t.Fatal("manual repair blocked")
	}
}

func TestManagedLogSelection(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "custom.log")
	if err := os.WriteFile(path, []byte("one\ntwo\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, filepath.Join(dir, "unsafe.log")); err != nil {
		t.Fatal(err)
	}
	if r := customLogs(dir, os.Getuid(), "", 1); r.Failed || r.Output != `["custom.log"]` {
		t.Fatal(r)
	}
	if r := customLogs(dir, os.Getuid(), "custom.log", 1); r.Failed || r.Output != "two\n" {
		t.Fatal(r)
	}
	if !customLogs(dir, os.Getuid()+1, "custom.log", 1).Failed || !customLogs(dir, os.Getuid(), "unsafe.log", 1).Failed {
		t.Fatal("unsafe log")
	}
	if err := os.Link(path, path+"2"); err != nil {
		t.Fatal(err)
	}
	if !customLogs(dir, os.Getuid(), "custom.log", 1).Failed {
		t.Fatal("hard link")
	}
	ref := SiteRef{ID: 12, Domain: "studio.test"}
	for _, n := range []string{"../x.log", "x.txt", ".env.log", "a/b.log", ""} {
		if (Request{Operation: "site-custom-log", Log: &ref, LogName: n, Lines: 10}).validate() == nil {
			t.Fatal(n)
		}
	}
	var tail journalTail
	_, _ = tail.Write(make([]byte, maxOutput))
	_, _ = tail.Write([]byte("latest"))
	if len(tail) != maxOutput || !strings.HasSuffix(string(tail), "latest") {
		t.Fatal("journal truncated newest records")
	}
}

func TestSiteInfoDistinguishesPendingTLS(t *testing.T) {
	s := siteRecord{SiteRef: SiteRef{ID: 1, Domain: "example.test"}, Kind: "static", TLS: "active", Aliases: []string{"a.test", "b.test"}, PendingTLS: []string{"a.test"}}
	info, err := s.runtimeInfo()
	if err != nil || !info.TLS || strings.Join(info.TLSNames, ",") != "example.test,b.test" || strings.Join(info.PendingTLS, ",") != "a.test" {
		t.Fatal(info, err)
	}
	s.TLS = ""
	if i, e := s.runtimeInfo(); e != nil || i.TLS || len(i.TLSNames) != 0 {
		t.Fatal(i, e)
	}
}
