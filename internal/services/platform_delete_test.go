package services

import (
	"os"
	"path/filepath"
	"testing"

	"deploycp/internal/models"
)

func TestPermanentDeletionConfirmation(t *testing.T) {
	site := &models.Website{Type: "docker", Domains: []models.WebsiteDomain{{Domain: "app.test", Primary: true}, {Domain: "alias.test"}}}
	for _, o := range []DeleteOptions{
		{Domain: "DELETE", Backups: "keep", Docker: true},
		{Domain: "alias.test", Backups: "keep", Docker: true},
		{Domain: "app.test", Backups: "delete"},
		{Domain: "app.test", Backups: "unknown", Docker: true},
		{Domain: "app.test", Docker: true},
	} {
		if o.validate(site) == nil {
			t.Fatalf("accepted %+v", o)
		}
	}
	for _, kind := range []string{"static", "docker"} {
		site.Type = kind
		for _, policy := range []string{"keep", "delete", "final"} {
			if err := (DeleteOptions{Domain: "app.test", Backups: policy, Docker: kind == "docker"}).validate(site); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestDeletionScopesExistingBackups(t *testing.T) {
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	other := filepath.Join(dir, "site-12")
	target := filepath.Join(dir, "site-1")
	must(os.Mkdir(other, 0700))
	keep := filepath.Join(other, "keep.tar.gz")
	must(os.WriteFile(keep, []byte("keep"), 0600))
	must(os.Symlink(other, target))
	if platformBackupFiles(dir, 1, true) == nil {
		t.Fatal("accepted redirected site directory")
	}
	must(os.Remove(target))
	must(os.Mkdir(target, 0700))
	file := filepath.Join(target, "backup.tar.gz")
	must(os.WriteFile(file, []byte("archive"), 0600))
	link := filepath.Join(target, "other.tar.gz")
	must(os.Symlink(keep, link))
	if platformBackupFiles(dir, 1, true) == nil {
		t.Fatal("accepted link inside site backups")
	}
	_, err := os.Stat(file)
	must(err)
	must(os.Remove(link))
	redirected := filepath.Join(t.TempDir(), "panel-backups")
	must(os.Symlink(dir, redirected))
	for _, remove := range []bool{false, true} {
		if platformBackupFiles(redirected, 1, remove) == nil {
			t.Fatal("followed redirected backup root")
		}
	}
	must(platformBackupFiles(dir, 1, false))
	_, err = os.Stat(file)
	must(err)
	must(platformBackupFiles(dir, 1, true))
	must(platformBackupFiles(dir, 1, true))
	if _, err = os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("left backup directory")
	}
	_, err = os.Stat(keep)
	must(err)
}
