package hostops

import (
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"
)

func TestManagedAliases(t *testing.T) {
	ref := SiteRef{ID: 42, Domain: "a.test"}
	a := Alias{SiteRef: ref, DomainName: "b.test", Previous: []string{"c.test", "d.test"}}
	if a.validate("alias-add") != nil || a.validate("alias-remove") == nil {
		t.Fatal("bad alias operation validation")
	}
	for _, name := range []string{"a.test", "c.test", "localhost", "*.a.test", "-host.test", "b.test;", "a.test\n", "127.0.0.1", "UPPER.test", strings.Repeat("a", 64) + ".test"} {
		bad := a
		bad.DomainName = name
		if bad.validate("alias-add") == nil {
			t.Errorf("accepted alias %q", name)
		}
	}
	a.Previous = []string{"b.test", "c.test"}
	if a.validate("alias-remove") != nil {
		t.Fatal("alias cannot be removed")
	}
	a.Previous = []string{"c.test", "c.test"}
	if a.validate("alias-add") == nil {
		t.Fatal("duplicate alias list")
	}
	s := siteRecord{SiteRef: ref, Kind: "static", Aliases: []string{"b.test", "c.test"}, PendingTLS: []string{"c.test"}, TLS: "/private"}
	text := s.nginx()
	if !strings.Contains(text, "server_name a.test b.test;") || !strings.Contains(text, "server_name c.test;") || strings.Count(text, "ssl_certificate_key ") != 1 || strings.Count(text, "ssl_reject_handshake on;") != 1 {
		t.Fatal(text)
	}
	cert, _, err := selfSigned(ref.Domain, s.Aliases...)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode([]byte(cert))
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil || leaf.VerifyHostname("a.test") != nil || leaf.VerifyHostname("c.test") != nil || leaf.VerifyHostname("unrelated.test") == nil {
		t.Fatal("SANs")
	}
}

func TestManagedLogins(t *testing.T) {
	a := SSHAccount{SiteRef: SiteRef{ID: 1, Domain: "one.test"}, Login: Login{User: "writer"}, Password: "FixtureOnly-123"}
	if a.validate("ssh-create") != nil || a.validate("ssh-password") == nil || a.validate("ssh-delete") == nil {
		t.Fatal("operation shape")
	}
	for _, name := range []string{"root", "-x", "deploycp-panel", "site:bad", "site\nname", "../user"} {
		bad := a
		bad.User = name
		if bad.validate("ssh-create") == nil {
			t.Errorf("accepted %q", name)
		}
	}
	for _, pw := range []string{"x", "                      ", "line\nbreaks-123", "abc:defghijklmn"} {
		bad := a
		bad.Password = pw
		if bad.validate("ssh-create") == nil {
			t.Fatal("unsafe password")
		}
	}
	a.UID = 1002
	a.GID = 1003
	if a.validate("ssh-password") != nil || a.validate("ssh-create") == nil || a.validate("ssh-delete") == nil {
		t.Fatal("identity must be supplied only on existing accounts")
	}
	a.Password = ""
	if a.validate("ssh-delete") != nil {
		t.Fatal("refused removal")
	}
	r := Request{Operation: "ssh-delete", SSH: &a, Unit: "nginx"}
	if r.validate() == nil {
		t.Fatal("mixed payload")
	}
	policy := "forcecommand " + restricted + "\ndisableforwarding yes\npasswordauthentication yes\n"
	if !restrictedPolicy(policy) || restrictedPolicy(strings.Replace(policy, "yes", "no", 1)) || restrictedPolicy(strings.Replace(policy, restricted, "/bin/bash", 1)) {
		t.Fatal("effective SSH restrictions")
	}
}

