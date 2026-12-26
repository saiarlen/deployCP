package handlers

import (
	"archive/tar"
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArchiveRoundTripAndPermissions(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "site")
	if err := os.Mkdir(src, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "start"), []byte("hello"), 0755); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(root, "site.zip")
	if err := writeZipArchive(root, archive, root, []string{"site"}); err != nil {
		t.Fatal(err)
	}
	if err := writeZipArchive(root, archive, root, []string{"site"}); err == nil {
		t.Fatal("overwrote existing archive")
	}
	dest := filepath.Join(root, "unpacked")
	if err := extractUpload(root, archive, dest); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dest, "site", "start")
	if content, err := os.ReadFile(path); err != nil || string(content) != "hello" {
		t.Fatalf("unexpected output %q %v", content, err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm()&0100 == 0 {
		t.Fatal("lost executable bit")
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(src, "outside")); err != nil {
		t.Fatal(err)
	}
	if err := writeZipArchive(root, archive+".other", root, []string{"site"}); err == nil {
		t.Fatal("followed symlink")
	}
	if _, err := os.Stat(archive + ".other"); !os.IsNotExist(err) {
		t.Fatal("left partial archive")
	}
}

func TestUploadRejectionCleansPartialDirectory(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{"../bad", "/absolute", "a/../b", "ok"} {
		f, err := os.CreateTemp(home, "fixture-*.zip")
		if err != nil {
			t.Fatal(err)
		}
		zw := zip.NewWriter(f)
		for _, entry := range []string{"ok", name} {
			w, err := zw.Create(entry)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte("data")); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		f.Close()
		dest := filepath.Join(home, "out")
		if err := extractUpload(home, f.Name(), dest); err == nil {
			t.Fatalf("accepted %q", name)
		}
		if _, err := os.Stat(dest); !os.IsNotExist(err) {
			t.Fatal("left partial directory")
		}
	}
	f, err := os.CreateTemp(home, "fixture-*.tar")
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(f)
	if err := tw.WriteHeader(&tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "../bad"}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := extractUpload(home, f.Name(), filepath.Join(home, "out")); err == nil {
		t.Fatal("accepted tar symlink")
	}
}

func TestArchiveLimits(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	budget := archiveBudget{files: 1, bytes: 4}
	if err := budget.write(root, "too-big", 0644, 5, strings.NewReader("12345")); err == nil {
		t.Fatal("missing size limit")
	}
	if err := budget.write(root, "ok", 0644, 4, strings.NewReader("1234")); err != nil {
		t.Fatal(err)
	}
	if err := budget.write(root, "next", 0644, 0, strings.NewReader("")); err == nil {
		t.Fatal("missing file limit")
	}
}
