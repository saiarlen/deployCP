package containers

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	syncatomic "sync/atomic"
	"syscall"
	"testing"
	"time"
)

func defaults() Options {
	return Options{Memory: 512, Pids: 256, CPU: 1, Restart: "unless-stopped", Interval: 30, Timeout: 5, Failures: 3, Successes: 2, Grace: 60}
}
func source(t *testing.T, files map[string]string) *bytes.Buffer {
	t.Helper()
	b := new(bytes.Buffer)
	w := tar.NewWriter(b)
	for name, data := range files {
		h := &tar.Header{Name: "htdocs/" + name, Size: int64(len(data)), Mode: 0644}
		if data == "symlink" {
			h.Typeflag = tar.TypeSymlink
			h.Linkname = "/"
			h.Size = 0
			data = ""
		}
		if e := w.WriteHeader(h); e != nil {
			t.Fatal(e)
		}
		if _, e := w.Write([]byte(data)); e != nil {
			t.Fatal(e)
		}
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	return b
}
func TestSourceChecks(t *testing.T) {
	dir := t.TempDir()
	for _, file := range []string{"../outside", "lib/../../app", "/etc/shadow"} {
		if snapshot(dir, source(t, map[string]string{file: "test"})) == nil {
			t.Fatal(file)
		}
	}
	if snapshot(dir, source(t, map[string]string{"link": "symlink"})) == nil {
		t.Fatal("accepted link")
	}
	if err := snapshot(dir, source(t, map[string]string{"Dockerfile": "FROM scratch\nEXPOSE 8080", ".env": "secret", ".git/config": "secret", "private.key": "secret"})); err != nil {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(dir); len(files) != 1 {
		t.Fatal(files)
	}
	r, e := compile(dir, "dcp-1", newID(), defaults())
	if e != nil || r.Options.Port != 8080 || r.Options.Primary != "web" {
		t.Fatal(e)
	}
}
func TestComposePolicy(t *testing.T) {
	dir := t.TempDir()
	o := defaults()
	o.Primary = "web"
	o.Port = 8080
	parse := func(data string) (Release, error) {
		if e := os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
		return compile(dir, "dcp-2", newID(), o)
	}
	if _, err := parse("name: ${PROJECT}\nservices: {web: {image: nginx}}"); err == nil || !strings.Contains(err.Error(), "Remove the top-level name:") {
		t.Fatalf("expected project name guidance, got %v", err)
	}
	if _, err := parse("services: {web: {image: nginx, name: custom}}"); err == nil || err.Error() != "unsupported Compose field name" {
		t.Fatalf("expected a service field error, got %v", err)
	}
	for _, field := range []string{"cpus: .nan", "environment: [TOKEN=${SECRET}]", "network_mode: host", "privileged: true", "volumes: [/etc:/data]", "volumes: [/var/run/docker.sock:/var/run/docker.sock]", "ports: [80,81]", "env_file: .env", "devices: [/dev/sda]", "cap_add: [ALL]", "pid: host", "extends: service", "build: ../other", "build: https://example.test", "depends_on: [web]", "image: second", "mem_limit: 4g", "cpus: 5", "logging: {driver: syslog}", "labels: {foo: x}", "command: &cmd hello", "environment: [SECRET]", "develop: {}", "post_start: []"} {
		if _, e := parse("services:\n  web:\n    image: nginx\n    " + field + "\n"); e == nil {
			t.Errorf("accepted %q", field)
		}
	}
	if _, e := parse("services: {web: {image: nginx}}\nvolumes: {unused: {}}"); e == nil {
		t.Fatal("unused volume breaks cold backup")
	}
	if e := os.Mkdir(filepath.Join(dir, "api"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dir, "api", "Dockerfile"), []byte("FROM scratch"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, build := range []string{"./api", "./api/", "{context: ./api/, dockerfile: Dockerfile}"} {
		if r, e := parse("services: {web: {build: " + build + "}}"); e != nil || r.Plan.Services["web"].Build != "api" {
			t.Errorf("project-relative build %s rejected: %v", build, e)
		}
	}
	for _, build := range []string{"/", "../api/", "./api/../api/", "{context: api, dockerfile: ../Dockerfile}", "{context: api, args: {X: Y}}"} {
		if _, e := parse("services: {web: {build: " + build + "}}"); e == nil {
			t.Errorf("accepted unsupported build %s", build)
		}
	}
	o.Env = "API_TOKEN=abc$123"
	r, e := parse(`services:
  web:
    image: nginx
    ports: ["8081:8080"]
    depends_on: [worker]
  worker:
    image: busybox
    depends_on:
      db:
        condition: service_healthy
  db:
    image: postgres:17
    volumes: ["data:/var/lib/postgresql/data"]
    healthcheck:
      test: [CMD, pg_isready]
volumes:
  data:
`)
	if e != nil {
		t.Fatal(e)
	}
	if !slices.Equal(r.Order, []string{"db", "worker", "web"}) || len(r.blockers("db", nil)) != 2 {
		t.Fatal(r.Order)
	}
	r.HostPort = 40123
	b, e := r.config()
	if e != nil {
		t.Fatal(e)
	}
	for _, want := range []string{"127.0.0.1:40123:8080", "abc$$123", "no-new-privileges", "max-size", "512m"} {
		if !bytes.Contains(b, []byte(want)) {
			t.Error(want)
		}
	}
	if len(r.Plan.Services["web"].Ports) != 0 {
		t.Fatal("render changed stored ports")
	}
	if bytes.Contains(b, []byte("8081:")) || strings.Contains(redact(r, "key=abc$123"), "abc") {
		t.Fatal("unsafe config or log")
	}
	if e := (&project{}).update(r, Request{Action: "stop", Service: "db"}); e == nil {
		t.Fatal("dependency stop accepted")
	}
}

// All CLI calls go through the stub. The HTTP endpoint is a private test socket.
func TestSimulatedProject(t *testing.T) {
	root := t.TempDir()
	p := project{ctx: t.Context(), name: "dcp-1", root: root + "/project"}
	sock := filepath.Join(root, "s")
	if len(sock) > 95 {
		f, e := os.CreateTemp("", "dc")
		if e != nil {
			t.Fatal(e)
		}
		sock = f.Name()
		f.Close()
		os.Remove(sock)
	}
	listener, e := net.Listen("unix", sock)
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	t.Setenv("DOCKER_HOST", "unix://"+sock)
	id := strings.Repeat("a", 64)
	img := "sha256:" + id
	var commands []string
	failNext, failRestore := false, false
	exists := false
	p.run = func(in io.Reader, out io.Writer, args ...string) error {
		// Match exec.Cmd.Dir on the real worker. No CLI is launched.
		if st, err := os.Stat(p.root); err != nil || !st.IsDir() {
			t.Fatalf("missing CLI working directory before %s", args[0])
		}
		cmd := strings.Join(args, " ")
		commands = append(commands, cmd)
		switch args[0] {
		case "info":
			fmt.Fprint(out, "28.1.0 2 systemd name=rootless")
		case "buildx":
			fmt.Fprint(out, "buildx")
		case "compose":
			if args[1] == "version" {
				fmt.Fprint(out, "2.37")
				return nil
			}
			b, _ := io.ReadAll(in)
			if !bytes.Contains(b, []byte("127.0.0.1:")) || !strings.Contains(cmd, "-p dcp-1 -f -") {
				t.Fatal(cmd)
			}
			if strings.Contains(cmd, " up ") && failNext {
				failNext = false
				return errors.New("synthetic failure")
			}
			if strings.Contains(cmd, " up ") {
				exists = true
			}
			if strings.Contains(cmd, " down ") {
				exists = false
			}
		case "logs":
			fmt.Fprint(out, "TOKEN=very-private")
		case "image":
			if strings.Contains(cmd, ".Config.Volumes") {
				fmt.Fprint(out, "null")
				return nil
			}
			if args[1] == "inspect" {
				fmt.Fprint(out, img)
			}
			if args[1] == "save" {
				return os.WriteFile(args[3], []byte("fixture"), 0600)
			}
		case "ps":
			if exists && !strings.Contains(cmd, "volume=") {
				fmt.Fprint(out, id)
			}
		case "volume":
			if args[1] == "ls" {
				fmt.Fprint(out, "dcp-1_data")
			}
			if args[1] == "inspect" {
				fmt.Fprint(out, p.name)
			}
		case "run":
			if failRestore && in != nil {
				failRestore = false
				return errors.New("interrupted volume import")
			}
			if out != nil {
				fmt.Fprint(out, "volume fixture")
			}
		case "stats":
			fmt.Fprintf(out, `{"ID":%q,"CPUPerc":"6.5%%","MemUsage":"12MiB / 512MiB","PIDs":"4"}`, id)
		default:
			t.Fatal(cmd)
		}
		return nil
	}
	do := func(req Request) Summary {
		req.ID = 1
		s, e := p.execute(req, nil)
		if e != nil {
			t.Fatalf("%s failed %v", req.Action, e)
		}
		b, _ := json.Marshal(s)
		if bytes.Contains(b, []byte("very-private")) {
			t.Fatal("secret in summary")
		}
		return s
	}
	if do(Request{Action: "status"}).Status != "Awaiting deployment" {
		t.Fatal("expected pending")
	}
	if _, e = os.Stat(p.root); !os.IsNotExist(e) {
		t.Fatal("read created state")
	}
	o := defaults()
	o.Image = "nginx:alpine"
	o.File = "image"
	o.Port = 80
	o.Env = "TOKEN=very-private"
	o.Storage = "/data"
	staged := do(Request{Action: "validate", Options: o})
	if len(staged.PendingKeys) != 1 || staged.PendingKeys[0] != "TOKEN" {
		t.Fatal("incorrect snapshot review")
	}
	if len(commands) < 4 || !strings.HasPrefix(commands[0], "info ") || strings.Count(strings.Join(commands, "\n"), "info ") != 1 {
		t.Fatalf("first validation should check the engine once: %v", commands)
	}
	r, e := p.load(staged.Pending)
	if e != nil {
		t.Fatal(e)
	}
	var warming syncatomic.Bool
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if warming.Swap(false) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer web.Close()
	r.HostPort = web.Listener.Addr().(*net.TCPAddr).Port
	if e = p.store(r); e != nil {
		t.Fatal(e)
	}
	port := strconv.Itoa(r.HostPort)
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v1.48/containers/"+id+"/json" {
			t.Errorf("invalid path %s", req.URL.Path)
		}
		fmt.Fprintf(w, `{"Id":%q,"Image":%q,"Config":{"Labels":{"com.docker.compose.project":"dcp-1","com.docker.compose.service":"web"}},"State":{"Status":"running","Health":{"Status":"healthy"}},"Mounts":[{"Type":"volume","Name":"dcp-1_data","Destination":"/data"}],"HostConfig":{"Memory":536870912,"NanoCpus":1000000000,"PidsLimit":256},"NetworkSettings":{"Ports":{"80/tcp":[{"HostIp":"127.0.0.1","HostPort":%q}]}}}`, id, img, port)
	})}
	go server.Serve(listener)
	defer server.Close()
	if _, e = p.execute(Request{ID: 1, Action: "deploy", Revision: newID()}, nil); e == nil {
		t.Fatal("stale approval")
	}
	s := do(Request{Action: "deploy", Revision: staged.Pending})
	if s.Active != staged.Pending || s.Status != "Healthy" || s.Port == 0 {
		t.Fatal(s.Status)
	}
	multi := r
	multi.Images = map[string]string{"web": img}
	multi.Plan.Services["cache"] = &Service{}
	multi.Order = append(multi.Order, "cache")
	p.state.Stopped = []string{"cache"}
	if state, err := p.status(multi, false, false); err != nil || state.Status != "Unhealthy" || state.Port != 0 {
		t.Fatal("stopped required dependency still routed", state.Status, err)
	}
	multi.Options.Optional = "cache"
	if state, err := p.status(multi, false, false); err != nil || state.Status != "Degraded" || state.Port == 0 {
		t.Fatal("optional dependency blocked routing", state.Status, err)
	}
	p.state.Stopped = nil
	if do(Request{Action: "status"}).Rows[0].CPU != "6.5%" {
		t.Fatal("metrics missing")
	}
	if do(Request{Action: "logs", Lines: 100, Service: "web"}).Logs != "TOKEN=[hidden]" {
		t.Fatal("unsafe logs")
	}
	if do(Request{Action: "stop"}).Port != 0 {
		t.Fatal("traffic enabled")
	}
	warming.Store(true)
	if started := do(Request{Action: "start"}); started.Port == 0 {
		t.Fatal("start returned before routing recovered")
	}
	// A concurrent status poll should delay a restart briefly, not reject it.
	poll, err := os.Open(p.root + "/lock")
	if err != nil {
		t.Fatal(err)
	}
	defer poll.Close()
	if err := syscall.Flock(int(poll.Fd()), syscall.LOCK_SH); err != nil {
		t.Fatal(err)
	}
	release := time.AfterFunc(50*time.Millisecond, func() { poll.Close() })
	defer release.Stop()
	do(Request{Action: "restart", Service: "web"})
	do(Request{Action: "recreate", Service: "web"})
	next := do(Request{Action: "validate", Options: o})
	pendingPath := p.root + "/" + next.Pending + ".enc"
	if e = os.Rename(pendingPath, pendingPath+".unavailable"); e != nil {
		t.Fatal(e)
	}
	if got := do(Request{Action: "sample"}); got.Port == 0 || got.Active != s.Active {
		t.Fatal("lost snapshot took live site offline")
	}
	if got := do(Request{Action: "status"}); got.Pending != "" || got.Port == 0 || !strings.Contains(got.Events[0], "Validate") {
		t.Fatal("invalid pending snapshot offered")
	}
	if e = os.Rename(pendingPath+".unavailable", pendingPath); e != nil {
		t.Fatal(e)
	}
	rebuilt := do(Request{Action: "rebuild"})
	if rebuilt.Active == s.Active || rebuilt.Pending != next.Pending {
		t.Fatal("rebuild must preserve the reviewed snapshot")
	}
	do(Request{Action: "rollback", Revision: s.Active})
	beforeFail := len(commands)
	failNext = true
	if _, e = p.execute(Request{ID: 1, Action: "deploy", Revision: next.Pending}, nil); e == nil || p.state.Active != s.Active || p.state.Interrupted != "" {
		t.Fatal("failed to restore previous release")
	}
	for _, c := range commands[beforeFail:] {
		if strings.Contains(c, " down ") {
			t.Fatal("healthy service torn down after pre-start failure")
		}
	}
	do(Request{Action: "deploy", Revision: next.Pending})
	do(Request{Action: "rollback", Revision: s.Active})
	saved := do(Request{Action: "backup"})
	stale := p.root + "/" + s.Active + "/stale"
	if e = os.WriteFile(stale, []byte("later"), 0600); e != nil {
		t.Fatal(e)
	}
	failRestore = true
	if _, err := p.execute(Request{ID: 1, Action: "restore", Revision: saved.Backups[0]}, nil); err == nil {
		t.Fatal("interrupted restore succeeded")
	}
	if got := do(Request{Action: "status"}); got.Status != "Interrupted" || got.Port != 0 || got.Restoring != saved.Backups[0] || got.RestoreSafety != got.Backups[0] {
		t.Fatal("partial volume was routed")
	}
	if _, err := os.Stat(p.root + "/route.json"); !os.IsNotExist(err) {
		t.Fatal("old route survived interrupted restore")
	}
	if _, err := p.execute(Request{ID: 1, Action: "resume"}, nil); err == nil {
		t.Fatal("resume enabled incomplete data")
	}
	other := newID()
	p.state.Backups = append(p.state.Backups, other)
	if err := p.restore(other); err == nil || !strings.Contains(err.Error(), "safety backup") {
		t.Fatalf("unrelated restore during retry: %v", err)
	}
	p.state.Backups = p.state.Backups[:len(p.state.Backups)-1]
	if got := do(Request{Action: "restore", Revision: saved.Backups[0]}); got.Restoring != "" || got.RestoreSafety != "" {
		t.Fatal("retry did not clear recovery state")
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("restore reused modified build context")
	}
	if len(p.state.Backups) != 2 {
		t.Fatal("safety copy missing")
	}
	path := p.root + "/backups/" + saved.Backups[0] + "/volume-data.tar"
	if e = os.WriteFile(path, []byte("corrupt"), 0600); e != nil {
		t.Fatal(e)
	}
	before := len(commands)
	if _, e = p.execute(Request{ID: 1, Action: "restore", Revision: saved.Backups[0]}, nil); e == nil || !strings.Contains(e.Error(), "integrity") {
		t.Fatal("damaged archive accepted", e)
	}
	for _, c := range commands[before:] {
		if strings.Contains(c, " down ") || strings.Contains(c, " stop ") {
			t.Fatal("damaged archive interrupted service")
		}
	}
	do(Request{Action: "forget", Revision: saved.Backups[0]})
	do(Request{Action: "export"})
	do(Request{Action: "export"})
	if len(p.state.Backups) != 2 {
		t.Fatal("unbounded exports")
	}
	// Reconstruct only the files needed on a new engine from a server export.
	fresh := project{root: root + "/recovered", ctx: p.ctx, name: p.name, run: p.run}
	if e = os.Mkdir(fresh.root, 0700); e != nil {
		t.Fatal(e)
	}
	for a, b := range map[string]string{"key": "key", "recovery.json": "state.json"} {
		raw, err := os.ReadFile(p.root + "/" + a)
		if err != nil {
			t.Fatal(err)
		}
		if e = os.WriteFile(fresh.root+"/"+b, raw, 0600); e != nil {
			t.Fatal(e)
		}
	}
	meta, err := os.ReadFile(fresh.root + "/state.json")
	if err != nil || !bytes.Contains(meta, []byte(`"ExportVolumes":["data"]`)) {
		t.Fatal("server export missing volume inventory")
	}
	idPath := "/backups/" + p.state.Exported
	if e = os.MkdirAll(fresh.root+"/backups", 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.CopyFS(fresh.root+idPath, os.DirFS(p.root+idPath)); e != nil {
		t.Fatal(e)
	}
	exists = false
	restored, e := fresh.execute(Request{ID: 1, Action: "restore", Revision: p.state.Exported}, nil)
	if e != nil || restored.Status != "Healthy" {
		t.Fatal("portable recovery", e, restored.Status)
	}
	do(Request{Action: "stop"})
	frozen := do(Request{Action: "backup"})
	do(Request{Action: "start"})
	if restored := do(Request{Action: "restore", Revision: frozen.Backups[0]}); restored.Status != "Stopped" || restored.Port != 0 {
		t.Fatal("restore undid intentional stop")
	}
	// Switch from the registry release to a nested Compose project and prove
	// that recovery and rebuild use its frozen context, even after local edits.
	nested := defaults()
	nested.Directory, nested.ClearEnv = "apps/shop", true
	files := map[string]string{
		"compose.yaml":   "services: {web: {build: ./api/, expose: ['80'], volumes: ['data:/data']}}\nvolumes: {data: {}}",
		"api/Dockerfile": "FROM scratch",
	}
	review, e := p.execute(Request{ID: 1, Action: "validate", Options: nested}, source(t, files))
	if e != nil || review.Source != "apps/shop/compose.yaml · web:80" {
		t.Fatal("nested project validation", e)
	}
	do(Request{Action: "deploy", Revision: review.Pending})
	snapshot := do(Request{Action: "backup"}).Backups[0]
	if e := os.Remove(p.root + "/" + review.Pending + "/api/Dockerfile"); e != nil {
		t.Fatal(e)
	}
	if got := do(Request{Action: "restore", Revision: snapshot}); got.Options.Directory != nested.Directory || len(got.EnvKeys) != 0 {
		t.Fatal("restore lost the directory or inherited the old project's variables")
	}
	if got := do(Request{Action: "rebuild"}); got.Options.Directory != nested.Directory || got.Active == review.Pending || got.Status != "Healthy" {
		t.Fatal("nested project rebuild failed")
	}
	if _, e = p.execute(Request{ID: 1, Action: "purge"}, nil); e == nil {
		t.Fatal("allowed active purge")
	}
	do(Request{Action: "remove"})
	do(Request{Action: "purge"})
	if _, e = os.Stat(p.root); !os.IsNotExist(e) {
		t.Fatal("project files remain")
	}
	for _, cmd := range commands {
		if strings.Contains(cmd, "prune") || strings.Contains(cmd, "very-private") {
			t.Fatal(cmd)
		}
	}
}

func TestHTTPReadiness(t *testing.T) {
	r := Release{Options: defaults()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/":
			if req.Method != "HEAD" {
				t.Error("implicit probe must not GET the homepage")
			}
			w.WriteHeader(401)
		case "/ready":
			w.WriteHeader(204)
		case "/redirect":
			http.Redirect(w, req, "/ready", 302)
		default:
			w.WriteHeader(503)
		}
	}))
	defer srv.Close()
	r.HostPort = srv.Listener.Addr().(*net.TCPAddr).Port
	for path, want := range map[string]bool{"": true, "/ready": true, "/redirect": false, "/failed": false} {
		r.Options.Path = path
		if probe(t.Context(), r) != want {
			t.Errorf("unexpected readiness for %q", path)
		}
	}
	r.Options.Path = ""
	srv.Close()
	if probe(t.Context(), r) {
		t.Fatal("accepted closed application port")
	}
}

