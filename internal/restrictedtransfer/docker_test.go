package restrictedtransfer

import (
	"deploycp/internal/hostops"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"
)

func TestDockerReadOnlyCommands(t *testing.T) {
	r, f, err := parseDockerRead(strings.Fields("logs --service web --tail 500 --since 24h --follow"))
	if err != nil || !f || r.Service != "web" || r.Lines != 500 || time.Since(time.Unix(r.Since, 0)) < 24*time.Hour {
		t.Fatal(r, f, err)
	}
	for _, bad := range []string{"status other", "logs --service ../db", "logs --service dcp-1.web", "logs --since -1h", "logs --tail 50000", "logs --project 1", "exec web", "logs --follow other"} {
		if _, _, err := parseDockerRead(strings.Fields(bad)); err == nil {
			t.Fatal(bad)
		}
	}
	if r, _, err := parseDockerRead([]string{"status"}); err != nil || !r.Status || !r.valid() {
		t.Fatal("status denied")
	}
	a, b := net.Pipe()
	defer a.Close()
	go handleRuntimeControl(b, "unassigned", hostops.ShellDocker{})
	if err := json.NewEncoder(a).Encode(runtimeControlRequest{Docker: &r}); err != nil {
		t.Fatal(err)
	}
	var resp runtimeControlResponse
	if json.NewDecoder(a).Decode(&resp) != nil || resp.Error == "" || resp.Output != "" {
		t.Fatal("unassigned session granted log access")
	}
}
