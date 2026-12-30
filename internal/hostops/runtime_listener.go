package hostops

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	errStartRuntime  = errors.New("start")
	errPortVariable  = errors.New("variable")
	errPortBusy      = errors.New("occupied")
	errRuntimeSSH    = errors.New("unknown ssh ports")
	errWrongListener = errors.New("owner")
	errNoListener    = errors.New("missing")
	errLoopback      = errors.New("loopback")
)

// Only return fixed messages to the panel, never command output or environment values.
func runtimeResponse(err error, port int) response {
	var detail string
	switch err {
	case errStartRuntime:
		detail = fmt.Sprintf("The runtime did not start on port %d. Check the port variable, executable and service journal for startup or ingress protection errors.", port)
	case errPortVariable:
		detail = "Choose a valid port variable that is not already set in the runtime environment."
	case errPortBusy:
		detail = fmt.Sprintf("Port %d is reserved or already in use. Choose an unused port.", port)
	case errRuntimeSSH:
		detail = "DeployCP could not verify SSH port reservations. Check the SSH configuration and listener before retrying."
	case errWrongListener:
		detail = fmt.Sprintf("The listener on port %d does not belong exclusively to this application.", port)
	case errNoListener:
		detail = fmt.Sprintf("The app did not listen on port %d. Check its startup logs and match the app port or set its port variable.", port)
	case errLoopback:
		detail = fmt.Sprintf("Port %d must accept connections on 127.0.0.1. Use IPv4 or enable dual-stack listening.", port)
	}
	return response{Failed: err != nil, Output: detail}
}

type runtimeSocket struct{ addr, uid, inode string }

func collectSockets(data []byte, port int, sockets []runtimeSocket) []runtimeSocket {
	suffix := fmt.Sprintf(":%04X", port)
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) > 9 && f[3] == "0A" && strings.HasSuffix(f[1], suffix) {
			sockets = append(sockets, runtimeSocket{strings.TrimSuffix(f[1], suffix), f[7], f[9]})
		}
	}
	return sockets
}

func runtimeSockets(port int) ([]runtimeSocket, error) {
	var sockets []runtimeSocket
	for _, path := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		b, e := os.ReadFile(path)
		if path == "/proc/net/tcp6" && os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return nil, e
		}
		sockets = collectSockets(b, port, sockets)
	}
	return sockets, nil
}

// Recheck reservations inside the registry lock. A configured SSH port may
// differ from the current listener until the next SSH restart.
func availableRuntimePort(ctx context.Context, port int) error {
	if port == 2024 || panelIPReserved(port) || relayReserved(port) || forwardPortReserved(port) || otherServiceOwnsPort(port, SiteRef{}, 0) || managedSQLPort(port) {
		return errPortBusy
	}
	ssh := protectedSSHPorts(ctx)
	if ssh == "" {
		return errRuntimeSSH
	}
	if !sshPortFree(ssh, strconv.Itoa(port)) {
		return errPortBusy
	}
	if sockets, err := runtimeSockets(port); err != nil || len(sockets) != 0 {
		return errPortBusy
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return errPortBusy
	}
	return ln.Close()
}

// UID alone is insufficient. An SSH session or a second service can run
// under the same account. Match every listening inode to a process in this unit.
func (a Runtime) ownsSockets(sockets []runtimeSocket, uid int) bool {
	if !appUnit.MatchString(a.unit()) || uid <= 0 {
		return false
	}
	b, err := os.ReadFile("/sys/fs/cgroup/system.slice/" + a.unit() + ".service/cgroup.procs")
	if err != nil {
		return false
	}
	need := map[string]bool{}
	for _, s := range sockets {
		if s.uid != strconv.Itoa(uid) || s.inode == "0" {
			return false
		}
		need["socket:["+s.inode+"]"] = true
	}
	for _, pid := range strings.Fields(string(b)) {
		dir := "/proc/" + pid + "/fd"
		entries, _ := os.ReadDir(dir)
		for _, fd := range entries {
			target, e := os.Readlink(dir + "/" + fd.Name())
			if e == nil {
				delete(need, target)
			}
			if len(need) == 0 {
				return true
			}
		}
	}
	return false
}

func (a Runtime) acceptsAddress(addr string) bool {
	switch addr {
	case "0100007F":
		return true
	// Wildcard IPv4, dual-stack IPv6, mapped loopback and IPv6 loopback.
	// An IPv6-only listener still fails the actual IPv4 connection below.
	case "00000000", "00000000000000000000000000000000", "0000000000000000FFFF00000100007F", "00000000000000000000000001000000":
		return a.Guarded
	}
	return false
}

func (a Runtime) listening(ctx context.Context, uid int) bool {
	return a.verifyListener(ctx, uid) == nil
}

// RuntimeReady runs as the site user on every start, including boots, automatic
// restarts and SSH-initiated restarts. The unit is still activating at this point.
func RuntimeReady(domain, value string) error {
	port, err := strconv.Atoi(value)
	if os.Geteuid() == 0 || err != nil || port < 1024 || port > 65535 || len(domain) > 120 || !dnsName.MatchString(domain) {
		return denied
	}
	a := Runtime{SiteRef: SiteRef{Domain: domain}, Port: port, Guarded: true}
	if err := a.waitForListener(context.Background(), os.Geteuid(), true); err != nil {
		return errors.New(runtimeResponse(err, port).Output)
	}
	return nil
}

func (a Runtime) verifyListener(ctx context.Context, uid int) error {
	return a.waitForListener(ctx, uid, false)
}

func (a Runtime) waitForListener(ctx context.Context, uid int, starting bool) error {
	var previous []runtimeSocket
	stable := 0
	// Managers can bind before workers are ready. Require the same listeners
	// for a full second and recheck them after connecting to Nginx's upstream.
	deadline, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	last := errNoListener
	for i := 0; i < 60; i++ {
		if i > 0 {
			select {
			case <-deadline.Done():
				return last
			case <-time.After(100 * time.Millisecond):
			}
		}
		sockets, err := runtimeSockets(a.Port)
		if err != nil {
			return errWrongListener
		}
		if !slices.Equal(previous, sockets) {
			stable = 0
			previous = sockets
		}
		if len(sockets) == 0 {
			last = errNoListener
			continue
		}
		for _, s := range sockets {
			if !a.acceptsAddress(s.addr) {
				return errLoopback
			}
		}
		stable++
		if starting && stable < 3 || a.Manager != "" && stable < 11 {
			continue
		}
		if !a.ownsSockets(sockets, uid) {
			return errWrongListener
		}
		c, e := (&net.Dialer{Timeout: 300 * time.Millisecond}).DialContext(deadline, "tcp4", "127.0.0.1:"+strconv.Itoa(a.Port))
		if e != nil {
			last = errLoopback
			continue
		}
		c.Close()
		if !starting && system(deadline, "is-active", "--quiet", a.unit()) != nil {
			last = errStartRuntime
			continue
		}
		current, e := runtimeSockets(a.Port)
		if e == nil && slices.Equal(current, sockets) && a.ownsSockets(current, uid) {
			return nil
		}
		last = errWrongListener
	}
	return last
}
