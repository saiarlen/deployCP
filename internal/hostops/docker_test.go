package hostops

import (
	"deploycp/internal/containers"
	"strings"
	"testing"
)

func TestDockerHostBoundary(t *testing.T) {
	ref := SiteRef{ID: 3, Domain: "example.test"}
	req := Request{Operation: "docker", Docker: &DockerRequest{SiteRef: ref, Job: containers.Request{ID: 3, Action: "status"}}}
	if e := req.validate(); e != nil {
		t.Fatal(e)
	}
	req.Unit = "nginx"
	if req.validate() == nil {
		t.Fatal("mixed operation")
	}
	req.Unit = ""
	req.Docker.Job.ID = 4
	if req.validate() == nil {
		t.Fatal("identity mismatch")
	}
	req.Docker.Job.ID = 3
	for _, op := range []string{"install", "engine", "export", "exec", "run", "prune", "delete", "deploy"} {
		req.Docker.Job.Action = op
		if req.validate() == nil {
			t.Fatal(op)
		}
	}
	req.Docker.Job = containers.Request{ID: 3, Action: "logs", Service: "--all", Lines: 100}
	if req.validate() == nil {
		t.Fatal("invalid service")
	}
	s := siteRecord{SiteRef: ref, Kind: "docker"}
	for _, active := range []bool{false, true} {
		s.ContainerProxy = active
		for _, maintenance := range []bool{false, true} {
			s.Disabled = maintenance
			raw := s.nginx()
			if strings.Contains(raw, "try_files") || strings.Contains(raw, "fastcgi_pass") || strings.Contains(raw, "proxy_pass http://unix:/run/deploycp-containers/3.sock;") != (active && !maintenance) || strings.Contains(raw, "@dcp_maintenance") != maintenance || strings.Contains(raw, "@dcp_unavailable") != (active && !maintenance) {
				t.Fatalf("unsafe docker proxy %s", raw)
			}
		}
	}
}

func TestDatabaseDescriptor(t *testing.T) {
	job := containers.Request{ID: 3, Action: "database", Service: "db", Revision: "1827791095001", DB: containers.Database{Engine: "mysql", User: "app", Name: "shop", Password: "test"}}
	r := Request{Operation: "docker", Docker: &DockerRequest{SiteRef: SiteRef{ID: 3, Domain: "example.test"}, Job: job}}
	for mode, stream := range map[string]bool{"tables": false, "import": true, "query": true, "export": true} {
		r.Docker.Job.DB.Mode = mode
		if r.validate() != nil || r.needsDescriptor() != stream {
			t.Fatal(mode)
		}
		if stream && !execute(r, nil).Failed {
			t.Fatal("missing descriptor accepted")
		}
	}
	r.Docker.Job.Action = "status"
	if r.validate() == nil {
		t.Fatal("credentials on a status request")
	}
}

func TestDockerEnvironmentWireLimit(t *testing.T) {
	opts := containers.Options{File: "compose.yaml", Primary: "web", Port: 8000, CPU: 1, Memory: 512, Pids: 256, Interval: 60, Timeout: 3, Failures: 3, Successes: 1, Restart: "unless-stopped", Vars: "PASSWORD=" + strings.Repeat("&<>", 5458)}
	r := Request{Operation: "docker", Docker: &DockerRequest{SiteRef: SiteRef{ID: 3, Domain: "example.test"}, Job: containers.Request{ID: 3, Action: "validate", Options: opts}}}
	if err := r.Check(); err != nil {
		t.Fatal(err)
	}
	b, e := r.wireData()
	if e != nil || len(b) > maxRequest {
		t.Fatal("bad framing", e)
	}
	got, e := decode(b)
	if e != nil || got.Docker.Job.Options != opts {
		t.Fatal("variables changed in transit", e)
	}
	r.Docker.Job.Options.Vars += "XX"
	if r.Check() == nil {
		t.Fatal("over limit")
	}
	r.Docker.Job.Options.Vars = "PASSWORD=\xff"
	if r.Check() == nil {
		t.Fatal("invalid UTF-8 silently changed")
	}
}
