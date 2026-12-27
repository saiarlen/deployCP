package hostops

import (
	"context"
	"encoding/json"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"

	linuxscripts "deploycp/scripts/linux"
)

type FirewallRule struct{ Protocol, Port, Source, Action string }

func (r FirewallRule) validate(op string) error {
	if (op == "ufw-status" || op == "ssh-protect" || op == "ssh-ports") && r == (FirewallRule{}) {
		return nil
	}
	if op != "ufw-add" && op != "ufw-delete" && op != "ufw-repair" {
		return denied
	}
	if (r.Protocol != "tcp" && r.Protocol != "udp") || (r.Action != "allow" && r.Action != "deny") {
		return denied
	}
	port, e := strconv.ParseUint(r.Port, 10, 16)
	if e != nil || port < 1024 || port == 2024 || strconv.FormatUint(port, 10) != r.Port {
		return denied
	}
	if addr, err := netip.ParseAddr(r.Source); err == nil && addr.Is4() {
		return nil
	}
	if prefix, err := netip.ParsePrefix(r.Source); err == nil && prefix.Addr().Is4() && prefix.Bits() > 0 && prefix.Masked() == prefix {
		return nil
	}
	return denied
}

// Report is the read-only host listing. Managed includes only exact rules
// that match both UFW's saved command and the worker's private record.
type FirewallStatus struct {
	Report  string
	Managed []FirewallRule
}

func (r FirewallRule) record() string {
	return strings.Join([]string{r.Action, "from", r.Source, "to", "any", "port", r.Port, "proto", r.Protocol}, " ")
}

func (r FirewallRule) marker() string { return "deploycp-" + r.Protocol + "-" + r.Port }
func (r FirewallRule) file() string   { return recordsDir + "/ufw-" + r.Protocol + "-" + r.Port }

func (r FirewallRule) savedCommand() string {
	return "ufw " + r.record() + " comment '" + r.marker() + "'"
}

func managedFirewallRules(added string, owns func(FirewallRule) bool) []FirewallRule {
	var rules []FirewallRule
	for line := range strings.Lines(added) {
		fields := strings.Fields(line)
		if len(fields) != 12 || fields[0] != "ufw" || fields[10] != "comment" {
			continue
		}
		r := FirewallRule{Action: fields[1], Source: fields[3], Port: fields[7], Protocol: fields[9]}
		if r.validate("ufw-add") == nil && strings.TrimSuffix(line, "\n") == r.savedCommand() &&
			strings.Count(added, "'"+r.marker()+"'") == 1 && owns(r) {
			rules = append(rules, r)
		}
	}
	return rules
}

func firewallRun(ctx context.Context, bin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C"}
	var out limited
	cmd.Stdout = &out
	err := cmd.Run()
	return out.buf.String(), err
}

// Preserve the conservative legacy rule check, but a relay marker or a
// longer relay port (e.g. 13306) must not claim an unrelated port (3306).
func firewallPortMentioned(added, port string) bool {
	n, _ := strconv.Atoi(port)
	for line := range strings.Lines(added) {
		if strings.Contains(line, " comment 'deploycp-relay-") {
			if mentionsTCPPort(line, n) {
				return true
			}
		} else if strings.Contains(line, port) {
			return true
		}
	}
	return false
}

func (r FirewallRule) apply(ctx context.Context, op string) response {
	const ufw = "/usr/sbin/ufw"
	if r.validate(op) != nil {
		return response{Failed: true}
	}
	if op == "ssh-protect" || op == "ssh-ports" {
		// The read-only lookup never edits or reloads the jail.
		mode := "ports"
		if op == "ssh-protect" {
			mode = "sync"
		}
		out, err := firewallRun(ctx, "/bin/bash", "-c", linuxscripts.SSHProtection, "deploycp-ssh", mode)
		return response{Failed: err != nil, Output: strings.TrimSpace(out)}
	}
	if op == "ufw-status" {
		out, err := firewallRun(ctx, ufw, "status")
		if err != nil || len(out) >= maxOutput {
			return response{Failed: true}
		}
		added, err := firewallRun(ctx, ufw, "show", "added")
		if err != nil || len(added) >= maxOutput {
			return response{Failed: true}
		}
		status := FirewallStatus{Report: out, Managed: managedFirewallRules(added, func(rule FirewallRule) bool {
			return matchesConfig(rule.file(), rule.record(), false)
		})}
		data, err := json.Marshal(status)
		if err != nil || len(data) >= maxOutput {
			return response{Failed: true}
		}
		return response{Output: string(data)}
	}
	err := withRegistry(func() error {
		port, _ := strconv.Atoi(r.Port)
		if r.Protocol == "tcp" && relayReserved(port) {
			return denied
		}
		added, err := firewallRun(ctx, ufw, "show", "added")
		if err != nil || len(added) >= maxOutput {
			return denied
		}
		file, marker, record := r.file(), r.marker(), r.record()
		args := strings.Fields(record)
		matches := strings.Count(added, "'"+marker+"'") == 1 && strings.Contains("\n"+added+"\n", "\n"+r.savedCommand()+"\n")
		if op == "ufw-repair" {
			if !matchesConfig(file, record, false) {
				return denied
			}
			if strings.Contains(added, marker) {
				if !matches {
					return denied
				}
				return nil
			}
			if firewallPortMentioned(added, r.Port) {
				return denied
			}
		}
		// Never change a configured SSH port or any active TCP listener.
		if !safeSSHPort(ctx, r.Port) {
			return denied
		}
		active, err := firewallRun(ctx, "/usr/bin/ss", "-H", "-lnt", "sport = :"+r.Port)
		if err != nil || strings.TrimSpace(active) != "" {
			return denied
		}
		if op == "ufw-repair" {
			_, err := firewallRun(ctx, ufw, append(args, "comment", marker)...)
			return err
		}
		if op == "ufw-delete" {
			if !matches || !matchesConfig(file, record, false) {
				return denied
			}
			if _, err = firewallRun(ctx, ufw, append([]string{"--force", "delete"}, args...)...); err != nil {
				return err
			}
			return os.Remove(file)
		}
		// Refuse to adopt or change an existing rule, including operator rules.
		_, recordErr := os.Lstat(file)
		if !os.IsNotExist(recordErr) || firewallPortMentioned(added, r.Port) {
			return denied
		}
		if err = publish(file, record, 0600, 0); err != nil {
			return err
		}
		if _, err = firewallRun(ctx, ufw, append(args, "comment", marker)...); err != nil {
			_ = removeKnown(file)
			return err
		}
		return nil
	})
	return response{Failed: err != nil}
}
