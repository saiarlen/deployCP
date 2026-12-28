package hostops

import (
	"strings"
	"testing"
)

func TestForwardBoundary(t *testing.T) {
	ref := SiteRef{ID: 2, Domain: "site.test"}
	target := ForwardTarget{Kind: "relay", Port: 13306, Revision: "current"}
	q := ForwardRequest{SiteRef: ref, Login: Login{"site_dev", 1200, 1200}, Targets: []ForwardTarget{target, {Kind: "runtime", Port: 18080}}}
	check := func(q ForwardRequest, op string, want bool) {
		t.Helper()
		request := Request{Operation: op, Forward: &q}
		if (request.Check() == nil) != want {
			t.Fatalf("bad validation %v", request)
		}
		request.Unit = "nginx"
		if request.Check() == nil {
			t.Fatal("accepted mixed operation")
		}
	}
	check(q, "ssh-forward-set", false)
	blank := ForwardRequest{SiteRef: ref, Login: q.Login}
	q.Previous = blank.Revision()
	if q.Revision() == q.Previous {
		t.Fatal("target change did not invalidate old form")
	}
	check(q, "ssh-forward-set", true)
	check(q, "ssh-forward-list", false)
	check(ForwardRequest{SiteRef: ref}, "ssh-forward-list", false)
	check(ForwardRequest{SiteRef: ref, Login: q.Login}, "ssh-forward-list", true)
	blank.Previous = q.Revision()
	check(blank, "ssh-forward-set", true)
	check(ForwardRequest{SiteRef: ref, Login: q.Login, Previous: q.Previous, Targets: []ForwardTarget{target, target}}, "ssh-forward-set", false)
	for _, user := range []string{"root", "*", "site*", "a\nMatch all", "deploycp-panel", "a,b", "../path"} {
		bad := q
		bad.User = user
		check(bad, "ssh-forward-set", false)
	}
	for _, bad := range []ForwardTarget{
		{Kind: "relay", Port: 13306}, {Kind: "runtime", Port: 22}, {Kind: "runtime", Port: 2024},
		{Kind: "redis", Port: 6381}, {Kind: "tcp", Port: 8080}, {Kind: "postgres", Port: 3306, Resource: 1, Name: "x"},
		{Kind: "mariadb", Port: 3306, Resource: 1, Name: "../other"}, {Kind: "runtime", Port: 8000, Name: "remote"},
	} {
		if bad.Valid() {
			t.Errorf("accepted %+v", bad)
		}
	}
	for _, want := range []string{"Match User site_dev Group deploycp-site-users\n", "AllowTcpForwarding local\n", "PermitOpen 127.0.0.1:13306 127.0.0.1:18080\n", "AllowStreamLocalForwarding no", "AllowAgentForwarding no", "X11Forwarding no", "PermitTunnel no"} {
		if !strings.Contains(q.config(), want) {
			t.Fatal(want)
		}
	}
	policy := "forcecommand " + restricted + "\npasswordauthentication yes\ndisableforwarding no\nallowtcpforwarding local\npermitopen " + q.destinations() + "\nallowstreamlocalforwarding no\nallowagentforwarding no\npermittunnel no\nx11forwarding no\n"
	if !q.effective(policy) {
		t.Fatal("policy refused")
	}
	for _, line := range strings.Split(strings.TrimSpace(policy), "\n") {
		if q.effective(strings.Replace(policy, line, line+" extra", 1)) {
			t.Fatalf("ignored drift %s", line)
		}
	}
	runtime := q.Targets[1]
	s := siteRecord{SiteRef: ref, Kind: "node", Runtime: &Runtime{SiteRef: ref, Kind: "node", Port: 18080}, Port: 18080}
	if !runtime.available(s) {
		t.Fatal("missing runtime")
	}
	s.Runtime.ID++
	if runtime.available(s) {
		t.Fatal("runtime belongs to another platform")
	}
	s.Runtime.ID--
	s.Disabled = true
	if runtime.available(s) {
		t.Fatal("disabled site")
	}
	s.Disabled = false
	s.Port++
	if runtime.available(s) {
		t.Fatal("stale port")
	}
}

func TestForwardRevision(t *testing.T) {
	q := ForwardRequest{SiteRef: SiteRef{ID: 42, Domain: "studio.test"}, Login: Login{"studio", 1201, 1201}}
	empty := q.Revision()
	q.Targets = []ForwardTarget{}
	if q.Revision() != empty {
		t.Fatal("empty JSON policy changed revision")
	}
	q.Targets = append(q.Targets, ForwardTarget{Kind: "relay", Port: 13306, Revision: "original"})
	before := q.Revision()
	q.Previous = empty
	if q.Revision() != before {
		t.Fatal("write precondition leaked into revision")
	}
	q.Targets[0].Revision = "changed"
	if q.Revision() == before {
		t.Fatal("replaced relay retained approval")
	}
	q.Targets = nil
	q.UID++
	if q.Revision() == empty {
		t.Fatal("different login retained approval")
	}
}

func TestRelayLocalPolicy(t *testing.T) {
	q := RelayRequest{SiteRef: SiteRef{ID: 1, Domain: "studio.test"}, Service: "db", Target: 3306, Port: 13306, Active: "1827791095001", Local: true}
	if q.validate("relay-add") != nil || !q.config().Local || q.config().policy(t.Context(), true) != nil || q.config().policy(t.Context(), false) != nil {
		t.Fatal("local relay used firewall")
	}
	q.Sources = []string{"192.0.2.1"}
	if q.validate("relay-add") == nil {
		t.Fatal("mixed exposure")
	}
	q.Local = false
	if q.validate("relay-add") != nil || strings.Contains(q.config().encode(), "Local") {
		t.Fatal("changed legacy relay encoding")
	}
}