func TestServiceRecoverySelection(t *testing.T) {
	r := Release{ID: newID(), Options: Options{Primary: "web", Jobs: "migrate"}, Order: []string{"db", "migrate", "web"}, Plan: Plan{Services: map[string]*Service{"db": {}, "migrate": {}, "web": {}}}}
	p := project{root: t.TempDir(), state: state{History: []string{r.ID}}}
	var started []string
	p.run = func(in io.Reader, _ io.Writer, argv ...string) error {
		var replay Plan
		if err := json.NewDecoder(in).Decode(&replay); err != nil || replay.Services["migrate"] != nil || replay.Services["web"] == nil {
			t.Fatal("unexpected replay configuration", err)
		}
		if r.Plan.Services["migrate"] == nil {
			t.Fatal("modified approved release")
		}
		started = argv
		if p.state.Restoring != "" {
			return nil
		}
		return errors.New("stop before readiness")
	}
	if p.activate(r) == nil || !slices.Contains(started, "--no-deps") || slices.Contains(started, "migrate") || !slices.Contains(started, "web") {
		t.Fatal(started)
	}
	p.state.Restoring = newID()
	p.state.Stopped = []string{"db"}
	if p.activate(r) != nil || slices.Contains(started, "db") || slices.Contains(started, "migrate") {
		t.Fatal(started)
	}
}

