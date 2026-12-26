package hostops

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestRestoreRequiresSiteManifestAndPlainFiles(t *testing.T) {
	ref := SiteRef{ID: 2, Domain: "lab.example.test"}
	manifest := `{"version":1,"platform_id":2,"files_root":"/home/deploycp-sites/lab.example.test"}`
	for _, tc := range []struct {
		name           string
		kind           byte
		path, metadata string
		ok             bool
	}{
		{"valid", tar.TypeReg, "htdocs/index.html", manifest, true},
		{"foreign", tar.TypeReg, "htdocs/index.html", `{"version":1,"platform_id":12}`, false},
		{"traversal", tar.TypeReg, "htdocs/../secret", manifest, false},
		{"symlink", tar.TypeSymlink, "htdocs/link", manifest, false},
		{"hardlink", tar.TypeLink, "htdocs/link", manifest, false},
		{"extra", tar.TypeReg, ".ssh/key", manifest, false},
		{"missing", tar.TypeReg, "htdocs/index.html", "", false},
		{"db", tar.TypeReg, "htdocs/index.html", manifest[:len(manifest)-1] + `,"databases":[{}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body bytes.Buffer
			gz := gzip.NewWriter(&body)
			tw := tar.NewWriter(gz)
			add := func(kind byte, name, value string) {
				if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: kind, Mode: 0755, Size: int64(len(value))}); err != nil {
					t.Fatal(err)
				}
				if _, err := tw.Write([]byte(value)); err != nil {
					t.Fatal(err)
				}
			}
			add(tar.TypeDir, "htdocs", "")
			data := ""
			if tc.kind == tar.TypeReg {
				data = "sample"
			}
			add(tc.kind, tc.path, data)
			if tc.metadata != "" {
				add(tar.TypeReg, ".deploycp-backup/manifest.json", tc.metadata)
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			if err := gz.Close(); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			if err := unpackWebsite(&body, dir, ref); (err == nil) != tc.ok {
				t.Fatalf("unexpected restore result %v", err)
			}
			if tc.ok {
				if b, err := os.ReadFile(filepath.Join(dir, "index.html")); err != nil || string(b) != "sample" {
					t.Fatal("missing file")
				}
			}
		})
	}
}

func TestRestoreWithoutService(t *testing.T) {
	for _, kind := range []string{"static", "php", "go", "python", "node", "binary"} {
		site := siteRecord{Kind: kind}
		if !site.canRestoreWithoutService() {
			t.Fatal(kind)
		}
		site.Port = 8123
		if site.canRestoreWithoutService() {
			t.Fatal("ignored port", kind)
		}
		site.Port = 0
		site.Runtime = &Runtime{}
		if site.canRestoreWithoutService() {
			t.Fatal("ignored runtime", kind)
		}
	}
	if (siteRecord{Kind: "proxy"}).canRestoreWithoutService() {
		t.Fatal("unexpected platform kind")
	}
}
