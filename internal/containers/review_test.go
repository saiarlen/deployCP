package containers

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestReviewPreservesEncryptedOverridesAndRejectsStaleDeploy(t *testing.T) {
	p := project{root: t.TempDir(), name: "dcp-1", run: func(io.Reader, io.Writer, ...string) error { return nil }}
	if err := p.open(); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"compose.yaml": "services:\n  web: {build: ., expose: [8080]}\n  db: {image: 'mysql:8.4', expose: [3306], environment: {DATA: '${DATA}'}}\n", "Dockerfile": "FROM scratch", "settings.py": "old", "remove": "file", ".env": "SECRET=private"}
	o := defaults()
	o.Env = "web.ONE=abc\nweb.TWO=unchanged\ndb.DELETE=this"
	o.Vars = "DATA=keepthis"
	if err := p.stage(o, source(t, files)); err != nil {
		t.Fatal(err)
	}
	p.state.Active = p.state.Pending
	p.state.Pending = ""
	o = defaults()
	o.MergeEnv = true
	o.Env = "web.ONE=updated"
	o.RemoveEnv = "db.DELETE"
	o.LogSize = 4
	o.LogFiles = 5
	files["settings.py"] = "new"
	files["added"] = "new"
	delete(files, "remove")
	if err := p.stage(o, source(t, files)); err != nil {
		t.Fatal(err)
	}
	r, err := p.load(p.state.Pending)
	if err != nil {
		t.Fatal(err)
	}
	if r.Options.Primary != "web" || r.Options.Port != 8080 || r.Options.Vars != "DATA=keepthis" || r.Options.Env != "web.TWO=unchanged\nweb.ONE=updated" || r.Options.MergeEnv || r.Options.RemoveEnv != "" {
		t.Fatal("merge failed")
	}
	if got := r.Review; got == nil || got.Count != 3 || !slices.Equal(got.Changes, []string{"Added  added", "Modified  settings.py", "Deleted  remove"}) {
		t.Fatalf("review: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(p.root, r.ID, ".env")); !os.IsNotExist(err) {
		t.Fatal("included .env")
	}
	b, _ := r.config()
	if !bytes.Contains(b, []byte("\"max-size\":\"4m\"")) || !bytes.Contains(b, []byte("\"max-file\":\"5\"")) {
		t.Fatal("log limits not applied")
	}
	var summary Summary
	summary.publicOptions(r.Options)
	b, _ = json.Marshal(summary)
	if bytes.Contains(b, []byte("unchanged")) || bytes.Contains(b, []byte("keepthis")) {
		t.Fatal("returned stored values")
	}
	o.MergeFrom = r.ID
	o.Env = ""
	o.RemoveEnv = ""
	if e := p.stage(o, source(t, files)); e != nil {
		t.Fatal(e)
	}
	again, e := p.load(p.state.Pending)
	if e != nil || again.Options.Env != r.Options.Env || again.Options.Vars != r.Options.Vars || again.Options.MergeFrom != "" {
		t.Fatal("re-check lost or exposed edited values")
	}
	if p.stage(o, source(t, files)) == nil {
		t.Fatal("accepted a replaced variable review")
	}
	r = again
	o.MergeFrom = ""
	o.RemoveEnv = "missing"
	if err := p.stage(o, source(t, files)); err == nil || p.state.Pending != r.ID {
		t.Fatal("invalid edit consumed prior review")
	}
	p.state.Active = newID()
	if err := p.deploy(r.ID, false); err == nil || !strings.Contains(err.Error(), "live release changed") {
		t.Fatal("stale review accepted")
	}
	if err := p.action(Request{Action: "validate", Revision: r.Review.Base, Options: defaults()}, nil); err == nil || !strings.Contains(err.Error(), "live release changed") {
		t.Fatal("stale configuration accepted")
	}
}

