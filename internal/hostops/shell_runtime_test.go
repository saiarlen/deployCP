package hostops

import "testing"

func TestShellPackage(t *testing.T) {
	for _, tc := range []struct {
		name string
		site siteRecord
		want Package
		bad  bool
	}{
		{"php follows pool", siteRecord{Kind: "php", PHP: "8.5", Version: "8.4"}, Package{"php", "8.5"}, false},
		{"before attachment", siteRecord{Kind: "node", Version: "node24.24.0"}, Package{"node", "node24.24.0"}, false},
		{"legacy service", siteRecord{Kind: "go", Runtime: &Runtime{Kind: "go", Version: "go1.27.5"}}, Package{"go", "go1.27.5"}, false},
		{"distribution", siteRecord{Kind: "python", Version: "python3.12"}, Package{"python", "python3.12"}, false},
		{"portable", siteRecord{Kind: "python", Version: "python3.13.18"}, Package{"python", "python3.13.18"}, false},
		{"static", siteRecord{Kind: "static"}, Package{}, false},
		{"binary", siteRecord{Kind: "binary"}, Package{}, false},
		{"unversioned legacy", siteRecord{Kind: "go"}, Package{}, false},
		{"disagree", siteRecord{Kind: "node", Version: "node22", Runtime: &Runtime{Kind: "node", Version: "node24"}}, Package{}, true},
		{"wrong kind", siteRecord{Kind: "node", Runtime: &Runtime{Kind: "python", Version: "python3.13"}}, Package{}, true},
		{"path", siteRecord{Kind: "go", Version: "../go1.27.5"}, Package{}, true},
		{"malformed PHP", siteRecord{Kind: "php", PHP: "8.5:other"}, Package{}, true},
		{"unknown", siteRecord{Kind: "other"}, Package{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.site.shellRuntime()
			if (err != nil) != tc.bad || !tc.bad && got.Package != tc.want {
				t.Fatalf("selection: %+v, %v", got, err)
			}
		})
	}
}

func TestShellTargetBoundaries(t *testing.T) {
	for _, tc := range []struct {
		kind, version, target string
		rpm, ok               bool
	}{
		{"node", "node24.24.0", runtimeRoot + "/node/node24.24.0/lib/node_modules/npm/bin/npm-cli.js", false, true},
		{"node", "node24.24.0", runtimeRoot + "/node/node26.15.1/bin/node", false, false},
		{"go", "go1.27.5", "/home/deploycp-sites/x.test/go", false, false},
		{"php", "8.5", "/usr/bin/php8.5", false, true},
		{"php", "8.5", "/usr/bin/php8.4", false, false},
		{"php", "8.0", "/usr/bin/php", true, true},
		{"python", "python3.12", "/usr/bin/python3.12", true, true},
		{"python", "python3.13.18", "/usr/bin/python3.14", false, false},
	} {
		pin, err := (siteRecord{Kind: tc.kind, Version: tc.version, PHP: tc.version}).shellRuntime()
		if err != nil || pin.allowedTarget(tc.target, tc.rpm) != tc.ok {
			t.Errorf("target %+v: %v", tc, err)
		}
	}
}
