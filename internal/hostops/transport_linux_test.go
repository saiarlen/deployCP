package hostops

import (
	"encoding/binary"
	"golang.org/x/sys/unix"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestHostPeerAndInvalidFrames(t *testing.T) {
	addr := &net.UnixAddr{Net: "unix", Name: filepath.Join(t.TempDir(), "host.sock")}
	listener, err := net.ListenUnix("unix", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	for _, tc := range []struct {
		name string
		size uint16
		data string
		file bool
	}{
		{"oversize", maxRequest + 1, "", false},
		{"truncated", 8, "{}", false},
		{"empty", 0, "", false},
		{"invalid", 2, "{}", false},
		{"unrelated file", 2, "{}", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, err := net.DialUnix("unix", nil, addr)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			conn, err := listener.AcceptUnix()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			uid := uint32(os.Geteuid())
			if !peer(conn, uid) || peer(conn, uid+1) {
				t.Fatal("incorrect caller identity")
			}
			var ancillary []byte
			if tc.file {
				file, err := os.CreateTemp(t.TempDir(), "other")
				if err != nil {
					t.Fatal(err)
				}
				defer file.Close()
				ancillary = unix.UnixRights(int(file.Fd()))
			}
			header := binary.BigEndian.AppendUint16(nil, tc.size)
			if _, _, err := client.WriteMsgUnix(header, ancillary, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := client.Write([]byte(tc.data)); err != nil {
				t.Fatal(err)
			}
			client.CloseWrite()
			if err := serve(conn); err == nil {
				t.Fatal("accepted invalid frame")
			}
		})
	}
}
