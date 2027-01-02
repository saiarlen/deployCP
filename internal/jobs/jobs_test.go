package jobs

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deploycp/internal/feedback"
	"deploycp/internal/models"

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
	s := Scope{DB: db, Actor: 7, Reference: "abc-123"}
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
	if err != nil || r.Reference != "abc-123" || r.Actor != 7 || r.State != "running" || r.Stage != "install" {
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
	if err := running.transition("queued", "running", nil); err != nil {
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

func TestRecoverInterruptedBackups(t *testing.T) {
	scope, _ := lab(t)
	db := scope.DB
	if err := db.AutoMigrate(&models.PlatformBackup{}); err != nil {
		t.Fatal(err)
	}
	rows := []models.PlatformBackup{
		{WebsiteID: 1, Status: "running", Kind: "manual"},
		{WebsiteID: 2, Status: "running", Kind: "pre-restore-files"},
		{WebsiteID: 2, Status: "completed", Kind: "manual"},
		{WebsiteID: 3, Status: "running", Kind: "files"},
	}
	records := []Record{
		{ResourceID: 1, State: "running", Kind: "site.backup"},
		{ResourceID: 2, State: "running", Kind: "site.restore"},
		{ResourceID: 3, State: "running", Kind: "git.deploy"},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&records).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := Recover(db); err != nil {
			t.Fatal(err)
		}
	}
	var got []models.PlatformBackup
	if err := db.Order("id").Find(&got).Error; err != nil || len(got) != 4 {
		t.Fatal(err, got)
	}
	for i, want := range []string{"interrupted", "interrupted", "completed", "running"} {
		if got[i].Status != want {
			t.Errorf("backup %d: got %s, want %s", got[i].ID, got[i].Status, want)
		}
	}
}

func TestRestoreOutcome(t *testing.T) {
	s, ctx := lab(t)
	for _, incomplete := range []bool{false, true} {
		result := RestoreFailure{SafetyID: 42, Incomplete: incomplete}
		err := Run(ctx, "site.restore", func(context.Context) error {
			cause := fmt.Errorf("private worker output: %w", result)
			if incomplete {
				return errors.Join(cause, context.DeadlineExceeded)
			}
			return cause
		})
		var r Record
		if n := feedback.Public(err); n.Code != "RESTORE_FAILED" || n.Title != result.Error() {
			t.Fatal(n)
		}
		if err == nil || s.DB.Last(&r).Error != nil || r.Detail != result.Error() || !strings.Contains(r.Detail, "#42") ||
			(r.State == "timeout") != incomplete || strings.Contains(r.Detail, "private") {
			t.Fatalf("unexpected journal result %+v", r)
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

func TestDockerSetupFailureDetails(t *testing.T) {
	s, ctx := lab(t)
	for stage := 41; stage <= 49; stage++ {
		failure := DockerSetupFailure(stage)
		err := Run(ctx, "docker.install", func(context.Context) error {
			return fmt.Errorf("private package output: %w", failure)
		})
		var row Record
		if err == nil || s.DB.Last(&row).Error != nil || row.State != "failed" ||
			row.Detail != failure.Error() || row.Detail == DockerSetupFailure(0).Error() {
			t.Fatalf("setup stage %d returned %q", stage, row.Detail)
		}
	}
}

func TestJobNotice(t *testing.T) {
	s, ctx := lab(t)
	for _, tc := range []struct {
		err  error
		code string
	}{
		{fmt.Errorf("sensitive wrapper: %w", feedback.Failure("DOCKER_PULL", "Image unavailable.", "Check registry access.")), "DOCKER_PULL"},
		{errors.New("sensitive diagnostic"), "JOB_FAILED"},
		{context.DeadlineExceeded, "TIMEOUT"},
	} {
		err := Run(ctx, "docker.pull", func(context.Context) error { return tc.err })
		var r Record
		if err == nil || s.DB.Last(&r).Error != nil || r.Reference != "abc-123" || r.Code != tc.code || r.Detail == "" || strings.Contains(r.Detail, "sensitive") {
			t.Fatal(r, err)
		}
	}
}

func TestDockerRestoreJobRecovery(t *testing.T) {
	s, ctx := lab(t)
	for _, cause := range []error{
		errors.New("private diagnostic"),
		context.DeadlineExceeded,
		errors.Join(context.DeadlineExceeded, feedback.Failure("DOCKER_RESTORE_INCOMPLETE", "Volume restore incomplete.", "Keep traffic paused and restore the safety backup.")),
	} {
		err := Run(ctx, "docker.restore", func(context.Context) error { return cause })
		var r Record
		if err == nil || s.DB.Last(&r).Error != nil || !strings.Contains(r.Detail, "Keep traffic paused") || strings.Contains(r.Detail, "private") || r.Reference != "abc-123" {
			t.Fatal(r, err)
		}
	}
	r := Record{Kind: "docker.restore", State: "running"}
	if s.DB.Create(&r).Error != nil || Recover(s.DB) != nil || s.DB.First(&r, r.ID).Error != nil || r.State != "interrupted" || !strings.Contains(r.Detail, "Keep traffic paused") {
		t.Fatal(r)
	}
}
