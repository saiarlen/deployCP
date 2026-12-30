package handlers

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func TestEditorSave(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := fiber.New()
	h := &ElfinderHandler{}
	app.Post("/", func(c *fiber.Ctx) error { return h.fileCommand(c, nil, root) })
	path := filepath.Join(root, "edit.txt")
	if err = os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	orig, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	var revision string
	call := func(cmd, content, expected string) {
		t.Helper()
		body := url.Values{"target": {elfHash("edit.txt")}, "cmd": {cmd}}
		if cmd == "put" && revision != "" {
			body.Set("revision", revision)
		}
		if content != "missing" {
			body.Set("content", content)
		}
		req := httptest.NewRequest("POST", "/", strings.NewReader(body.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res, e := app.Test(req, 5000)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		data, e := io.ReadAll(res.Body)
		if e != nil || !strings.Contains(string(data), expected) {
			t.Fatalf("%s expected %q, got %.90s (%v)", cmd, expected, data, e)
		}
	}
	call("put", "unversioned edit", "Missing file revision")
	revision = editorRevision([]byte("previous"))
	call("put", "stale edit", "File changed on disk")
	revision = editorRevision([]byte("keep"))
	call("get", "missing", revision)
	call("get", "missing", `"content":"keep"`)
	lock, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	call("put", "second worker", "File is busy")
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	call("put", "missing", "error")
	call("put", strings.Repeat("é", editorLimit/2+1), "256 KiB")
	call("put", "\xff", "error")
	if data, e := os.ReadFile(path); e != nil || string(data) != "keep" {
		t.Fatal("failed save modified original", e)
	}
	exact := strings.Repeat("&", editorLimit)
	call("put", exact, "changed")
	if st, e := os.Stat(path); e != nil || st.Size() != editorLimit || st.Mode().Perm() != 0600 || os.SameFile(orig, st) {
		t.Fatal("expected atomic replacement with matching permissions", e)
	}
	call("put", "stale edit", "File changed on disk")
	revision = editorRevision([]byte(exact))
	call("put", "", "changed")
	revision = ""
	call("get", "missing", `"content":""`)
	if err = os.WriteFile(path, []byte(exact+"x"), 0600); err != nil {
		t.Fatal(err)
	}
	call("get", "missing", "256 KiB")
	if err = os.Link(path, path+".link"); err != nil {
		t.Fatal(err)
	}
	revision = editorRevision([]byte(exact + "x"))
	call("put", "other", "error")
}

func TestUploadChunks(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, "file.dat")
	if err = os.WriteFile(dest, []byte("original"), 0644); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("b", 32)
	part := strings.Repeat("a", uploadPart)
	const size = uploadPart + 3
	write := func(path string, offset, total int64, data string) error {
		return appendUpload(root, path, token, offset, total, strings.NewReader(data), true)
	}
	if write(dest, 0, maxUpload+1, part) == nil || write(dest, uploadPart, size, "end") == nil || write(dest, 0, size, "short") == nil || write(filepath.Dir(root), 0, 3, "bad") == nil {
		t.Fatal("invalid upload allowed")
	}
	if err = write(dest, 0, size, part); err != nil {
		t.Fatal(err)
	}
	if write(dest, 0, size, part) == nil || write(dest+"2", uploadPart, size, "end") == nil || write(dest, uploadPart, size+1, "test") == nil {
		t.Fatal("accepted duplicate or mismatched chunk")
	}
	if data, e := os.ReadFile(dest); e != nil || string(data) != "original" {
		t.Fatal("published partial upload")
	}
	if err = write(dest, uploadPart, size, "end"); err != nil {
		t.Fatal(err)
	}
	if data, e := os.ReadFile(dest); e != nil || string(data) != part+"end" {
		t.Fatal("file content mismatch")
	}
	if write(dest, uploadPart, size, "end") == nil {
		t.Fatal("replayed last chunk")
	}
}

func TestChunkReplacementPermissions(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, "target")
	token := strings.Repeat("a", 32)
	write := func() error { return appendUpload(root, dest, token, 0, 3, strings.NewReader("new"), true) }
	for _, mode := range []os.FileMode{0600, 0750, 0755} {
		if err = os.WriteFile(dest, []byte("old"), 0600); err != nil {
			t.Fatal(err)
		}
		if err = os.Chmod(dest, mode); err != nil {
			t.Fatal(err)
		}
		if err = write(); err != nil {
			t.Fatal(err)
		}
		st, e := os.Stat(dest)
		if e != nil {
			t.Fatal(e)
		}
		if st.Mode().Perm() != mode {
			t.Errorf("wanted %o, got %o", mode, st.Mode().Perm())
		}
	}
	if err = os.Rename(dest, dest+".bak"); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(dest+".bak", dest); err != nil {
		t.Fatal(err)
	}
	if write() == nil {
		t.Fatal("replaced a symlink")
	}
}