func TestReviewRejectsAmbiguousTargetAndInvalidLimits(t *testing.T) {
	dir := t.TempDir()
	content := "services: {web: {image: nginx, expose: ['80']}, app: {image: backend, expose: ['8000']}}"
	if e := os.WriteFile(filepath.Join(dir, "compose.yml"), []byte(content), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := compile(dir, "dcp-1", newID(), defaults()); e == nil || !strings.Contains(e.Error(), "primary service") {
		t.Fatal("guessed HTTP target")
	}
	for _, change := range []func(*Options){
		func(o *Options) { o.LogSize = 51 }, func(o *Options) { o.LogFiles = 11 }, func(o *Options) { o.LogFiles = -1 },
		func(o *Options) { o.MergeEnv = true; o.ClearEnv = true }, func(o *Options) { o.RemoveEnv = "web.KEY" },
	} {
		o := defaults()
		change(&o)
		if o.check() == nil {
			t.Fatal("accepted invalid settings")
		}
	}
}

func TestDockerLogsIsolationAndMasking(t *testing.T) {
	r := Release{Plan: Plan{Services: map[string]*Service{"web": {Environment: map[string]string{"API": "sensitive", "FLAG": "1"}}, "db": {}}}}
	rows := []Row{{Name: "web", ID: strings.Repeat("a", 64)}, {Name: "db", ID: strings.Repeat("b", 64)}}
	calls := 0
	p := project{run: func(_ io.Reader, w io.Writer, args ...string) error {
		calls++
		if args[0] != "logs" || !slices.Contains(args, "--since") || !slices.Contains(args, "--until") || slices.Contains(args, "--tail") {
			t.Fatal(args)
		}
		if args[len(args)-1] == rows[0].ID {
			io.WriteString(w, "2026-12-31T20:30:02.000000000Z GET /api/v1/kyc/check?pan=ABCDE")
			io.WriteString(w, "1234F&other=hide HTTP/1.1 401 sensitive DEBUG=1\n")
		} else {
			io.WriteString(w, "2026-12-31T20:30:01.000000000Z ABCDE1234F password=never\n")
		}
		return nil
	}}
	req := Request{Action: "logs", ID: 1, Lines: 100, LogQuery: LogQuery{All: true, Since: 10, Until: 30}}
	text, _, e := p.containerLogs(r, rows, req, nil)
	if e != nil || calls != 2 || !strings.HasPrefix(text, "2026-12-31T20:30:01.000000000Z [db]") || !strings.Contains(text, "[web]") {
		t.Fatal("service ordering or timestamp", text, e)
	}
	if !strings.Contains(text, "GET /api/v1/kyc/check?") || !strings.Contains(text, " 401 ") || !strings.Contains(text, "DEBUG=[hidden]") {
		t.Fatal("lost searchable route, status or flag masking", text)
	}
	for _, value := range []string{"ABCDE", "hide", "sensitive", "never"} {
		if strings.Contains(text, value) {
			t.Fatal("exposed log data")
		}
	}
	req.All = false
	req.Service = "unknown"
	if _, _, e := p.containerLogs(r, rows, req, nil); e == nil || calls != 2 {
		t.Fatal("read unknown service")
	}
	req.Service = "web"
	req.Download = true
	var dump bytes.Buffer
	if _, _, e := p.containerLogs(r, rows, req, &dump); e != nil || calls != 3 || !strings.Contains(dump.String(), "?[hidden]") {
		t.Fatal("selected download", e)
	}
	for _, invalid := range []LogQuery{{All: true}, {Since: 50, Until: 10}, {Since: -1}, {Release: "invalid"}} {
		req.LogQuery = invalid
		if req.Check() == nil {
			t.Fatalf("accepted invalid log query %+v", invalid)
		}
	}
}

func TestDockerLogsQuotedAndPrefixedFields(t *testing.T) {
	r := Release{Options: Options{Vars: "FLAG=1\nVALUE=token\nTEXT=hidden?key=private"}}
	for _, line := range []string{
		`{"password":"with spaces and \"private\"","uid":401}`,
		"Authorization: Bearer private", "access_token=private",
		"DB_PASSWORD='my private word'", "token=private", "hidden?key=private",
		"Cookie: sid=private; flag=1", "Set-Cookie: session=private", "postgres://user:private@localhost/db",
	} {
		if got := redact(r, line); strings.Contains(got, "private") || !strings.Contains(got, "[hidden]") {
			t.Fatalf("unmasked field %q", got)
		}
	}
}

func TestReviewVariablePatchAndSourceBoundary(t *testing.T) {
	o := defaults()
	o.MergeEnv = true
	o.RemoveEnv = "LAST"
	o.RemoveVars = "DROP"
	if e := mergeVariables(&o, Options{Env: "KEEP=preserved\r\nLAST=x", Vars: "KEEP=y\r\nDROP=x"}); e != nil || o.Env != "KEEP=preserved" || o.Vars != "KEEP=y" {
		t.Fatal("CRLF variables corrupted", e)
	}
	o = defaults()
	o.MergeEnv = true
	if (Request{ID: 1, Action: "validate", Options: o}).Check() == nil {
		t.Fatal("unversioned edit accepted")
	}
	p := project{root: t.TempDir(), name: "dcp-1", run: func(io.Reader, io.Writer, ...string) error { return nil }}
	if e := p.open(); e != nil {
		t.Fatal(e)
	}
	o = defaults()
	o.File, o.Image, o.Port, o.Env = "image", "sample/server:1", 8080, "PRIVATE=saved"
	if e := p.stage(o, nil); e != nil {
		t.Fatal(e)
	}
	p.state.Active, p.state.Pending = p.state.Pending, ""
	o.Env = ""
	o.MergeEnv = true
	o.Image = "sample/server:2"
	if e := p.stage(o, nil); e != nil {
		t.Fatal(e)
	}
	pending := p.state.Pending
	r, e := p.load(pending)
	if e != nil || r.Options.Env != "PRIVATE=saved" {
		t.Fatal("tag update dropped variables", e)
	}
	o.Image = "another/server:2"
	if e := p.stage(o, nil); e == nil || p.state.Pending != pending {
		t.Fatal("unexpected transfer to other image")
	}
	o.Image, o.File = "", "Dockerfile"
	if e := p.stage(o, source(t, map[string]string{"Dockerfile": "FROM scratch"})); e == nil {
		t.Fatal("unexpected transfer to local root")
	}
	o.MergeEnv, o.ClearEnv = false, true
	if e := p.stage(o, source(t, map[string]string{"Dockerfile": "FROM scratch"})); e != nil {
		t.Fatal(e)
	}
	r, e = p.load(p.state.Pending)
	if e != nil || r.Options.Env != "" {
		t.Fatal("explicit clear did not work", e)
	}
}

func TestDeploymentLogExport(t *testing.T) {
	p := project{ctx: t.Context(), root: t.TempDir()}
	data := "2026-12-29T23:59:59Z yesterday\n" + strings.Repeat("2026-12-30T00:00:00Z token=private\n", 175) + "2026-12-31T00:00:00Z tomorrow\n"
	if err := os.WriteFile(filepath.Join(p.root, "operation.log"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	req := Request{Action: "logs", ID: 1, Lines: 100, LogQuery: LogQuery{Deployment: true, Since: 1798588800, Until: 1798675200}}
	if err := req.Check(); err != nil {
		t.Fatal(err)
	}
	s, err := p.view(req)
	if err != nil || !s.Truncated || strings.Count(s.Logs, "[hidden]") != 100 {
		t.Fatalf("preview %v %d", err, len(s.Logs))
	}
	req.Download = true
	var b bytes.Buffer
	if _, err := p.viewLogs(req, &b); err != nil || strings.Count(b.String(), "[hidden]") != 175 || strings.Contains(b.String(), "private") {
		t.Fatal(err, b.Len())
	}
	req.All = true
	if req.Check() == nil {
		t.Fatal("ambiguous source")
	}
}

func TestContainerLogPreviewAndRetention(t *testing.T) {
	r := Release{Plan: Plan{Services: map[string]*Service{"web": {}}}}
	rows := []Row{{Name: "web"}}
	req := Request{Action: "logs", Service: "web", Lines: 100}
	line := strings.Repeat("x", 70000) + "\n"
	p := project{run: func(_ io.Reader, w io.Writer, args ...string) error { _, err := io.WriteString(w, line); return err }}
	if _, _, err := p.containerLogs(r, rows, req, nil); err == nil {
		t.Fatal("missing container reported an empty log")
	}
	rows[0].ID = strings.Repeat("b", 64)
	preview, clipped, err := p.containerLogs(r, rows, req, nil)
	if err != nil || !clipped || !strings.Contains(preview, "oversized") {
		t.Fatal("missing preview explanation", err)
	}
	req.Download = true
	var out bytes.Buffer
	if _, _, err = p.containerLogs(r, rows, req, &out); err != nil || out.String() != line {
		t.Fatal("download lost the long log line", err)
	}
}