func TestProjectIdentityAndLimits(t *testing.T) {
	p := project{name: "dcp-12"}
	r := Release{Images: map[string]string{"db": "expected"}, Plan: Plan{Volumes: map[string]map[string]any{"data": {}}, Services: map[string]*Service{"db": {Pids: 64, CPU: 1, Volumes: []string{"data:/db"}}}}, Options: Options{Memory: 512}}
	var c inspected
	c.Image = "expected"
	c.HostConfig.Memory = 512 << 20
	c.HostConfig.PidsLimit = 64
	c.HostConfig.NanoCpus = 1e9
	c.Mounts = append(c.Mounts, struct{ Type, Name, Destination string }{"volume", "dcp-12_data", "/db"})
	if err := p.verify(r, "db", c); err != nil {
		t.Fatal(err)
	}
	r.Plan.Services["db"].Memory = "128m"
	if p.verify(r, "db", c) == nil {
		t.Fatal("service memory exceeded its approved limit")
	}
	c.HostConfig.Memory = 128 << 20
	if e := p.verify(r, "db", c); e != nil {
		t.Fatal(e)
	}
	c.Mounts[0].Destination = "/wrong"
	if p.verify(r, "db", c) == nil {
		t.Fatal("wrong mount destination")
	}
	c.Mounts[0].Destination = "/db"
	c.HostConfig.PidsLimit++
	if p.verify(r, "db", c) == nil {
		t.Fatal("higher process limit")
	}
	c.HostConfig.PidsLimit--
	c.Image = "changed"
	if p.verify(r, "db", c) == nil {
		t.Fatal("changed image")
	}
}

