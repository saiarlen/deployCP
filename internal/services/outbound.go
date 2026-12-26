package services

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"syscall"
	"time"
)

var specialNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("2002::/16"),
}

// Control receives the resolved destination of each actual dial. Do not
// pre-resolve a name and subsequently connect via a second DNS lookup.
func publicDestination(_ string, address string, _ syscall.RawConn) error {
	target, err := netip.ParseAddrPort(address)
	ip := target.Addr().Unmap()
	if err != nil || ip.Zone() != "" || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return errors.New("external destination required")
	}
	for _, network := range specialNetworks {
		if network.Contains(ip) {
			return errors.New("reserved destination")
		}
	}
	return nil
}
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

var externalClient = &http.Client{Timeout: 4 * time.Second, CheckRedirect: noRedirect, Transport: &http.Transport{
	DialContext:     (&net.Dialer{Control: publicDestination, Timeout: 3 * time.Second}).DialContext,
	IdleConnTimeout: 30 * time.Second, MaxIdleConns: 8, MaxResponseHeaderBytes: 65536,
}}

func probeRuntime(ctx context.Context, host string, port int, path string) (int, error) {
	if host != "127.0.0.1" && host != "localhost" && host != "::1" || port < 1024 || port > 65535 {
		return 0, errors.New("expected a managed runtime listener")
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 4 * time.Second, CheckRedirect: noRedirect, Transport: &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 65536}}
	return checkHTTP(ctx, client, "http://"+net.JoinHostPort(host, strconv.Itoa(port))+path)
}
