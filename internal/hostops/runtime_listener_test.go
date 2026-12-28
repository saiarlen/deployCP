package hostops

import (
	"fmt"
	"strings"
	"testing"
)

func TestRuntimeBindingPolicy(t *testing.T) {
	for _, kind := range []string{"go", "node", "python", "binary"} {
		a := Runtime{SiteRef: SiteRef{ID: 7, Domain: "one.test"}, Kind: kind, Entry: "app", Port: 3007}
		old := a.service("runner")
		if strings.Contains(old, "runtime-guard") || strings.Contains(old, "runtime-ready") || strings.Contains(old, "StartLimit") || !a.acceptsAddress("0100007F") || a.acceptsAddress("00000000") {
			t.Fatal("legacy unit policy changed")
		}
		a.Guarded = true
		unit := a.service("runner")
		if !strings.Contains(unit, "ExecStartPre=+/opt/deploycp/bin/deploycp runtime-guard deploycp-app-one-test 3007\n") || !strings.Contains(unit, "Environment=HOST=127.0.0.1 PORT=3007\n") {
			t.Fatal(unit)
		}
		if !strings.Contains(unit, "ExecStartPost=/opt/deploycp/bin/deploycp runtime-ready one.test 3007\n") || !strings.Contains(unit, "StartLimitBurst=") {
			t.Fatalf("%s missing unprivileged readiness check or start limit", kind)
		}
		for _, addr := range []string{"0100007F", "00000000", strings.Repeat("0", 32), "0000000000000000FFFF00000100007F"} {
			if !a.acceptsAddress(addr) {
				t.Errorf("%s rejects %s", kind, addr)
			}
		}
		for _, addr := range []string{"010200C0", "0200007F", "", "0000000", strings.Repeat("F", 32)} {
			if a.acceptsAddress(addr) {
				t.Errorf("unexpected accepted bind %s", addr)
			}
		}
	}
}

func TestRuntimeSocketTable(t *testing.T) {
	if err := availableRuntimePort(t.Context(), 2024); err != errPortBusy {
		t.Fatalf("panel port reservation: %v", err)
	}
	rows := []byte("  sl local_address rem_address st\n" +
		"  0: 0100007F:0BBF 00000000:0000 0A 0 0 0 1057 0 201\n" +
		"  1: 00000000:0BBF 00000000:0000 01 0 0 0 1057 0 203\n" +
		"  2: 00000000:0BBE 00000000:0000 0A 0 0 0 1057 0 204\n" +
		"  3: 00000000000000000000000000000000:0BBF 00000000:0000 0A 0 0 0 1107 0 987\n")
	s := collectSockets(rows, 3007, nil)
	if len(s) != 2 || s[0].addr != "0100007F" || s[0].inode != "201" || s[1].uid != "1107" {
		t.Fatalf("socket selection: %+v", s)
	}
}

func TestRuntimePortVariable(t *testing.T) {
	key := "APP_PORT"
	a := Runtime{SiteRef: SiteRef{ID: 7, Domain: "one.test"}, Guarded: true, Port: 3007, PortEnv: &key, Vars: map[string]string{"TOKEN": "private"}}
	for _, port := range []int{3007, 8080} {
		a.Port = port
		data, err := a.envData()
		if err != nil || !strings.Contains(data, fmt.Sprintf("APP_PORT='%d'\n", port)) {
			t.Fatal(err, data)
		}
		unit := a.service("runner")
		if strings.Contains(unit, "private") || strings.Contains(unit, "EnvironmentFile=") || !strings.Contains(unit, "LoadCredential=runtime.env:") || !strings.Contains(unit, "ExecStart=/opt/deploycp/bin/deploycp runtime-exec ") {
			t.Fatal(unit)
		}
	}
	for _, invalid := range []string{"HOST", "PATH", "TOKEN", "RUNTIME_VERSION", "LD_PRELOAD", "1PORT", "BAD NAME", "X\nUser=root", strings.Repeat("A", 65)} {
		key = invalid
		if a.ValidEnvironment() {
			t.Errorf("accepted invalid alias %q", key)
		}
	}
}
