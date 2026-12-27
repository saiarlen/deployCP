package bootstrap

import (
	"fmt"
	"strings"
	"testing"

	"deploycp/internal/models"
	"deploycp/internal/services"
)

func TestServicesPanelLifecycle(t *testing.T) {
	app := testPanelSecurity(t, false, false)
	issue, request := panelRequests(t, app)
	admin := issue(1)
	app.Config.App.Separated = true
	app.Config.Features.EnableServiceManage = true
	if app.Config.Features.PlatformMode != "dryrun" {
		t.Fatal("dry-run adapter required")
	}
	page := func() string { return request(admin, "GET", "/settings?tab=services", "", 200) }
	post := func(unit, action string) { request(admin, "POST", "/services/"+unit+"/actions/"+action, "", 302) }
	// Existing local and remote connections must not require a manual import.
	for _, cache := range []models.RedisConnection{{ID: 7, Host: "localhost", Port: 6381, Label: "site-7"}, {ID: 8, Host: "127.0.0.1", Port: 6379, Label: "shared"}, {ID: 9, Host: "remote.test", Port: 6399, Label: "external"}} {
		if err := app.DB.Create(&cache).Error; err != nil {
			t.Fatal(err)
		}
	}
	body := page()
	for _, part := range []string{"deploycp-redis-7/logs", "site-7", "/services/fail2ban/logs", "/services/proftpd/logs", "Show older maintained versions", "available to add", "Host binary", "/services/nginx/actions/enable"} {
		if !strings.Contains(body, part) {
			t.Errorf("missing %s", part)
		}
	}
	for _, bad := range []string{"deploycp-redis-8", "deploycp-redis-9", "deploycp-redis-7/actions/disable", "fail2ban/actions/disable"} {
		if strings.Contains(body, bad) {
			t.Errorf("unexpected %s", bad)
		}
	}
	app.Config.Features.EnableServiceManage = false
	if view := page(); strings.Contains(view, "/services/nginx/actions/") || !strings.Contains(view, "/services/nginx/logs") {
		t.Fatal("read-only services must show logs without actions")
	}
	app.Config.Features.EnableServiceManage = true
	post("nginx", "enable")
	if !strings.Contains(page(), "/services/nginx/actions/disable") {
		t.Fatal("enable not reflected")
	}
	post("nginx", "disable")
	if !strings.Contains(page(), "/services/nginx/actions/enable") {
		t.Fatal("disable not reflected")
	}
	if n, e := app.Repos.Services.Count(); e != nil || n != 0 {
		t.Fatalf("autostart created tracking rows: %d %v", n, e)
	}
	for _, unit := range []string{"fail2ban", "deploycp-redis-7", "redis-server"} {
		post(unit, "start")
		post(unit, "enable")
		post(unit, "stop")
		post(unit, "disable")
		var count int64
		if err := app.DB.Model(&models.AuditLog{}).Where("action=? AND resource_id=?", "service.action.blocked", unit).Count(&count).Error; err != nil || count != 2 {
			t.Errorf("expected two blocked actions for %s, got %d %v", unit, count, err)
		}
	}
	if logs := request(admin, "GET", "/services/deploycp-redis-7/logs?lines=1000", "", 200); !strings.Contains(logs, "deploycp-redis-7") || !strings.Contains(logs, "1000 lines") {
		t.Fatal("missing log view")
	}
	request(admin, "POST", "/services", "name=sshd.service&type=custom&unit_path=/etc/systemd/system/sshd.service", 302)
	if n, _ := app.Repos.Services.Count(); n != 0 {
		t.Fatal("unapproved tracking")
	}
	if err := app.DB.Delete(&models.RedisConnection{}, 7).Error; err != nil {
		t.Fatal(err)
	}
	if strings.Contains(page(), `data-service-name="deploycp-redis-7"`) {
		t.Fatal("orphan Redis unit")
	}
	request(admin, "GET", "/services/deploycp-redis-7/logs", "", 302)

	// Newly created connections use exactly the same view as upgraded sites.
	if err := app.DatabaseService.CreateRedis(services.RedisInput{Host: "localhost", DB: 256}, nil, ""); err == nil {
		t.Fatal("invalid dedicated Redis database number accepted")
	}
	if err := app.DatabaseService.CreateRedis(services.RedisInput{Label: "new-site", Host: "::1", Port: 6384}, nil, ""); err != nil {
		t.Fatal(err)
	}
	var fresh models.RedisConnection
	if err := app.DB.Where("label = ?", "new-site").First(&fresh).Error; err != nil {
		t.Fatal(err)
	}
	if fresh.Host != "127.0.0.1" {
		t.Fatal("dedicated Redis must use the address bound by its unit")
	}
	if fresh.DB != 0 {
		t.Fatal("dedicated Redis database number changed because of another connection")
	}
	path := fmt.Sprintf("/services/deploycp-redis-%d/logs", fresh.ID)
	if !strings.Contains(page(), path) {
		t.Fatal("new Redis unit missing")
	}
	if err := app.DatabaseService.DeleteRedis(fresh.ID, nil, ""); err != nil {
		t.Fatal(err)
	}
	request(admin, "GET", path, "", 302)

	// A legacy record cannot authorize access after the owner or approval is gone.
	for _, name := range []string{"sshd.service", "deploycp-redis-7", "deploycp-app-site"} {
		row := models.ManagedService{Name: name, Type: "custom"}
		if err := app.DB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(name, "deploycp-") {
			url := "/services/" + fmt.Sprint(row.ID)
			request(admin, "POST", url, "name=nginx&type=custom", 302)
			request(admin, "POST", url+"/delete", "", 302)
			if current, err := app.Repos.Services.Find(row.ID); err != nil || current.Name != name {
				t.Fatal("tracking controls modified an owner-managed service")
			}
		}
		for _, ref := range []string{name, fmt.Sprint(row.ID)} {
			request(admin, "GET", "/services/"+ref+"/logs", "", 302)
		}
	}
	legacy := models.ManagedService{Name: "nginx.service", Type: "web"}
	if err := app.DB.Create(&legacy).Error; err != nil {
		t.Fatal(err)
	}
	request(admin, "POST", "/services", "name=nginx&type=web", 302)
	if _, err := app.Repos.Services.FindByName("nginx"); err == nil {
		t.Fatal("tracking a legacy .service name created a duplicate")
	}
	request(admin, "POST", fmt.Sprintf("/services/%d/delete", legacy.ID), "", 302)
	if err := app.Repos.Services.UpdateAutostart(legacy.ID, legacy.Name, true); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Repos.Services.Find(legacy.ID); err == nil {
		t.Fatal("completion of a delayed action restored an untracked service")
	}
	if !strings.Contains(page(), "Host approval required") {
		t.Fatal("missing approval warning")
	}
}
