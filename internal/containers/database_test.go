package containers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const dbCompose = `services:
  web:
    image: python:3
    environment:
      PASSWORD: "${DB_PASSWORD}"
      HOST: db
  db:
    image: docker.io/library/postgres:17
    environment:
      - POSTGRES_PASSWORD=${DB_PASSWORD}
  cache:
    image: redis:7
`

func TestScopedVariables(t *testing.T) {
	dir := t.TempDir()
	o := defaults()
	o.Primary = "web"
	o.Port = 8080
	secret := "private$#=${literal}"
	o.Vars = "DB_PASSWORD=" + secret + "\r\nOTHER=hidden-value"
	o.Env = "HOST=updated\ndb.POSTGRES_USER=app\ncache.TAG=one"
	parse := func(body string, opts Options) (Release, error) {
		if e := os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte(body), 0600); e != nil {
			t.Fatal(e)
		}
		return compile(dir, "dcp-1", newID(), opts)
	}
	r, e := parse(dbCompose, o)
	if e != nil {
		t.Fatal(e)
	}
	env := func(k string) map[string]string { return r.Plan.Services[k].Environment.(map[string]string) }
	if env("web")["HOST"] != "updated" || env("web")["PASSWORD"] != secret || env("db")["POSTGRES_PASSWORD"] != secret || env("db")["POSTGRES_USER"] != "app" || len(env("cache")) != 1 || env("cache")["TAG"] != "one" {
		t.Fatal("missing or leaked environment")
	}
	if r.Databases["db"] != "postgres" || r.Databases["cache"] != "redis" || len(r.Databases) != 2 {
		t.Fatal(r.Databases)
	}
	var s Summary
	s.publicOptions(o)
	data, _ := json.Marshal(s)
	if bytes.Contains(data, []byte("private")) || bytes.Contains(data, []byte("hidden-value")) || len(s.EnvKeys) != 3 || len(s.VarKeys) != 2 || s.Options.Env != "" || s.Options.Vars != "" {
		t.Fatal("exposed variables")
	}
	if text := redact(r, secret+" hidden-value"); strings.Contains(text, "private") || strings.Contains(text, "hidden-value") {
		t.Fatal("unredacted secret")
	}
	data, _ = r.config()
	if !bytes.Contains(data, []byte("private$$#=$${literal}")) {
		t.Fatal("dollars not escaped")
	}
	for _, mutate := range []func(*Options){
		func(o *Options) { o.Env = "other.SECRET=1" }, func(o *Options) { o.Env = "A=1\nweb.A=2" }, func(o *Options) { o.Vars = "" }, func(o *Options) { o.Vars += "\nDB_PASSWORD=duplicate" }, func(o *Options) { o.ClearEnv = true }, func(o *Options) { o.Primary = "db" }, func(o *Options) { o.Vars += strings.Repeat("a", 16385) },
	} {
		bad := o
		mutate(&bad)
		if _, e := parse(dbCompose, bad); e == nil {
			t.Fatal("invalid variables accepted")
		}
	}
	for _, body := range []string{strings.Replace(dbCompose, "python:3", "${DB_PASSWORD}", 1), strings.Replace(dbCompose, "${DB_PASSWORD}", "${DB_PASSWORD:-secret}", 1), strings.Replace(dbCompose, "python:3", "python:3\n    command: '${DB_PASSWORD}'", 1)} {
		if _, e := parse(body, o); e == nil {
			t.Fatal("invalid substitution accepted")
		}
	}
	if _, e := envMap(map[string]any{"A": strings.Repeat("${X}", 8)}, map[string]string{"X": strings.Repeat("x", 16384)}, nil); e == nil {
		t.Fatal("expansion limit")
	}
	if databaseImage("other/postgres:17") != "" || databaseImage("mysql:8") != "mysql" || databaseImage("mariadb@sha256:"+strings.Repeat("a", 64)) != "mariadb" {
		t.Fatal("image identity")
	}
}

