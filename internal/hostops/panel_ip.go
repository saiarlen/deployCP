package hostops

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const panelIPFile = recordsDir + "/panel-ip.json"
const panelIPHost = enabled + "/deploycp-ip.conf"
const DefaultPanelPort = 8103

type PanelAccess struct {
	IP      string
	Port    int
	Sources []string
}

func PanelIPAssigned(ip string) bool {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addresses {
		if addr, ok := a.(*net.IPNet); ok && addr.IP.String() == ip {
			return true
		}
	}
	return false
}

type PanelIPStatus struct {
	LocalAddress bool
	PanelAccess
	Backend string
	Private bool
	Expires time.Time
	Slot    bool
	Zone    string `json:",omitempty"`
}

func (a PanelAccess) validate(op string) error {
	if op == "panel-ip-status" || op == "panel-ip-disable" || op == "panel-ip-renew" {
		if a.IP != "" || a.Port != 0 || a.Sources != nil {
			return denied
		}
		return nil
	}
	ip, e := netip.ParseAddr(a.IP)
	if op != "panel-ip-enable" || e != nil || !ip.Is4() || !ip.IsGlobalUnicast() || ip.As4()[0] == 0 || ip.As4()[0] >= 240 || a.Port < 1024 || a.Port > 65535 || a.Port == 2024 || len(a.Sources) == 0 || len(a.Sources) > 16 {
		return denied
	}
	for i, s := range a.Sources {
		if s == "any" && len(a.Sources) == 1 {
			continue
		}
		if slices.Contains(a.Sources[:i], s) || (FirewallRule{Source: s, Protocol: "tcp", Port: strconv.Itoa(a.Port), Action: "allow"}).validate("ufw-add") != nil {
			return denied
		}
	}
	return nil
}

func (a PanelAccess) Allows(client string) bool {
	ip, e := netip.ParseAddr(client)
	if e != nil || !ip.Is4() {
		return false
	}
	for _, s := range a.Sources {
		if s == "any" || s == client {
			return true
		}
		if p, e := netip.ParsePrefix(s); e == nil && p.Contains(ip) {
			return true
		}
	}
	return false
}

func readPanelIP() (s PanelIPStatus, err error) {
	b, e := os.ReadFile(panelIPFile)
	if os.IsNotExist(e) {
		return s, nil
	}
	if e != nil || json.Unmarshal(b, &s) != nil || s.Zone != "" && (s.Backend != "firewalld" || !validPanelZone.MatchString(s.Zone)) || s.validate("panel-ip-enable") != nil || (s.Backend != "ufw" && s.Backend != "firewalld" && s.Backend != "iptables") {
		return s, denied
	}
	return s, nil
}

func panelIPReserved(port int) bool {
	s, e := readPanelIP()
	return e != nil || s.Port != 0 && port == s.Port
}

func (s PanelIPStatus) prefix() string {
	return recordsDir + "/panel-tls-" + strconv.FormatBool(s.Slot)
}
func (s PanelIPStatus) config() string { return s.render(true) }

