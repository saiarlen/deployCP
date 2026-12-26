package services

import (
	"deploycp/internal/config"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Requires the dedicated account and empty local database fixtures in
// tests/adminer-linux.sh. Only run this inside the disposable container.
func TestIsolatedAdminerLinux(t *testing.T) {
	if os.Getenv("DEPLOYCP_DISPOSABLE_DB_TEST") != "1" || os.Geteuid() != 0 {
		t.Skip("requires disposable Linux database fixtures")
	}
	if _, err := os.Stat("/.dockerenv"); err != nil {
		t.Skip("requires disposable container")
	}
	base, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(base)
	root, err := os.MkdirTemp("/tmp", "deploycp-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	if err := os.Chmod(root, 0755); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{}
	cfg.Paths.StorageRoot = root
	cfg.Paths.LogRoot = filepath.Join(root, "logs")
	cfg.Security.SessionSecret = "fixture-panel-secret"
	cfg.Integrations.AdminerURL = "http://127.0.0.1:18081"
	cfg.Integrations.AdminerRunAs = "deploycp-dbui"
	db := &DatabaseService{cfg: cfg}
	settings := &SettingsService{cfg: cfg}
	if err := db.EnsureAdminerReady(); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, engine := range []string{"mariadb", "postgres"} {
		driver := "server"
		if engine == "postgres" {
			driver = "pgsql"
		}
		params := url.Values{driver: {"127.0.0.1"}, "username": {"dcp_fixture"}, "db": {"dcp_fixture"}}
		token, err := db.signAdminerToken(adminerTokenPayload{Engine: engine, Server: "127.0.0.1", Database: "dcp_fixture", Username: "dcp_fixture", Password: "fixture-password", Expires: time.Now().Add(time.Minute).Unix()})
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest("GET", cfg.Integrations.AdminerURL+"/?"+params.Encode(), nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Deploycp-Engine", engine)
		req.Header.Set("X-Deploycp-Adminer-Token", token)
		req.Header.Set("X-Deploycp-Proof", settings.AdminerProof(engine, token))
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		// PostgreSQL selects a default schema with a same-helper redirect.
		for redirects := 0; redirects < 3 && res.StatusCode == 302; redirects++ {
			next, err := res.Location()
			res.Body.Close()
			if err != nil || next.Host != req.URL.Host || next.Scheme != req.URL.Scheme {
				t.Fatal("unexpected helper redirect")
			}
			t.Logf("redirect path %s fields %v", next.Path, next.Query().Has("ns"))
			req.URL = next
			res, err = client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != 200 || !strings.Contains(string(body), "dcp_sentinel") || strings.Contains(string(body), "fixture-password") {
			t.Fatalf("%s auto-login: status %d, sentinel missing or credentials disclosed, %v", engine, res.StatusCode, err)
		}
		t.Logf("verified %s table", engine)
	}
	for _, path := range []string{"/", "/adminer.php", "/index.php"} {
		res, err := client.Get(cfg.Integrations.AdminerURL + path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 403 {
			t.Fatal(fmt.Sprintf("unsigned %s: %d", path, res.StatusCode))
		}
	}
}
