package webpolicy

import "testing"

func TestDirectives(t *testing.T) {
	for _, bad := range []string{"gzip on; root /tmp;", "include other;", "etag on;\netag off;", "gzip on; #", "send_timeout 301s;", "send_timeout 0s;", "gzip $arg;", "location /", "gzip off;}", "log_not_found yes"} {
		if _, err := Directives(bad); err == nil {
			t.Fatal(bad)
		}
	}
	for input, want := range map[string]string{"": "", "  gzip  on;\r\n send_timeout 300s ": "gzip on;\nsend_timeout 300s;"} {
		got, err := Directives(input)
		if err != nil || got != want {
			t.Fatal(got, err)
		}
	}
}

func TestTypedSiteOptions(t *testing.T) {
	for _, tc := range []struct{ kind, value string }{
		{"static", "websocket on;"}, {"php", "asset_cache 1d;"}, {"php", "spa_fallback on;"}, {"proxy", "asset_cache 30d;"}, {"php", "proxy_send_timeout 30s;"},
		{"proxy", "proxy_read_timeout 301s;"}, {"proxy", "proxy_read_timeout 1s; include x;"},
		{"static", "redirect /index.html /;"}, {"php", "rewrite /index.php /;"}, {"static", "redirect /blog/index.html /blog;"},
		{"static", "redirect /old //external;"}, {"static", "rewrite /old /.git;"}, {"static", "redirect /test /test;"},
		{"static", "redirect /a /b;\nrewrite /b /a;"}, {"proxy", "rewrite /x /b;\nrewrite /x /c;"}, {"static", "add_header Set-Cookie secret;"}, {"php", "add_header X-Frame-Options $host;"},
	} {
		if _, err := Compile(tc.value, tc.kind); err == nil {
			t.Fatalf("unexpected rule %s for %s", tc.value, tc.kind)
		}
	}
}

func TestIndexRoutingAllowsUnrelatedTargets(t *testing.T) {
	for kind, rule := range map[string]string{"proxy": "redirect /index.html /;", "php": "rewrite /archive/index.php /news;", "static": "redirect /legacy /;"} {
		if _, err := Compile(rule, kind); err != nil {
			t.Fatal(err)
		}
	}
}
