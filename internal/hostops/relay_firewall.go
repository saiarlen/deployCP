package hostops

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const ufwPath = "/usr/sbin/ufw"

var errRelayFirewall = errors.New("TCP relays require active UFW with incoming traffic denied by default")
var errRelayConflict = errors.New("this port has an existing firewall rule or a changed relay policy")
var errRelayBusy = errors.New("external port is reserved or already in use")

func safeSSHPort(ctx context.Context, port string) bool {
	return sshPortFree(protectedSSHPorts(ctx), port)
}

// Protect both configured listeners and the actual SSH master or systemd
// socket, whose port can differ from the port printed by sshd -T.
func protectedSSHPorts(ctx context.Context) string {
	config, err := firewallRun(ctx, "/usr/sbin/sshd", "-T")
	if err != nil || len(config) >= maxOutput {
		return ""
	}
	active := (FirewallRule{}).apply(ctx, "ssh-ports")
	if active.Failed {
		return ""
	}
	return combineSSHPorts(config, active.Output)
}

func combineSSHPorts(config, active string) string {
	if !sshPortFree(config, "0") {
		return ""
	}
	for _, port := range strings.Split(active, ",") {
		n, e := strconv.Atoi(port)
		if e != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
			return ""
		}
		config += "\nport " + port
	}
	return config
}

func sshPortFree(config, port string) bool {
	seen := false
	for line := range strings.Lines(config) {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "port":
			seen = true
			if fields[1] == port {
				return false
			}
		case "listenaddress":
			// ListenAddress can override Port for an individual interface.
			if _, p, err := net.SplitHostPort(fields[1]); err != nil || p == port {
				return false
			}
		}
	}
	return seen
}

func relayFirewall(ctx context.Context, requireActive bool) (string, error) {
	if requireActive {
		status, e := firewallRun(ctx, ufwPath, "status", "verbose")
		if e != nil || !strings.HasPrefix(status, "Status: active\n") || !(strings.Contains(status, "Default: deny (incoming)") || strings.Contains(status, "Default: reject (incoming)")) {
			return "", errRelayFirewall
		}
	}
	added, e := firewallRun(ctx, ufwPath, "show", "added")
	if e != nil || len(added) >= maxOutput {
		return "", errRelayFirewall
	}
	return added, nil
}

// Match destination port tokens, including UFW's short syntax and lists.
// Never adopt an operator rule by updating its comment.
func mentionsTCPPort(line string, port int) bool {
	return mentionsPort(line, "tcp", port)
}

func mentionsPort(line, protocol string, port int) bool {
	body, _, _ := strings.Cut(line, " comment ")
	other := "udp"
	if protocol == "udp" {
		other = "tcp"
	}
	if strings.Contains(body, " proto "+other) {
		return false
	}
	fields := strings.Fields(body)
	for i, s := range fields {
		if i == 0 || strings.HasSuffix(s, "/"+other) {
			continue
		}
		if fields[i-1] != "port" && !strings.HasSuffix(s, "/"+protocol) && i != len(fields)-1 {
			continue
		}
		for _, part := range strings.Split(strings.TrimSuffix(s, "/"+protocol), ",") {
			lo, hi, ranged := strings.Cut(part, ":")
			a, e := strconv.Atoi(lo)
			b, f := strconv.Atoi(hi)
			if e == nil && (a == port || ranged && f == nil && a <= port && port <= b) {
				return true
			}
		}
	}
	return false
}

func (r RelayRecord) rules() []FirewallRule {
	var rules []FirewallRule
	for _, s := range r.Sources {
		rules = append(rules, FirewallRule{Protocol: "tcp", Port: strconv.Itoa(r.Port), Source: s, Action: "allow"})
	}
	return rules
}

func (r RelayRecord) marker(i int) string {
	return fmt.Sprintf("deploycp-relay-%d-%d-%d", r.ID, r.Port, i+1)
}

