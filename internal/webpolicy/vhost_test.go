package webpolicy

import (
	"strings"
	"testing"
)

func TestVhostPolicyRoundTrip(t *testing.T) {
	for _, tc := range []struct{ kind, rules string }{
		{"static", "spa_fallback on;\ngzip on;\ngzip_comp_level 9;\nlocation /assets/ {\nexpires 30d;\n}"},
		{"node", "websocket on;\nproxy_buffering off;\nlocation /stream/ {\nproxy_pass @app;\nproxy_read_timeout 120s;\n}"},
		{"docker", "location /api/ {\nproxy_pass @app;\n}"},
		{"php", "add_header Access-Control-Allow-Origin https://client.demo.test;\nfastcgi_read_timeout 300s;\nfastcgi_buffering off;"},
	} {
		d, e := ParseVhost("client_max_body_size 10m;\n"+tc.rules, tc.kind)
		if e != nil || d.Limit != "10M" {
			t.Fatalf("%s: %v", tc.kind, e)
		}
		copy, e := ParseVhost(d.Text(), tc.kind)
		if e != nil || copy.Text() != d.Text() {
			t.Fatal(tc.kind, e)
		}
	}
}

func TestVhostPolicyScopeAndBounds(t *testing.T) {
	for _, tc := range []struct{ kind, rule string }{
		{"unknown", "proxy_buffering on;"}, {"static", "client_max_body_size 1G;"}, {"static", "gzip on;\ngzip off;"},
		{"static", "include /etc/nginx/other.conf;"}, {"static", "location /a/ {\nexpires 1h;\n}\nasset_cache 7d;"},
		{"static", "location /a/ {\nexpires 11d;\n}"}, {"php", "location /files/ {\nexpires 1d;\n}"},
		{"php", "fastcgi_read_timeout 301s;"}, {"php", "fastcgi_pass @app;"}, {"php", "fastcgi_param PHP_ADMIN_VALUE;"}, {"php", "fastcgi_buffering on; include other;"},
		{"node", "fastcgi_buffering on;"}, {"node", "location /a/ {\nproxy_pass http://localhost;\n}"},
		{"node", "location /a/ {\nproxy_read_timeout 1s;\n}"},
		{"node", "location /a/ {\nproxy_pass @app;\nproxy_pass @app;\n}"},
		{"node", "location /.well-known/ {\nproxy_pass @app;\n}"},
		{"node", "location /api/ {\nproxy_pass @app;\nallow all;\n}"},
		{"node", "location /api/ {\nproxy_pass @app;"}, {"node", "location /new/ {\nlocation /api/ {\n}"},
		{"node", "proxy_pass @app;"}, {"node", "proxy_buffering on;\nproxy_buffering off;"},
		{"docker", "listen 80;"}, {"docker", "server_name example.test;"},
		{"static", "add_header Access-Control-Allow-Origin *;"}, {"static", "add_header Access-Control-Allow-Origin https://$host;"},
		{"php", "rewrite /a /b;\nredirect /b /c;"}, {"static", "gzip_comp_level 10;"},
		{"static", strings.Repeat(" ", 4096)},
	} {
		if _, e := ParseVhost("client_max_body_size 5M;\n"+tc.rule, tc.kind); e == nil {
			t.Errorf("accepted %q", tc.rule)
		}
	}
	if _, err := ParseVhost("gzip on;", "static"); err == nil {
		t.Error("missing limit")
	}
}

func TestVhostCacheRouteAndScope(t *testing.T) {
	for _, tc := range []struct{ kind, location string }{
		{"static", "expires 1d;"},
		{"node", "proxy_pass @app;"},
	} {
		input := "client_max_body_size 5M;\nredirect /asset_cache /new;\nlocation /files/ {\n" + tc.location + "\n}"
		if _, err := ParseVhost(input, tc.kind); err != nil {
			t.Errorf("%s route mistaken for a setting: %v", tc.kind, err)
		}
	}
}
