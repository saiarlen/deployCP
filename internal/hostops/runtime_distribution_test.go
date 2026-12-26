package hostops

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRuntimeDigests(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64", "arm"} {
		for _, kind := range []string{"go", "node"} {
			versions := distributions(kind, arch)
			if len(versions) == 0 {
				t.Fatalf("missing %s/%s", kind, arch)
			}
			for _, d := range versions {
				p := Package{kind, d.version}
				if p.validate("runtime-remove") != nil || len(d.digest) != 64 || !strings.HasPrefix(d.url, "https://") {
					t.Fatal(d)
				}
			}
		}
	}
	for _, p := range []Package{{"node", "node22.99.99"}, {"go", "go1.26.999"}} {
		if p.validate("runtime-install") == nil || p.validate("runtime-remove") != nil {
			t.Fatal(p)
		}
	}
	if len(distributions("node", "unsupported")) != 0 {
		t.Fatal("unknown arch")
	}
	file, err := os.CreateTemp(t.TempDir(), "fixture")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if distributions("node", "amd64")[0].verifiedCopy(file, strings.NewReader("bad archive")) == nil {
		t.Fatal("accepted corrupted payload")
	}
}

func TestRPMSelectors(t *testing.T) {
	got := rpmVersions("php-cli 8.2.1\nphp-fpm 8.1.4\npython3.11 3.11.2\npython3.12 3.12.9\npython3.12-pip 23.1\n")
	if len(got["php"]) != 0 || len(got["python"]) != 1 || got["python"][0] != "python3.12" {
		t.Fatal(got)
	}
}

// Only in tests/runtime-rpm-docker.sh, in an empty, disposable container.
func TestDisposableRPMRuntime(t *testing.T) {
	if os.Getenv("DEPLOYCP_RPM_LAB") != "1" {
		t.Skip("requires disposable AlmaLinux")
	}
	if _, e := os.Stat("/.dockerenv"); e != nil || !rpmHost() || os.Geteuid() != 0 {
		t.Fatal("requires root in Docker")
	}
	if data, err := os.ReadFile("/proc/net/route"); err != nil || strings.Count(string(data), "\n") != 1 {
		t.Fatal("requires network isolation")
	}
	ctx := context.Background()
	candidates, err := RPMVersions(ctx)
	if err != nil || len(candidates["php"]) != 1 {
		t.Fatal(candidates, err)
	}
	t.Log(candidates)
	root := "/var/lib/deploycp/runtimes"
	if err = os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	act := func(p Package, op string, fail bool) {
		t.Helper()
		if p.validate("runtime-"+op) != nil || p.apply(ctx, "runtime-"+op).Failed != fail {
			t.Fatalf("unexpected %s %v", op, p)
		}
	}
	var added []Package
	for _, kind := range []string{"node", "go", "python", "php"} {
		versions := OfficialVersions(kind)
		if kind == "python" {
			versions = []string{"python3.11", "python3.12"}
		} else if kind == "php" {
			versions = candidates[kind]
		}
		for _, version := range versions {
			p := Package{kind, version}
			t.Log("install", p)
			act(p, "install", false)
			added = append(added, p)
			if kind == "node" || kind == "go" {
				act(p, "default", false)
				act(p, "remove", true)
				act(Package{Kind: kind}, "default", false)
			}
		}
	}
	s := siteRecord{SiteRef: SiteRef{ID: 1}, Kind: "php", User: "nobody", PHP: candidates["php"][0]}
	if !strings.Contains(s.nginx(), "unix:"+s.socketPath()+";") || publish(s.poolFile(), s.poolText(), 0644, 0) != nil || s.reloadPool(ctx) != nil {
		t.Fatal("native PHP pool")
	}
	for range 100 {
		if st, e := os.Stat(s.socketPath()); e == nil && st.Mode()&os.ModeSocket != 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if st, e := os.Stat(s.socketPath()); e != nil || st.Mode()&os.ModeSocket == 0 {
		t.Fatal("FPM socket", e)
	}
	for _, p := range added {
		act(p, "remove", false)
	}
}
