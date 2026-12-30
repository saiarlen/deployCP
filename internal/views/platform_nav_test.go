package views

import (
	"bytes"
	"strings"
	"testing"

	"deploycp/internal/config"
	"deploycp/internal/models"
	"deploycp/internal/services"
)

func TestPlatformHeader(t *testing.T) {
	engine := NewEngine(&config.Config{})
	if err := engine.Load(); err != nil {
		t.Fatal(err)
	}
	site := &models.Website{ID: 7, Type: "docker", Enabled: true}
	data := map[string]any{
		"PlatformKind": "website", "Item": site, "Title": "example.test", "PrimaryDomain": "example.test", "DomainScheme": "https",
		"CSRFToken": "test-token", "ServerAddress": "192.0.2.7", "CacheOn": false, "RuntimeSetupLocked": false, "ProxySite": false,
	}
	render := func() string {
		t.Helper()
		var out bytes.Buffer
		if err := engine.Render(&out, "platform_nav", data); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	header := render()
	for _, want := range []string{`aria-orientation="horizontal"`, `href="/docker"`, `href="https://example.test/"`, `name="_csrf" value="test-token"`, `name="enabled" value="false"`, `data-confirm-message="Enable maintenance mode for example.test?`, `data-tab="docker"`, `data-tab="logs"`, `data-tab="operations"`} {
		if !strings.Contains(header, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(header, "data-pm-menu") || strings.Contains(header, "disabled") || strings.Count(header, `/websites/7/toggle`) != 1 {
		t.Fatal("unexpected platform actions")
	}
	data["CacheOn"] = true
	if cached := render(); !strings.Contains(cached, "disabled") || !strings.Contains(cached, `href="#varnish"`) {
		t.Fatal("maintenance must be blocked while caching")
	}
	site.Enabled = false
	if off := render(); !strings.Contains(off, `name="enabled" value="true"`) || !strings.Contains(off, `data-confirm-message="End maintenance mode for example.test?`) || strings.Contains(off, "disabled") {
		t.Fatal("maintenance exit must be available with explicit confirmation")
	}
	delete(data, "Item")
	data["PlatformKind"] = "app"
	data["RuntimeVersion"] = "24"
	data["Status"] = &services.AppStatus{App: &models.GoApp{Runtime: "node", Host: "127.0.0.1", Port: 3001}}
	if app := render(); strings.Contains(app, "/toggle") || strings.Contains(app, `data-tab="docker"`) || !strings.Contains(app, `data-tab="runtime"`) {
		t.Fatal("standalone app received website actions")
	}
}
