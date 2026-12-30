package hostops

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRuntimePackageSelectors(t *testing.T) {
	for _, test := range []struct{ kind, selector, first, match, wrong string }{
		{"go", "go1.22", "golang-1.22-go", "go version go1.22.4 linux/arm64", "go version go1.220 linux/arm64"},
		{"node", "node18", "nodejs", "v18.20.4", "v180.1"},
		{"python", "python3.11", "python3.11-minimal", "Python 3.11.2", "Python 3.110.2"},
		{"php", "8.5", "php8.5-cli", "PHP 8.5.4 (cli)", "PHP 8.50.0 (cli)"},
		{"php", "9.0", "php9.0-cli", "PHP 9.0.0 (cli)", "PHP 8.5.4 (cli)"},
		{"php", "8.2", "php8.2-cli", "PHP 8.2.12 (cli)", "PHP 8.3.0 (cli)"},
	} {
		p := Package{test.kind, test.selector}
		plan, err := p.plan()
		if err != nil || plan.names[0] != test.first || !p.matches(test.match) || p.matches(test.wrong) || p.matches("") {
			t.Errorf("bad plan/version check for %v", p)
		}
		for _, op := range []string{"runtime-install", "runtime-remove"} {
			r := Request{Operation: op, Package: &p}
			if r.validate() != nil || !execute(r, nil).Failed {
				t.Errorf("%s for %v must require lock", op, p)
			}
		}
	}
	for _, p := range []Package{{"go", "go1.22/../go"}, {"node", "node18 -y"}, {"node", "node18\n"}, {"python", "python3.11=*"}, {"php", "php8.2"}, {"php", "08.5"}, {"php", "8.05"}, {"php", "8.5-fpm"}, {"ruby", "3.2"}, {"node", "python3.11"}} {
		if p.validate("runtime-install") == nil {
			t.Errorf("accepted %v", p)
		}
	}
	p := Package{"node", "node18"}
	if !p.referencedBy(siteRecord{Kind: "node"}) || !p.referencedBy(siteRecord{Kind: "node", Runtime: &Runtime{Version: "node18"}}) || !p.referencedBy(siteRecord{Kind: "node", Version: "node18"}) || p.referencedBy(siteRecord{Kind: "node", Version: "node20"}) || p.referencedBy(siteRecord{Kind: "php", PHP: "8.2"}) {
		t.Fatal("incorrect package usage check")
	}
}

