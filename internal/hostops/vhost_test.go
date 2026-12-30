package hostops

import (
	"deploycp/internal/webpolicy"
	"fmt"
	"strings"
	"testing"
)

func TestVhostHistoryAndProtectedUpstream(t *testing.T) {
	s := siteRecord{SiteRef: SiteRef{ID: 7, Domain: "a.test"}, Port: 12345, Kind: "node"}
	s.Rules.AuthFile = "auth"
	original := s.vhostVersion()
	d, err := webpolicy.ParseVhost("client_max_body_size 1G;\nwebsocket on;\nlocation /events/ {\nproxy_pass @app;\nproxy_buffering off;\n}", "node")
	if err != nil {
		t.Fatal(err)
	}
	next := s
	next.Directives, next.Extra, next.Limit = d.Basic, d.Extra, d.Limit
	s.remember(&next, 3)
	if next.vhostVersion() == original || len(next.History) != 1 || next.History[0].Text != "client_max_body_size 5M;" {
		t.Fatal("wrong initial revision")
	}
	for _, want := range []string{"proxy_pass http://127.0.0.1:12345;", "proxy_set_header Authorization \"\";", "proxy_set_header Upgrade $http_upgrade;"} {
		if strings.Count(next.nginx(), want) != 2 {
			t.Error("managed proxy missing", want)
		}
	}
	next.Disabled = true
	if strings.Contains(next.nginx(), "/events/") {
		t.Fatal("maintenance did not suppress location")
	}
	next.Disabled = false
	next.Port = 0
	if strings.Contains(next.nginx(), "/events/") || strings.Contains(next.nginx(), "proxy_pass") {
		t.Fatal("inactive runtime exposed")
	}
	next.Kind = "docker"
	next.ContainerProxy = true
	if strings.Count(next.nginx(), "unix:/run/deploycp-containers/7.sock") != 2 {
		t.Fatal("not using managed socket")
	}
	for i := 1; i <= 8; i++ {
		curr := next
		next.Limit = fmt.Sprintf("%dM", i)
		curr.remember(&next, uint(i))
	}
	if len(next.History) != 5 || next.History[0].Actor != 7 || next.History[4].Actor != 3 {
		t.Fatal("wrong revision retention", next.History)
	}
	next.Extra += "\nroot /other;"
	if _, err := next.checkedDraft(); err == nil {
		t.Fatal("accepted noncanonical policy")
	}
}
func TestVhostWireScope(t *testing.T) {
	e := SiteEdit{SiteRef: SiteRef{ID: 1, Domain: "a.test"}, Actor: 1, Revision: strings.Repeat("a", 64), Limit: "1M", Extra: "gzip_vary on;"}
	for _, op := range []string{"site-vhost-save", "site-vhost-test"} {
		if err := e.validate(op); err != nil {
			t.Fatal(err)
		}
	}
	for _, op := range []string{"site-edit", "site-vhost-view", "site-limit", "site-vhost", "site-php"} {
		if e.validate(op) == nil {
			t.Fatal("unexpected editor fields accepted", op)
		}
	}
	e.Revision = ""
	if e.validate("site-vhost-save") == nil {
		t.Fatal("missing revision")
	}
}

func TestVhostRegeneratesWithCurrentPlatformSettings(t *testing.T) {
	s := siteRecord{SiteRef: SiteRef{ID: 19, Domain: "api.test"}, Kind: "go", Port: 3007}
	if strings.Contains(s.encode(), "Vhost") || strings.Contains(s.encode(), "History") || strings.Contains(s.encode(), "Extra") {
		t.Fatal("existing records would change without an edit")
	}
	initial := s.nginx()
	draft, err := webpolicy.ParseVhost("client_max_body_size 20M;\nlocation /api/ {\nproxy_pass @app;\nproxy_buffering off;\n}", "proxy")
	if err != nil {
		t.Fatal(err)
	}
	next := s
	next.Limit, next.Extra = draft.Limit, draft.Extra
	s.remember(&next, 1)
	next.Port = 4000
	next.Aliases = []string{"other.test"}
	next.TLS = "/etc/letsencrypt/live/api.test"
	next.Rules.AllowOnly = true
	next.Rules.IPs = []string{"192.0.2.1"}
	config := next.nginx()
	for _, part := range []string{"server_name api.test other.test;", "listen 443 ssl;", "/fullchain.pem;", "$dcp_block_19", "proxy_buffering off;", "location /api/", "/.well-known/acme-challenge/", "disable_symlinks on;"} {
		if !strings.Contains(config, part) {
			t.Error("missing", part)
		}
	}
	if strings.Contains(config, "3007") || strings.Count(config, "127.0.0.1:4000") != 2 {
		t.Fatal("stale upstream")
	}
	prev, err := webpolicy.ParseVhost(next.History[0].Text, next.Kind)
	if err != nil {
		t.Fatal(err)
	}
	next.Limit, next.Directives, next.Extra = prev.Limit, prev.Basic, prev.Extra
	restored := next.nginx()
	if restored == initial || strings.Contains(restored, "location /api/") || !strings.Contains(restored, "other.test;") || !strings.Contains(restored, "$dcp_block_19") || !strings.Contains(restored, "127.0.0.1:4000") {
		t.Fatal("restore changed protected settings")
	}
}

func TestVhostRejectsMalformedRevision(t *testing.T) {
	e := SiteEdit{SiteRef: SiteRef{ID: 2, Domain: "api.test"}, Actor: 3, Limit: "5M", Revision: strings.Repeat("z", 64)}
	for _, op := range []string{"site-vhost-test", "site-vhost-save"} {
		if e.validate(op) == nil {
			t.Errorf("%s accepted malformed revision", op)
		}
	}
}
