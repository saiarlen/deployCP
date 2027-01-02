package utils

import (
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLogExportRetainedDates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "access.log")
	old := "127.0.0.1 - - [29/Dec/2026:23:59:59 +0530] previous\n"
	start := "127.0.0.1 - - [30/Dec/2026:00:00:00 +0530] first\n"
	middle := "2026/12/30 12:23:44 [error] issue\n  trace\n" + strings.Repeat("x", 200000) + "\n"
	last := "2026-12-30T18:29:59.999999999Z final\n"
	after := "[2026-12-30 18:30:00+00:00] next"
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	z.Write([]byte(old + start))
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	for suffix, data := range map[string]string{".2.gz": b.String(), ".1": middle, "": last + after, ".bak": "private", ".1.other": "unrelated"} {
		if e := os.WriteFile(path+suffix, []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
	}
	stamp, _ := time.Parse(time.RFC3339, "2026-12-30T00:00:00+05:30")
	day := LogWindow{stamp.Unix(), stamp.Add(24 * time.Hour).Unix(), "Asia/Kolkata"}
	for _, test := range []struct {
		window LogWindow
		want   string
	}{{day, start + middle + last}, {LogWindow{Zone: "UTC"}, old + start + middle + last + after}} {
		var out strings.Builder
		if e := test.window.Files(t.Context(), &out, path, os.Getuid()); e != nil || out.String() != test.want {
			t.Fatalf("got %d bytes want %d, %v", out.Len(), len(test.want), e)
		}
	}
	if e := day.Files(t.Context(), &b, path, os.Getuid()+1); !errors.Is(e, os.ErrPermission) {
		t.Fatal(e)
	}
	if e := os.Symlink(path+".bak", path+".3"); e != nil {
		t.Fatal(e)
	}
	if e := day.Files(t.Context(), &b, path, -1); e == nil {
		t.Fatal("symlink accepted")
	}
}
func TestLogExportUndated(t *testing.T) {
	day := LogWindow{Zone: "UTC", Since: 1}
	var dst bytes.Buffer
	if err := day.Copy(t.Context(), &dst, strings.NewReader("undated entry\n")); !errors.Is(err, ErrLogDates) || dst.Len() != 0 {
		t.Fatal(err)
	}
	day.Since = 0
	if err := day.Copy(t.Context(), &dst, strings.NewReader("undated entry\n")); err != nil || dst.String() != "undated entry\n" {
		t.Fatal(err)
	}
}

func TestLogExportExplicitZoneAndStructuredEntries(t *testing.T) {
	start := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	window := LogWindow{start.Unix(), start.AddDate(0, 0, 1).Unix(), "Asia/Kolkata"}
	for _, tc := range []struct{ hit, miss string }{
		{"2026-12-30 23:59:59.999 +0000", "2026-12-31 00:00:00 +0000"},
		{"2026-12-30 23:59:59 UTC", "2026-12-31 00:00:00 UTC"},
		{"time=2026-12-30T00:00:00Z level=INFO", "time=2026-12-31T00:00:00Z level=WARN"},
		{"{\"time\":\"2026-12-30T00:00:00Z\"}", "{\"timestamp\":\"2026-12-31T00:00:00Z\"}"},
	} {
		var out strings.Builder
		err := window.Copy(t.Context(), &out, strings.NewReader(tc.hit+"\n"+tc.miss+"\n"))
		if err != nil || out.String() != tc.hit+"\n" {
			t.Errorf("%q got %q, %v", tc.hit, out.String(), err)
		}
	}
}

func TestLogExportMixedRotations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "worker.log")
	dated := "2026-12-30T12:00:00Z new\n"
	for name, body := range map[string]string{path: dated, path + ".1": "old unstructured output\n"} {
		if err := os.WriteFile(name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var dst strings.Builder
	window := LogWindow{Zone: "UTC", Since: 1}
	if err := window.Files(t.Context(), &dst, path, -1); err != nil || dst.String() != dated {
		t.Fatal(err, dst.String())
	}
}

type rotationWriter func()

func (r rotationWriter) Write(b []byte) (int, error) { r(); return len(b), nil }

func TestLogExportConcurrentRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "worker.log")
	for _, name := range []string{path, path + ".1"} {
		if err := os.WriteFile(name, []byte("line\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	rotated := false
	dst := rotationWriter(func() {
		if rotated {
			return
		}
		rotated = true
		if err := os.Rename(path, path+".1"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("new\n"), 0600); err != nil {
			t.Fatal(err)
		}
	})
	if err := (LogWindow{Zone: "UTC"}).Files(t.Context(), dst, path, -1); err == nil || !rotated {
		t.Fatal("served incomplete log after rotation", err)
	}
}
