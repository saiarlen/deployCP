package ingress

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"os/user"
	"strconv"
	"syscall"
	"time"

	"deploycp/internal/panelidentity"

	"golang.org/x/sys/unix"
)

const ControllerSocket = "/run/deploycp/controller/control.sock"
const BindFile = "/run/deploycp/controller/address"

func Restricted() bool {
	nnp, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0)
	groups, gerr := os.Getgroups()
	if err != nil || nnp != 1 || gerr != nil || os.Geteuid() == 0 || os.Getegid() == 0 {
		return false
	}
	for _, g := range groups {
		if g != os.Getegid() {
			return false
		}
	}
	return true
}

func UIDMatches(c *net.UnixConn, uid uint32) bool {
	raw, err := c.SyscallConn()
	if err != nil {
		return false
	}
	var cred *unix.Ucred
	err = raw.Control(func(fd uintptr) { cred, _ = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) })
	return err == nil && cred != nil && cred.Uid == uid && cred.Pid > 0
}

// Ingress receives no EnvironmentFile or secret credentials.
func Ingress() error {
	uid, err := panelidentity.UID()
	if err != nil || !Restricted() || int(uid) == os.Geteuid() {
		return errors.New("invalid ingress privileges")
	}
	var address []byte
	for i := 0; i < 150; i++ {
		address, err = os.ReadFile(BindFile)
		if err == nil && len(address) > 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	_, port, err := net.SplitHostPort(string(address))
	n, e := strconv.Atoi(port)
	if err != nil || e != nil || n < 1024 || n > 65535 {
		return errors.New("invalid controller address")
	}
	dial := func() (net.Conn, error) {
		c, err := net.DialTimeout("unix", ControllerSocket, 3*time.Second)
		if err != nil {
			return nil, err
		}
		if !UIDMatches(c.(*net.UnixConn), uid) {
			c.Close()
			return nil, errors.New("invalid controller peer")
		}
		return c, nil
	}
	var trim IdleTrim
	handler := Proxy(dial)
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.RemoteAddr == panelPeer {
			// This listener checks SO_PEERCRED before reading any HTTP bytes.
			// Nginx overwrites this header with its actual client address.
			addr, err := netip.ParseAddr(r.Header.Get("X-Real-IP"))
			if err != nil || addr.Zone() != "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			// Only the UID-checked socket represents the trusted TLS proxy.
			r.RemoteAddr = "127.0.0.1:0"
			r.Header.Set("X-Forwarded-Proto", "https")
			r.Header.Del("Forwarded")
			r.Header.Set("X-Forwarded-For", addr.String())
		} else if ip, _, e := net.SplitHostPort(r.RemoteAddr); e == nil && net.ParseIP(ip).IsLoopback() {
			for _, h := range []string{"Forwarded", "X-Real-IP", "X-Forwarded-For", "X-Forwarded-Proto", "X-Forwarded-Host", "X-Forwarded-Port"} {
				r.Header.Del(h)
			}
		}
		trim.Begin()
		defer trim.End()
		handler.ServeHTTP(w, r)
	}), MaxHeaderBytes: MaxMetadata, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 2 * time.Minute, IdleTimeout: 60 * time.Second}
	ln, err := net.Listen("tcp4", string(address))
	if err != nil {
		return err
	}
	// Earlier units without the optional runtime directory keep TCP only.
	if os.Getenv("RUNTIME_DIRECTORY") == "/run/deploycp/ingress" {
		if local, err := panelProxyListener(); err == nil {
			defer local.Close()
			go server.Serve(local)
		} else {
			// Keep the original login path available on setup failure.
			os.Stderr.WriteString("Panel hostname socket unavailable\n")
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- server.Serve(ln) }()
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		stop, done := context.WithTimeout(context.Background(), 20*time.Second)
		defer done()
		return server.Shutdown(stop)
	}
}

const panelPeer = "nginx-unix"

type panelListener struct {
	*net.UnixListener
	uid uint32
}
type panelConn struct{ *net.UnixConn }

func (panelConn) RemoteAddr() net.Addr { return &net.UnixAddr{Name: panelPeer, Net: "unix"} }

func (l panelListener) Accept() (net.Conn, error) {
	for {
		c, err := l.AcceptUnix()
		if err != nil {
			return nil, err
		}
		if UIDMatches(c, l.uid) {
			return panelConn{c}, nil
		}
		c.Close()
	}
}

func panelProxyListener() (net.Listener, error) {
	u, err := user.Lookup(panelidentity.NginxAccount())
	if err != nil {
		return nil, err
	}
	uid, err := strconv.ParseUint(u.Uid, 10, 32)
	if err != nil || uid == 0 || uid == uint64(os.Geteuid()) {
		return nil, errors.New("unexpected nginx user")
	}
	dir, err := os.Lstat("/run/deploycp/ingress")
	if err != nil || !dir.IsDir() || dir.Mode().Perm() != 0711 || dir.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return nil, errors.New("invalid ingress directory")
	}
	socket, err := net.ListenUnix("unix", &net.UnixAddr{Name: panelidentity.ProxySocket, Net: "unix"})
	if err != nil {
		return nil, err
	}
	if err = os.Chmod(panelidentity.ProxySocket, 0666); err != nil {
		socket.Close()
		return nil, err
	}
	return panelListener{socket, uint32(uid)}, nil
}
