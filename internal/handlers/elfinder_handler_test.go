package handlers

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func TestElfinderRejectsSymlinkTargetOutsideRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link.txt")
	if err := os.Symlink(outsideFile, link); err != nil {
		t.Fatal(err)
	}

	if err := ensureExistingPathWithinRoot(root, link); err == nil {
		t.Fatal("expected symlink outside root to be rejected")
	}
}

func TestElfinderRejectsCreateThroughSymlinkDirectoryOutsideRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	linkDir := filepath.Join(root, "outside")
	if err := os.Symlink(outside, linkDir); err != nil {
		t.Fatal(err)
	}

	if err := ensureCreatablePathWithinRoot(root, filepath.Join(linkDir, "new.txt")); err == nil {
		t.Fatal("expected create through symlink directory outside root to be rejected")
	}
}

func TestElfinderAllowsSymlinkTargetInsideRoot(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	if err := os.Mkdir(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(root, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}

	if err := ensureCreatablePathWithinRoot(root, filepath.Join(linkDir, "new.txt")); err != nil {
		t.Fatalf("expected symlink inside root to be allowed: %v", err)
	}
}

func TestElfinderMutations(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := fiber.New()
	h := &ElfinderHandler{}
	app.Post("/", func(c *fiber.Ctx) error { return h.fileCommand(c, nil, root) })
	call := func(cmd, target, name string, wantError bool, items ...string) []string {
		t.Helper()
		form := url.Values{"cmd": {cmd}, "target": {elfHash(target)}, "dst": {elfHash(target)}, "name": {name}}
		if cmd == "chmod" {
			form.Set("mode", name)
		}
		for _, item := range items {
			form.Add("targets[]", elfHash(item))
		}
		req := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res, err := app.Test(req, 5000)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var reply struct {
			Error   string
			Removed []string
			Added   []elfEntry
		}
		if err := json.NewDecoder(res.Body).Decode(&reply); err != nil {
			t.Fatal(err)
		}
		if (reply.Error != "") != wantError || strings.Contains(reply.Error, root) ||
			(!wantError && cmd != "rm" && cmd != "chmod" && len(reply.Added) == 0) {
			t.Fatalf("%s %s %s %v: unexpected result %+v", cmd, target, name, items, reply)
		}
		return reply.Removed
	}
	path := func(rel string) string { return filepath.Join(root, rel) }
	write := func(rel string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path(rel), []byte(rel), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path(rel), mode); err != nil {
			t.Fatal(err)
		}
	}
	check := func(rel, content string, mode os.FileMode) {
		t.Helper()
		data, err := os.ReadFile(path(rel))
		if err != nil || string(data) != content {
			t.Fatalf("%s: content %q, %v", rel, data, err)
		}
		if info, err := os.Stat(path(rel)); err != nil || info.Mode().Perm() != mode {
			t.Fatalf("%s: unexpected mode %v, %v", rel, info, err)
		}
	}

	write("source", 0755)
	write("existing", 0640)
	call("mkfile", "", "existing", true)
	if err := os.Symlink(path("existing"), path("link")); err != nil {
		t.Fatal(err)
	}
	call("mkfile", "", "link", true)
	call("rename", "source", "link", true)
	if _, err := os.Readlink(path("link")); err != nil {
		t.Fatal(err)
	}
	call("rename", "source", "existing", true)
	check("source", "source", 0755)
	check("existing", "existing", 0640)
	for _, cmd := range []string{"open", "tree", "parents", "ls", "search", "size"} {
		call(cmd, "missing", "", true)
	}
	call("open", "existing", "", true)
	call("chmod", "missing", "0755", true)
	call("chmod", "", "0755", true)
	call("chmod", "link", "0777", true)
	call("chmod", "existing", "4755", true)
	check("existing", "existing", 0640)
	call("chmod", "existing", "600", false)
	check("existing", "existing", 0600)
	call("chmod", "existing", "0640", false)
	call("archive", "", "partial.zip", true, "source", "missing")
	if _, err := os.Stat(path("partial.zip")); !os.IsNotExist(err) {
		t.Fatal("published incomplete archive", err)
	}
	call("archive", "", "complete.zip", false, "source", "existing")
	call("extract", "complete.zip", "", false)
	if data, err := os.ReadFile(path("complete/source")); err != nil || string(data) != "source" {
		t.Fatal("archive contents", err)
	}
	call("mkfile", "", "fresh", false)
	call("rename", "fresh", "renamed", false)
	for _, name := range []string{"", ".", "..", "dir/file"} {
		call("mkfile", "", name, true)
		call("rename", "renamed", name, true)
	}
	call("mkdir", "", "tree", false)
	call("mkdir", "", "tree", true)
	call("mkdir", "", "out", false)
	call("rename", "tree", "out", true)
	call("mkdir", "tree", "child", false)
	write("tree/child/run", 0750)
	if err := os.Chmod(path("tree/child"), 0770); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path("tree/child"), path("alias")); err != nil {
		t.Fatal(err)
	}
	for _, dest := range []string{"tree", "tree/child", "alias"} {
		call("paste", dest, "", true, "tree")
		if _, err := os.Lstat(path(dest + "/tree")); !os.IsNotExist(err) {
			t.Fatal("created recursive destination", dest, err)
		}
	}
	call("paste", "out", "", false, "source", "tree")
	check("out/source", "source", 0755)
	check("out/tree/child/run", "tree/child/run", 0750)
	if info, err := os.Stat(path("out/tree/child")); err != nil || info.Mode().Perm() != 0770 {
		t.Fatal("lost directory mode", err)
	}
	call("paste", "out", "", false, "source")
	check("out/source(1)", "source", 0755)
	// The read-only child is copied before the loop stops the operation.
	if err := os.Chmod(path("tree/child"), 0555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(path("tree/child"), 0755)
	if err := os.Symlink(path("tree"), path("tree/loop")); err != nil {
		t.Fatal(err)
	}
	call("paste", "out", "", true, "tree")
	if entries, err := os.ReadDir(path("out")); err != nil || len(entries) != 3 {
		t.Fatalf("failed copy left partial items: %v, %v", entries, err)
	}
	call("rm", "", "", true)
	call("rm", "", "", true, "")
	removed := call("rm", "", "", true, "renamed", "missing", "existing")
	if len(removed) != 1 || removed[0] != elfHash("renamed") {
		t.Fatal("wrong partial result", removed)
	}
	check("existing", "existing", 0640)
	if os.Geteuid() != 0 {
		if err := os.Chmod(path("out"), 0000); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(path("out"), 0755)
		call("open", "out", "", true)
		if err := os.Chmod(path("out"), 0555); err != nil {
			t.Fatal(err)
		}
		if removed := call("rm", "", "", true, "out/source"); len(removed) != 0 {
			t.Fatal("reported failed deletion as successful")
		}
		check("out/source", "source", 0755)
	}
	if removed := call("rm", "", "", false, "source"); len(removed) != 1 {
		t.Fatal(removed)
	}
}

