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