func TestProjectDirectoryBoundary(t *testing.T) {
	o := defaults()
	for _, path := range []string{"", "myapp", "apps/shop-api", "web v2.1/服务"} {
		o.Directory = path
		if err := (Request{ID: 1, Action: "validate", Options: o}).Check(); err != nil {
			t.Errorf("%q: %v", path, err)
		}
	}
	for _, path := range []string{"/etc", ".", "..", "../sibling", "a/../b", "a//b", "a/", "a/.ssh", ".git/source", "keys.pem/app", "x\\y", "bad\nfolder", "a\x00b", strings.Repeat("a", 256)} {
		o.Directory = path
		if o.check() == nil {
			t.Errorf("accepted %q", path)
		}
	}
	o.Directory = "app"
	o.File = "image"
	o.Image = "nginx:alpine"
	if o.check() == nil {
		t.Fatal("registry image accepted a directory")
	}
	if (Request{ID: 1, Action: "sources", Options: Options{Directory: "app"}}).Check() == nil {
		t.Fatal("scan accepted a path")
	}
}

func TestSelectedProjectSnapshot(t *testing.T) {
	p := project{ctx: t.Context(), name: "dcp-3", root: t.TempDir(), run: func(io.Reader, io.Writer, ...string) error { return nil }}
	if err := p.open(); err != nil {
		t.Fatal(err)
	}
	o := defaults()
	o.Directory = "apps/shop"
	o.Env = "TOKEN=test-only"
	// The archive is rooted at the selected directory, even on rebuild.
	files := map[string]string{"compose.yml": "services: {web: {build: ./api, expose: ['8080']}}", "api/Dockerfile": "FROM scratch", "Dockerfile": "FROM scratch\nEXPOSE 9000"}
	if err := p.stage(o, source(t, files)); err != nil {
		t.Fatal(err)
	}
	s, err := p.view(Request{Action: "status"})
	if err != nil || s.Source != "apps/shop/compose.yml · web:8080" || s.Options.Directory != o.Directory || s.Options.Env != "" {
		t.Fatalf("wrong review %q: %v", s.Source, err)
	}
	r, err := p.load(s.Pending)
	if err != nil || r.Options.File != "compose.yml" || r.Plan.Services["web"].Build != "api" {
		t.Fatal("wrong context", err)
	}
	clone, err := compile(filepath.Join(p.root, r.ID), p.name, newID(), r.Options)
	if err != nil || clone.Options.Directory != o.Directory || clone.Options.Port != 8080 {
		t.Fatal("frozen rebuild", err)
	}
	files["docker-compose.yaml"] = files["compose.yml"]
	if p.stage(o, source(t, files)) == nil || p.state.Pending != r.ID {
		t.Fatal("ambiguous validation replaced pending release")
	}
	p.state.Active, p.state.Pending = r.ID, ""
	o.Env = ""
	o.File = "Dockerfile"
	o.Directory = "apps/another"
	if err := p.stage(o, source(t, files)); err == nil || !strings.Contains(err.Error(), "saved variables") {
		t.Fatal("inherited variables across directories", err)
	}
	o.ClearEnv = true
	if err := p.stage(o, source(t, files)); err != nil {
		t.Fatal(err)
	}
	r, err = p.load(p.state.Pending)
	if err != nil || r.Options.Port != 9000 || r.Options.Env != "" || r.Options.Directory != o.Directory {
		t.Fatal("explicit Dockerfile selection", err)
	}
}

