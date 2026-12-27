package hostops

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRuntimeSize(t *testing.T) {
	base := t.TempDir()
	app := filepath.Join(base, "htdocs", "app")
	if err := os.MkdirAll(filepath.Join(app, "src"), 0700); err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string]string{"htdocs/app/main": "abc", "htdocs/app/src/file": "12345", "htdocs/unrelated": "not counted"} {
		if err := os.WriteFile(filepath.Join(base, path), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range map[string]string{"linked": "../../htdocs/unrelated", "loop": ".", "outside": t.TempDir()} {
		if err := os.Symlink(target, filepath.Join(app, name)); err != nil {
			t.Fatal(err)
		}
	}
	size, err := measureDirectory(t.Context(), base, "htdocs/app", 6)
	if err != nil || size.Bytes != 8 || size.Capped {
		t.Fatal(size, err)
	}
	if size, err = measureDirectory(t.Context(), base, "htdocs/app", 5); err != nil || !size.Capped {
		t.Fatal(size, err)
	}
	for _, dir := range []string{"htdocs/app/outside", "htdocs/app/loop/src", "htdocs/missing", "htdocs/../htdocs"} {
		if _, err := measureDirectory(t.Context(), base, dir, 10); err == nil {
			t.Errorf("accepted %s", dir)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := measureDirectory(ctx, base, "htdocs/app", 10); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestRuntimeSizeRequest(t *testing.T) {
	ref := SiteRef{ID: 12, Domain: "studio.test"}
	req := Request{Operation: "site-runtime-size", Log: &ref, Lines: 1}
	if err := req.validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Request{{Lines: 2}, {Lines: 1, LogName: "some.log"}, {Lines: 1, Unit: "nginx"}, {Lines: 1, Profile: "/tmp"}} {
		bad.Operation, bad.Log = req.Operation, req.Log
		if bad.validate() == nil {
			t.Errorf("unexpected request accepted: %+v", bad)
		}
	}
	var site siteRecord
	site.SiteRef = ref
	if !site.runtimeSize(t.Context()).Failed {
		t.Fatal("missing runtime accepted")
	}
	if _, err := RuntimeDiskUsage(t.Context(), ref.ID, t.TempDir(), true); err == nil {
		t.Fatal("separated mode read an arbitrary local directory")
	}
}
