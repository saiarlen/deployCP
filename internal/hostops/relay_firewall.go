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
	ssh, err := firewallRun(ctx, "/usr/sbin/sshd", "-T")
	return err == nil && len(ssh) < maxOutput && sshPortFree(ssh, port)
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
	body, _, _ := strings.Cut(line, " comment ")
	if strings.Contains(body, " proto udp") {
		return false
	}
	fields := strings.Fields(body)
	for i, s := range fields {
		if i == 0 || strings.HasSuffix(s, "/udp") {
			continue
		}
		if fields[i-1] != "port" && !strings.HasSuffix(s, "/tcp") && i != len(fields)-1 {
			continue
		}
		for _, part := range strings.Split(strings.TrimSuffix(s, "/tcp"), ",") {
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

func checkRelayReservations(ctx context.Context, port int) error {
	p := strconv.Itoa(port)
	if !safeSSHPort(ctx, p) || !recordsAllow(func(s siteRecord) bool { return s.Port != port }) {
		return errRelayBusy
	}
	// A stopped, managed Redis instance still owns its loopback port.
	files, e := filepath.Glob(recordsDir + "/deploycp-redis-*.conf")
	if e != nil {
		return errRelayBusy
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil || strings.Contains(string(data), "\nport "+p+"\n") {
			return errRelayBusy
		}
	}
	if _, e := os.Lstat((FirewallRule{Protocol: "tcp", Port: p}).file()); !os.IsNotExist(e) {
		return errRelayConflict
	}
	return nil
}

func checkRelayPort(ctx context.Context, port int) error {
	if err := checkRelayReservations(ctx, port); err != nil {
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