func TestFileManagerMultipartSelection(t *testing.T) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for _, item := range []string{"one", "two"} {
		if err := form.WriteField("targets[]", item); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	app := fiber.New()
	app.Post("/", func(c *fiber.Ctx) error { return c.SendString(strings.Join(elfTargets(c, false), ",")) })
	req := httptest.NewRequest("POST", "/", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body.Reset()
	if _, err := body.ReadFrom(res.Body); err != nil || body.String() != "one,two" {
		t.Fatal("incomplete selection", body.String(), err)
	}
}

func TestFileManagerReadMethods(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &ElfinderHandler{}
	app := fiber.New()
	app.All("/", func(c *fiber.Ctx) error { return h.fileCommand(c, nil, root) })
	for _, test := range []struct {
		method, cmd, body string
		want              int
	}{
		{"GET", "open", "", 200},
		{"GET", "open", "cmd=mkfile", 400},
		{"GET", "mkfile", "", 405},
		{"HEAD", "mkfile", "", 405},
		{"GET", "rm", "", 405},
	} {
		req := httptest.NewRequest(test.method, "/?cmd="+test.cmd+"&name=new.txt", strings.NewReader(test.body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != test.want {
			t.Errorf("%s %s: got %d, want %d", test.method, test.cmd, res.StatusCode, test.want)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "new.txt")); !os.IsNotExist(err) {
		t.Fatal("unexpected file", err)
	}
}
