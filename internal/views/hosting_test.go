package views

import (
	"bytes"
	"strings"
	"testing"

	"deploycp/internal/config"
	"deploycp/internal/models"
	"deploycp/internal/services"
)

func TestPlatformHostingVariants(t *testing.T) {
	engine := NewEngine(&config.Config{})
	if err := engine.Load(); err != nil {
		t.Fatal(err)
	}
	data := map[string]any{
		"CSRFToken": "fixture", "ManagedRestore": true, "IsAdmin": true,
		"dbRoot": "/apps", "dbOwner": &models.GoApp{ID: 12, Name: "test"},
		"MariaDBItems":  []models.DatabaseConnection{{ID: 1, Database: "shop", Username: "shop_owner", Host: "localhost", Port: 3306}},
		"PostgresItems": []models.DatabaseConnection{{ID: 2, Database: "reports", Host: "remote.test", Port: 5432, PasswordEnc: "private-marker"}},
		"RedisItems":    []models.RedisConnection{{ID: 3, Host: "::1", Port: 6381}},
		"DBTools":       map[string]bool{"MariaDB": false, "Postgres": true, "Redis": false},
		"localDatabase": services.LocalDatabaseHost,
	}
	render := func(name string, want ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := engine.Render(&out, "platform_"+name, data); err != nil {
			t.Fatal(err)
		}
		html := out.String()
		for _, fragment := range want {
			if !strings.Contains(html, fragment) {
				t.Errorf("%s missing %q", name, fragment)
			}
		}
		return html
	}
	db := render("databases", "/apps/12/manage/database/1/password", "/apps/12/manage/database/2/postgres-adminer",
		"/apps/12/manage/redis/3/delete", "Update saved credentials", "remote.test:5432", "test-pg", `data-copy-value="[::1]:6381"`, `data-copy-value="::1"`)
	for _, unexpected := range []string{"/websites/", "private-marker", "/1/adminer", "/3/info", "127.0.0.1:5432</code>"} {
		if strings.Contains(db, unexpected) {
			t.Errorf("unexpected connection detail or action %q", unexpected)
		}
	}
	if strings.Count(db, "confirm_database") != 1 || strings.Count(db, "type=\"password\"") != 6 {
		t.Error("local confirmation or password masking lost")
	}

	site := &models.Website{ID: 7, Name: "shop.test", Type: "proxy", Enabled: false}
	data["Item"], data["ManagedVhost"], data["ProxySite"] = site, true, true
	data["VhostContent"] = "server { # <demo> }"
	if strings.Contains(render("nginx", "websocket on;", "proxy_read_timeout 60s;", "Validate and save", "&lt;demo&gt;"), "spa_fallback") {
		t.Error("static example exposed for proxy")
	}
	data["IsAdmin"] = false
	for _, managed := range []bool{true, false} {
		data["ManagedVhost"] = managed
		if html := render("nginx", "Generated configuration", "&lt;demo&gt;"); strings.Contains(html, "<form") {
			t.Error("read-only Nginx view includes editing actions")
		}
	}
	data["IsAdmin"] = true
	render("nginx", "name=\"vhost_content\"")
	data["ManagedVhost"], data["CacheReady"], data["CacheStatus"] = true, false, "Service stopped"
	data["CacheBlocked"], data["CacheOn"] = true, true
	data["VarnishCfg"] = &models.VarnishConfig{Enabled: true, Server: "127.0.0.1:6081", CacheLifetime: 90}
	data["BasicAuth"] = &models.BasicAuth{Enabled: true}
	data["IPBlocks"], data["BotBlocks"] = []models.IPBlock{{}}, []models.BotBlock{{}}
	cache := render("varnish", "Disable policy", "Service stopped", "platform is disabled", "IP access rules", "Bot blocking", "Basic authentication", "value=\"90\"")
	if strings.Contains(cache, "cache_action") || !strings.Contains(cache, "disabled aria-label=\"Varnish policy\"") {
		t.Error("blocked policy permits purge or activation")
	}
}
