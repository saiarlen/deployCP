package repositories

import (
	"deploycp/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"path/filepath"
	"testing"
	"time"
)

func TestActivityExportScopeAndPaging(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "activity.sqlite")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(&models.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	a, _ := time.Parse(time.RFC3339, "2026-12-30T00:00:00+05:30")
	rows := make([]models.AuditLog, 0, 620)
	for i := 0; i < 610; i++ {
		rows = append(rows, models.AuditLog{CreatedAt: a, Action: "start", Payload: "private", IP: "127.0.0.1", Resource: "website", ResourceID: "2"})
		if i%2 == 0 {
			rows[i].Resource = "app"
			rows[i].ResourceID = "8"
		}
	}
	rows[4].ResourceID = "10"
	rows[501].CreatedAt = a.Add(-time.Second)
	rows[608].CreatedAt = a.Add(24 * time.Hour)
	if err = db.CreateInBatches(rows, 100).Error; err != nil {
		t.Fatal(err)
	}
	r := AuditLogRepository{db: db}
	var count int
	var last uint
	err = r.ExportActivity(t.Context(), AuditFilter{Start: a, End: a.Add(24 * time.Hour)}, 2, 8, func(row models.AuditLog) error {
		if row.ID <= last || row.Payload != "" || row.IP != "" || row.Action != "start" {
			t.Fatalf("unexpected event %d", row.ID)
		}
		count++
		last = row.ID
		return nil
	})
	if err != nil || count != 607 {
		t.Fatal(count, err)
	}
}

func TestActivityExportSubsecondBoundaries(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "boundary.sqlite")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(&models.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	start, _ := time.Parse(time.RFC3339, "2026-12-30T00:00:00+05:30")
	end := start.AddDate(0, 0, 1)
	for _, at := range []time.Time{start.Add(-time.Nanosecond), start, end.Add(-time.Nanosecond), end} {
		if err := db.Create(&models.AuditLog{CreatedAt: at, Action: "edge"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := AuditLogRepository{db: db}
	var matched []uint
	if err := repo.ExportActivity(t.Context(), AuditFilter{Start: start, End: end}, 0, 0, func(a models.AuditLog) error { matched = append(matched, a.ID); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(matched) != 2 || matched[0] != 2 || matched[1] != 3 {
		t.Fatalf("expected [2 3], got %v", matched)
	}
}
