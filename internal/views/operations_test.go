package views

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"deploycp/internal/config"
	"deploycp/internal/models"
	"deploycp/internal/services"
)

func TestPlatformOperationsVariants(t *testing.T) {
	engine := NewEngine(&config.Config{})
	if err := engine.Load(); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	data := map[string]any{
		"Title": "Example", "PrimaryDomain": "app.example.test", "CSRFToken": "fixture",
		"PlatformKind": "app", "Status": &services.AppStatus{App: &models.GoApp{Runtime: "go"}},
		"OpsActionBase": "/platforms/fixture/manage/ops", "AppWorkingDir": "/srv/app",
		"ManagedRestore": true, "RuntimeStopped": true, "IsAdmin": true,
		"Ops": services.PlatformOpsView{
			OpenAlerts: []models.AlertEvent{{Severity: "critical", Message: "Runtime service is stopped."}},
			DeployConfig: &models.PlatformDeployConfig{
				DeployKeyPrivateEnc: "private-marker", DeployKeyPublic: "public-marker",
				LastDeployAt: &now, LastDeployStatus: "failed", LastDeployMessage: "<b>build failed</b>",
			},
			Backups: []models.PlatformBackup{
				{ID: 1, Status: "completed", FilePath: "fixture.tar.gz", DataMAC: "mac-marker", SizeBytes: 2048},
				{ID: 2, Status: "failed", Message: "internal-failure-marker"},
			},
		},
	}
	check := func(want, omit []string) {
		t.Helper()
		var out bytes.Buffer
		if err := engine.Render(&out, "platform_operations", data); err != nil {
			t.Fatal(err)
		}
		page := out.String()
		for _, fragment := range append(want, "Runtime service is stopped.", "No checks yet", "/manage/ops/health") {
			if !strings.Contains(page, fragment) {
				t.Errorf("missing %q", fragment)
			}
		}
		for _, fragment := range append(omit, "private-marker", "mac-marker", "internal-failure-marker", "<b>build failed</b>", `data-restore="2"`) {
			if strings.Contains(page, fragment) {
				t.Errorf("unexpected %q", fragment)
			}
		}
	}
	check([]string{"Runtime systemd service", "public-marker", "build failed", "2.0 KiB", "data-with-data",
		"confirm_data", "go-test-build", "Repair app.example.test", "restore-runtime-note"}, []string{"npm-ci-build", "PHP-FPM", "deploy_command"})
	data["ManagedRestore"] = false
	check([]string{"deploy_command", "work_dir", "Platform archive", `data-restore="1"`},
		[]string{"build_preset", "data-with-data", "confirm_data", `name="scope"`, "git-progress"})
	data["PlatformKind"], data["Item"], data["ManagedRestore"] = "website", &models.Website{Type: "php"}, true
	check([]string{"PHP-FPM pool configuration"}, []string{"Runtime systemd service", "runtime-restart", "build_preset"})
	data["IsAdmin"] = false
	check(nil, []string{"public-marker", "git-config", "op-restore", "fixture.tar.gz", "/manage/ops/repair"})
}
