package panelcli

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestRestrictedInvocation(t *testing.T) {
	for _, cmd := range []string{"runtime", "deploy", "health-check"} {
		if !Supported(cmd, 0) {
			t.Fatalf("missing command %q", cmd)
		}
	}
	if Supported("reconcile-managed", 0) || !Supported("reconcile-managed", 5) {
		t.Fatal("repair must be scoped")
	}
	for _, cmd := range []string{Worker, RetireWorker, ExportWorker, "panel-controller", "host-action", "serve", "teardown-managed", "bootstrap-host", "backup-databases", "site-git"} {
		if Supported(cmd, 5) {
			t.Fatalf("unexpected platform command %q", cmd)
		}
		if _, e := decode(strings.NewReader(`{"Args":["` + cmd + `"]}`)); e == nil {
			t.Fatal("accepted command", cmd)
		}
	}
	input := Invocation{Args: []string{"deploy", "--branch", "release/$TAG"}, Directory: "/home/deploycp-sites/site.test/htdocs", Platform: "example.test", Branch: "--uid=root"}
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	cmd := command(data, 1012)
	got, err := decode(cmd.Stdin)
	if err != nil || !reflect.DeepEqual(got, input) {
		t.Fatalf("round trip: %#v %v", got, err)
	}
	for _, value := range []string{"--reuid=1012", "--regid=deploycp-panel", "--no-new-privs", "--bounding-set=-all", "--clear-groups", "--ambient-caps=-all", installed, Worker} {
		if !slices.Contains(cmd.Args, value) {
			t.Fatalf("missing %q", value)
		}
	}
	for _, value := range []string{input.Directory, input.Platform, input.Branch, input.Args[2]} {
		if strings.Contains(strings.Join(cmd.Args, " "), value) || strings.Contains(strings.Join(cmd.Env, " "), value) {
			t.Fatalf("interpolated input %q", value)
		}
	}
	for _, bad := range []string{"{}", "not-json", `{"Args":["deploy"],"Platform":"` + strings.Repeat("a", 65536) + `"}`} {
		if _, e := decode(strings.NewReader(bad)); e == nil {
			t.Fatal("accepted invalid CLI input")
		}
	}
}

func TestFilteredCLIEnvironment(t *testing.T) {
	values := map[string]string{"SESSION_SECRET": "private", "MARIADB_ADMIN_PASSWORD": "db", "POSTGRES_ADMIN_PASSWORD": "db", "HOME": "/root", "PATH": "/root/bin", "DEPLOYCP_ENV_FILE": "local"}
	filterSettings(values)
	if len(values) != 1 || values["SESSION_SECRET"] != "private" {
		t.Fatal("incorrect worker settings")
	}
}

func TestInspectionHasNoCredentials(t *testing.T) {
	settings := inspectionSettings(map[string]string{
		"SQLITE_PATH": "/state/data.sqlite", "PLATFORM_MODE": "auto",
		"SESSION_SECRET": "secret", "BOOTSTRAP_ADMIN_PASSWORD": "secret",
		"POSTGRES_ADMIN_PASSWORD": "secret", "ALERT_WEBHOOK_URL": "secret",
	})
	if len(settings) != 2 || settings["SQLITE_PATH"] != "/state/data.sqlite" || settings["PLATFORM_MODE"] != "auto" {
		t.Fatal("unexpected inspection environment")
	}
	if !Supported("inventory", 0) {
		t.Fatal("inventory cannot be delegated")
	}
}