func TestDatabaseClients(t *testing.T) {
	for _, engine := range []string{"postgres", "mysql", "mariadb", "redis"} {
		d := Database{Engine: engine, User: "app", Name: "store", Password: "$uper-private", Mode: "tables"}
		if engine == "redis" {
			d.Mode = "info"
			d.Name = ""
		}
		if !d.valid() {
			t.Fatal(engine)
		}
		cmd, _ := d.client()
		args := strings.Join(cmd, " ")
		if !strings.Contains(args, "127.0.0.1") || strings.Contains(args, d.Password) {
			t.Fatal("unsafe client")
		}
		if engine == "redis" {
			d.Mode = "query"
			if d.valid() {
				t.Fatal("redis SQL accepted")
			}
			continue
		}
		if engine != "postgres" && (!strings.Contains(args, "--binary-mode") || !strings.Contains(args, "--local-infile=0")) {
			t.Fatal("unsafe mysql client")
		}
		d.Mode = "preview"
		d.Table = "orders"
		in, e := d.input(nil)
		if e != nil {
			t.Fatal(e)
		}
		b, _ := io.ReadAll(in)
		if !bytes.Contains(b, []byte("LIMIT 100")) || !strings.HasPrefix(string(b), d.Password+"\n") {
			t.Fatal("preview")
		}
		d.Table = "orders;"
		if d.valid() {
			t.Fatal("invalid table")
		}
		d.Table = ""
		d.Mode = "import"
		for _, bad := range []string{" ", "a\x00b", strings.Repeat("x", MaxSQL+1)} {
			if _, e := d.input(strings.NewReader(bad)); e == nil {
				t.Fatal("invalid sql accepted")
			}
		}
		d.Password = "line\nbreak"
		if d.valid() {
			t.Fatal("multiline password")
		}
	}
}

func TestDatabaseScope(t *testing.T) {
	root := t.TempDir()
	p := project{ctx: t.Context(), name: "dcp-1", root: root}
	if e := p.open(); e != nil {
		t.Fatal(e)
	}
	o := defaults()
	o.Port = 8080
	o.Primary = "web"
	o.Vars = "DB_PASSWORD=sample-secret"
	if e := os.WriteFile(filepath.Join(root, "compose.yaml"), []byte(dbCompose), 0600); e != nil {
		t.Fatal(e)
	}
	r, e := compile(root, p.name, newID(), o)
	if e != nil {
		t.Fatal(e)
	}
	id := strings.Repeat("a", 64)
	img := "sha256:" + id
	r.Images = map[string]string{"db": img}
	p.state.Active = r.ID
	if e = p.store(r); e != nil {
		t.Fatal(e)
	}
	enc, e := os.ReadFile(filepath.Join(root, r.ID+".enc"))
	if e != nil || bytes.Contains(enc, []byte("sample-secret")) {
		t.Fatal("unencrypted release")
	}
	sock, err := os.CreateTemp("", "dc")
	if err != nil {
		t.Fatal(err)
	}
	sock.Close()
	os.Remove(sock.Name())
	l, err := net.Listen("unix", sock.Name())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_HOST", "unix://"+sock.Name())
	obj := inspected{ID: id, Image: img}
	obj.State.Status = "running"
	obj.Config.Labels = map[string]string{"com.docker.compose.project": p.name, "com.docker.compose.service": "db"}
	obj.HostConfig.Memory = 512 << 20
	obj.HostConfig.NanoCpus = 1e9
	obj.HostConfig.PidsLimit = 256
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { json.NewEncoder(w).Encode(obj) })}
	go server.Serve(l)
	defer server.Close()
	var input, cmd string
	calls := 0
	p.run = func(in io.Reader, out io.Writer, args ...string) error {
		switch args[0] {
		case "ps":
			fmt.Fprint(out, id)
		case "exec":
			calls++
			cmd = strings.Join(args, " ")
			b, _ := io.ReadAll(in)
			input = string(b)
			if strings.Contains(cmd, "pg_dump") {
				fmt.Fprint(out, "SELECT 1;")
			} else {
				fmt.Fprint(out, strings.Repeat("a", 40000))
			}
		default:
			t.Fatal(args[0])
		}
		return nil
	}
	req := Request{Action: "database", ID: 1, Revision: r.ID, Service: "db", DB: Database{Engine: "postgres", User: "postgres", Name: "store", Password: "sample-secret", Mode: "query"}}
	s, e := p.database(req, strings.NewReader("SELECT 1;"))
	if e != nil {
		t.Fatal(e)
	}
	if !s.Truncated || len(s.Result) != 32768 || !strings.HasPrefix(input, "sample-secret\n\\restrict ") || !strings.Contains(input, "SELECT 1;") || strings.Contains(cmd, "sample-secret") || strings.Contains(cmd, "SELECT") || !strings.Contains(cmd, "exec -i --user postgres "+id) {
		t.Fatal("unsafe execution or truncation")
	}
	req.DB.Mode = "export"
	var dump bytes.Buffer
	if _, e := p.database(req, &dump); e != nil || dump.String() != "SELECT 1;" {
		t.Fatal("export", e)
	}
	req.DB.Mode = "tables"
	for _, mutate := range []func(*Request){
		func(q *Request) { q.Revision = "1827791095001" }, func(q *Request) { q.ID = 2 }, func(q *Request) { q.DB.Engine = "mysql" }, func(q *Request) { q.Service = "web" }, func(q *Request) { q.DB.Password = "wrong" }, func(q *Request) { q.DB.User = "other" }, func(q *Request) { p.state.Interrupted = "pending" }, func(q *Request) { p.state.Stopped = []string{"db"} },
	} {
		bad := req
		mutate(&bad)
		if _, e := p.database(bad, nil); e == nil {
			t.Fatal("unapproved service")
		}
		p.state.Interrupted = ""
		p.state.Stopped = nil
	}
	r.Images["db"] = "drift"
	if e = p.store(r); e != nil {
		t.Fatal(e)
	}
	if _, e := p.database(req, nil); e == nil || calls != 2 {
		t.Fatal("unexpected execution")
	}
}

