package hostops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBypassAndWorkingDirectories(t *testing.T) {
	ref := SiteRef{ID: 7, Domain: "site.test"}
	for _, bad := range []string{"127.0.0.1;", "10.0.0.1/8", "localhost", "198.51.100.10\ninclude /etc/passwd"} {
		if (SiteEdit{SiteRef: ref, MaintenanceIPs: bad}).validate("site-edit") == nil {
			t.Fatal(bad)
		}
	}
	s := siteRecord{SiteRef: ref, Kind: "php", Disabled: true, MaintenanceIPs: "10.0.0.0/8\n2001:db8::1"}
	conf := s.nginx()
	if !strings.Contains(conf, "geo $dcp_maintenance_7") || strings.Count(conf, "if ($dcp_maintenance_7)") < 2 {
		t.Fatal(conf)
	}
	if dir := os.Getenv("DEPLOYCP_RENDER_FIXTURES"); dir != "" {
		s.Kind = "static"
		s.MaintenanceIPs = "127.0.0.1\n127.0.0.3"
		s.Rules.IPs = []string{"127.0.0.3"}
		s.Aliases = []string{"alias.test"}
		s.MaintenanceMessage = "Back at 9 <am> & $host ' \\"
		conf := s.nginx()
		for _, fixture := range []siteRecord{
			{SiteRef: SiteRef{8, "pending.test"}, Kind: "python"},
			{SiteRef: SiteRef{9, "gateway.test"}, Kind: "go", Port: 19081, Directives: "proxy_read_timeout 1s;"},
			{SiteRef: SiteRef{10, "offline.test"}, Kind: "node", Disabled: true},
			{SiteRef: SiteRef{11, "php.test"}, Kind: "php", PHP: "8.5"},
			{SiteRef: SiteRef{12, "bypass.test"}, Kind: "node", Disabled: true, MaintenanceIPs: "127.0.0.1", MaintenanceMessage: strings.Repeat("$", 200)},
		} {
			conf += fixture.nginx()
		}
		if err := os.WriteFile(filepath.Join(dir, "maintenance.conf"), []byte(conf), 0600); err != nil {
			t.Fatal(err)
		}
	}
	a := Runtime{SiteRef: ref, Kind: "node", Port: 3333, Version: "node20", Entry: "index.js", WorkDir: "apps/api"}
	if a.validate("site-runtime") != nil || !strings.Contains(a.service("tenant"), "WorkingDirectory="+ref.Home()+"/htdocs/apps/api\n") {
		t.Fatal(a)
	}
	a.WorkDir = "../outside"
	if a.validate("site-runtime") == nil {
		t.Fatal("unsafe runtime path")
	}
}
func TestNestedDependencies(t *testing.T) {
	d := t.TempDir()
	for name, content := range map[string]string{"requirements.txt": "-r more.txt", "more.txt": "pkg==1"} {
		if e := os.WriteFile(filepath.Join(d, name), []byte(content), 0600); e != nil {
			t.Fatal(e)
		}
	}
	a, e := pythonRequirements(d)
	if e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(d, "more.txt"), []byte("pkg==2"), 0600); e != nil {
		t.Fatal(e)
	}
	if b, e := pythonRequirements(d); e != nil || a == b {
		t.Fatal("reused obsolete environment", e)
	}
}

func TestNodeRollbackPreservesOwnerModules(t *testing.T) {
	home := t.TempDir()
	failed := filepath.Join(home, "failed")
	git := filepath.Join(failed, ".git")
	modules := filepath.Join(home, "node_modules")
	for _, dir := range []string{git, modules} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(git, "deploycp-npm"), "absent")
	if err := revertNodeModules(home, failed); err == nil {
		t.Fatal("moved unmarked modules")
	}
	write(filepath.Join(modules, ".deploycp-inputs"), strings.Repeat("a", 64))
	if err := revertNodeModules(home, failed); err != nil {
		t.Fatal(err)
	}
	if current, e := nodeMarker(modules); e != nil || current != "absent" {
		t.Fatal(current, e)
	}
}
