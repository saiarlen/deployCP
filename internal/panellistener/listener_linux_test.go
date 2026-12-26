package panellistener

import (
	"deploycp/internal/ingress"
	"net"
	"os"
	"testing"
)

func TestPeerIdentity(t *testing.T) {
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: t.TempDir() + "/peer", Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c, err := net.DialUnix("unix", nil, l.Addr().(*net.UnixAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s, err := l.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	uid := uint32(os.Getuid())
	if !ingress.UIDMatches(s, uid) || ingress.UIDMatches(s, uid+1) {
		t.Fatal("incorrect peer credential check")
	}
	for _, name := range []string{"root", "nobody", "deploycp", "deploycp-dbui", "deploycp-web-admin", ""} {
		if _, err := credentials(name); err == nil {
			t.Fatal("unsafe identity", name)
		}
	}
}
