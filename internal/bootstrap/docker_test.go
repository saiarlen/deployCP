package bootstrap

import (
	"bytes"
	"deploycp/internal/models"
	"deploycp/internal/services"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDockerAccessAndHistory(t *testing.T) {
	app := testPanel(t, false)
	sessionFor, request := panelRequests(t, app)
	admin := sessionFor(1)
	request(admin, "GET", "/settings/docker", "", 404)
	app.Config.App.Separated = true
	for _, role := range []string{"site_manager", "user"} {
		if e := app.DB.Exec("INSERT INTO users (username,email,password_hash,role,is_admin,is_active) VALUES (?,?, 'test',?,0,1)", role, role+"@example.invalid", role).Error; e != nil {
			t.Fatal(e)
		}
	}
	for _, kind := range []string{"docker", "docker", "php"} {
		name := fmt.Sprintf("%s%d.test", kind, time.Now().UnixNano())
		site := models.Website{Type: kind, Name: name, RootPath: "/home/deploycp-sites/" + name + "/htdocs", Domains: []models.WebsiteDomain{{Domain: name, Primary: true}}}
		if e := app.DB.Create(&site).Error; e != nil {
			t.Fatal(e)
		}
		if e := app.Repos.Websites.RecordDocker(&models.DockerMetric{WebsiteID: site.ID, At: time.Now(), Status: "Healthy"}); e != nil {
			t.Fatal(e)
		}
	}
	if e := app.Repos.UserPlatformAccess.ReplaceForUser(3, []uint{1}); e != nil {
		t.Fatal(e)
	}
	manager, viewer := sessionFor(2), sessionFor(3)
	for _, who := range []*http.Cookie{manager, viewer} {
		request(who, "POST", "/websites/1/delete", "confirm_domain=wrong.test&backups=delete&purge_docker=yes", 403)
	}
	request(admin, "POST", "/websites/1/delete?confirm_domain=wrong.test", "backups=keep", 400)
	path := "/websites/1/docker/postgres/db/1827791095001"
	request(admin, "GET", path, "", 200)
	request(admin, "GET", strings.Replace(path, "postgres", "shell", 1), "", 400)
	request(admin, "POST", path, "mode=tables", 400)
	for _, tc := range []struct {
		mode, confirm string
		want          int
	}{{"query", "", 400}, {"import", "", 400}, {"import", "IMPORT", 400}, {"query", "RUN", 422}, {"export", "", 422}, {"exec", "", 422}} {
		var buf bytes.Buffer
		form := multipart.NewWriter(&buf)
		for name, value := range map[string]string{"mode": tc.mode, "confirm": tc.confirm, "database": "shop", "user": "app", "password": "never-return-this", "sql": "SELECT 42;"} {
			if e := form.WriteField(name, value); e != nil {
				t.Fatal(e)
			}
		}
		if e := form.Close(); e != nil {
			t.Fatal(e)
		}
		req := httptest.NewRequest("POST", path, &buf)
		req.AddCookie(admin)
		req.Header.Set("Content-Type", form.FormDataContentType())
		req.Header.Set("Accept", "application/json")
		res, e := app.Fiber.Test(req, 5000)
		if e != nil {
			t.Fatal(e)
		}
		body, e := io.ReadAll(res.Body)
		res.Body.Close()
		// No owner is provisioned for this fixture. Confirmed requests
		// must stop before the host helper and disclose no credentials.
		if e != nil || res.StatusCode != tc.want || bytes.Contains(body, []byte("never-return-this")) || bytes.Contains(body, []byte("SELECT 42")) {
			t.Fatalf("%s %d", tc.mode, res.StatusCode)
		}
	}
	request(viewer, "GET", path, "", 403)
	request(manager, "GET", path, "", 403)
	policy := services.InitialDatabaseAccess()
	policy.Postgres = "platform"
	policy.MariaDB = "disabled"
	save := func() {
		if err := app.SettingsService.SaveDatabaseAccess(policy, nil, ""); err != nil {
			t.Fatal(err)
		}
	}
	save()
	request(viewer, "GET", path, "", 200)
	request(viewer, "GET", strings.Replace(path, "/1/", "/2/", 1), "", 403)
	request(admin, "GET", strings.Replace(path, "postgres", "mysql", 1), "", 403)
	request(admin, "GET", strings.Replace(path, "/1/", "/3/", 1), "", 404)
	policy.Reconfirm = true
	save()
	request(admin, "GET", path, "", 302)
	request(admin, "POST", path, "mode=tables", 403)
	policy.Postgres = "disabled"
	save()
	request(admin, "GET", path, "", 403)
	policy = services.InitialDatabaseAccess()
	save()
	for _, role := range []*http.Cookie{manager, viewer} {
		request(role, "GET", "/websites/1/docker?view=relays", "", 403)
		for _, action := range []string{"check", "add", "enable", "edit", "disable", "remove"} {
			request(role, "POST", "/websites/1/docker", "action=relay-"+action+"&port=13306", 403)
		}
	}
	request(admin, "GET", "/websites/3/docker?view=relays", "", 404)
	request(admin, "POST", "/websites/1/docker", "action=relay-add&port=13306&target=3306&service=db&sources=0.0.0.0%2F0", 422)
	request(admin, "POST", "/websites/1/docker", "action=relay-invalid&port=13306", 400)
	request(manager, "GET", "/settings/docker", "", 403)
	request(manager, "POST", "/settings/docker", "action=install&confirm=INSTALL", 403)
	request(admin, "POST", "/settings/docker", "action=install", 400)
	request(admin, "POST", "/settings/docker", "action=install&confirm=install", 400)
	request(admin, "POST", "/websites/1/docker", "action=install&confirm=INSTALL", 400)
	request(manager, "POST", "/platforms", "create_kind=docker", 403)
	request(viewer, "GET", "/websites/2/docker?view=history", "", 403)
	request(viewer, "GET", "/websites/1/docker?view=logs", "", 403)
	request(viewer, "GET", "/websites/1/docker?view=logs&download=1&deployment=1&period=today", "", 403)
	request(viewer, "GET", "/websites/2/manage/log-content?file=access.log&download=1&period=today", "", 403)
	request(viewer, "GET", "/settings?tab=events&download=1&period=all", "", 403)
	request(viewer, "GET", "/settings/panel-logs/app-access?download=1&period=today", "", 403)
	request(viewer, "GET", "/websites/1/docker?view=logs&download=1&all=1", "", 403)
	request(viewer, "GET", "/websites/2/docker?view=logs&download=1&service=web", "", 403)
	request(manager, "GET", "/websites/1/docker?view=changes&release=1827791095001", "", 403)
	request(viewer, "GET", "/websites/1/docker?view=changes&release=1827791095001", "", 403)
	request(manager, "POST", "/websites/1/docker", "action=validate&MergeEnv=on&revision=1827791095001", 403)
	for _, query := range []string{"all=1&service=web", "deployment=1&all=1", "deployment=1&service=web", "service=web&lines=20000", "all=1&release=stale", "service=web&period=custom&from=2026-01-04&to=2026-01-03", "service=--all", "period=today"} {
		request(admin, "GET", "/websites/1/docker?view=logs&download=1&"+query, "", 400)
	}
	for _, field := range []string{"LogSize=", "LogSize=0", "LogSize=51", "LogFiles=", "LogFiles=0", "LogFiles=11", "LogFiles=invalid", "LogFiles=3&LogFiles=7"} {
		if data := request(admin, "POST", "/websites/1/docker", "action=validate&"+field, 422); !strings.Contains(data, "log files per container") {
			t.Fatal(data)
		}
	}
	request(viewer, "GET", "/websites/1/docker?view=sources", "", 403)
	request(manager, "GET", "/websites/1/docker?view=sources", "", 403)
	request(admin, "GET", "/websites/3/docker?view=sources", "", 404)
	if data := request(admin, "POST", "/websites/1/docker", "action=validate&Directory=..%2Foutside", 422); !strings.Contains(data, "relative to htdocs") {
		t.Fatal(data)
	}
	request(viewer, "POST", "/websites/1/docker", "action=start", 403)
	request(manager, "POST", "/websites/1/docker", "action=stop&override=yes&service=db", 403)
	request(manager, "POST", "/websites/1/docker", "action=deploy", 403)
	request(admin, "GET", "/websites/3/docker?view=history", "", 404)
	request(admin, "GET", "/websites/1/docker?view=purge", "", 400)
	request(admin, "POST", "/settings/docker", "action=stop&confirm=BULK&ids=1,3", 404)
	request(admin, "POST", "/websites/1/docker", "action=purge", 422)
	request(admin, "POST", "/websites/1/docker", "action=recover", 400)
	if data := request(viewer, "GET", "/websites/1/docker?view=history", "", 200); !strings.Contains(data, "Healthy") || strings.Contains(data, "WebsiteID\":2") {
		t.Fatal(data)
	}
	if data := request(viewer, "GET", "/docker?view=apps", "", 200); strings.Contains(data, `"id":2`) || !strings.Contains(data, `"id":1`) {
		t.Fatal("unexpected Docker application scope", data)
	}
	if data := request(admin, "GET", "/settings/docker", "", 200); strings.Count(data, "Healthy") != 2 {
		t.Fatal(data)
	}
}
