package views

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"deploycp/internal/config"
	"deploycp/internal/hostops"
	"deploycp/internal/models"
	"deploycp/internal/services"
)

func TestRuntimePlatformVariants(t *testing.T) {
	engine := NewEngine(&config.Config{})
	if err := engine.Load(); err != nil {
		t.Fatal(err)
	}
	app := &models.GoApp{ID: 12, Runtime: "node", ServiceName: "example", Host: "127.0.0.1", Port: 3007, HealthPath: "/ready", EntryPoint: "index.js", WorkingDirectory: "/srv/site/htdocs"}
	site := &models.Website{ID: 12, Type: "proxy", RootPath: app.WorkingDirectory, ShellRuntimeVersion: "node24.1.2"}
	status := &services.AppStatus{App: app, State: "Running", Autostart: "Enabled", HealthOK: true}
	status.Service.Active = true
	health := services.RuntimeInspection{Applicable: true, SelectedVersion: "node24.1.2", SSHVersion: "24.1.2", ServiceVersion: "node24.1.2", Healthy: true}
	versions := []string{"node24.1.2", "node24.2.0", "node24.3.0", "node24.4.0", "node24.5.0", "node24.6.0", "node24.7.0", "node24.8.0", "node24.9.0"}
	data := map[string]any{
		"PlatformKind": "website", "Item": site, "LinkedApp": app, "LinkedAppStatus": status, "LinkedRuntimeHealth": health,
		"ManagedRestore": true, "RuntimeStopped": false, "RuntimeSetupLocked": true, "ProxySite": true,
		"RuntimeSetupRuntime": "node", "RuntimeSetupLabel": "Node.js", "PlatformVersions": versions, "PlatformVersionLabel": "24.1.2",
		"LinkedAppWorkingDir": app.WorkingDirectory, "ManagedRuntimeInfo": &hostops.RuntimeInfo{PortEnv: "APP_PORT"},
		"LaunchEntry": app.EntryPoint, "WorkSubdir": "", "VariableNames": "EXAMPLE", "CSRFToken": "fixture",
	}
	render := func(name string, want ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := engine.Render(&out, "platform_runtime", data); err != nil {
			t.Fatal(err)
		}
		html := out.String()
		for _, fragment := range want {
			if !strings.Contains(html, fragment) {
				t.Errorf("%s missing %q", name, fragment)
			}
		}
		if dir := os.Getenv("DEPLOYCP_RENDER_FIXTURES"); dir != "" {
			if err := os.WriteFile(filepath.Join(dir, "runtime-"+name+".fragment"), out.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return html
	}
	running := render("running", `data-rt-switch="Enabled"`, "/actions/disable", "/actions/restart", "/actions/stop", "APP_PORT", "EXAMPLE", "/ready", "node24.9.0")
	if strings.Contains(running, "/actions/start") || strings.Contains(running, "/actions/enable") {
		t.Error("redundant running actions")
	}
	site.ShellRuntimeVersion = "node24.2.0"
	data["PlatformVersionLabel"] = "24.2.0"
	if page := render("mismatch", "different versions configured", "Needs attention"); strings.Contains(page, ">Verified</span>") {
		t.Error("version mismatch was marked verified")
	}
	site.ShellRuntimeVersion = "node24.1.2"
	data["PlatformVersionLabel"] = "24.1.2"
	status.Service.Active = false
	status.Autostart = "Disabled"
	data["RuntimeStopped"] = true
	for _, state := range []string{"Stopped", "Failed", "Missing", "Starting", "Stopping"} {
		status.State = state
		page := render(strings.ToLower(state), state, `data-rt-switch="Disabled"`, "/actions/enable", "/actions/start", `disabled value="reset"`)
		if (state == "Stopped" || state == "Missing") && strings.Contains(page, "/actions/restart") {
			t.Errorf("invalid restart for %s", state)
		}
	}
	for boot, label := range map[string]string{"Temporary": "Current boot only", "Masked": "Masked"} {
		status.Autostart = boot
		if page := render(strings.ToLower(boot), label, "Autostart actions"); strings.Contains(page, "data-rt-switch") {
			t.Errorf("%s should not be a binary switch", boot)
		}
	}
	status.Autostart = "Disabled"
	data["LinkedAppStatus"] = (*services.AppStatus)(nil)
	render("unknown", "Unknown", "Refresh status", "/actions/enable", "/actions/disable")
	data["PlatformKind"] = "app"
	data["Status"], data["RuntimeHealth"] = status, health
	data["RuntimeVersion"], data["NodeVersions"] = "node24.1.2", versions
	if html := render("standalone", `action="/apps/12/manage/runtime-settings"`, "node24.9.0"); strings.Contains(html, "delete-app") || strings.Contains(html, "launch_edit") {
		t.Error("linked-site forms exposed on standalone application")
	}
	data["PlatformKind"] = "website"
	data["RuntimeSetupRuntime"], data["RuntimeSetupLabel"] = "binary", "Binary / Other"
	data["LinkedApp"] = (*models.GoApp)(nil)
	data["RuntimeStopped"] = false
	render("binary", "ca-binary-input", "Binary / Other", "create-app-form")
	data["RuntimeSetupLocked"] = false
	data["GoVersions"], data["NodeVersions"], data["PythonVersions"] = []string{"go1.26.1"}, versions, []string{"python3.14"}
	render("legacy", "ca-version-go", "ca-version-python", "ca-version-node", "ca-version-binary")
}
