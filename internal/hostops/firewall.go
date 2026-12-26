package hostops

import (
	"context"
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

func firewallRun(ctx context.Context, bin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C"}
	var out limited
	cmd.Stdout = &out
	err := cmd.Run()
	return out.buf.String(), err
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
		return response{Failed: err != nil, Output: out}
	}
	err := withRegistry(func() error {
		added, err := firewallRun(ctx, ufw, "show", "added")
		if err != nil || len(added) >= maxOutput {
			return denied
		}
		file := recordsDir + "/ufw-" + r.Protocol + "-" + r.Port
		marker := "deploycp-" + r.Protocol + "-" + r.Port
		args := []string{r.Action, "from", r.Source, "to", "any", "port", r.Port, "proto", r.Protocol}
		record := strings.Join(args, " ")
		if op == "ufw-repair" {
			if !matchesConfig(file, record, false) {
				return denied
			}
			if strings.Contains(added, marker) {
				// UFW reports normalized commands with a quoted comment.
				expected := "ufw " + record + " comment '" + marker + "'"
				if strings.Count(added, marker) != 1 || !strings.Contains("\n"+added+"\n", "\n"+expected+"\n") {
					return denied
				}
				return nil
			}
			if strings.Contains(added, r.Port) {
				return denied
			}
		}
		// Never change a configured SSH port or any active TCP listener.
		ssh, err := firewallRun(ctx, "/usr/sbin/sshd", "-T")
		if err != nil || !strings.Contains(ssh, "port ") || strings.Contains("\n"+ssh, "\nport "+r.Port+"\n") {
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
		recorded, recordErr := os.ReadFile(file)
		if op == "ufw-delete" {
			if recordErr != nil || string(recorded) != record || strings.Count(added, marker) != 1 {
				return denied
			}
			if _, err = firewallRun(ctx, ufw, append([]string{"--force", "delete"}, args...)...); err != nil {
				return err
			}
			return os.Remove(file)
		}
		// Refuse to adopt or change an existing rule, including operator rules.
		if !os.IsNotExist(recordErr) || strings.Contains(added, r.Port) {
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
