package handlers

import (
	"compress/gzip"
	"context"
	"deploycp/internal/utils"
	"github.com/gofiber/fiber/v2"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogDownloadHTTP(t *testing.T) {
	app := fiber.New()
	path := filepath.Join(t.TempDir(), "app-access.log")
	day := "2026-12-30T12:00:00Z "
	want := strings.Repeat(day+strings.Repeat("a", 140)+"\n", 3000)
	if e := os.WriteFile(path, []byte("2026-12-01T12:00:00Z yesterday\n"+want+"2027-01-01T12:00:00Z tomorrow\n"), 0600); e != nil {
		t.Fatal(e)
	}
	app.Get("/logs", func(c *fiber.Ctx) error { return panelLogDownload(c, "app-access", path) })
	app.Get("/failed", func(c *fiber.Ctx) error {
		return logArchive(c, "bad.log", func(_ context.Context, _ utils.LogWindow, dst io.Writer) error {
			io.WriteString(dst, "partial content")
			return utils.ErrLogSize
		})
	})
	for url, status := range map[string]int{"/logs?period=custom&from=2026-12-30&to=2026-12-30&lines=1": 200, "/logs?period=custom&from=2026-12-32": 400, "/failed": 422, "/logs?period=custom&from=2026-02-01&to=2026-02-01": 422, "/logs?from=2026-01-01": 400} {
		res, err := app.Test(httptest.NewRequest("GET", url, nil), 5000)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != status {
			t.Fatalf("%s returned %d", url, res.StatusCode)
		}
		if status != 200 {
			if res.Header.Get("Content-Disposition") != "" {
				t.Fatal("failed archive returned attachment")
			}
			continue
		}
		if res.ContentLength <= 0 {
			t.Fatal("missing completed archive length")
		}
		if !strings.Contains(res.Header.Get("Content-Disposition"), "app-access.log.gz") || res.Header.Get("Content-Type") != "application/gzip" || !strings.Contains(res.Header.Get("Cache-Control"), "no-store") {
			t.Fatal(res.Header)
		}
		z, e := gzip.NewReader(res.Body)
		if e != nil {
			t.Fatal(e)
		}
		data, e := io.ReadAll(z)
		if e != nil || string(data) != want {
			t.Fatalf("%v got %d bytes", e, len(data))
		}
		z.Close()
	}
}