func TestSeparatedLifecycleRequests(t *testing.T) {
	ref := SiteRef{ID: 7, Domain: "site.test"}
	pool := PHPOptions{"128M", "60", "30", "1000", "16M", "8M"}
	owner := Retire{ref, "testuser", 1001, 1002}
	a := Runtime{SiteRef: ref, Kind: "node", Version: "node18", Port: 8001, Entry: "app.js", Vars: map[string]string{"TOKEN": "private=%$value", "A": "two words"}}
	for _, r := range []Request{
		{Operation: "site-edit", Edit: &SiteEdit{SiteRef: ref, Enabled: true}},
		{Operation: "site-php", Edit: &SiteEdit{SiteRef: ref, PHP: "8.2", Settings: &pool}},
		{Operation: "site-limit", Edit: &SiteEdit{SiteRef: ref, Limit: "1G"}},
		{Operation: "site-version", Edit: &SiteEdit{SiteRef: ref, Version: "python3.11"}},
		{Operation: "runtime-edit", Runtime: &a},
		{Operation: "runtime-detach", Retire: &owner},
		{Operation: "site-delete", Retire: &owner},
		{Operation: "site-purge-check", Retire: &owner},
		{Operation: "site-purge", Retire: &owner},
		{Operation: "site-purge-ack", Retire: &owner},
	} {
		if r.validate() != nil {
			t.Errorf("refused %s", r.Operation)
		}
		r.Package = &Package{"node", "node18"}
		if r.validate() == nil {
			t.Errorf("accepted mixed %s", r.Operation)
		}
	}
	pool.Memory = "32M\nuser=root"
	for _, r := range []Request{
		{Operation: "site-php", Edit: &SiteEdit{SiteRef: ref, PHP: "8.2", Settings: &pool}},
		{Operation: "site-version", Edit: &SiteEdit{SiteRef: ref, Version: "../node18"}},
		{Operation: "site-limit", Edit: &SiteEdit{SiteRef: ref, Limit: "1G; root /tmp"}},
		{Operation: "site-edit", Edit: &SiteEdit{SiteRef: ref, Limit: "2M"}},
		{Operation: "site-delete", Retire: &Retire{ref, "root", 1001, 1001}},
		{Operation: "site-delete", Retire: &Retire{ref, "siteuser", 0, 1001}},
		{Operation: "site-delete", Retire: &Retire{ref, "siteuser", 1001, 0}},
		{Operation: "runtime-edit", Retire: &owner},
		{Operation: "site-purge", Retire: &Retire{ref, "root", 1001, 1001}},
		{Operation: "site-purge", Retire: &Retire{SiteRef{ID: 1, Domain: "../site.test"}, "testuser", 1001, 1002}},
	} {
		if r.validate() == nil {
			t.Errorf("accepted malformed %s", r.Operation)
		}
	}
	text, err := a.envData()
	unit := a.service(owner.User)
	if err != nil || text != "A='two words'\nTOKEN='private=%$value'\n" || strings.Contains(unit, "private=") || !strings.Contains(unit, "EnvironmentFile="+recordsDir+"/dcp-7.env\n") {
		t.Fatal("environment serialization or exposure")
	}
	for k, v := range map[string]string{"PORT": "1", "LD_PRELOAD": "x", "RUNTIME_VERSION": "node18", "BAD NAME": "a", "VALUE": "a'", "LONG": strings.Repeat("x", 4097), "FOO": "a\nB=c"} {
		a.Vars = map[string]string{k: v}
		if a.validate("runtime-edit") == nil {
			t.Errorf("accepted %q", k)
		}
	}
}

func TestPreviousPoolAndMaintenance(t *testing.T) {
	var s siteRecord
	if err := json.Unmarshal([]byte(`{"ID":5,"Domain":"one.test","Kind":"php","User":"member","PHP":"8.2"}`), &s); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.nginx(), "fastcgi_pass unix:/run/php/dcp-5.sock;") || strings.Contains(s.nginxConfig(false), "client_max_body_size") || !strings.Contains(s.nginx(), "client_max_body_size 5M;") || strings.Contains(s.poolText(), "php_admin_value") {
		t.Fatal("legacy manifest changed")
	}
	s.Disabled = true
	s.Limit = "64M"
	if !strings.Contains(s.nginx(), "return 503;") || strings.Contains(s.nginx(), "fastcgi_pass") || !strings.Contains(s.nginx(), "client_max_body_size 64M;") {
		t.Fatal("maintenance and request size")
	}
	s.VersionedPool = true
	if !strings.Contains(s.poolText(), "listen = /run/php/dcp-5-8.2.sock") {
		t.Fatal("listener must not conflict with previous pool")
	}
}

func TestPHPInstallationPlan(t *testing.T) {
	fresh := "Inst php8.2-fpm (8.2.37 Debian [arm64])\nConf php8.2-fpm (8.2.37 Debian [arm64])\n"
	if !newPackagesOnly(fresh) {
		t.Fatal("architecture was mistaken for a replacement")
	}
	for _, line := range []string{"Inst php8.2-cli [8.2.32] (8.2.37 Debian [arm64])", "Remv php8.1", "Purg php8.1", "Inst php8.2-cli unknown", "Inst", "Conf other (1.2.3 Debian [arm64])", "Conf"} {
		if newPackagesOnly(fresh + line) {
			t.Errorf("unsafe APT plan %q", line)
		}
	}
}
