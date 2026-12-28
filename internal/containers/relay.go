package containers

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Relay is resolved from the active project on every service start. No host,
// container IP, network name or command is accepted from the controller.
type Relay struct {
	ID           uint
	Service      string
	Target, Port int
	Sources      []string
	Local        bool   `json:",omitempty"`
	Project      string `json:",omitempty"`
}

// A site can be repointed at an unrelated project with the same service
// names. Only a new explicit enable may transfer a listener to that project.
func (o Options) RelayProject() string {
	if o.File == "image" {
		return "image"
	}
	return "htdocs/" + o.Directory
}

func (r Relay) Valid() bool {
	if r.ID == 0 || !serviceName.MatchString(r.Service) || r.Target < 1 || r.Target > 65535 || r.Port < 1024 || r.Port > 65535 || r.Port == 2024 || len(r.Sources) > 16 {
		return false
	}
	if r.Local {
		return len(r.Sources) == 0
	}
	if len(r.Sources) == 0 {
		return false
	}
	sources, err := RelaySources(r.Sources)
	return err == nil && slices.Equal(sources, r.Sources)
}

func RelaySources(values []string) ([]string, error) {
	var sources []string
	for _, value := range values {
		prefix, err := netip.ParsePrefix(value)
		if a, e := netip.ParseAddr(value); e == nil && a.Is4() {
			prefix = netip.PrefixFrom(a, 32)
			err = nil
		}
		if err != nil || !prefix.Addr().Is4() || prefix.Bits() < 1 || !prefix.Addr().IsGlobalUnicast() || !prefix.Masked().Addr().IsGlobalUnicast() {
			return nil, fmt.Errorf("enter specific IPv4 addresses or networks without /0")
		}
		value = prefix.Masked().String()
		if prefix.Bits() == 32 {
			value = prefix.Addr().String()
		}
		if !slices.Contains(sources, value) {
			sources = append(sources, value)
		}
	}
	if len(sources) < 1 || len(sources) > 16 {
		return nil, fmt.Errorf("enter 1 to 16 allowed IPv4 addresses or networks")
	}
	return sources, nil
}

func (r Relay) permits(ip netip.Addr) bool {
	if r.Local {
		return ip == netip.AddrFrom4([4]byte{127, 0, 0, 1})
	}
	if !ip.Is4() {
		return false
	}
	for _, s := range r.Sources {
		if p, err := netip.ParsePrefix(s); err == nil && p.Contains(ip) || ip.String() == s {
			return true
		}
	}
	return false
}

func tcpPorts(r Release, service string, c inspected) []int {
	ports := []int{}
	add := func(s string) {
		n, e := strconv.Atoi(strings.TrimSuffix(s, "/tcp"))
		if e == nil && n > 0 && n <= 65535 && !slices.Contains(ports, n) && len(ports) < 128 {
			ports = append(ports, n)
		}
	}
	if service == r.Options.Primary {
		add(strconv.Itoa(r.Options.Port))
	}
	for _, s := range r.Plan.Services[service].Expose {
		add(s)
	}
	for s := range c.Config.ExposedPorts {
		add(s)
	}
	slices.Sort(ports)
	return ports
}

func daemonPID() (string, error) {
	b, e := os.ReadFile(os.Getenv("XDG_RUNTIME_DIR") + "/docker.pid")
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if e != nil || err != nil || n <= 1 {
		return "", invalid
	}
	return strconv.Itoa(n), nil
}

// Docker can run dockerd in the host network while RootlessKit keeps
// the bridge namespace mounted only inside the daemon's mount namespace.
// The corresponding path in the host mount namespace is an empty file.
func relayNamespace(pid string) (string, error) {
	root := "/proc/" + pid
	detached := root + "/root" + os.Getenv("XDG_RUNTIME_DIR") + "/dockerd-rootless/netns"
	if _, err := os.Stat(detached); err == nil {
		return detached, nil
	} else if !os.IsNotExist(err) {
		return "", err
	}
	return root + "/ns/net", nil
}

