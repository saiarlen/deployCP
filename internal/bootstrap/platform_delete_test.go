package bootstrap

import (
	"deploycp/internal/models"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestPermanentDeletionRollbackAndReuse(t *testing.T) {
	app := testPanel(t, false)
	repo := app.Repos.Websites
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	domain := "retire.test"
	create := func() *models.Website {
		site := models.Website{Name: domain, Type: "docker", RootPath: "/home/deploycp-sites/" + domain + "/htdocs", Enabled: true}
		owner := models.SiteUser{Username: "qaowner", SSHEnabled: true}
		ok(repo.Provision(&site, domain, &owner, func() error { return nil }))
		loaded, e := repo.Find(site.ID)
		ok(e)
		return loaded
	}
	s := create()
	id := s.ID
	yes := func() error { return nil }
	for _, m := range []any{
		&models.DatabaseConnection{WebsiteID: &id},
		&models.RedisConnection{WebsiteID: &id},
		&models.DatabaseConnection{GoAppID: &id},
		&models.RedisConnection{GoAppID: &id},
		&models.FTPUser{WebsiteID: id},
		&models.CronJob{WebsiteID: id},
		&models.SiteUser{WebsiteID: &id, Username: "second"},
	} {
		ok(app.DB.Create(m).Error)
		reached := false
		err := repo.RetireManaged(s, true, func() error { reached = true; return nil })
		if reached || err == nil {
			t.Fatalf("missed blocker %T", m)
		}
		ok(app.DB.Delete(m).Error)
	}
	t.Log("all dependency blocks verified")
	old := *s.SiteUser
	s.SiteUser.Username = "changed"
	if repo.RetireManaged(s, true, yes) == nil {
		t.Fatal("stale site owner accepted")
	}
	*s.SiteUser = old
	rows := []any{
		&models.NginxSiteConfig{WebsiteID: id},
		&models.PlatformHealthCheck{WebsiteID: id},
		&models.PlatformBackup{WebsiteID: id, FilePath: "fixture"},
		&models.PlatformDeployConfig{WebsiteID: id},
		&models.AlertEvent{WebsiteID: id},
		&models.VarnishConfig{WebsiteID: id},
		&models.IPBlock{WebsiteID: id},
		&models.BotBlock{WebsiteID: id},
		&models.BasicAuth{WebsiteID: id},
		&models.CloudflareConfig{WebsiteID: id},
		&models.AppEnvVar{GoAppID: id, Key: "FLAG"},
		&models.UserPlatformAccess{PlatformID: id, UserID: 1},
		&models.SSLCertificate{Domain: domain, CertPath: fmt.Sprintf("/var/lib/deploycp/registry/dcp-%d-cert", id)},
		&models.DockerMetric{WebsiteID: id, At: time.Now()},
	}
	for _, m := range rows {
		ok(app.DB.Create(m).Error)
	}
	rows = append(rows, s, s.SiteUser, &s.Domains[0])
	verify := func(deleted bool) {
		for _, m := range rows {
			var count int64
			ok(app.DB.Model(m).Count(&count).Error)
			if deleted && count > 0 {
				t.Fatalf("retained: %T", m)
			} else if !deleted && count != 1 {
				t.Fatalf("rollback failed %T count %d", m, count)
			}
		}
	}
	refused := errors.New("worker refused")
	if err := repo.RetireManaged(s, true, func() error { return refused }); !errors.Is(err, refused) {
		t.Fatalf("host rollback %v", err)
	}
	verify(false)
	t.Log("all records intact after simulated worker refusal")
	ok(repo.RetireManaged(s, true, yes))
	verify(true)
	if repo.RecordDocker(&models.DockerMetric{WebsiteID: id, At: time.Now()}) == nil {
		t.Fatal("stale sample recreated metrics")
	}
	verify(true)
	changed := create()
	if changed.ID == s.ID {
		t.Fatal("duplicate site id")
	}
	t.Logf("DB accepts same domain and username after success with new site ID %d", changed.ID)
}