func TestWebRuleAndDefaultBoundary(t *testing.T) {
	ref := SiteRef{ID: 8, Domain: "test.example"}
	for _, v := range []string{"127.0.0.1", "2001:db8::/32", "10.0.0.0/8"} {
		if !(validAddress(v)) {
			t.Errorf("refused %q", v)
		}
	}
	for _, v := range []string{"all", "127.0.0.1;", "192.0.2.1/24", "fe80::1%eth0", "0.0.0.0/0\n"} {
		if validAddress(v) {
			t.Errorf("accepted %q", v)
		}
	}
	for _, r := range []Request{
		{Operation: "web-ip-add", Rule: &RuleChange{SiteRef: ref, Value: "1.2.3.4; include /etc"}},
		{Operation: "web-bot-add", Rule: &RuleChange{SiteRef: ref, Value: ".*"}},
		{Operation: "web-auth", Rule: &RuleChange{SiteRef: ref, Enabled: true, Value: "bob", Hash: "plaintext"}},
		{Operation: "web-cloudflare", Rule: &RuleChange{SiteRef: ref, Value: "127.0.0.1"}},
		{Operation: "runtime-default", Package: &Package{"python", "python3.11"}},
		{Operation: "runtime-default", Package: &Package{"php", "/bin/sh"}},
		{Operation: "runtime-refresh", Package: &Package{"php", "8.2"}},
		{Operation: "runtime-refresh", Package: &Package{"node", ""}},
	} {
		if r.validate() == nil {
			t.Errorf("unsafe %s", r.Operation)
		}
	}
	for _, r := range []Request{
		{Operation: "runtime-default", Package: &Package{"go", "go1.19"}},
		{Operation: "runtime-default", Package: &Package{"node", ""}},
		{Operation: "runtime-refresh", Package: &Package{"php", ""}},
	} {
		if r.validate() != nil || !execute(r, nil).Failed {
			t.Errorf("operation requires verified lock: %s", r.Operation)
		}
	}
}

func TestScopedConfiguration(t *testing.T) {
	ref := SiteRef{ID: 1, Domain: "app.test"}
	for _, value := range []string{"0.0.0.0", "::1", "127.0.0.1", "1.2.3.4\nDefaultRoot /", "invalid.test"} {
		if (FTPMasquerade{Address: value}).validate("ftp-masquerade") == nil {
			t.Fatalf("unsafe FTP address %q", value)
		}
	}
	for _, policy := range []CachePolicy{{Seconds: 0}, {Seconds: 36700000}, {Seconds: 15, Tag: "raw;"}, {Seconds: 15, Paths: []string{"/.*"}}, {Seconds: 15, Params: []string{"a|b"}}} {
		if (CacheChange{SiteRef: ref, Policy: &policy}).validate("site-cache") == nil {
			t.Fatalf("accepted %+v", policy)
		}
	}
	s := siteRecord{SiteRef: ref, Port: 1234, Rules: WebRules{AuthFile: "/private"}, Cache: &CachePolicy{Seconds: 60, Paths: []string{"/private"}}}
	if !strings.Contains(s.nginx(), "proxy_set_header Authorization \"\";") {
		t.Fatal("basic auth forwarded to backend")
	}
	vcl := renderCache([]siteRecord{s})
	for _, expected := range []string{"app[.]test", "^/private", "req.http.Authorization", "req.http.Cookie", "beresp.http.Set-Cookie", "beresp.ttl > 60s", "no-store"} {
		if !strings.Contains(vcl, expected) {
			t.Errorf("missing %s", expected)
		}
	}
}

func TestPanelDomainBoundary(t *testing.T) {
	for _, name := range []string{"", "*.example.com", "local", "127.0.0.1", "a.test;", "UPPER.test", "abc.com/.."} {
		d := PanelDomain{Domain: name}
		if d.validate("panel-domain") == nil {
			t.Errorf("accepted %q", name)
		}
	}
	for _, d := range []PanelDomain{{Domain: "panel.example"}, {Previous: "panel.example", Domain: "new.example"}, {Previous: "panel.example"}} {
		if d.validate("panel-domain") != nil || d.validate("site-edit") == nil {
			t.Fatal("incorrect panel operation")
		}
		if (Request{Operation: "panel-domain", Panel: &d, Unit: "nginx"}).validate() == nil {
			t.Fatal("mixed request")
		}
	}
	stage := panelConfig("panel.example", true)
	live := panelConfig("panel.example", false)
	if strings.Contains(stage, "proxy_pass") || !strings.Contains(stage, acmeRoot) || !strings.Contains(live, "proxy_pass http://unix:"+PanelSocket+":;") || strings.Contains(live, "127.0.0.1:") {
		t.Fatal("panel upstream")
	}
}
