package hostops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"deploycp/internal/webpolicy"
)

func TestSiteIPAccess(t *testing.T) {
	ref := SiteRef{ID: 41, Domain: "private.test"}
	a := webpolicy.IPAccess{AllowOnly: true, IPs: []string{"127.0.0.1", "127.0.0.4/30", "2001:db8::/32"}}
	change := &RuleChange{SiteRef: ref, Revision: webpolicy.IPAccess{}.Revision(), Access: &a}
	if change.validate("web-ip-access") != nil || change.validate("web-ip-add") == nil {
		t.Fatal("unexpected allowed operations")
	}
	for _, ips := range [][]string{nil, {"1.2.3.4; deny all"}, {"10.0.0.1/8"}, {"127.0.0.1\n127.0.0.2"}} {
		bad := webpolicy.IPAccess{AllowOnly: true, IPs: ips}
		change.Access = &bad
		if change.validate("web-ip-access") == nil {
			t.Fatal(ips)
		}
	}
	rules := WebRules{IPs: a.IPs, AllowOnly: true, Cloudflare: true}
	site := siteRecord{SiteRef: ref, Aliases: []string{"alias.private.test"}, Kind: "static", Rules: rules, TLS: "/tmp/ip-test-tls", Directives: "redirect /old /new;"}
	auth := rules
	auth.AuthFile = "/tmp/ip-test-auth"
	auth.Exempt = []string{"127.0.0.2", "127.0.0.4"}
	conf := ""
	for _, s := range []siteRecord{
		site,
		{SiteRef: SiteRef{42, "auth.test"}, Kind: "static", Rules: auth},
		{SiteRef: SiteRef{43, "maintenance.test"}, Kind: "static", Rules: rules, Disabled: true, MaintenanceIPs: "127.0.0.2"},
		{SiteRef: SiteRef{44, "app.test"}, Kind: "docker", ContainerProxy: true, Rules: rules},
		{SiteRef: SiteRef{45, "wordpress.test"}, Kind: "php", PHP: "8.5", WordPress: true, Rules: rules},
		{SiteRef: SiteRef{46, "node.test"}, Kind: "node", Port: 18088, Rules: rules, Directives: "websocket on;"},
		{SiteRef: SiteRef{47, "python.test"}, Kind: "python", Port: 18088, Rules: rules},
		{SiteRef: SiteRef{48, "go.test"}, Kind: "go", Port: 18088, Rules: rules},
	} {
		text := s.nginx()
		if !strings.Contains(text, "{ return 403; }") || !strings.Contains(text, "2001:db8::/32 0;") {
			t.Fatal(s.Domain)
		}
		conf += text
	}
	conf += (siteRecord{SiteRef: SiteRef{49, "public.test"}, Kind: "static"}).nginx()
	if dir := os.Getenv("DEPLOYCP_RENDER_FIXTURES"); dir != "" {
		if e := os.WriteFile(filepath.Join(dir, "ip-access.conf"), []byte(conf), 0600); e != nil {
			t.Fatal(e)
		}
	}
}
