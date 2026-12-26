package hostops

import "testing"

func TestSeparatedReleaseGate(t *testing.T) {
	r := Release{Version: "v1.10.2"}
	if !r.newerThan("v1.9.22") || !r.newerThan("v1.10.1") || !r.newerThan("v0.11.0") {
		t.Fatal("stable upgrade rejected")
	}
	for _, v := range []string{"v1.10.2", "v1.10.3", "v2.1.1", "dev", "1.1.0", "v1.2.3-beta", "v01.2.3"} {
		if r.newerThan(v) {
			t.Errorf("unsafe current release %q", v)
		}
	}
	for _, v := range []string{"", "latest", "v01.2.3", "v1.0", "v1.2.3-rc1", "v1.2.3\n", "--version", "v1.2.3/other"} {
		if (Release{Version: v}).validate("panel-update") == nil {
			t.Errorf("unsafe target %q", v)
		}
	}
	req := Request{Operation: "panel-update", Update: &r}
	if req.validate() != nil {
		t.Fatal("missing release operation")
	}
	req.Unit = "other"
	if req.validate() == nil {
		t.Fatal("unexpected unit override")
	}
}

func TestChannelOperation(t *testing.T) {
	r := Release{Channel: []byte("signed payload")}
	req := Request{Operation: "panel-channel", Update: &r}
	if req.validate() != nil {
		t.Fatal("missing channel operation")
	}
	if r.validate("panel-update") == nil {
		t.Fatal("channel mistaken for an update")
	}
	for _, bad := range []Release{{}, {Version: "v1.2.1", Channel: r.Channel}, {Channel: make([]byte, 8193)}} {
		if bad.validate("panel-channel") == nil {
			t.Fatal("unsafe channel operation")
		}
	}
}
