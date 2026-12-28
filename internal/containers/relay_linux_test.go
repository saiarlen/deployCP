package containers

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Use a synthetic Engine API to check that a pinned TCP connection is never
// authorized for a different deployment, service, address or container.
func TestRelayLiveIdentity(t *testing.T) {
	// A minimal container may exec the test as init. The synthetic daemon
	// needs an ordinary process ID, just like the real rootless daemon.
	if os.Getpid() == 1 {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRelayLiveIdentity$")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return
	}
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	write := func(file, body string) {
		if e := os.WriteFile(dir+"/"+file, []byte(body), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write("docker.pid", strconv.Itoa(os.Getpid()))
	write("state.json", `{"Active":"1234567890123"}`)
	path := dir + "/docker.sock"
	t.Setenv("DOCKER_HOST", "unix://"+path)
	ln, e := net.Listen("unix", path)
	if e != nil {
		t.Fatal(e)
	}
	p := project{name: "dcp-19", root: dir}
	r := Release{ID: "1234567890123", Images: map[string]string{"db": "pinned"}, Options: Options{Memory: 256}, Plan: Plan{Services: map[string]*Service{"db": {CPU: 1, Pids: 64}}}}
	q := Relay{Service: "db", ID: 19, Target: 3306, Project: "htdocs/"}
	id := strings.Repeat("a", 64)
	var obj inspected
	obj.ID = id
	obj.Image = "pinned"
	obj.Config.Labels = map[string]string{"com.docker.compose.project": p.name, "com.docker.compose.service": "db"}
	obj.HostConfig.PidsLimit = 64
	obj.HostConfig.Memory = 256 << 20
	obj.HostConfig.NanoCpus = 1e9
	obj.State.Status = "running"
	obj.State.StartedAt = "original"
	obj.NetworkSettings.Networks = map[string]struct{ NetworkID, IPAddress string }{"dcp-19_default": {"bridge", "172.20.0.7"}}
	pinned, e := p.endpoint(r, q, obj)
	if e != nil {
		t.Fatal(e)
	}
	responses := make(chan []byte, 1)
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !strings.HasSuffix(req.URL.Path, "/containers/"+id+"/json") {
			http.NotFound(w, req)
			return
		}
		w.Write(<-responses)
	})}
	go server.Serve(ln)
	defer server.Close()
	check := func(v inspected, expected bool) {
		t.Helper()
		b, _ := json.Marshal(v)
		responses <- b
		if p.relayCurrent(r, q, pinned) != expected {
			t.Fatalf("expected current=%t", expected)
		}
	}
	check(obj, true)
	replacement := obj
	replacement.ID = strings.Repeat("b", 64)
	check(replacement, false)
	replacement = obj
	replacement.State.StartedAt = "restarted"
	check(replacement, false)
	obj.Config.Labels["com.docker.compose.project"] = "dcp-20"
	check(obj, false)
	obj.Config.Labels["com.docker.compose.project"] = p.name
	obj.NetworkSettings.Networks["dcp-19_default"] = struct{ NetworkID, IPAddress string }{"bridge", "172.20.0.8"}
	check(obj, false)
	for _, st := range []string{`{"Active":"9999999999999"}`, `{"Active":"1234567890123","Interrupted":"1234567890123"}`, `{"Active":"1234567890123","Stopped":["db"]}`} {
		write("state.json", st)
		if p.relayCurrent(r, q, pinned) {
			t.Fatal(st)
		}
	}
}

func TestRelayNamespaceLayouts(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	pid := strconv.Itoa(os.Getpid())
	root := "/proc/" + pid
	if v, e := relayNamespace(pid); e != nil || v != root+"/ns/net" {
		t.Fatal(v, e)
	}
	if err := os.Mkdir(dir+"/dockerd-rootless", 0700); err != nil {
		t.Fatal(err)
	}
	path := dir + "/dockerd-rootless/netns"
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if v, e := relayNamespace(pid); e != nil || v != root+"/root"+path {
		t.Fatal(v, e)
	}
}

// Stand in for systemd. The retained descriptor must still prevent another
// process binding after the original worker closes its copy.
func TestRelayListenerStorage(t *testing.T) {
	for _, local := range []bool{true, false} {
		t.Run(strconv.FormatBool(local), func(t *testing.T) { testRelayListenerStorage(t, Relay{Local: local}) })
	}
}

func testRelayListenerStorage(t *testing.T, relay Relay) {
	path := t.TempDir() + "/notify"
	socket, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Net: "unixgram", Name: path})
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	t.Setenv("NOTIFY_SOCKET", path)
	t.Setenv("LISTEN_FDS", "")
	f, err := relay.listener()
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	data, control := make([]byte, 100), make([]byte, 128)
	socket.SetReadDeadline(time.Now().Add(time.Second))
	n, m, _, _, err := socket.ReadMsgUnix(data, control)
	if err != nil || string(data[:n]) != "FDSTORE=1\nFDNAME=relay" {
		t.Fatal(err)
	}
	messages, err := syscall.ParseSocketControlMessage(control[:m])
	if err != nil || len(messages) != 1 {
		t.Fatal(err)
	}
	rights, err := syscall.ParseUnixRights(&messages[0])
	if err != nil || len(rights) != 1 {
		t.Fatal(err)
	}
	held := os.NewFile(uintptr(rights[0]), "held")
	defer held.Close()
	ln, err := net.FileListener(held)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if !ln.Addr().(*net.TCPAddr).IP.Equal(relay.bindIP()) {
		t.Fatalf("wrong relay binding %v", ln.Addr())
	}
	if duplicate, e := net.Listen("tcp4", ln.Addr().String()); e == nil {
		duplicate.Close()
		t.Fatal("stored socket no longer reserves its port")
	}
	t.Setenv("LISTEN_FDS", "1")
	t.Setenv("LISTEN_PID", strconv.Itoa(os.Getpid()))
	t.Setenv("LISTEN_FDNAMES", "other")
	if _, err = relay.listener(); err == nil {
		t.Fatal("accepted unrelated descriptor")
	}
}
