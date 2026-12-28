package containers

import (
	"net/netip"
	"testing"
)

func TestRelayLocal(t *testing.T) {
	r := Relay{ID: 1, Port: 13306, Target: 3306, Service: "db", Local: true}
	if !r.Valid() || r.bindIP().String() != "127.0.0.1" || !r.permits(netip.MustParseAddr("127.0.0.1")) {
		t.Fatal(r)
	}
	for _, ip := range []string{"::1", "127.0.0.2", "192.0.2.1", "0.0.0.0"} {
		if r.permits(netip.MustParseAddr(ip)) {
			t.Fatal(ip)
		}
	}
	r.Sources = []string{"192.0.2.1"}
	if r.Valid() {
		t.Fatal("local relay with remote sources")
	}
	r.Local = false
	if !r.Valid() || r.bindIP().String() != "0.0.0.0" || !r.permits(netip.MustParseAddr("192.0.2.1")) {
		t.Fatal("direct relay regression")
	}
}
