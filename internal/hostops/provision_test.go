package hostops

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestProvisionCatalog(t *testing.T) {
	ref := SiteRef{ID: 7, Domain: "user.example.test"}
	good := Provision{SiteRef: ref, Kind: "static", User: "site7"}
	run := Runtime{SiteRef: ref, Kind: "node", Version: "node20", Entry: "server/index.js", Port: 12345, Memory: "128M", CPU: 50}
	git := Git{SiteRef: ref, Remote: "https://origin.test/example.git", Branch: "release/next"}
	for _, req := range []Request{
		{Operation: "site-repair-check", Repair: &ref},
		{Operation: "site-create", Site: &good}, {Operation: "site-runtime", Runtime: &run},
		{Operation: "site-repair", Repair: &ref}, {Operation: "git-check", Git: &git},
		{Operation: "site-git", Git: &git}, {Operation: "tls-self", TLS: &Certificate{SiteRef: ref}},
	} {
		data, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := decode(data); err != nil {
			t.Errorf("%s: %v", req.Operation, err)
		}
		req.Unit = "nginx"
		if req.validate() == nil {
			t.Errorf("extraneous unit on %s", req.Operation)
		}
		req.Unit = ""
		req.Cron = &CronJob{}
		if req.validate() == nil {
			t.Errorf("mixed operation %s", req.Operation)
		}
	}
	for _, domain := range []string{"../home", "a.test/..", "a.test;return 200", "a..test", "foo.test\n", "*.example.com", "-a.b", "127.0.0.1", "A.test"} {
		p := good
		p.Domain = domain
		if p.validate("site-create") == nil {
			t.Errorf("accepted domain %q", domain)
		}
	}
	for _, name := range []string{"root", "-o", "deploycp-panel", "x:y", "user\n"} {
		p := good
		p.User = name
		if p.validate("site-create") == nil {
			t.Errorf("accepted username %q", name)
		}
	}
	for _, password := range []string{"short", "valid-looking\nother:xx", "colon:inside"} {
		p := good
		p.Password = password
		if p.validate("site-create") == nil {
			t.Errorf("accepted invalid password")
		}
	}
	for _, value := range []string{"8.2;", "../../", "8.2\n", "php8.2", ""} {
		p := good
		p.Kind = "php"
		p.PHP = value
		if p.validate("site-create") == nil {
			t.Errorf("accepted PHP %q", value)
		}
	}
	for _, edit := range []func(*Runtime){
		func(x *Runtime) { x.Entry = "../x" }, func(x *Runtime) { x.Entry = "/usr/bin/id" }, func(x *Runtime) { x.Args = "one\nUser=root" },
		func(x *Runtime) { x.Args = "%n" }, func(x *Runtime) { x.Port = 22 }, func(x *Runtime) { x.Memory = "1G\nExecStart=cmd" },
		func(x *Runtime) { x.Restart = "always\nUser=root" }, func(x *Runtime) { x.Version = "node20/../x" }, func(x *Runtime) { x.Kind = "python" },
	} {
		x := run
		edit(&x)
		if x.validate("site-runtime") == nil {
			t.Errorf("invalid runtime %+v", x)
		}
	}
	unit := run.service(good.User)
	for _, want := range []string{"User=site7\n", "NoNewPrivileges=yes", "CPUQuota=50%", "MemoryMax=128M", "/node/node20/bin/node " + ref.Home() + "/htdocs/server/index.js"} {
		if !strings.Contains(unit, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, remote := range []string{"file:///tmp/repo", "git@host:repo", "https://user:pw@host/repo", "https://ok.test/r?token=123", "https://host/repo\n", "http://example.test/r", "ext::command"} {
		g := git
		g.Remote = remote
		if g.validate("site-git") == nil {
			t.Errorf("accepted remote %q", remote)
		}
	}
	for _, branch := range []string{"--help", "ref..name", "x${1}", "main:next", "a.lock", "a\nb", "../main", "a//b"} {
		g := git
		g.Branch = branch
		if g.validate("site-git") == nil {
			t.Errorf("accepted ref %q", branch)
		}
	}
}
func TestCertificateChecks(t *testing.T) {
	c := Certificate{SiteRef: SiteRef{ID: 1, Domain: "one.example.test"}}
	var err error
	c.PEM, c.Key, err = selfSigned(c.Domain)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cert, err := c.verify(now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.verify(cert.NotAfter); err == nil {
		t.Fatal("expired certificate")
	}
	if _, err = c.verify(cert.NotBefore.Add(-time.Minute)); err == nil {
		t.Fatal("future certificate")
	}
	if c.validate("tls-self") == nil || c.validate("tls-import") != nil {
		t.Fatal("PEM allowed outside import")
	}
	c.Domain = "other.example.test"
	if _, err = c.verify(now); err == nil {
		t.Fatal("wrong domain")
	}
	c.Domain = "one.example.test"
	_, c.Key, _ = selfSigned(c.Domain)
	if _, err = c.verify(now); err == nil {
		t.Fatal("wrong key")
	}
	c.Key = strings.Repeat("x", 12289)
	if c.validate("tls-import") == nil {
		t.Fatal("oversized key")
	}
}
func TestManagedVhost(t *testing.T) {
	s := siteRecord{SiteRef: SiteRef{ID: 2, Domain: "example.test"}, Kind: "python"}
	if !strings.Contains(s.nginx(), "return 503") || strings.Contains(s.nginx(), "try_files") {
		t.Fatal("source files exposed before attach")
	}
	s.Port = 12000
	if !strings.Contains(s.nginx(), "proxy_pass http://127.0.0.1:12000;") {
		t.Fatal("incorrect target")
	}
	s.Port = 0
	s.Kind = "php"
	if !strings.Contains(s.nginx(), "/run/php/dcp-2.sock;") {
		t.Fatal("missing per-site pool")
	}
}

func TestManagedWordPress(t *testing.T) {
	p := Provision{SiteRef: SiteRef{ID: 4, Domain: "blog.example.test"}, WordPress: true, User: "site4", Kind: "static"}
	if p.validate("site-create") == nil {
		t.Fatal("WordPress needs a PHP pool")
	}
	p.Kind = "php"
	p.PHP = "8.2"
	if err := p.validate("site-create"); err != nil {
		t.Fatal(err)
	}
	s := siteRecord{SiteRef: p.SiteRef, Kind: p.Kind, PHP: p.PHP, WordPress: true}
	conf := s.nginx()
	for _, part := range []string{"try_files $uri $uri/ /index.php?$args;", "wp-config[.]php", "wp-content/uploads/", "fastcgi_pass unix:/run/php/dcp-4.sock;"} {
		if !strings.Contains(conf, part) {
			t.Fatal(conf)
		}
	}
	s.WordPress = false
	if strings.Contains(s.nginx(), "/index.php?$args") {
		t.Fatal("ordinary PHP changed")
	}
}
