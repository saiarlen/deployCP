package repositories

import (
	"errors"
	"path/filepath"
	"testing"

	"deploycp/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestManagedAccessTransactions(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "access.sqlite")), &gorm.Config{DisableForeignKeyConstraintWhenMigrating: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	if err = db.AutoMigrate(&models.Website{}, &models.WebsiteDomain{}, &models.SiteUser{}, &models.Setting{}); err != nil {
		t.Fatal(err)
	}
	owner := uint(25)
	site := models.Website{Name: "fixture", Type: "static", RootPath: "/home/deploycp-sites/a.test/htdocs", SiteUserID: &owner}
	if err = db.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	domains := []models.WebsiteDomain{{WebsiteID: site.ID, Domain: "b.test"}, {WebsiteID: site.ID, Domain: "a.test", Primary: true}, {WebsiteID: site.ID + 1, Domain: "other.test", Primary: true}}
	if err = db.Create(&domains).Error; err != nil {
		t.Fatal(err)
	}
	site.Domains = domains[:2]
	sites := &WebsiteRepository{db: db}
	if site.ManagedDomain() != "a.test" {
		t.Fatal("first alias treated as primary")
	}
	never := func() error { t.Fatal("invalid request reached host"); return nil }
	refused := errors.New("host refused")
	reject := func() error { return refused }
	ok := func() error { return nil }
	for _, d := range domains[1:] {
		if err = sites.ChangeAlias(&site, d, true, never); err == nil {
			t.Fatal("removed unrelated or primary domain")
		}
	}
	more := models.WebsiteDomain{WebsiteID: site.ID, Domain: "OTHER.TEST"}
	if err = sites.ChangeAlias(&site, more, false, never); err == nil {
		t.Fatal("accepted case-insensitive duplicate")
	}
	more.Domain = "new.test"
	if err = sites.ChangeAlias(&site, more, false, reject); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	if err = sites.ChangeAlias(&site, domains[0], true, reject); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	if err = sites.ChangeAlias(&site, more, false, ok); err != nil {
		t.Fatal(err)
	}
	if err = sites.ChangeAlias(&site, domains[0], true, ok); err != nil {
		t.Fatal(err)
	}
	if d, err := sites.FindDomainOwner("a.test", 0); err != nil || d == nil || d.ID != domains[1].ID || !d.Primary {
		t.Fatal("lost primary identity")
	}

	users := &SiteUserRepository{db: db}
	login := models.SiteUser{WebsiteID: &site.ID, Username: "editor", IsActive: true}
	if err = users.ManagedSSH(&site, &login, "ssh-create", reject); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	login.ID = 0
	if err = users.ManagedSSH(&site, &login, "ssh-create", func() error { uid, gid := 1010, 1011; login.UID = &uid; login.GID = &gid; return nil }); err != nil {
		t.Fatal(err)
	}
	if err = users.ManagedSSH(&site, &login, "ssh-delete", reject); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	var saved models.SiteUser
	if err = db.First(&saved, login.ID).Error; err != nil || saved.UID == nil || *saved.UID != 1010 || saved.GID == nil || *saved.GID != 1011 {
		t.Fatal("login changed after refused retirement")
	}
	saved.ID = owner
	if err = users.ManagedSSH(&site, &saved, "ssh-delete", never); err == nil {
		t.Fatal("primary deletion allowed")
	}

	settings := &SettingRepository{db: db}
	tz, ip := "Asia/Kolkata", "192.0.2.33"
	if err = settings.ManagedGeneral(nil, &ip, &tz, func(op, old string) error { return refused }); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	if _, err = settings.Get("panel_timezone"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal("partial settings saved")
	}
}
