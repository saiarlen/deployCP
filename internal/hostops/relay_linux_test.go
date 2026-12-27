package hostops

import (
	"net"
	"strconv"
	"testing"
	"time"
)

func TestRelayWildcardReservation(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	if f, e := reserveRelayPort(port); e == nil {
		f.Close()
		t.Fatal("ignored live loopback listener")
	}
	ln.Close()
	f, e := reserveRelayPort(port)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if conn, e := net.DialTimeout("tcp4", "127.0.0.1:"+strconv.Itoa(port), time.Second); e == nil {
		conn.Close()
		t.Fatal("port check accepted a connection")
	}
}