func TestWholeUpload(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	dest := filepath.Join(root, "upload")
	for _, data := range []string{"", "hello", strings.Repeat("x", uploadPart+5)} {
		if e = uploadWhole(root, dest, int64(len(data)), strings.NewReader(data), true); e != nil {
			t.Fatal(e)
		}
		if out, e := os.ReadFile(dest); e != nil || string(out) != data {
			t.Fatal("bad complete upload", e)
		}
	}
	if uploadWhole(root, dest, 10, strings.NewReader("short"), true) == nil {
		t.Fatal("short read accepted")
	}
	if err := os.Link(dest, dest+"-link"); err != nil {
		t.Fatal(err)
	}
	if uploadWhole(root, dest, 5, strings.NewReader("other"), true) == nil {
		t.Fatal("hard link accepted")
	}
	if st, e := os.Stat(dest); e != nil || st.Size() != uploadPart+5 {
		t.Fatal("damaged original file")
	}
}

func TestUploadRequiresConfirmation(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := fiber.New()
	h := &ElfinderHandler{}
	app.Post("/", func(c *fiber.Ctx) error { return h.fileCommand(c, nil, root) })
	send := func(content string, overwrite bool, expected string) {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		if err := form.WriteField("cmd", "upload"); err != nil {
			t.Fatal(err)
		}
		if overwrite {
			if err := form.WriteField("overwrite", "1"); err != nil {
				t.Fatal(err)
			}
		}
		w, err := form.CreateFormFile("upload[]", "draft.txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(w, content); err != nil {
			t.Fatal(err)
		}
		if err = form.Close(); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", "/", &body)
		req.Header.Set("Content-Type", form.FormDataContentType())
		res, err := app.Test(req, 5000)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil || !strings.Contains(string(data), expected) {
			t.Fatalf("want %s, got %s (%v)", expected, data, err)
		}
	}
	path := filepath.Join(root, "draft.txt")
	send("original", false, `"added"`)
	send("unconfirmed", false, `"conflict":true`)
	if b, err := os.ReadFile(path); err != nil || string(b) != "original" {
		t.Fatal("overwrote original", err)
	}
	send("approved", true, `"added"`)
	if b, err := os.ReadFile(path); err != nil || string(b) != "approved" {
		t.Fatal("replacement failed", err)
	}
}

func TestChunkUploadLateCollision(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "draft.txt")
	id := strings.Repeat("c", 32)
	part := strings.Repeat("x", uploadPart)
	if err := appendUpload(root, path, id, 0, uploadPart+1, strings.NewReader(part), false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("concurrent"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := appendUpload(root, path, id, uploadPart, uploadPart+1, strings.NewReader("y"), true); err == nil {
		t.Fatal("changed overwrite flag mid-upload")
	}
	if err := appendUpload(root, path, id, uploadPart, uploadPart+1, strings.NewReader("y"), false); err != os.ErrExist {
		t.Fatal("expected collision", err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "concurrent" {
		t.Fatal("lost concurrent file", err)
	}
	if entries, err := os.ReadDir(filepath.Join(root, ".deploycp-uploads")); err != nil || len(entries) != 0 {
		t.Fatal("left staged copy", err)
	}
	if err := appendUpload(root, path, id, 0, uploadPart+1, strings.NewReader(part), false); err != os.ErrExist {
		t.Fatal("collision not detected on first chunk", err)
	}
}