// Source-only edits can reuse the same certificate. Require a response
// from the new worker configuration, not an old worker draining connections.
func (s PanelIPStatus) probeID() string {
	b, _ := json.Marshal(s)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func (s PanelIPStatus) render(probe bool) string {
	if s.IP == "" {
		return ""
	}
	var b strings.Builder
	if !s.Private {
		b.WriteString(panelConfig(s.IP, true))
	}
	fmt.Fprintf(&b, `server {
 listen %d ssl;
 server_name %s;
 if ($host != %s) { return 444; }
 ssl_certificate %s.crt;
 ssl_certificate_key %s.key;
 ssl_protocols TLSv1.2 TLSv1.3;
 client_max_body_size 128m;
`, s.Port, s.IP, s.IP, s.prefix(), s.prefix())
	for _, src := range s.Sources {
		if src != "any" {
			fmt.Fprintf(&b, " allow %s;\n", src)
		}
	}
	if s.Sources[0] != "any" {
		b.WriteString(" deny all;\n")
	}
	host := s.IP + ":" + strconv.Itoa(s.Port)
	if probe {
		// This location only forwards a fixed, unauthenticated read. It never
		// forwards a browser's cookies, arguments, request body or destination.
		fmt.Fprintf(&b, ` location = /.well-known/deploycp-ready {
  allow 127.0.0.1;
  deny all;
  if ($args != "") { return 404; }
  proxy_method GET;
  proxy_pass_request_headers off;
  proxy_pass_request_body off;
  proxy_set_header Content-Length "";
  proxy_set_header Host %s;
  proxy_set_header X-Real-IP 127.0.0.1;
  proxy_set_header X-Forwarded-Proto https;
  proxy_pass http://unix:%s:/robots.txt;
  add_header X-DeployCP-Ready "%s-$upstream_status" always;
 }
`, host, PanelSocket, s.probeID())
	}
	fmt.Fprintf(&b, ` location / {
  proxy_pass http://unix:%s:;
  proxy_http_version 1.1;
  proxy_set_header Host %s;
  proxy_set_header X-Real-IP $remote_addr;
  proxy_set_header X-Forwarded-For $remote_addr;
  proxy_set_header X-Forwarded-Proto https;
  proxy_set_header X-Forwarded-Host %s;
  proxy_set_header X-Forwarded-Port %d;
  proxy_set_header Forwarded "";
  proxy_read_timeout 240s;
 }
}
`, PanelSocket, host, host, s.Port)
	return b.String()
}

func verifyIPCert(ip string, crt, key []byte) (*x509.Certificate, error) {
	pair, e := tls.X509KeyPair(crt, key)
	if e != nil {
		return nil, e
	}
	opts := x509.VerifyOptions{DNSName: ip, Intermediates: x509.NewCertPool()}
	for _, raw := range pair.Certificate[1:] {
		c, e := x509.ParseCertificate(raw)
		if e != nil {
			return nil, e
		}
		opts.Intermediates.AddCert(c)
	}
	leaf, e := x509.ParseCertificate(pair.Certificate[0])
	if e != nil {
		return nil, e
	}
	_, e = leaf.Verify(opts)
	return leaf, e
}

var ipTLSFailure = errors.New("A trusted IP certificate is required. Check the address, public access to TCP 80 or the private certificate files. SSH access remains available.")
var ipConfigFailure = errors.New("Could not verify the panel listener or Nginx configuration. Check the host and retry through SSH.")
var ipPolicyFailure = errors.New("Could not verify the panel firewall rules. Check the active firewall and conflicting rules for this port.")

// Stage only verified material. A failed renewal must leave the previous
// key pair usable until Nginx serves the new certificate.
func (s *PanelIPStatus) certificate(ctx context.Context, renew bool) error {
	var crt, key []byte
	var e, k error
	if s.Private {
		dir := "/etc/deploycp/panel-ip/" + s.IP
		if trustedParent(dir+"/privkey.pem") != nil {
			return ipTLSFailure
		}
		for _, name := range []string{"/fullchain.pem", "/privkey.pem"} {
			st, e := os.Lstat(dir + name)
			if e != nil || !st.Mode().IsRegular() || st.Sys().(*syscall.Stat_t).Uid != 0 || st.Mode().Perm()&0022 != 0 || name == "/privkey.pem" && st.Mode().Perm()&0077 != 0 {
				return ipTLSFailure
			}
		}
		crt, e = os.ReadFile(dir + "/fullchain.pem")
		key, k = os.ReadFile(dir + "/privkey.pem")
	} else {
		crt, key, e = issuePanelIP(ctx, s.IP)
	}
	leaf, v := verifyIPCert(s.IP, crt, key)
	if e != nil || k != nil || v != nil || !leaf.NotAfter.After(time.Now().Add(time.Hour)) || renew && !leaf.NotAfter.After(s.Expires) {
		return ipTLSFailure
	}
	s.Expires = leaf.NotAfter
	if replaceFile(s.prefix()+".key", string(key), 0600) != nil || replaceFile(s.prefix()+".crt", string(crt), 0600) != nil {
		return ipTLSFailure
	}
	return nil
}

func writeIPHost(content string) error {
	if content == "" {
		e := os.Remove(panelIPHost)
		if os.IsNotExist(e) {
			return nil
		}
		return e
	}
	return replaceFile(panelIPHost, content, 0644)
}

func (a PanelAccess) apply(ctx context.Context, op string) response {
	// A status read or scheduled renewal must never initialize a registry
	// or contend with deployments on a server that has not opted in.
	if op == "panel-ip-status" || op == "panel-ip-renew" {
		if _, err := os.Lstat(panelIPFile); os.IsNotExist(err) {
			if op == "panel-ip-status" {
				return response{Output: "{}"}
			}
			return response{}
		}
	}
	var out string
	err := withRegistry(func() error {
		old, e := readPanelIP()
		if e != nil {
			return ipConfigFailure
		}
		if op == "panel-ip-status" {
			b, _ := json.Marshal(old)
			out = string(b)
			return nil
		}
		renew := op == "panel-ip-renew"
		if op == "panel-ip-init" && old.IP != "" {
			return ipConfigFailure
		}
		if renew && old.LocalAddress && !PanelIPAssigned(old.IP) {
			return ipConfigFailure
		}
		if renew && old.IP == "" {
			return nil
		}
		previous := old.config()
		if trustedParent(panelIPHost) != nil {
			return ipConfigFailure
		}
		if old.IP != "" && !matchesConfig(panelIPHost, previous, false) {
			previous = old.render(false)
			if !matchesConfig(panelIPHost, previous, false) {
				return ipConfigFailure
			}
		}
		if renew && old.Backend == "iptables" {
			if !safeSSHPort(ctx, strconv.Itoa(old.Port)) || !panelProxyReady() || panelFirewallBackend(ctx) != "iptables" {
				return ipPolicyFailure
			}
		}
		if renew && old.Expires.After(time.Now().Add(60*time.Hour)) {
			if old.Backend == "iptables" {
				// Do not reopen a volatile rule for a port now held by a different service.
				if !old.listening(ctx) {
					return ipConfigFailure
				}
				_, e := changePanelFirewall(ctx, old, old)
				return e
			}
			return nil
		}
		if old.IP == "" {
			if _, e := os.Lstat(panelIPHost); !os.IsNotExist(e) {
				return ipConfigFailure
			}
			if op == "panel-ip-disable" {
				return nil
			}
		}
		if !renew && old.IP != "" && !safeSSHPort(ctx, strconv.Itoa(old.Port)) {
			return ipPolicyFailure
		}
		next := PanelIPStatus{PanelAccess: a}
		if renew {
			next = old
		}
		if next.IP != "" {
			if !panelProxyReady() {
				return ipConfigFailure
			}
			if next.Port != old.Port && (availableRuntimePort(ctx, next.Port) != nil || checkRelayReservations(ctx, next.Port) != nil) {
				return errRelayBusy
			}
			if !renew {
				next.Backend = panelFirewallBackend(ctx)
				if next.Backend == "" || old.IP != "" && old.Backend != next.Backend {
					return ipPolicyFailure
				}
				if next.Backend == "firewalld" {
					next.Zone = old.Zone
					if next.Zone == "" {
						zone, err := firewallRun(ctx, firewallCmd, "--get-default-zone")
						next.Zone = strings.TrimSpace(zone)
						if err != nil || !validPanelZone.MatchString(next.Zone) {
							return ipPolicyFailure
						}
						old.Zone = next.Zone
					}
				}
				if next.Backend == "ufw" && checkPanelUFW(ctx, old, next) != nil {
					return ipPolicyFailure
				}
				next.Private = netip.MustParseAddr(a.IP).IsPrivate()
				next.LocalAddress = PanelIPAssigned(a.IP) || old.IP == a.IP && old.LocalAddress
			}
		}
		committed, changed := false, false
		defer func() {
			if !committed && changed {
				rollback(func(c context.Context) {
					if writeIPHost(previous) == nil && reloadWeb(c) == nil && next.IP != "" && next.Slot != old.Slot {
						_ = os.Remove(next.prefix() + ".key")
						_ = os.Remove(next.prefix() + ".crt")
					}
				})
			}
		}()
		if next.IP != "" {
			next.Slot, next.Expires = old.Slot, old.Expires
			if renew || next.IP != old.IP || !old.Expires.After(time.Now().Add(time.Hour)) {
				if !next.Private && next.IP != old.IP {
					if writeIPHost(previous+panelConfig(next.IP, true)) != nil {
						return ipConfigFailure
					}
					changed = true
					if reloadWeb(ctx) != nil {
						return ipConfigFailure
					}
				}
				next.Slot = !old.Slot
				if e := next.certificate(ctx, renew); e != nil {
					return e
				}
			}
		}
		if writeIPHost(next.config()) != nil {
			return ipConfigFailure
		}
		changed = true
		if reloadWeb(ctx) != nil {
			return ipConfigFailure
		}
		if next.IP != "" && !next.listening(ctx) {
			return ipConfigFailure
		}
		if old.Port != 0 && old.Port != next.Port && !panelPortClosed(ctx, old.Port) {
			return ipConfigFailure
		}
		if !renew || next.Backend == "iptables" {
			undo, err := changePanelFirewall(ctx, old, next)
			if err != nil {
				return ipPolicyFailure
			}
			defer func() {
				if !committed {
					rollback(undo)
				}
			}()
		}
		if next.IP == "" {
			e = os.Remove(panelIPFile)
		} else {
			b, _ := json.Marshal(next)
			e = replaceFile(panelIPFile, string(b), 0600)
		}
		if e != nil {
			return ipConfigFailure
		}
		committed = true
		if old.IP != "" && (next.IP == "" || old.Slot != next.Slot) {
			_ = os.Remove(old.prefix() + ".key")
			_ = os.Remove(old.prefix() + ".crt")
		}
		return nil
	})
	if err != nil {
		switch err {
		case ipPolicyFailure, ipConfigFailure, ipTLSFailure, errRelayBusy:
			out = err.Error()
		default:
			out = "Panel access is busy or unavailable. Retry after other host operations finish."
		}
	}
	return response{Failed: err != nil, Output: out}
}

// nginx reload returns before old workers stop accepting connections.
// Retain the firewall rule and reservation until the old listener is gone.
func panelPortClosed(ctx context.Context, port int) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		sockets, e := runtimeSockets(port)
		if e != nil {
			return false
		}
		if len(sockets) == 0 {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

// Old and new Nginx workers overlap during reload. Require a stable
// response across independent connections before accepting a change.
func stablePanelResponse(ctx context.Context, probe func(context.Context) bool) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	consecutive := 0
	for ctx.Err() == nil {
		if probe(ctx) {
			consecutive++
			if consecutive == 3 {
				return true
			}
		} else {
			consecutive = 0
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

func (s PanelIPStatus) listening(ctx context.Context) bool {
	client := http.Client{
		Transport:     &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{ServerName: s.IP, MinVersion: tls.VersionTLS12}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       2 * time.Second,
	}
	port := strconv.Itoa(s.Port)
	return stablePanelResponse(ctx, func(ctx context.Context) bool {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://127.0.0.1:"+port+"/.well-known/deploycp-ready", nil)
		if err != nil {
			return false
		}
		req.Host = net.JoinHostPort(s.IP, port)
		res, e := client.Do(req)
		if e == nil {
			res.Body.Close()
			if res.TLS.PeerCertificates[0].NotAfter.Equal(s.Expires) && res.Header.Get("X-DeployCP-Ready") == s.probeID()+"-"+strconv.Itoa(res.StatusCode) {
				switch res.StatusCode {
				case 200, 301, 302, 303, 307, 308, 401, 403:
					return true
				}
			}
		}
		return false
	})
}

// EnableInitialPanelIP is only called by the root installer.
func EnableInitialPanelIP(a PanelAccess) error {
	if os.Geteuid() != 0 || a.validate("panel-ip-enable") != nil || a.Port != DefaultPanelPort {
		return denied
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if r := a.apply(ctx, "panel-ip-init"); r.Failed {
		return errors.New(r.Output)
	}
	return nil
}

func DisablePanelIP() error {
	if os.Geteuid() != 0 {
		return denied
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if r := (PanelAccess{}).apply(ctx, "panel-ip-disable"); r.Failed {
		return errors.New(r.Output)
	}
	return nil
}
