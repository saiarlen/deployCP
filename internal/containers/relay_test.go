package containers

import (
	"io"
	"net"
	"net/netip"
	"slices"
	syncatomic "sync/atomic"
	"testing"
	"time"
)

func TestRelaySources(t *testing.T) {
	values, err := RelaySources([]string{"192.0.2.10", "192.0.2.10/32", "192.168.1.1/24"})
	if err != nil || !slices.Equal(values, []string{"192.0.2.10", "192.168.1.0/24"}) {
		t.Fatal(values, err)
	}
	r := Relay{ID: 19, Port: 13306, Target: 3306, Service: "db", Sources: values}
	if !r.Valid() {
		t.Fatal(r)
	}
	for ip, allow := range map[string]bool{"192.0.2.10": true, "192.168.1.200": true, "192.168.2.1": false, "192.0.2.11": false, "::1": false} {
		if r.permits(netip.MustParseAddr(ip)) != allow {
			t.Fatal(ip)
		}
	}
	for _, bad := range [][]string{nil, {"*"}, {"::/0"}, {"1.2.3.4/0"}, {"0.0.0.0"}, {"10.0.0.1", "anything"}, {"10.0.0.1/48"}, {"127.0.0.1"}} {
		if _, e := RelaySources(bad); e == nil {
			t.Fatal(bad)
		}
	}
}

func TestRelayEndpoint(t *testing.T) {
	p := project{name: "dcp-19"}
	r := Release{ID: "1234567890123", Images: map[string]string{"db": "pinned"}, Options: Options{Memory: 512}, Plan: Plan{Services: map[string]*Service{"db": {Pids: 64, CPU: 1, Expose: []string{"3306", "53/udp"}}}}}
	var c inspected
	c.State.Status = "running"
	c.Config.Labels = map[string]string{"com.docker.compose.project": "dcp-19", "com.docker.compose.service": "db"}
	c.Config.ExposedPorts = map[string]struct{}{"3306/tcp": {}, "33060/tcp": {}, "3307/udp": {}}
	if got := tcpPorts(r, "db", c); !slices.Equal(got, []int{3306, 33060}) {
		t.Fatal(got)
	}
	c.Image = "pinned"
	c.HostConfig.Memory = 256 << 20
	c.HostConfig.NanoCpus = 1e9
	c.HostConfig.PidsLimit = 64
	c.NetworkSettings.Networks = map[string]struct{ NetworkID, IPAddress string }{"dcp-19_default": {"bridge", "172.18.0.3"}}
	relay := Relay{ID: 19, Service: "db", Target: 3306, Project: "htdocs/"}
	target, e := p.endpoint(r, relay, c)
	if e != nil || target.address != "172.18.0.3:3306" {
		t.Fatal(target, e)
	}
	other := r
	other.Options.Directory = "apps/other"
	if _, e = p.endpoint(other, relay, c); e == nil {
		t.Fatal("relay followed a different project with a matching db service")
	}
	other.Options.Directory, other.Options.File = "", "image"
	if _, e = p.endpoint(other, relay, c); e == nil {
		t.Fatal("relay followed a switch to a registry image")
	}
	c.Image = "replacement"
	if _, e = p.endpoint(r, relay, c); e == nil {
		t.Fatal("accepted changed image")
	}
	c.Image = "pinned"
	c.Config.Labels["com.docker.compose.service"] = "worker"
	if _, e = p.endpoint(r, relay, c); e == nil {
		t.Fatal("accepted other service")
	}
	c.Config.Labels["com.docker.compose.service"] = "db"
	delete(c.NetworkSettings.Networks, "dcp-19_default")
	c.NetworkSettings.Networks["dcp-20_default"] = struct{ NetworkID, IPAddress string }{"other", "172.18.0.3"}
	if _, e = p.endpoint(r, relay, c); e == nil {
		t.Fatal("accepted wrong network")
	}
}

func TestRelayLoopback(t *testing.T) {
	listen := func() net.Listener {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		return ln
	}
	target := listen()
	go func() {
		c, e := target.Accept()
		if e == nil {
			defer c.Close()
			io.Copy(c, c)
		}
	}()
	var calls syncatomic.Int32
	for _, allowed := range []bool{false, true} {
		ln := listen()
		relay := Relay{Sources: []string{"192.0.2.10"}}
		if allowed {
			relay.Sources = []string{"127.0.0.1"}
		}
		go serveRelay(ln, relay, func() (net.Conn, error) {
			calls.Add(1)
			return net.DialTimeout("tcp4", target.Addr().String(), time.Second)
		})
		c, e := net.DialTimeout("tcp4", ln.Addr().String(), time.Second)
		if e != nil {
			t.Fatal(e)
		}
		c.SetDeadline(time.Now().Add(2 * time.Second))
		_, _ = c.Write([]byte("hello"))
		b := make([]byte, 5)
		_, e = io.ReadFull(c, b)
		c.Close()
		if allowed && (e != nil || string(b) != "hello" || calls.Load() != 1) {
			t.Fatal("forward failed", e)
		}
		if !allowed && (e == nil || calls.Load() != 0) {
			t.Fatal("denied source reached target")
		}
	}
}

func TestRelayUserNamespace(t *testing.T) {
	const runtime = "/run/user/1058"
	const socket = "unix:///run/user/1058/docker.sock"
	if !relayUserNamespace("0 1058 1\n1 100000 65536", runtime, socket) {
		t.Fatal("rootless mapping rejected")
	}
	for _, mapping := range []string{"", "0 0 4294967295", "0 1059 1", "0 1058 2", "1 1058 1"} {
		if relayUserNamespace(mapping, runtime, socket) {
			t.Fatal(mapping)
		}
	}
	if relayUserNamespace("0 1058 1", runtime, "unix:///var/run/docker.sock") {
		t.Fatal("accepted host socket")
	}
}

func TestRelayFailedDialAndHalfClose(t *testing.T) {
	listen := func() net.Listener {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		return ln
	}
	dst, ln := listen(), listen()
	go func() {
		c, err := dst.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(4 * time.Second))
		data, err := io.ReadAll(c)
		if err == nil {
			c.Write(append([]byte("reply:"), data...))
		}
	}()
	var calls syncatomic.Int32
	go serveRelay(ln, Relay{Sources: []string{"127.0.0.1"}}, func() (net.Conn, error) {
		if calls.Add(1) == 1 {
			return nil, net.ErrClosed
		}
		return net.DialTimeout("tcp4", dst.Addr().String(), time.Second)
	})
	dial := func() *net.TCPConn {
		c, err := net.DialTimeout("tcp4", ln.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		c.SetDeadline(time.Now().Add(3 * time.Second))
		return c.(*net.TCPConn)
	}
	if _, err := dial().Read(make([]byte, 1)); err != io.EOF {
		t.Fatal("failed connection wasn't closed", err)
	}
	c := dial()
	if _, err := c.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := c.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	reply, err := io.ReadAll(c)
	if err != nil || string(reply) != "reply:hello" {
		t.Fatal(string(reply), err)
	}
}
