package containers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// The Nginx upstream is a systemd-owned Unix socket. A stale proxy must
// never send requests to a different process that acquired a freed port.
type Route struct {
	ID   string
	Port int
}

func (p *project) route(s Summary) error {
	path := p.root + "/route.json"
	if s.Port == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	for _, row := range s.Rows {
		if row.Name == s.Primary && row.State == "running" {
			b, _ := json.Marshal(Route{row.ID, s.Port})
			if old, e := os.ReadFile(path); e == nil && bytes.Equal(b, old) {
				return nil
			}
			return atomic(path, b)
		}
	}
	return invalid
}
func Gateway(arg string) error {
	id, e := strconv.ParseUint(arg, 10, 32)
	if e != nil || id == 0 || os.Geteuid() == 0 || os.Getenv("HOME") != Home {
		return invalid
	}
	f := os.NewFile(3, "socket")
	ln, e := net.FileListener(f)
	if e != nil {
		return e
	}
	defer ln.Close()
	f.Close()
	name := fmt.Sprintf("dcp-%d", id)
	root := Home + "/projects/" + name
	slots := make(chan struct{}, 256)
	for {
		c, e := ln.Accept()
		if e != nil {
			return e
		}
		select {
		case slots <- struct{}{}:
			go func() { defer func() { <-slots }(); defer c.Close(); forward(root, name, c) }()
		default:
			c.Close()
		}
	}
}
func forward(root, name string, c net.Conn) {
	b, e := os.ReadFile(root + "/route.json")
	var r Route
	if e != nil || json.Unmarshal(b, &r) != nil || len(r.ID) != 64 || r.Port < 1024 || r.Port > 65535 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	dst, e := (&net.Dialer{}).DialContext(ctx, "tcp4", "127.0.0.1:"+strconv.Itoa(r.Port))
	if e != nil {
		return
	}
	defer dst.Close()
	// Check both the accepted peer and the live project binding before
	// copying any bytes, including cookies and authorization headers.
	if !ownedPeer(ctx, dst) {
		return
	}
	p := project{ctx: ctx, name: name, root: root}
	obj, e := p.inspect(r.ID, false)
	if e != nil || obj.State.Status != "running" {
		return
	}
	match := false
	for _, bindings := range obj.NetworkSettings.Ports {
		for _, binding := range bindings {
			if binding.HostIP == "127.0.0.1" && binding.HostPort == strconv.Itoa(r.Port) {
				match = true
			}
		}
	}
	if !match {
		return
	}
	go func() { _, _ = io.Copy(dst, c); _ = dst.(*net.TCPConn).CloseWrite() }()
	_, _ = io.Copy(c, dst)
}
func ownedPeer(ctx context.Context, c net.Conn) bool {
	local := fmt.Sprintf("0100007F:%04X", c.RemoteAddr().(*net.TCPAddr).Port)
	remote := fmt.Sprintf("0100007F:%04X", c.LocalAddr().(*net.TCPAddr).Port)
	// The handshake can complete before RootlessKit accepts the connection
	// and the kernel reports the accepting UID. Keep this exact connection
	// idle until ownership is confirmed, or fail closed after a short wait.
	for delay := time.Millisecond; delay <= 32*time.Millisecond; delay *= 2 {
		if peerMatches(local, remote) {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(delay):
		}
	}
	return peerMatches(local, remote)
}

func peerMatches(local, remote string) bool {
	file, e := os.Open("/proc/net/tcp")
	if e != nil {
		return false
	}
	defer file.Close()
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		if !bytes.Contains(lines.Bytes(), []byte(local)) {
			continue
		}
		f := strings.Fields(lines.Text())
		if len(f) > 7 && f[1] == local && f[2] == remote && f[3] == "01" {
			return f[7] == strconv.Itoa(os.Geteuid())
		}
	}
	return false
}