// Exact marker AND command required. An incomplete set can only be
// torn down, never counted as ready or imported as ordinary panel rules.
func (r RelayRecord) ownedRules(added string, strict bool) ([]FirewallRule, error) {
	expected := map[string]FirewallRule{}
	for i, rule := range r.rules() {
		expected["ufw "+rule.record()+" comment '"+r.marker(i)+"'"] = rule
	}
	// UFW deletes by command, without the comment. Never issue an
	// ambiguous delete if a second rule has the same command.
	commands := map[string]int{}
	var owned []FirewallRule
	for line := range strings.Lines(added) {
		line = strings.TrimSuffix(line, "\n")
		body, _, _ := strings.Cut(line, " comment ")
		commands[body]++
		if rule, ok := expected[line]; ok {
			owned = append(owned, rule)
			delete(expected, line)
		} else if strings.Contains(line, fmt.Sprintf("deploycp-relay-%d-%d-", r.ID, r.Port)) || strict && mentionsTCPPort(line, r.Port) {
			return nil, errRelayConflict
		}
	}
	if strict && len(expected) > 0 {
		return nil, errRelayConflict
	}
	for _, rule := range owned {
		if commands["ufw "+rule.record()] != 1 {
			return nil, errRelayConflict
		}
	}
	return owned, nil
}

// Existing assignments still matter when the service is stopped. Only
// a grant to that exact runtime or cache may use its reservation.
func otherServiceOwnsPort(port int, runtimeOwner SiteRef, redisID uint) bool {
	if !recordsAllow(func(s siteRecord) bool { return s.Port != port || runtimeOwner.ID != 0 && s.SiteRef == runtimeOwner }) {
		return true
	}
	if port < 6380 {
		return false
	}
	files, err := filepath.Glob(recordsDir + "/deploycp-redis-*.conf")
	if err != nil {
		return true
	}
	for _, path := range files {
		if redisID != 0 && path == fmt.Sprintf("%s/deploycp-redis-%d.conf", recordsDir, redisID) {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil || strings.Contains(string(data), "\nport "+strconv.Itoa(port)+"\n") {
			return true
		}
	}
	return false
}

func managedSQLPort(port int) bool {
	var engine string
	switch port {
	case 3306:
		engine = "mariadb"
	case 5432:
		engine = "postgres"
	default:
		return false
	}
	files, err := filepath.Glob(recordsDir + "/db-" + engine + "-*")
	return err != nil || len(files) > 0
}

func checkRelayReservations(ctx context.Context, port int) error {
	p := strconv.Itoa(port)
	if !safeSSHPort(ctx, p) || otherServiceOwnsPort(port, SiteRef{}, 0) || managedSQLPort(port) {
		return errRelayBusy
	}
	base := ruleFile("tcp-" + p)
	if _, e := os.Lstat(base); !os.IsNotExist(e) {
		return errRelayConflict
	}
	if files, e := filepath.Glob(base + "-*"); e != nil || len(files) > 0 {
		return errRelayConflict
	}
	return nil
}

func checkRelayPort(ctx context.Context, port int, local bool) error {
	if panelIPReserved(port) || forwardPortReserved(port) {
		return errRelayBusy
	}
	if err := checkRelayReservations(ctx, port); local || err != nil {
		return err
	}
	added, e := relayFirewall(ctx, true)
	if e != nil {
		return e
	}
	for line := range strings.Lines(added) {
		if mentionsTCPPort(line, port) {
			return errRelayConflict
		}
	}
	return nil
}

func (r RelayRecord) policy(ctx context.Context, enable bool) error {
	if r.Local {
		return nil
	}
	if enable {
		for i, rule := range r.rules() {
			if _, e := firewallRun(ctx, ufwPath, append(strings.Fields(rule.record()), "comment", r.marker(i))...); e != nil {
				return errRelayFirewall
			}
		}
	}
	added, err := relayFirewall(ctx, enable)
	if err != nil {
		return err
	}
	owned, err := r.ownedRules(added, enable)
	if err != nil || enable {
		return err
	}
	for _, rule := range owned {
		if _, err = firewallRun(ctx, ufwPath, append([]string{"--force", "delete"}, strings.Fields(rule.record())...)...); err != nil {
			return errRelayConflict
		}
	}
	if len(owned) > 0 {
		added, err = relayFirewall(ctx, false)
		if err != nil {
			return err
		}
		remaining, e := r.ownedRules(added, false)
		if e != nil || len(remaining) > 0 {
			return errRelayConflict
		}
	}
	return nil
}
