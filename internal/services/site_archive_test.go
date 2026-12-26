package services

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"testing"

	"deploycp/internal/hostops"
)

func TestSiteArchiveBoundary(t *testing.T) {
	for _, tc := range []struct {
		path  string
		kind  byte
		valid bool
	}{
		{"./htdocs/index.html", tar.TypeReg, true},
		{"./.deploycp-user-state", tar.TypeDir, false},
		{"./.deploycp-user-state/editor/.bash_history", tar.TypeReg, false},
		{"./htdocs/.deploycp-user-state/readme", tar.TypeReg, true},
		{"./.deploycp-backup/manifest.json", tar.TypeReg, false},
		{"./.deploycp/deploy/id_deploy", tar.TypeReg, false},
		{"../other/private", tar.TypeReg, false},
		{"/etc/passwd", tar.TypeReg, false},
		{"./pipe", tar.TypeFifo, false},
		{"./htdocs/nested/link", tar.TypeSymlink, false},
	} {
		var b bytes.Buffer
		src := tar.NewWriter(&b)
		if err := src.WriteHeader(&tar.Header{Name: tc.path, Typeflag: tc.kind}); err != nil {
			t.Fatal(err)
		}
		if err := src.Close(); err != nil {
			t.Fatal(err)
		}
		tw := tar.NewWriter(io.Discard)
		if err := mergeSiteFiles(tw, tar.NewReader(&b)); (err == nil) != tc.valid {
			t.Errorf("%s unexpected result %v", tc.path, err)
		}
		tw.Close()
	}
}

func TestDocumentRootStream(t *testing.T) {
	ref := hostops.SiteRef{ID: 42, Domain: "site.example.test"}
	for _, tc := range []string{"valid", "implicit", "corrupt", "foreign", "duplicate", "link", "traversal", "missing"} {
		t.Run(tc, func(t *testing.T) {
			var src, dst bytes.Buffer
			gz := gzip.NewWriter(&src)
			w := tar.NewWriter(gz)
			add := func(name, data string, kind byte) {
				if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: int64(len(data)), Typeflag: kind}); err != nil {
					t.Fatal(err)
				}
				if _, err := w.Write([]byte(data)); err != nil {
					t.Fatal(err)
				}
			}
			add("htdocs", "", tar.TypeDir)
			add("htdocs/start", "start", tar.TypeReg)
			add("logs/secret", "private", tar.TypeReg)
			add(".deploycp-backup/databases/1.sql", "private", tar.TypeReg)
			add(".deploycp-backup/redis/r.json", "private", tar.TypeReg)
			if tc == "traversal" {
				add("htdocs/../etc", "", tar.TypeReg)
			}
			if tc == "link" {
				add("htdocs/alias", "", tar.TypeSymlink)
			}
			id := ref.ID
			if tc == "foreign" {
				id++
			}
			data := fmt.Sprintf(`{"version":1,"platform_id":%d,"files_root":%q,"databases":[{"database":"private"}],"redis":[{"label":"private"}]}`, id, ref.Home())
			const manifest = ".deploycp-backup/manifest.json"
			if tc != "missing" {
				add(manifest, data, tar.TypeReg)
			}
			if tc == "duplicate" {
				add(manifest, data, tar.TypeReg)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			if err := gz.Close(); err != nil {
				t.Fatal(err)
			}
			if tc == "corrupt" {
				src.Truncate(src.Len() - 4)
			}
			err := streamDocumentRoot(&dst, &src, ref, tc != "implicit")
			if tc != "valid" {
				if err == nil {
					t.Fatal("invalid source accepted")
				}
				if r, e := gzip.NewReader(&dst); e == nil {
					defer r.Close()
					if _, e = io.Copy(io.Discard, r); e == nil {
						t.Fatal("published gzip on error")
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			r, err := gzip.NewReader(&dst)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			plain, err := io.ReadAll(r)
			if err != nil || bytes.Contains(plain, []byte("private")) {
				t.Fatal("bad stream or leaked private material")
			}
			reader := tar.NewReader(bytes.NewReader(plain))
			for _, name := range []string{"htdocs", "htdocs/start", manifest} {
				h, err := reader.Next()
				if err != nil || h.Name != name || name == "htdocs/start" && h.Mode != 0755 {
					t.Fatalf("missing %s or lost executable mode", name)
				}
			}
			if _, err := reader.Next(); err != io.EOF {
				t.Fatal("unexpected entries")
			}
		})
	}
}
