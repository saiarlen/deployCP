package hostops

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRelayProtocol(t *testing.T) {
	q := RelayRequest{SiteRef: SiteRef{ID: 19, Domain: "example.test"}, Port: 13306, Service: "db", Target: 3306, Sources: []string{"192.0.2.10", "192.168.1.0/24"}}
	check := func(q RelayRequest, op string, want bool) {
		t.Helper()
		req := Request{Operation: op, Relay: &q}
		b, _ := json.Marshal(req)
		if _, err := decode(b); (err == nil) != want {
			t.Fatal(string(b), err)
		}
		req.Unit = "nginx"
		if req.Check() == nil {
			t.Fatal("mixed operation")
		}
	}
	check(q, "relay-add", false)
	q.Active = "1827791095001"
	check(q, "relay-add", true)
	check(q, "relay-edit", false)
	edit := q
	edit.Revision = "current"
	check(edit, "relay-edit", true)
	check(edit, "relay-add", false)
	check(q, "relay-enable", false)
	check(q, "relay-list", false)
	check(RelayRequest{}, "relay-list", true)
	for _, action := range []string{"relay-remove", "relay-disable", "relay-enable"} {
		check(RelayRequest{SiteRef: q.SiteRef, Port: 13306}, action, false)
		req := RelayRequest{SiteRef: q.SiteRef, Port: 13306, Revision: "current"}
		if action == "relay-enable" {
			check(req, action, false)
			req.Active = q.Active
		}
		check(req, action, true)
	}
	for _, modify := range []func(*RelayRequest){
		func(q *RelayRequest) { q.ID = 0 },
		func(q *RelayRequest) { q.Port = 2024 },
		func(q *RelayRequest) { q.Port = 22 },
		func(q *RelayRequest) { q.Service = "--all" },
		func(q *RelayRequest) { q.Target = 65536 },
		func(q *RelayRequest) { q.Sources = nil },
		func(q *RelayRequest) { q.Sources = []string{"0.0.0.0/0"} },
		func(q *RelayRequest) { q.Sources = []string{"192.168.1.1/24"} },
	} {
		bad := q
		modify(&bad)
		check(bad, "relay-add", false)
	}
	r := q.config()
	for _, v := range []string{"User=deploycp-docker", "Type=notify", "docker-relay-verify 13306", "LoadCredential=relay:" + relayFile(13306)} {
		if !strings.Contains(r.unit(), v) {
			t.Fatal(r.unit())
		}
	}
}

func TestRelayBindsReviewedDeployment(t *testing.T) {
	r := (RelayRequest{Service: "db"}).config()
	current := response{Output: `{"Active":"1827791095001","Options":{"Directory":"apps/shop"},"Rows":[{"Name":"db","Desired":true,"State":"running"}]}`}
	if r.bindDeployment(current, "1827791095000") == nil || r.Project != "" {
		t.Fatal("accepted stale deployment")
	}
	if err := r.bindDeployment(current, "1827791095001"); err != nil || r.Project != "htdocs/apps/shop" {
		t.Fatal("failed to bind active directory", err)
	}
}

func TestRelayProtectsSSHListenAddresses(t *testing.T) {
	const ssh = "port 22\nlistenaddress 127.0.0.1:7722\nlistenaddress [::]:7723\n"
	for _, port := range []string{"22", "7722", "7723"} {
		if sshPortFree(ssh, port) {
			t.Fatal("allowed SSH port", port)
		}
	}
	combined := combineSSHPorts(ssh, "8000,18772")
	if sshPortFree(combined, "18772") || sshPortFree(combined, "8000") || sshPortFree(combined, "7722") || !sshPortFree(combined, "13306") {
		t.Fatal("socket and configured port protection")
	}
	for _, value := range []string{"", "broken", "22,", "22,0", "22,65536"} {
		if sshPortFree(combineSSHPorts(ssh, value), "13306") {
			t.Fatal("accepted invalid listener list", value)
		}
	}
	if !sshPortFree(ssh, "13306") || sshPortFree("gatewayports no\n", "13306") {
		t.Fatal("invalid SSH configuration decision")
	}
}

func TestRelayFirewallOwnership(t *testing.T) {
	r := (RelayRequest{SiteRef: SiteRef{ID: 19, Domain: "example.test"}, Port: 13306, Service: "db", Target: 3306, Sources: []string{"192.0.2.10", "192.168.1.0/24"}}).config()
	first := "ufw allow from 192.0.2.10 to any port 13306 proto tcp comment 'deploycp-relay-19-13306-1'\n"
	second := "ufw allow from 192.168.1.0/24 to any port 13306 proto tcp comment 'deploycp-relay-19-13306-2'\n"
	other := "ufw allow 22/tcp\nufw deny 13306/udp\nufw allow 3306/tcp\n"
	if got, e := r.ownedRules(first+second+other, true); e != nil || len(got) != 2 {
		t.Fatal(got, e)
	}
	ordinary := FirewallRule{Protocol: "tcp", Port: "3306", Source: "192.0.2.5"}
	if ordinary.conflict(first+second, "") || !r.rules()[0].conflict(first+second, "") || !ordinary.conflict(first+other, "") {
		t.Fatal("relay and ordinary rule conflict checks overlapped")
	}
	if managed := firewallInventory("", first+second, "port 22").Managed; len(managed) != 0 {
		t.Fatal("relay became editable as ordinary firewall rule")
	}
	for _, bad := range []string{first, first + second + second, first + second + "ufw allow 13306/tcp", first + second + "ufw allow 13300:13310/tcp", strings.Replace(first, "192.0.2.10", "192.0.2.11", 1) + second} {
		if _, e := r.ownedRules(bad, true); e == nil {
			t.Fatal(bad)
		}
	}
	if got, e := r.ownedRules(first+other+"ufw allow 13306/tcp", false); e != nil || len(got) != 1 || got[0].Source != "192.0.2.10" {
		t.Fatal(got, e)
	}
	if _, e := r.ownedRules("ufw allow from 192.0.2.10 to any port 13306 proto tcp\n"+first, false); e == nil {
		t.Fatal("ambiguous delete by command")
	}
	if _, e := r.ownedRules(first+first, false); e == nil {
		t.Fatal("ambiguous marker")
	}
}

func TestRelayAbsentUnitRequiresStoppedProcess(t *testing.T) {
	const missing = "MainPID=0\nLoadState=not-found\nActiveState=inactive\nFragmentPath=\nDropInPaths=\n"
	if !relayUnitAbsent(missing) {
		t.Fatal("absent unit rejected")
	}
	for _, s := range []string{"", "LoadState=not-found\n", strings.Replace(missing, "inactive", "active", 1), strings.Replace(missing, "PID=0", "PID=333", 1), strings.Replace(missing, "not-found", "loaded", 1), strings.Replace(missing, "DropInPaths=", "DropInPaths=override.conf", 1)} {
		if relayUnitAbsent(s) {
			t.Fatal("released uncertain unit", s)
		}
	}
}