// Bind in the host namespace so we see the original client address. Only
// the dedicated rootless account enters dockerd's user and network namespaces.
// No container mount namespace or workload-provided executable is used.
func StartRelay() error {
	if os.Geteuid() < 1000 || os.Getenv("HOME") != Home {
		return invalid
	}
	runtimeDir := "/run/user/" + strconv.Itoa(os.Geteuid())
	if os.Setenv("XDG_RUNTIME_DIR", runtimeDir) != nil || os.Setenv("DOCKER_HOST", "unix://"+runtimeDir+"/docker.sock") != nil {
		return invalid
	}
	b, e := os.ReadFile(os.Getenv("CREDENTIALS_DIRECTORY") + "/relay")
	var config struct {
		Relay
		Enabled, Pending bool
	}
	if e != nil || json.Unmarshal(b, &config) != nil || !config.Valid() || !config.Enabled || config.Pending {
		return invalid
	}
	r := config.Relay
	f, e := r.listener()
	if e != nil {
		return e
	}
	defer f.Close()
	pid, e := daemonPID()
	if e != nil {
		return e
	}
	network, e := relayNamespace(pid)
	if e != nil {
		return e
	}
	target, e := os.Stat(network)
	host, err := os.Stat("/proc/self/ns/net")
	if e != nil || err != nil || os.SameFile(target, host) {
		return fmt.Errorf("private Docker network namespace unavailable")
	}
	cmd := exec.Command("/usr/bin/nsenter", "--user", "--preserve-credentials", "--net="+network, "--target", pid, "--", "/opt/deploycp/bin/deploycp", "docker-relay-connect")
	cmd.ExtraFiles = []*os.File{f}
	cmd.Stdin = strings.NewReader(string(b))
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func (r Relay) bindIP() net.IP {
	if r.Local {
		return net.IPv4(127, 0, 0, 1)
	}
	return net.IPv4zero
}

// Have systemd retain the listener across automatic restarts so another
// process cannot take over a destination with SSH or firewall access.
func (r Relay) listener() (*os.File, error) {
	if os.Getenv("LISTEN_FDS") != "" {
		if os.Getenv("LISTEN_FDS") != "1" || os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) || os.Getenv("LISTEN_FDNAMES") != "relay" {
			return nil, invalid
		}
		f := os.NewFile(3, "relay")
		if f == nil {
			return nil, invalid
		}
		syscall.CloseOnExec(3)
		return f, nil
	}
	ln, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: r.bindIP(), Port: r.Port})
	if e != nil {
		return nil, e
	}
	f, e := ln.File()
	ln.Close()
	if e != nil {
		return nil, e
	}
	notify, e := net.ListenUnixgram("unixgram", &net.UnixAddr{Net: "unixgram", Name: "@deploycp-relay-" + rand.Text()})
	if e == nil {
		_, _, e = notify.WriteMsgUnix([]byte("FDSTORE=1\nFDNAME=relay"), syscall.UnixRights(int(f.Fd())), &net.UnixAddr{Net: "unixgram", Name: os.Getenv("NOTIFY_SOCKET")})
		notify.Close()
	}
	if e != nil {
		f.Close()
		return nil, e
	}
	return f, nil
}

type relayEndpoint struct{ id, started, network, address string }

func (p *project) endpoint(r Release, relay Relay, obj inspected) (relayEndpoint, error) {
	if relay.Project != r.Options.RelayProject() {
		return relayEndpoint{}, invalid
	}
	network, ok := obj.NetworkSettings.Networks[p.name+"_default"]
	ip, err := netip.ParseAddr(network.IPAddress)
	if !ok || len(obj.NetworkSettings.Networks) != 1 || network.NetworkID == "" || err != nil || !ip.Is4() || !ip.IsPrivate() ||
		obj.Config.Labels["com.docker.compose.project"] != p.name || obj.Config.Labels["com.docker.compose.service"] != relay.Service || obj.State.Status != "running" || obj.State.Health != nil && obj.State.Health.Status == "unhealthy" ||
		r.job(relay.Service) || p.verify(r, relay.Service, obj) != nil {
		return relayEndpoint{}, invalid
	}
	return relayEndpoint{obj.ID, obj.State.StartedAt, network.NetworkID, net.JoinHostPort(ip.String(), strconv.Itoa(relay.Target))}, nil
}

