package repositories

import (
	"errors"
	"path/filepath"
	"testing"

	"deploycp/internal/models"
	"deploycp/internal/webpolicy"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestIPAccessUpgradeAndRollback(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "rules.sqlite")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	for _, q := range []string{"CREATE TABLE ip_blocks (id integer primary key autoincrement, website_id integer not null, ip text not null, created_at datetime)", "INSERT INTO ip_blocks(website_id,ip) VALUES(1,'192.0.2.1'),(2,'203.0.113.2'),(1,'192.0.2.3')"} {
		if err = db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err = db.AutoMigrate(&models.IPBlock{}); err != nil {
		t.Fatal(err)
	}
	r := &WebsiteRepository{db}
	policy := func(id uint) webpolicy.IPAccess {
		rows, e := (&IPBlockRepository{db}).ListByWebsite(id)
		if e != nil {
			t.Fatal(e)
		}
		a, e := SiteIPAccess(rows)
		if e != nil {
			t.Fatal(e)
		}
		return a
	}
	before, other := policy(1), policy(2)
	if before.Mode() != "block" || len(before.IPs) != 2 || before.IPs[0] != "192.0.2.1" {
		t.Fatal(before)
	}
	next := webpolicy.IPAccess{AllowOnly: true, IPs: []string{"2001:db8::/48", "10.0.0.1"}}
	refuse := errors.New("nginx rejected")
	if e := r.ReplaceIPAccess(1, before.Revision(), next, func() error { return refuse }); !errors.Is(e, refuse) || policy(1).Revision() != before.Revision() {
		t.Fatal("failed reload changed rules", e)
	}
	ok := func() error { return nil }
	if e := r.ReplaceIPAccess(1, before.Revision(), next, ok); e != nil || policy(1).Revision() != next.Revision() {
		t.Fatal("replace", e)
	}
	if e := r.ReplaceIPAccess(1, before.Revision(), webpolicy.IPAccess{}, func() error { t.Fatal("stale request applied"); return nil }); e == nil {
		t.Fatal("stale")
	}
	if e := r.ReplaceIPAccess(1, next.Revision(), webpolicy.IPAccess{}, ok); e != nil || policy(1).Mode() != "public" || policy(2).Revision() != other.Revision() {
		t.Fatal("clear", e)
	}
}
