package services

import (
	"deploycp/internal/containers"
	"deploycp/internal/hostops"
	"strings"
	"testing"
)

func TestRelayPortConflicts(t *testing.T) {
	r := hostops.RelayRecord{Domain: "example.test", Relay: containers.Relay{Service: "db", Target: 3306, Port: 13306}}
	for _, enabled := range []bool{false, true} {
		r.Enabled = enabled
		rows := []hostops.RelayRecord{r}
		if e := relayConflict(rows, 13306); e == nil || !strings.Contains(e.Error(), "example.test") || !strings.Contains(e.Error(), "db:3306") {
			t.Fatal(e)
		}
		if e := relayConflict(rows, 3306); e != nil {
			t.Fatal(e)
		}
	}
	for _, host := range []string{"127.0.0.1", "0.0.0.0", "192.0.2.10", "::"} {
		if !appBindingsConflict(host, 13306, "0.0.0.0", 13306) {
			t.Fatal(host)
		}
	}
}
