package bootstrap

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"deploycp/internal/handlers"
)

func TestPanelAssetCaching(t *testing.T) {
	app := testPanelSecurity(t, false, true)
	issue, _ := panelRequests(t, app)
	session := issue(1)
	check := func(path string, cache bool) {
		t.Helper()
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh) Chrome/120.0")
		if path == "/platforms" {
			req.AddCookie(session)
		}
		resp, err := app.Fiber.Test(req, 10000)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		value := resp.Header.Get("Cache-Control")
		if resp.StatusCode != 200 || strings.Contains(value, "immutable") != cache || strings.Contains(value, "no-store") == cache {
			t.Errorf("%s returned %d with Cache-Control %q", path, resp.StatusCode, value)
		}
		if cache && (resp.Header.Get("Pragma") != "" || resp.Header.Get("Set-Cookie") != "") {
			t.Errorf("unexpected cookie or no-cache directive on %s", path)
		}
	}
	version := "?v=" + handlers.AssetVersion()
	check("/assets/css/app.css"+version, true)
	check("/assets/platform.js"+version, true)
	check("/assets/css/app.css?v=old", false)
	check("/assets/css/app.css", false)
	check("/login"+version, false)
	check("/platforms", false)
	files, _ := filepath.Glob("frontend/assets/vendor/workspace-*.js")
	for _, file := range files {
		check(strings.TrimPrefix(file, "frontend"), true)
	}
}

func TestPanelAssetCompression(t *testing.T) {
	app := testPanelSecurity(t, false, true)
	for _, path := range []string{"/assets/css/app.css", "/assets/platform.js", "/login"} {
		for _, tc := range []struct {
			header string
			gzip   bool
		}{
			{"", false}, {"br, gzip, deflate", true}, {"gzip;q=0", false}, {"identity", false}, {"gzip", true},
			{"gzip;q=0, *;q=1", false}, {"gzipfoo", false}, {"GZip", true}, {"gzip;q=0.2, identity;q=0.9", false},
		} {
			encoding := tc.header
			req := httptest.NewRequest("GET", path+"?v="+handlers.AssetVersion(), nil)
			req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh) Chrome/120.0")
			req.Header.Set("Accept-Encoding", encoding)
			resp, err := app.Fiber.Test(req, 10000)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil || resp.StatusCode != 200 {
				t.Fatalf("%s status %d: %v", path, resp.StatusCode, err)
			}
			want := path != "/login" && tc.gzip
			if (resp.Header.Get("Content-Encoding") == "gzip") != want {
				t.Fatalf("%s encoding %q response %v", path, encoding, resp.Header.Get("Content-Encoding"))
			}
			if path == "/login" {
				continue
			}
			if !strings.Contains(resp.Header.Get("Vary"), "Accept-Encoding") {
				t.Fatal("missing Vary")
			}
			if want {
				reader, err := gzip.NewReader(bytes.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				body, err = io.ReadAll(reader)
				reader.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			expected, err := os.ReadFile("frontend" + path)
			if err != nil || !bytes.Equal(body, expected) {
				t.Fatalf("incorrect file %s for %q", path, encoding)
			}
		}
	}
}