func TestPurgeChecksEveryVolumeBeforeRemoval(t *testing.T) {
	for _, issue := range []string{"owner", "attached", "invalid"} {
		t.Run(issue, func(t *testing.T) {
			p := project{root: t.TempDir(), name: "dcp-42", ctx: t.Context()}
			p.state.Volumes = []string{"data", "cache"}
			if issue == "invalid" {
				p.state.Volumes[1] = "../bad"
			}
			p.run = func(_ io.Reader, out io.Writer, args ...string) error {
				last := args[len(args)-1]
				switch args[0] + " " + args[1] {
				case "ps -aq":
					if last == "volume=dcp-42_cache" && issue == "attached" {
						fmt.Fprint(out, "foreign-container")
					}
				case "volume ls":
					fmt.Fprint(out, strings.TrimSuffix(strings.TrimPrefix(last, "name=^"), "$"))
				case "volume inspect":
					if issue == "owner" && last == "dcp-42_cache" {
						fmt.Fprint(out, "other")
					} else {
						fmt.Fprint(out, p.name)
					}
				default:
					t.Fatalf("unexpected mutation or command %v", args)
				}
				return nil
			}
			if err := p.action(Request{ID: 42, Action: "purge"}, nil); err == nil {
				t.Fatal("unsafe purge allowed")
			}
		})
	}
}

