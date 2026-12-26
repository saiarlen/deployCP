package jobs

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func lab(t *testing.T) (Scope, context.Context) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "jobs.db")))
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := db.DB()
	t.Cleanup(func() { pool.Close() })
	if err = Migrate(db); err != nil {
		t.Fatal(err)
	}
	s := Scope{db, 7}
	return s, context.WithValue(context.Background(), Key, s)
}

func TestDetached(t *testing.T) {
	s, ctx := lab(t)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	release, started := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	id, err := Submit(ctx, "profile.expand", func(ctx context.Context) error {
		Stage(ctx, "install")
		close(started)
		<-release
		return Run(ctx, "nested", func(ctx context.Context) error { return ctx.Err() })
	}, func(err error) { done <- err })
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	<-started
	var r Record
	err = s.DB.First(&r, id).Error
	close(release)
	if e := <-done; e != nil {
		t.Fatal(e)
	}
	if err != nil || r.Actor != 7 || r.State != "running" || r.Stage != "install" {
		t.Fatal(r, err)
	}
	var rows []Record
	if err = s.DB.Find(&rows).Error; err != nil || len(rows) != 1 || rows[0].State != "complete" {
		t.Fatal(rows, err)
	}
}

func TestNoReplay(t *testing.T) {
	s, ctx := lab(t)
	stale, _ := s.enqueue("site.restore", time.Minute)
	running, _ := s.enqueue("git.deploy", time.Minute)
	if err := running.transition("queued", "running"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := Recover(s.DB); err != nil {
			t.Fatal(err)
		}
	}
	for _, old := range []task{stale, running} {
		if err := old.execute(ctx, func(context.Context) error { t.Fatal("replayed"); return nil }); err == nil {
			t.Fatal("started interrupted operation")
		}
	}
	timeout, _ := s.enqueue("certificate", time.Nanosecond)
	if err := timeout.execute(ctx, func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if err := Run(ctx, "git.deploy", func(context.Context) error { panic("secret") }); err == nil || err.Error() == "secret" {
		t.Fatal("panic leaked")
	}
	if err := Run(ctx, "git.deploy", func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	var rows []Record
	if e := s.DB.Order("id").Find(&rows).Error; e != nil || len(rows) != 5 {
		t.Fatal(e, rows)
	}
	for i, state := range []string{"interrupted", "interrupted", "timeout", "failed", "complete"} {
		if rows[i].State != state {
			t.Fatal(rows[i])
		}
	}
}

func TestRejectUnrecordedWork(t *testing.T) {
	s, ctx := lab(t)
	if err := s.DB.Migrator().DropTable(&Record{}); err != nil {
		t.Fatal(err)
	}
	finished := 0
	id, err := Submit(ctx, "profile.expand", func(context.Context) error { panic("invoked") }, func(error) { finished++ })
	if id != 0 || err == nil || finished != 1 {
		t.Fatal(id, err, finished)
	}
}
