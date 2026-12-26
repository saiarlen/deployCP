package hostops

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestPrivatePHPRemovalRequiresEmptyPools(t *testing.T) {
	dir := t.TempDir()
	if !emptyPHPPools(dir) || emptyPHPPools(dir+"/missing") {
		t.Fatal("only an existing empty directory is safe")
	}
	link := t.TempDir() + "/pool.d"
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if emptyPHPPools(link) {
		t.Fatal("accepted a symlinked pool directory")
	}
	if err := os.WriteFile(dir+"/manual.conf", []byte("[manual]"), 0600); err != nil {
		t.Fatal(err)
	}
	if emptyPHPPools(dir) {
		t.Fatal("unregistered pool would be deleted")
	}
}

func TestCatalogSelectionAndValidation(t *testing.T) {
	digest := strings.Repeat("a", 64)
	for _, tc := range []struct{ kind, file, version string }{
		{"go", "go1.27.10.linux-amd64.tar.gz", "go1.27.10"},
		{"node", "node-v26.16.0-linux-x64.tar.gz", "node26.16.0"},
		{"python", "cpython-3.13.20+20261231-x86_64-unknown-linux-gnu-install_only.tar.gz", "python3.13.20"},
		{"php", "php-8.4.31.tar.gz", "8.4"},
	} {
		entry, ok := parseRelease(tc.kind, "amd64", tc.file, digest)
		if !ok || entry.version != tc.version || !strings.HasPrefix(entry.url, "https://") {
			t.Fatal(tc)
		}
		fresh := catalogFor(tc.kind, "amd64", []distribution{entry})
		found := false
		for _, d := range fresh {
			if d.file == tc.file {
				found = true
			}
		}
		if !found {
			t.Fatal("new release not selected", tc)
		}
		for _, bad := range []string{"../" + tc.file, tc.file + "?query", tc.file + "/", strings.Replace(tc.file, ".", "-rc1.", 1)} {
			if _, ok := parseRelease(tc.kind, "amd64", bad, digest); ok {
				t.Fatal(bad)
			}
		}
		if _, ok := parseRelease(tc.kind, "amd64", tc.file, strings.Repeat("g", 64)); ok {
			t.Fatal("bad digest")
		}
	}
	old := catalogFor("node", "amd64", nil)[0]
	altered := old
	altered.digest = digest
	lower, _ := parseRelease("node", "amd64", "node-v26.1.0-linux-x64.tar.gz", digest)
	if got := catalogFor("node", "amd64", []distribution{altered, lower}); got[0] != old {
		t.Fatal("replaced trusted release", got)
	}
}

func TestDiscoveryFiltersUnstableAndForeignAssets(t *testing.T) {
	digest := strings.Repeat("b", 64)
	for _, tc := range []struct{ kind, input string }{
		{"go", `[{"stable":false,"files":[{"filename":"go1.31.0.linux-amd64.tar.gz","sha256":"%s"}]},{"stable":true,"files":[{"filename":"go1.30.0.linux-amd64.tar.gz","sha256":"%s"}]}]`},
		{"python", `{"tag_name":"20261231","assets":[{"name":"cpython-3.13.1+20261230-x86_64-unknown-linux-gnu-install_only.tar.gz","digest":"sha256:%s"},{"name":"cpython-3.13.1+20261231-x86_64-unknown-linux-gnu-install_only.tar.gz","digest":"sha256:%s"}]}`},
		{"php", `{"supported_versions":["8.4","../8.5"],"version":"8.4.29","source":[{"filename":"php-8.4.30.tar.gz","sha256":"%s"},{"filename":"php-8.4.29.tar.gz","sha256":"%s"}]}`},
	} {
		files, err := discover(t.Context(), tc.kind, "amd64", func(url string) ([]byte, error) {
			if strings.Contains(url, "..") {
				t.Fatal(url)
			}
			return []byte(fmt.Sprintf(tc.input, digest, digest)), nil
		})
		if err != nil || len(files) != 1 || files[0].digest != digest {
			t.Fatal(tc.kind, files, err)
		}
	}
	for _, k := range []string{"go", "node", "php", "python"} {
		if _, err := discover(t.Context(), k, "amd64", func(string) ([]byte, error) { return []byte("bad metadata"), nil }); err == nil {
			t.Fatal(k)
		}
	}
}

func TestCatalogPythonRebuild(t *testing.T) {
	makeBuild := func(date, digit string) distribution {
		d, ok := parseRelease("python", "amd64", "cpython-3.15.99+"+date+"-x86_64-unknown-linux-gnu-install_only.tar.gz", strings.Repeat(digit, 64))
		if !ok {
			t.Fatal(date)
		}
		return d
	}
	first := makeBuild("20261201", "a")
	rebuild := makeBuild("20261215", "b")
	conflict := makeBuild("20261215", "c")
	got := catalogFor("python", "amd64", []distribution{first, rebuild, conflict, first})
	if got[0] != rebuild {
		t.Fatal("expected newest build without replacing its pinned digest", got)
	}
	if _, ok := parseRelease("php", "amd64", "php-8.4.01.tar.gz", first.digest); ok {
		t.Fatal("accepted a noncanonical version")
	}
}

func TestCatalogOfflineReason(t *testing.T) {
	offline := errors.New("network unavailable")
	for _, kind := range []string{"node", "go", "python", "php"} {
		_, err := discover(t.Context(), kind, "amd64", func(string) ([]byte, error) { return nil, offline })
		if !errors.Is(err, offline) {
			t.Fatalf("%s lost refresh failure: %v", kind, err)
		}
	}
}