func TestComposeInheritsTimezoneWithoutChangingSavedPlan(t *testing.T) {
	r := Release{HostPort: 10244, Options: Options{Primary: "app", Port: 8080}, Plan: Plan{Services: map[string]*Service{
		"app":    {Environment: map[string]string{"FOO": "example"}},
		"db":     {Environment: map[string]any{"TZ": "UTC"}},
		"worker": {},
	}}}
	r.Images = map[string]string{"app": "img", "db": "img", "worker": "worker"}
	baked, e := r.configWithZone("Asia/Kolkata", []string{"worker:TZ"})
	if e != nil || bytes.Contains(baked, []byte("Kolkata")) {
		t.Fatal("image timezone overwritten")
	}
	for _, zone := range []string{"Asia/Kolkata", "America/New_York"} {
		data, err := r.configWithZone(zone, []string{"img", "worker"})
		if err != nil {
			t.Fatal(err)
		}
		var p Plan
		if err := json.Unmarshal(data, &p); err != nil {
			t.Fatal(err)
		}
		for name, s := range p.Services {
			want := zone
			if name == "db" {
				want = "UTC"
			}
			if s.Environment.(map[string]any)["TZ"] != want {
				t.Fatalf("wrong zone for %s", name)
			}
		}
		if p.Services["app"].Environment.(map[string]any)["FOO"] != "example" || len(p.Services["app"].Ports) != 1 {
			t.Fatal("lost environment or port")
		}
		if len(r.Plan.Services["app"].Environment.(map[string]string)) != 1 || r.Plan.Services["worker"].Environment != nil {
			t.Fatal("mutated saved release")
		}
	}
}
