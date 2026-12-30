package hostops

import (
	"context"
	"strings"
	"testing"
)

func TestPanelIPBoundary(t *testing.T) {
	a := PanelAccess{"203.0.113.7", 8103, []string{"198.51.100.20", "192.168.2.0/24"}}
	request := Request{Operation: "panel-ip-enable", Access: &a}
	if request.Check() != nil || !a.Allows("198.51.100.20") || !a.Allows("192.168.2.18") || a.Allows("192.168.3.1") {
		t.Fatal("IPv4 source policy")
	}
	for _, bad := range []PanelAccess{
		{"127.0.0.1", 8103, a.Sources}, {"::1", 8103, a.Sources}, {"203.0.113.7;", 8103, a.Sources},
		{a.IP, 2024, a.Sources}, {a.IP, 443, a.Sources}, {a.IP, 65536, a.Sources}, {a.IP, 8103, nil},
		{a.IP, 8103, []string{"any", "192.0.2.1"}}, {a.IP, 8103, []string{"0.0.0.0/0"}},
		{a.IP, 8103, []string{"203.0.113.1; allow all"}}, {a.IP, 8103, []string{"192.0.2.1/24"}},
	} {
		if bad.validate("panel-ip-enable") == nil {
			t.Errorf("accepted %v", bad)
		}
	}
	request.Unit = "nginx"
	if request.Check() == nil {
		t.Fatal("mixed request")
	}
	for _, op := range []string{"panel-ip-status", "panel-ip-disable", "panel-ip-renew"} {
		if a.validate(op) == nil || (Request{Operation: op, Access: &PanelAccess{}}).Check() != nil {
			t.Errorf("operation %s", op)
		}
	}
	s := PanelIPStatus{PanelAccess: a, Backend: "firewalld"}
	config := s.config()
	for _, want := range []string{"listen 8103 ssl;", "allow 198.51.100.20;", "allow 192.168.2.0/24;", "deny all;", "proxy_set_header Host 203.0.113.7:8103;", "proxy_set_header X-Real-IP $remote_addr;", "proxy_set_header X-Forwarded-Proto https;", "unix:" + PanelSocket + ":;"} {
		if !strings.Contains(config, want) {
			t.Error(want)
		}
	}
	if strings.Contains(config, "2024") || strings.Count(config, "proxy_pass http://unix:"+PanelSocket+":") != 2 || !strings.Contains(config, "allow 127.0.0.1;\n  deny all;") || !strings.Contains(config, PanelSocket+":/robots.txt;") || len(s.rules()) != 4 {
		t.Fatal("proxy or firewall")
	}
	s.Private = true
	if strings.Contains(s.config(), "listen 80;") {
		t.Fatal("private endpoint published a challenge")
	}
	s.Sources = []string{"any"}
	if strings.Count(s.config(), "deny all;") != 1 || !s.Allows("192.0.2.3") {
		t.Fatal("explicit public option")
	}
}

func TestPanelIPFirewallOwnership(t *testing.T) {
	s := PanelIPStatus{PanelAccess: PanelAccess{"203.0.113.10", 8103, []string{"198.51.100.2"}}, Backend: "firewalld", Zone: "external"}
	for _, r := range s.rules() {
		for _, verb := range []string{"query", "add", "remove"} {
			args := strings.Join(r.firewalldArgs(verb), " ")
			if !strings.Contains(args, "--zone=external") || strings.Contains(args, "--permanent") != r.permanent {
				t.Fatal(args)
			}
		}
	}
	first := s.probeID()
	s.Sources = []string{"198.51.100.3"}
	if first == s.probeID() {
		t.Fatal("a worker with the old access policy must not satisfy the probe")
	}
}

func TestPanelIPWaitsForWorkerHandover(t *testing.T) {
	responses := []bool{true, false, true, true, true}
	calls := 0
	ready := stablePanelResponse(t.Context(), func(context.Context) bool {
		calls++
		if calls > len(responses) {
			t.Fatal("unexpected request")
		}
		return responses[calls-1]
	})
	if !ready || calls != len(responses) {
		t.Fatalf("premature readiness after %d requests", calls)
	}
}
