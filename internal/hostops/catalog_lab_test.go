package hostops

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func requireRuntimeLab(t *testing.T) {
	if os.Getenv("DEPLOYCP_CATALOG_LAB") != "1" {
		t.Skip("disposable catalog container only")
	}
	if _, err := os.Stat("/.dockerenv"); err != nil || os.Geteuid() != 0 {
		t.Fatal("requires root inside Docker")
	}
}
func TestLiveCatalogLab(t *testing.T) {
	requireRuntimeLab(t)
	if err := RefreshCatalogs(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"go", "node", "python", "php"} {
		t.Log(k, OfficialVersions(k))
	}
}
func TestSideBySideLab(t *testing.T) {
	requireRuntimeLab(t)
	ctx := context.Background()
	var python string
	for _, v := range OfficialVersions("python") {
		if strings.HasPrefix(v, "python3.13.") {
			python = v
		}
	}
	for _, p := range []Package{{"python", python}, {"php", "8.4"}} {
		t.Run(p.Kind, func(t *testing.T) {
			if p.validate("runtime-install") != nil {
				t.Fatal("plan")
			}
			if !p.ownsSlot(runtimeRoot+"/"+p.Kind+"/"+p.Version) && p.apply(ctx, "runtime-install").Failed {
				t.Fatal("install", p)
			}
			if p.Kind == "python" {
				tool := runtimeRoot + "/python/" + p.Version + "/bin/python3"
				dir, err := os.MkdirTemp("", "venv-")
				if err != nil {
					t.Fatal(err)
				}
				defer os.RemoveAll(dir)
				if os.Chmod(dir, 0777) != nil || p.verifyTool(ctx, tool, "-Im", "venv", dir+"/env") != nil || p.verifyTool(ctx, dir+"/env/bin/python", "-m", "pip", "--version") != nil {
					t.Fatal("managed venv and pip")
				}
			}
			if p.Kind == "php" {
				if !PrivatePHP(p.Version) {
					t.Fatal("not private")
				}
				s := siteRecord{SiteRef: SiteRef{ID: 942}, Kind: "php", User: "deploycpbuildtest", PHP: p.Version, VersionedPool: true}
				if !strings.Contains(s.nginx(), "unix:"+s.socketPath()+";") || publish(s.poolFile(), s.poolText(), 0644, 0) != nil || s.reloadPool(ctx) != nil {
					t.Fatal("pool")
				}
				for range 100 {
					if st, e := os.Stat(s.socketPath()); e == nil && st.Mode()&os.ModeSocket != 0 {
						break
					}
					time.Sleep(50 * time.Millisecond)
				}
				if _, err := os.Stat(s.socketPath()); err != nil {
					t.Fatal("socket", err)
				}
				if !p.apply(ctx, "runtime-remove").Failed {
					t.Fatal("removed a private version with an unregistered pool")
				}
				if os.Remove(s.poolFile()) != nil || s.reloadPool(ctx) != nil {
					t.Fatal("cleanup pool")
				}
				if p.selectDefault(ctx) != nil || !p.apply(ctx, "runtime-remove").Failed || (Package{Kind: "php"}).selectDefault(ctx) != nil {
					t.Fatal("default")
				}
			}
		})
	}
}

func TestFPMMigrationLab(t *testing.T) {
	requireRuntimeLab(t)
	ctx := context.Background()
	native := "8.5"
	if rpmHost() {
		native = "8.0"
	}
	s := siteRecord{SiteRef: SiteRef{ID: 951, Domain: "migration.test"}, PHP: native, Kind: "php", User: "deploycpbuildtest"}
	if !PrivatePHP("8.4") {
		t.Fatal("private PHP missing")
	}
	if err := os.MkdirAll(s.Home()+"/htdocs", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.Home()+"/htdocs/index.php", []byte("<?php echo PHP_MAJOR_VERSION,'.',PHP_MINOR_VERSION;"), 0644); err != nil {
		t.Fatal(err)
	}
	if replaceFile(s.poolFile(), s.poolText(), 0644) != nil || s.reloadPool(ctx) != nil || replaceFile(s.config(), s.nginx(), 0644) != nil || replaceFile(s.record(), s.encode(), 0600) != nil || reloadWeb(ctx) != nil {
		t.Fatal("native setup")
	}
	probe := func(want string) {
		for range 100 {
			out, e := command(ctx, "/usr/bin/curl", "-fsS", "--max-time", "2", "-H", "Host: migration.test", "http://127.0.0.1/index.php").Output()
			if e == nil && string(out) == want {
				if !s.SiteRef.HasPHPListener(want, true) {
					t.Fatal("missed active listener", want)
				}
				t.Log("HTTP 200 PHP", want)
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("HTTP check failed for", want)
	}
	probe(native)
	for _, target := range []string{"8.4", native} {
		next := s
		next.PHP = target
		next.VersionedPool = true
		if err := s.switchPool(ctx, next); err != nil {
			t.Fatal("switch", target, err)
		}
		probe(target)
		if !(Package{"php", target}).inUse() {
			t.Fatal("active pool was not protected")
		}
		s = next
	}
}

func TestRemoveCatalogLab(t *testing.T) {
	requireRuntimeLab(t)
	ctx := context.Background()
	p := Package{"php", "8.4"}
	if !PrivatePHP(p.Version) || p.apply(ctx, "runtime-remove").Failed {
		t.Fatal("unused private FPM removal")
	}
	for _, path := range []string{privateUnitFile(p.Version), phpSlot(p.Version)} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("not removed", path)
		}
	}
	if command(ctx, "/usr/bin/php", "-v").Run() != nil {
		t.Fatal("distribution PHP was affected")
	}
}
