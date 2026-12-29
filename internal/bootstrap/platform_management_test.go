package bootstrap

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"deploycp/internal/models"
)

func TestPlatformCronEdit(t *testing.T) {
	app := testPanel(t, false)
	session, request := panelRequests(t, app)
	admin := session(1)
	root := t.TempDir()
	for _, name := range []string{"site.test", "other.test"} {
		site := models.Website{Name: name, RootPath: filepath.Join(root, name), Type: "static"}
		if err := app.DB.Create(&site).Error; err != nil {
			t.Fatal(err)
		}
	}
	path := "/websites/1/manage/cron-jobs"
	for _, invalid := range []url.Values{
		{"schedule": {"61 * * * *"}, "command": {"echo test"}},
		{"schedule": {"@daily"}, "command": {strings.Repeat("a", 4097)}},
		{"schedule": {"@daily"}, "command": {"echo\x00test"}},
	} {
		request(admin, "POST", path, invalid.Encode(), 302)
	}
	var count int64
	if err := app.DB.Model(&models.CronJob{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("invalid job saved: count %d, err %v", count, err)
	}
	request(admin, "POST", path, "schedule=@daily&command=echo+original", 302)
	var job models.CronJob
	if err := app.DB.First(&job).Error; err != nil {
		t.Fatal(err)
	}
	form := url.Values{"job_id": {fmt.Sprint(job.ID)}, "schedule": {"@hourly"}, "command": {"echo changed"}}
	request(admin, "POST", "/websites/2/manage/cron-jobs", form.Encode(), 404)
	check := func(command string) {
		t.Helper()
		var rows []models.CronJob
		if err := app.DB.Find(&rows).Error; err != nil || len(rows) != 1 || rows[0].ID != job.ID || rows[0].Command != command {
			t.Fatalf("unexpected jobs: %+v, %v", rows, err)
		}
		script, err := os.ReadFile(filepath.Join(app.Config.Paths.StorageRoot, "generated", "cron", fmt.Sprintf("website-1-%d.sh", job.ID)))
		if err != nil || !strings.Contains(string(script), command) {
			t.Fatalf("script out of sync: %v", err)
		}
	}
	check("echo original")
	form.Set("schedule", "99 * * * *")
	request(admin, "POST", path, form.Encode(), 302)
	check("echo original")
	form.Set("schedule", "@hourly")
	form.Set("command", "echo first\r\necho changed")
	request(admin, "POST", path, form.Encode(), 302)
	check("echo first\necho changed")
	if err := app.DB.Exec("CREATE TRIGGER reject_cron BEFORE UPDATE ON cron_jobs BEGIN SELECT RAISE(ABORT, 'fixture'); END").Error; err != nil {
		t.Fatal(err)
	}
	form.Set("command", "echo rejected")
	request(admin, "POST", path, form.Encode(), 302)
	check("echo first\necho changed")
}
