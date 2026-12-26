//go:build restorelab

package bootstrap

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"deploycp/internal/config"
	"deploycp/internal/hostops"
	"deploycp/internal/models"
	"deploycp/internal/panelidentity"
	"deploycp/internal/repositories"
)

// This fixture is separate from the restoration database and website.
func TestRetireLabFixture(t *testing.T) {
	uid, err := panelidentity.UID()
	cmdline, _ := os.ReadFile("/proc/cmdline")
	routes, _ := os.ReadFile("/proc/net/route")
	if err != nil || int(uid) != os.Geteuid() || !strings.Contains(string(cmdline), "deploycp_repair_lab=1") || len(strings.Split(strings.TrimSpace(string(routes)), "\n")) != 1 || os.Getenv("DEPLOYCP_RESTORE_LAB") != "1" {
		t.Fatal("requires offline recovery VM")
	}
	cfg := &config.Config{}
	cfg.Database.SQLitePath = "/var/lib/deploycp/db/retire.sqlite"
	db, err := NewDB(cfg)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	switch os.Getenv("DEPLOYCP_RETIRE_STEP") {
	case "create":
		ref := hostops.SiteRef{ID: 64, Domain: "retire.test"}
		site := models.Website{ID: 64, Name: ref.Domain, RootPath: ref.Home() + "/htdocs", Enabled: true, Type: "static"}
		owner := models.SiteUser{HomeDirectory: ref.Home(), AllowedRoot: ref.Home(), Shell: "/usr/sbin/nologin", RestrictedPolicy: "nologin", IsActive: true}
		err = repositories.New(db, "").Websites.Provision(&site, ref.Domain, &owner, func() error {
			out, e := hostops.Call(t.Context(), hostops.Request{Operation: "site-create", Site: &hostops.Provision{SiteRef: ref, Kind: "static", User: owner.Username}}, nil)
			if e != nil {
				return e
			}
			var ids struct{ UID, GID int }
			if e = json.Unmarshal([]byte(out), &ids); e != nil {
				return e
			}
			owner.UID, owner.GID = &ids.UID, &ids.GID
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		err = db.Create(&models.CronJob{ID: 64, WebsiteID: 64, Schedule: "0 0 * * *", Command: "/bin/true"}).Error
	case "unlink":
		result := db.Where("id=64 AND website_id=64").Delete(&models.CronJob{})
		if result.Error != nil || result.RowsAffected != 1 {
			t.Fatal("missing linked fixture", result.Error)
		}
	case "verify":
		for _, model := range []any{&models.Website{}, &models.WebsiteDomain{}, &models.SiteUser{}} {
			var n int64
			if e := db.Model(model).Count(&n).Error; e != nil || n != 0 {
				t.Fatalf("remaining %T: %d %v", model, n, e)
			}
		}
	default:
		t.Fatal("unknown fixture step")
	}
	if err != nil {
		t.Fatal(err)
	}
}
