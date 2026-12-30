package bootstrap

import (
	"testing"
	"time"

	"deploycp/internal/models"
	"deploycp/internal/repositories"
)

func TestHistoryAcrossServerTimezoneChanges(t *testing.T) {
	app := testPanel(t, false)
	loc, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 30, 0, 0, 0, 0, loc)
	west := time.FixedZone("west", -8*3600)
	// Old and new rows can have different offsets, in either direction.
	for i, ts := range []time.Time{start.Add(-time.Minute), start.In(west), start.Add(time.Minute).UTC(), start.Add(23 * time.Hour), start.AddDate(0, 0, 1).In(west)} {
		if err := app.Repos.Audit.Create(&models.AuditLog{Action: "zone.boundary", CreatedAt: ts}); err != nil {
			t.Fatal(err)
		}
		if err := app.DB.Create(&models.SystemMetricSnapshot{CreatedAt: ts, CPUUsage: float64(i)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	rows, n, err := app.Repos.Audit.FilterPage(repositories.AuditFilter{Event: "zone.boundary", Start: start, End: start.AddDate(0, 0, 1)}, 10, 0)
	if err != nil || n != 3 || len(rows) != 3 || !rows[2].CreatedAt.Equal(start) || !rows[0].CreatedAt.Equal(start.Add(23*time.Hour)) {
		t.Errorf("wrong local day %d %v %v", n, rows, err)
	}
	history, err := app.Repos.SystemData.ListSince(start.UTC(), 0)
	if err != nil || len(history) != 4 || history[0].CPUUsage != 1 || history[3].CPUUsage != 4 {
		t.Errorf("wrong history %v %v", history, err)
	}
	if err := app.Repos.SystemData.DeleteOlderThan(start.UTC()); err != nil {
		t.Fatal(err)
	}
	var oldest models.SystemMetricSnapshot
	if err := app.DB.Order("id").First(&oldest).Error; err != nil || oldest.CPUUsage != 1 {
		t.Errorf("wrong retention boundary %v %v", oldest, err)
	}
}
