package hostops

import (
	"strings"
	"testing"
)

func TestStatusPageContent(t *testing.T) {
	ref := SiteRef{ID: 2, Domain: "example.test"}
	for _, kind := range []string{"go", "node", "python"} {
		s := siteRecord{SiteRef: ref, Kind: kind}
		if conf := s.nginx(); !strings.Contains(conf, pendingPage.title) || strings.Contains(conf, "try_files") || strings.Contains(conf, "proxy_pass") {
			t.Errorf("%s must never serve files while pending", kind)
		}
		s.Port = 9200
		if conf := s.nginx(); !strings.Contains(conf, "error_page 502 504 @dcp_unavailable;") || strings.Contains(conf, pendingPage.title) || !strings.Contains(conf, "proxy_intercept_errors off;") {
			t.Errorf("%s missing gateway fallback", kind)
		}
		s.Disabled = true
		if conf := s.nginx(); !strings.Contains(conf, maintenancePage.title) || strings.Contains(conf, "proxy_pass") {
			t.Errorf("%s maintenance must take priority", kind)
		}
	}
	s := siteRecord{SiteRef: ref, Kind: "static", MaintenanceMessage: "offline"}
	if strings.Replace(s.nginx(), "client_max_body_size 5M;\n ", "", 1) != s.nginxConfig(false) || strings.Contains(s.nginx(), "offline") {
		t.Fatal("active static site changed")
	}
	s.Disabled = true
	s.MaintenanceMessage = "</p><img src=x> ' $host \\ 👋"
	conf := s.nginx()
	if strings.Contains(conf, "<img") || strings.Contains(conf, "$host") || !strings.Contains(conf, "&lt;/p&gt;&lt;img src=x&gt; &#39; &#36;host &#92; 👋") {
		t.Fatal("message must be plain text in HTML and Nginx")
	}
}

func TestMaintenanceMessageBoundary(t *testing.T) {
	e := SiteEdit{SiteRef: SiteRef{ID: 8, Domain: "domain.test"}}
	for _, bad := range []string{"a\nline", "a\rb", "x\x00", "\xff", strings.Repeat("界", 201)} {
		e.MaintenanceMessage = bad
		if e.validate("site-edit") == nil {
			t.Fatal("accepted invalid public text")
		}
	}
	for _, char := range []string{"界", "$", "\\", "'", "&", "👋"} {
		e.MaintenanceMessage = strings.Repeat(char, 200)
		if e.validate("site-edit") != nil || e.validate("site-limit") == nil {
			t.Fatal("wrong message scope or limit")
		}
		p := maintenancePage
		p.description = e.MaintenanceMessage
		if len(p.response(200)) >= 4096 || strings.Count(p.response(200), "'") != 2 {
			t.Fatal("unsafe Nginx token")
		}
	}
}

func TestStatusPageProvision(t *testing.T) {
	p := Provision{SiteRef: SiteRef{ID: 9, Domain: "demo.test"}, Kind: "static", User: "demouser", MaintenanceMessage: "Back soon", MaintenanceIPs: "192.0.2.0/24"}
	req := Request{Operation: "site-create", Site: &p}
	if err := req.Check(); err != nil {
		t.Fatal(err)
	}
	p.MaintenanceMessage = "two\nlines"
	if req.Check() == nil {
		t.Fatal("invalid maintenance message passed provisioning")
	}
	p.MaintenanceMessage, p.MaintenanceIPs = "", "not-a-network"
	if req.Check() == nil {
		t.Fatal("invalid maintenance IP passed provisioning")
	}
}