// Pin a connection to the same running container on both sides of dial.
// Docker can reuse an address as soon as a service is recreated.
func (p project) relayCurrent(r Release, relay Relay, pinned relayEndpoint) bool {
	pid, e := daemonPID()
	if e != nil {
		return false
	}
	network, e := relayNamespace(pid)
	if e != nil {
		return false
	}
	ns, e := os.Stat(network)
	own, err := os.Stat("/proc/self/ns/net")
	if e != nil || err != nil || !os.SameFile(ns, own) {
		return false
	}
	b, e := os.ReadFile(p.root + "/state.json")
	var st state
	if e != nil || json.Unmarshal(b, &st) != nil || st.Active != r.ID || st.Interrupted != "" || slices.Contains(st.Stopped, relay.Service) {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	p.ctx = ctx
	obj, e := p.inspect(pinned.id, false)
	if e != nil {
		return false
	}
	current, e := p.endpoint(r, relay, obj)
	return e == nil && current == pinned
}

// Inside the rootless user namespace UID 0 maps to the unprivileged
// account that owns the daemon. Never use a host-root Docker socket.
func relayUserNamespace(mapping, runtimeDir, socket string) bool {
	fields := strings.Fields(mapping)
	if len(fields) < 3 || fields[0] != "0" || fields[2] != "1" {
		return false
	}
	uid, err := strconv.Atoi(fields[1])
	return err == nil && uid >= 1000 && runtimeDir == "/run/user/"+strconv.Itoa(uid) && socket == "unix://"+runtimeDir+"/docker.sock"
}

func RelayConnector() error {
	mapping, err := os.ReadFile("/proc/self/uid_map")
	if err != nil || os.Geteuid() != 0 || !relayUserNamespace(string(mapping), os.Getenv("XDG_RUNTIME_DIR"), os.Getenv("DOCKER_HOST")) {
		return invalid
	}

	var relay Relay
	if os.Getenv("HOME") != Home || json.NewDecoder(io.LimitReader(os.Stdin, 4096)).Decode(&relay) != nil || !relay.Valid() {
		return invalid
	}
	f := os.NewFile(3, "listener")
	ln, e := net.FileListener(f)
	f.Close()
	if e != nil {
		return e
	}
	defer ln.Close()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok || !addr.IP.Equal(relay.bindIP()) || addr.Port != relay.Port {
		return invalid
	}
	name := fmt.Sprintf("dcp-%d", relay.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	p := project{ctx: ctx, name: name, root: Home + "/projects/" + name}
	p.run = p.cmd
	// Read only. A connector racing purge must never recreate project data.
	key, err := os.ReadFile(p.root + "/key")
	if err != nil || len(key) < 32 {
		return invalid
	}
	p.key = string(key)
	stateData, err := os.ReadFile(p.root + "/state.json")
	if err != nil || json.Unmarshal(stateData, &p.state) != nil || p.state.Interrupted != "" {
		return invalid
	}
	r, e := p.load(p.state.Active)
	if e != nil {
		return e
	}
	objs, e := p.inventory(r, false)
	if e != nil {
		return e
	}
	pinned, e := p.endpoint(r, relay, objs[relay.Service])
	if e != nil {
		return e
	}
	current := func() bool { return p.relayCurrent(r, relay, pinned) }
	dial := func() (net.Conn, error) {
		if !current() {
			return nil, invalid
		}
		dst, e := net.DialTimeout("tcp4", pinned.address, 3*time.Second)
		if e != nil {
			return nil, e
		}
		if !current() {
			dst.Close()
			return nil, invalid
		}
		return dst, nil
	}
	probe, e := dial()
	if e != nil {
		return e
	}
	probe.Close()
	notify, e := net.Dial("unixgram", os.Getenv("NOTIFY_SOCKET"))
	if e != nil {
		return e
	}
	_, e = notify.Write([]byte("READY=1"))
	notify.Close()
	if e != nil {
		return e
	}
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			if !current() {
				ln.Close()
				return
			}
		}
	}()
	return serveRelay(ln, relay, dial)
}

func serveRelay(ln net.Listener, relay Relay, dial func() (net.Conn, error)) error {
	slots := make(chan struct{}, 128)
	for {
		client, e := ln.Accept()
		if e != nil {
			return e
		}
		addr, ok := client.RemoteAddr().(*net.TCPAddr)
		if !ok || !relay.permits(addr.AddrPort().Addr().Unmap()) {
			client.Close()
			continue
		}
		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { <-slots }()
				defer client.Close()
				dst, e := dial()
				if e != nil {
					// A refused connection belongs to this client. The identity
					// monitor handles service changes independently of individual dials.
					return
				}
				defer dst.Close()
				relayStream(client, dst)
			}()
		default:
			client.Close()
		}
	}
}

// Preserve half-closes in both directions. Bound the final drain so a
// disconnected client cannot hold a slot indefinitely on a silent peer.
func relayStream(client, dst net.Conn) {
	done := make(chan error, 2)
	pump := func(to, from net.Conn) {
		_, err := io.Copy(to, from)
		if half, ok := to.(interface{ CloseWrite() error }); ok && err == nil {
			err = half.CloseWrite()
		}
		done <- err
	}
	go pump(dst, client)
	go pump(client, dst)
	if err := <-done; err != nil {
		return
	}
	deadline := time.Now().Add(30 * time.Second)
	_ = client.SetDeadline(deadline)
	_ = dst.SetDeadline(deadline)
	<-done
}
