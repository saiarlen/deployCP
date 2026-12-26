package services

import "testing"

func TestPlatformPlan(t *testing.T) {
	for _, kind := range []string{"static", "php", "wordpress", "go", "node", "python", "binary"} {
		p := PlatformPlan{Domain: " WWW.Example.Test ", Kind: kind, Category: "site", Version: "selected"}
		in, err := p.Input("/home/deploycp-sites/", []string{"8.2"})
		if err != nil || in.RootPath != "/home/deploycp-sites/www.example.test/htdocs" || in.Name != "example-test" || !in.Enabled || in.SiteUserID != nil || len(in.Domains) != 1 || in.Domains[0] != "www.example.test" {
			t.Fatal(kind, in, err)
		}
		if in.WordPress != (kind == "wordpress") {
			t.Fatal(kind)
		}
		switch kind {
		case "php", "wordpress":
			if in.Type != "php" || in.PHPVersion != "8.2" || in.ShellRuntime != "" {
				t.Fatal(in)
			}
			if _, err := p.Input("/sites", nil); err == nil {
				t.Fatal("PHP not available")
			}
		case "static":
			if in.Type != "static" || in.ShellRuntime != "" {
				t.Fatal(in)
			}
		default:
			if in.Type != "static" || in.ShellRuntime != kind || in.ProxyTarget != "" {
				t.Fatal(in)
			}
			if kind != "binary" {
				p.Version = ""
				if _, err := p.Input("/sites", nil); err == nil {
					t.Fatal("version missing")
				}
			}
		}
	}
	for _, p := range []PlatformPlan{{Kind: "static"}, {Kind: "other", Domain: "a.test"}, {Kind: "php", PHP: "7.1", Domain: "a.test"}, {Kind: "node", Category: "other", Domain: "a.test"}} {
		if _, err := p.Input("/sites", []string{"8.2"}); err == nil {
			t.Fatal(p)
		}
	}
}