func TestPGImport(t *testing.T) {
	data := "INSERT INTO a VALUES ('a\n\\restrict data\nb');\n--\n"
	raw := "--\n-- PostgreSQL database dump\n--\n\n\\restrict Key123\n" + data + "-- PostgreSQL database dump complete\n--\n\n\\unrestrict Key123\n\n"
	if pgImport(raw) != data || pgImport(data) != data {
		t.Fatal("import changed data")
	}
	bad := strings.Replace(raw, "Key123", "Key456", 1)
	if pgImport(bad) != bad {
		t.Fatal("unmatched guard ignored")
	}
}

func TestApplicationDatabaseSnapshot(t *testing.T) {
	guide, e := os.ReadFile("../../docs/docker-hosting.md")
	if e != nil {
		t.Fatal(e)
	}
	_, example, ok := strings.Cut(string(guide), "## Connect a Python app")
	if !ok {
		t.Fatal("guide missing")
	}
	_, example, _ = strings.Cut(example, "```yaml\n")
	example, _, _ = strings.Cut(example, "```")
	p := project{ctx: t.Context(), name: "dcp-1", root: t.TempDir(), run: func(io.Reader, io.Writer, ...string) error { return nil }}
	if e = p.open(); e != nil {
		t.Fatal(e)
	}
	o := defaults()
	o.Primary = "web"
	o.Port = 8000
	o.File = "compose.yaml"
	o.Env = "web.LOG_LEVEL=info"
	o.Vars = "DB_PASSWORD=test-password"
	stage := func(body string) error {
		return p.stage(o, source(t, map[string]string{"compose.yaml": body, "Dockerfile": "FROM scratch\n"}))
	}
	if e = stage(example); e != nil {
		t.Fatal(e)
	}
	p.state.Active = p.state.Pending
	p.state.Pending = ""
	o.Env = ""
	o.Vars = ""
	if e = stage(example); e != nil {
		t.Fatal(e)
	}
	r, e := p.load(p.state.Pending)
	if e != nil {
		t.Fatal(e)
	}
	if r.Options.Env != "web.LOG_LEVEL=info" || r.Options.Vars != "DB_PASSWORD=test-password" || r.Databases["db"] != "postgres" {
		t.Fatal("active values not inherited")
	}
	o.ClearEnv = true
	if stage(example) == nil || p.state.Pending != r.ID {
		t.Fatal("missing variable replaced pending revision")
	}
	if e = stage("services: {web: {image: nginx}}"); e != nil {
		t.Fatal(e)
	}
	cleared, e := p.load(p.state.Pending)
	if e != nil || cleared.Options.Env != "" || cleared.Options.Vars != "" {
		t.Fatal("clear failed", e)
	}
}

func TestVariableSources(t *testing.T) {
	if _, err := envMap([]any{"TOKEN=one", "TOKEN=two"}, nil, nil); err == nil {
		t.Fatal("ambiguous secret")
	}
	o := defaults()
	o.Port = 80
	o.File = "image"
	o.Image = "nginx"
	o.Vars = "PASSWORD=unused"
	if _, err := compile(t.TempDir(), "dcp-1", newID(), o); err == nil {
		t.Fatal("ignored compose-only variable")
	}
	d := Database{Engine: "mysql", User: "app", Name: "shop", Password: "\xff", Mode: "tables"}
	if d.valid() {
		t.Fatal("invalid password encoding")
	}
}
