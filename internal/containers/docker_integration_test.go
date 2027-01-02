package containers

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Opt-in local engine smoke test. Only the Compose and release path is
// exercised here. Production worker admission still requires rootless Docker.
func TestLocalDockerReleases(t *testing.T) {
	if os.Getenv("DEPLOYCP_DOCKER_LAB") != "1" {
		t.Skip("set DEPLOYCP_DOCKER_LAB=1 on a disposable local Docker engine")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	socket, err := exec.CommandContext(ctx, "docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}").Output()
	if err != nil || !strings.HasPrefix(strings.TrimSpace(string(socket)), "unix:///") {
		t.Fatal("a local Unix Docker endpoint is required")
	}
	t.Setenv("DOCKER_HOST", strings.TrimSpace(string(socket)))
	t.Setenv("DOCKER_CONTEXT", "")
	p := project{root: t.TempDir(), name: "dcp143lab" + newID(), ctx: ctx}
	p.run = func(in io.Reader, out io.Writer, args ...string) error {
		cmd := exec.CommandContext(ctx, "docker", args...)
		cmd.Dir = p.root
		cmd.Stdin = in
		cmd.Stdout = out
		if args[0] == "compose" || args[0] == "logs" {
			cmd.Stderr = out
		} else {
			cmd.Stderr = os.Stderr
		}
		return cmd.Run()
	}
	if e := p.open(); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(p.root, "empty.env"), nil, 0600); e != nil {
		t.Fatal(e)
	}
	var live Release
	var tags []string
	defer func() {
		if live.ID != "" {
			if e := p.compose(live, "down", "--remove-orphans"); e != nil {
				t.Error(e)
			}
		}
		for _, tag := range tags {
			if _, e := p.output("image", "rm", tag); e != nil {
				t.Log(e)
			}
		}
	}()
	check := func(err error) {
		if err != nil {
			b, _ := os.ReadFile(p.root + "/operation.log")
			t.Fatalf("%v\n%s", err, b)
		}
	}
	upload := func(content string) Release {
		o := defaults()
		o.LogSize, o.LogFiles = 2, 2
		o.Grace = 18
		check(p.stage(o, source(t, map[string]string{
			"compose.yaml": "services:\n  web: {build: ., expose: [80], depends_on: [worker]}\n  worker: {image: 'nginx:1.28-alpine'}\n",
			"Dockerfile":   "FROM nginx:1.28-alpine\nCOPY settings.py /usr/share/nginx/html/index.html\nEXPOSE 80\n",
			"settings.py":  content,
		})))
		r, e := p.load(p.state.Pending)
		check(e)
		for _, name := range r.Order {
			tags = append(tags, "dcp-local/"+p.name+"-"+name+":"+r.ID)
		}
		return r
	}
	get := func(want string) {
		url := fmt.Sprintf("http://127.0.0.1:%d/?pan=ABCDE1234F", live.HostPort)
		client := http.Client{Timeout: 4 * time.Second}
		res, e := client.Get(url)
		check(e)
		defer res.Body.Close()
		b, e := io.ReadAll(res.Body)
		check(e)
		if string(b) != want {
			t.Fatalf("live response %q, wanted %q", b, want)
		}
	}
	first := upload("old")
	live = first
	check(p.deploy(first.ID, false))
	get("old")
	updated := upload("new")
	if updated.Review.Count != 1 || !strings.Contains(updated.Review.Changes[0], "settings.py") {
		t.Fatal(updated.Review)
	}
	get("old")
	check(p.deploy(updated.ID, false))
	live = updated
	get("new")
	s, e := p.view(Request{ID: 1, Action: "logs", Service: "web", Lines: 100})
	check(e)
	if !strings.Contains(s.Logs, "?[hidden]") || strings.Contains(s.Logs, "ABCDE1234F") {
		t.Fatal("query masking failed")
	}
	var export strings.Builder
	_, e = p.viewLogs(Request{ID: 1, Action: "logs", Lines: 100, LogQuery: LogQuery{All: true, Download: true, Since: time.Now().Add(-time.Hour).Unix()}}, &export)
	check(e)
	if !strings.Contains(export.String(), "[web]") || !strings.Contains(export.String(), "[worker]") || strings.Contains(export.String(), "ABCDE1234F") {
		t.Fatal("export did not include redacted service output")
	}
	if strings.Count(export.String(), "HEAD / HTTP/") != strings.Count(s.Logs, "HEAD / HTTP/") {
		t.Fatal("downloading logs generated a new application request")
	}
	// Push the first access outside Docker's most recent 100 lines.
	var until int64
	for _, line := range strings.Split(s.Logs, "\n") {
		if strings.Contains(line, "?[hidden]") {
			stamp, _, _ := strings.Cut(line, " ")
			at, err := time.Parse(time.RFC3339Nano, stamp)
			check(err)
			until = at.Unix() + 1
		}
	}
	time.Sleep(1200 * time.Millisecond)
	for range 105 {
		get("new")
	}
	older, e := p.view(Request{ID: 1, Action: "logs", Service: "web", Lines: 100, LogQuery: LogQuery{Until: until}})
	check(e)
	if until == 0 || strings.Count(older.Logs, "?[hidden]") != 1 {
		t.Fatal("historical log preview lost the selected time window")
	}
	export.Reset()
	_, e = p.viewLogs(Request{ID: 1, Action: "logs", Service: "web", Lines: 100, LogQuery: LogQuery{Download: true, Since: time.Now().Add(-time.Hour).Unix(), Until: time.Now().Add(time.Hour).Unix()}}, &export)
	check(e)
	if strings.Count(export.String(), "?[hidden]") != 106 {
		t.Fatal("ranged archive lost lines outside the preview")
	}
	export.Reset()
	_, e = p.viewLogs(Request{ID: 1, Action: "logs", Lines: 100, LogQuery: LogQuery{Deployment: true, Download: true, Since: time.Now().Add(-time.Hour).Unix()}}, &export)
	check(e)
	if export.Len() == 0 {
		t.Fatal("missing dated operation output")
	}
	updated, e = p.load(updated.ID)
	check(e)
	dep := Request{ID: 1, Action: "stop", Service: "worker"}
	if e := p.update(updated, dep); e == nil || !strings.Contains(e.Error(), "required by web") {
		t.Fatal("stopped a dependency without confirmation")
	}
	check(p.update(updated, Request{ID: 1, Action: "stop"}))
	check(p.update(updated, Request{ID: 1, Action: "start"}))
	check(p.waitReady(updated))
	get("new")
	check(p.deploy(first.ID, true))
	live = first
	get("old")
}
