package hostops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManagedProcessCommands(t *testing.T) {
	a := Runtime{SiteRef: SiteRef{ID: 13, Domain: "api.example.test"}, Kind: "python", Version: "python3.11", Manager: "gunicorn", Entry: "pkg.main:app", Port: 18000, Workers: 2, Timeout: 60, WorkerClass: "gthread", Memory: "128M"}
	verify := func(a Runtime, want ...string) {
		t.Helper()
		for _, op := range []string{"site-runtime", "runtime-prepare", "runtime-edit"} {
			if (Request{Operation: op, Runtime: &a}).validate() != nil {
				t.Fatalf("valid %s %s refused", op, a.Manager)
			}
		}
		unit := a.service("dcp13")
		for _, s := range append(want, "User=dcp13", "MemoryMax=128M", "NoNewPrivileges=yes", "CapabilityBoundingSet=") {
			if !strings.Contains(unit, s) {
				t.Errorf("missing %q in %s", s, unit)
			}
		}
	}
	verify(a, "/python3.11-gunicorn/bin/python -m gunicorn --bind 127.0.0.1:18000", "--workers 2 --timeout 60 --worker-class gthread pkg.main:app")
	for _, invalid := range []func(*Runtime){
		func(r *Runtime) { r.Entry = "app:foo\nUser=root" },
		func(r *Runtime) { r.WorkerClass = "gthread --bind 0.0.0.0" },
		func(r *Runtime) { r.Entry = "a/b:app" },
		func(r *Runtime) { r.Workers = -1 },
		func(r *Runtime) { r.Timeout = 86401 },
		func(r *Runtime) { r.Manager = "pm2" },
		func(r *Runtime) { r.Manager = "../gunicorn" },
		func(r *Runtime) { r.Vars = map[string]string{"TOKEN": "private"} },
	} {
		b := a
		invalid(&b)
		if b.validate("runtime-prepare") == nil {
			t.Errorf("unsafe setup allowed: %v", b)
		}
	}
	a.WorkerClass = ""
	a.Manager = "uwsgi"
	verify(a, "/python3.11-uwsgi/bin/uwsgi --master --need-app --die-on-term", "--http-socket 127.0.0.1:18000 --module pkg.main:app --processes 2 --harakiri 60")
	a.Kind, a.Version, a.Manager, a.Entry, a.Timeout = "node", "node18", "pm2", "index.js", 0
	verify(a, "/node18/bin/node ", "/node18-pm2/node_modules/pm2/bin/pm2-runtime start ", " -i 2 --max-memory-restart 128M", "Environment=PM2_HOME=")
	if strings.Contains(a.service("dcp13"), "--exec-mode") {
		t.Fatal("unsupported PM2 flag")
	}
	a.Manager = ""
	a.Workers = 0
	if a.validate("runtime-prepare") != nil || a.validate("site-runtime") != nil || strings.Contains(a.service("dcp13"), "managers/") {
		t.Fatal("changed direct service")
	}
}

func TestSiteDependencies(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "requirements.txt")
	if got, err := pythonRequirements(dir); err != nil || got != "" {
		t.Fatal(got, err)
	}
	write := func(content string) string {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		digest, err := pythonRequirements(dir)
		if err != nil || !requirementDigest.MatchString(digest) {
			t.Fatal(digest, err)
		}
		return digest
	}
	first := write("one")
	if first == write("two") || first != write("one") {
		t.Fatal("wrong environment reuse")
	}
	a := Runtime{SiteRef: SiteRef{ID: 1, Domain: "web.test"}, Kind: "python", Version: "python3.11", Entry: "app.py", Port: 18080}
	if a.validate("runtime-prepare") != nil || strings.Contains(a.service("dcp1"), "/managers/") {
		t.Fatal("plain service changed")
	}
	a.Requirements = first
	if a.validate("runtime-prepare") == nil || a.validate("runtime-edit") != nil || !strings.Contains(a.service("dcp1"), "/python3.11-venv-"+first+"/bin/python /home/deploycp-sites/web.test/htdocs/app.py") {
		t.Fatal("derived interpreter")
	}
	a.Kind, a.Version = "node", "node18"
	if a.validate("site-runtime") == nil {
		t.Fatal("Python environment on node")
	}
	a.Kind, a.Version = "python", "python3.11"
	for _, bad := range []string{"../venv", first + "\nUser=root", strings.ToUpper(first)} {
		a.Requirements = bad
		if a.validate("runtime-edit") == nil {
			t.Fatal("invalid environment suffix")
		}
	}
	if err := os.Rename(path, path+".orig"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".orig", path); err != nil {
		t.Fatal(err)
	}
	if _, err := pythonRequirements(dir); err == nil {
		t.Fatal("followed symlink")
	}
}

func TestSelectedRuntimePathForChildCommands(t *testing.T) {
	for kind, ver := range map[string]string{"node": "node26.15.1", "go": "go1.27.5", "python": "python3.12"} {
		r := Runtime{Kind: kind, Version: ver, Entry: "app", Port: 8888}
		legacy := r.service("tenant")
		r.PinPath = true
		path := "Environment=PATH=" + runtimeRoot + "/" + kind + "/" + ver + "/bin:/usr/local/bin:/usr/bin:/bin\n"
		if updated := r.service("tenant"); !strings.Contains(updated, path) || strings.Replace(updated, path, "", 1) != legacy {
			t.Fatal(updated)
		}
	}
}
