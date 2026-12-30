package views

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"deploycp/internal/config"
	"deploycp/internal/models"
	"deploycp/internal/services"
)

func TestPlatformAccessVariants(t *testing.T) {
	engine := NewEngine(&config.Config{})
	if err := engine.Load(); err != nil {
		t.Fatal(err)
	}
	domains := []models.WebsiteDomain{{Domain: "example.test", Primary: true}, {ID: 2, Domain: "www.example.test"}}
	data := map[string]any{
		"PlatformKind": "app", "Status": &services.AppStatus{App: &models.GoApp{ID: 12}},
		"ManagedRestore": true, "IsAdmin": true, "CSRFToken": "fixture", "PrimaryDomain": "example.test",
		"AliasDomains": domains, "AliasBase": "/apps/12/manage/domain", "DefaultHomeDir": "/srv",
		"SSHUsers":         []models.SiteUser{{ID: 1, Username: "owner", IsActive: true, SSHEnabled: true}, {ID: 2, Username: "extra", IsActive: true, SSHEnabled: true}},
		"PrimarySSHUserID": uint(1), "SSHCommands": map[string]string{"owner": "ssh -p 7722 owner@example.test", "extra": "ssh -p 7722 extra@example.test"},
		"FTPUsers": []models.FTPUser{{ID: 8, Username: "ftpuser", IsActive: true}},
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
	app := render("accounts", "/apps/12/manage/ftp-users/8/password", "/apps/12/manage/site-user/2/delete", "ssh -p 7722 extra@example.test", "app-ftp-password")
	if strings.Contains(app, "site-user/1/") || strings.Contains(app, "data-forwarding") || strings.Contains(app, "ftp_subdir") {
		t.Error("unexpected app actions")
	}
	ssl := render("ssl", "/apps/12/manage/domain/2/delete", "/apps/12/manage/ssl/letsencrypt", "/apps/12/manage/ssl/import", "/apps/12/manage/ssl/self-signed")
	if strings.Count(ssl, `name="domain"`) != 4 || strings.Contains(ssl, "/websites/") {
		t.Error("standalone domain inputs or targets changed")
	}
	expiry := time.Now().Add(time.Hour)
	data["PlatformKind"], data["ManagedVhost"], data["CacheOn"] = "website", true, false
	data["Item"] = &models.Website{ID: 7, Domains: domains}
	data["RootPathBase"] = "/srv/example.test/htdocs"
	data["AliasBase"] = "/websites/7/manage/domain"
	data["CertificateCoverage"] = []struct{ Domain, Status string }{{"example.test", "Covered"}, {"www.example.test", "Pending issuance"}}
	data["SSLItems"] = []models.SSLCertificate{
		{ID: 4, Domain: "example.test", Status: "active", Issuer: "Let's Encrypt", AutoRenew: true, NotAfter: &expiry},
		{ID: 5, Domain: "www.example.test", Status: "active", Issuer: "Imported"},
	}
	data["RenewFailed"], data["RenewRetry"] = &expiry, &expiry
	ssl = render("ssl", "Covered", "Pending issuance", "Automatic renewal failed", "data-expiry", "Auto-renewal on", "/ssl/4/renew", "/ssl/5/delete")
	if strings.Contains(ssl, "/ssl/5/renew") {
		t.Error("imported certificates must be replaced manually")
	}
	if !strings.Contains(ssl, "disabled>Delete</button>") || !strings.Contains(ssl, "cannot be renewed or deleted separately") {
		t.Error("managed alias cannot be modified independently")
	}
	data["ManagedVhost"] = false
	if legacy := render("ssl", "/ssl/5/renew", "/ssl/5/delete"); strings.Contains(legacy, "disabled>Delete</button>") {
		t.Error("legacy certificate actions were disabled")
	}
	data["ManagedVhost"] = true
	render("accounts", "data-forwarding", "ftp_subdir", "/websites/7/manage/ftp-users/8/password")
	data["IsAdmin"] = false
	if strings.Contains(render("accounts"), "data-forwarding") || strings.Contains(render("ssl", "Pending issuance"), "pa-alias") {
		t.Error("administrator controls exposed")
	}
	data["BasicAuth"] = &models.BasicAuth{Enabled: true, Username: "viewer", PasswordEnc: "private-marker"}
	data["CloudflareConfig"] = &models.CloudflareConfig{Enabled: true}
	data["SiteIPMode"], data["SiteIPList"], data["SiteClientIP"], data["SiteIPRevision"] = "public", "", "", "revision"
	data["BotBlocks"] = []models.BotBlock{{ID: 9, BotName: "ExampleBot"}}
	security := render("security", "viewer", `data-saved="yes"`, "Leave blank to keep current password", "/bot-block/9/delete", "ExampleBot")
	if strings.Contains(security, "private-marker") || strings.Index(security, "maintenance_bypass_ips") < strings.Index(security, "site-ip-access") {
		t.Error("unexpected credential or keyboard order")
	}
}
