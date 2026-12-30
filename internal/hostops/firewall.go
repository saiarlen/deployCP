package hostops

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	linuxscripts "deploycp/scripts/linux"
)

type FirewallRule struct{ Protocol, Port, Source, Action string }

func (r FirewallRule) validate(op string) error {
	if (op == "ufw-status" || op == "ssh-protect" || op == "ssh-ports") && r == (FirewallRule{}) {
		return nil
	}
	if op != "ufw-add" && op != "ufw-delete" && op != "ufw-repair" && op != "ufw-adopt" {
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
	if prefix, err := netip.ParsePrefix(r.Source); err == nil && prefix.Addr().Is4() && prefix.Bits() > 0 && prefix.Bits() < 32 && prefix.Masked() == prefix {
		return nil
	}
	return denied
}

// Report is the read-only host listing. Managed includes only exact rules
// that match both UFW's saved command and the worker's private record.
type FirewallStatus struct {
	Report   string
	Managed  []FirewallRule
	Entries  []FirewallEntry
	SSHPorts []string
}

func (r FirewallRule) record() string {
	return strings.Join([]string{r.Action, "from", r.Source, "to", "any", "port", r.Port, "proto", r.Protocol}, " ")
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
		if err != nil || len(out) >= maxOutput {
			return response{Failed: true}
		}
		added, err := firewallRun(ctx, ufw, "show", "added")
		if err != nil || len(added) >= maxOutput {
			return response{Failed: true}
		}
		status := firewallInventory(out, added, protectedSSHPorts(ctx))
		data, err := json.Marshal(status)
		if err != nil || len(data) >= maxOutput {
			return response{Failed: true}
		}
		return response{Output: string(data)}
	}
	return r.change(ctx, op, nil)
}

// Recheck the live socket and sshd configuration inside the registry lock.
// Failure to discover either is a refusal, including for deletes.
func (r FirewallRule) protect(ctx context.Context, ports []string, opening bool) error {
	if len(ports) == 0 {
		return errors.New("Could not verify SSH ports. No firewall changes were made")
	}
	if slices.Contains(ports, r.Port) {
		return errors.New("This port is protected for SSH")
	}
	n, _ := strconv.Atoi(r.Port)
	if r.Protocol == "tcp" && panelIPReserved(n) {
		return errors.New("This port is reserved for panel HTTPS")
	}
	if r.Protocol == "tcp" && relayReserved(n) {
		return errors.New("This port is reserved by a Docker relay")
	}
	flag := "-lntp"
	if r.Protocol == "udp" {
		flag = "-lnup"
	}
	out, err := firewallRun(ctx, "/usr/bin/ss", "-H", flag, "sport = :"+r.Port)
	if err != nil || len(out) >= maxOutput {
		return errors.New("Could not verify the port's listeners")
	}
	if strings.Contains(out, "sshd") || strings.Contains(out, "systemd") {
		return errors.New("This listener is protected by SSH or systemd")
	}
	if opening && strings.TrimSpace(out) != "" {
		return errors.New("This " + strings.ToUpper(r.Protocol) + " port already has a listener. Stop it before granting new access")
	}
	return nil
}

func (r FirewallRule) write(ctx context.Context, key string, remove bool) bool {
	args := strings.Fields(r.record())
	if remove {
		args = append([]string{"--force", "delete"}, args...)
	} else {
		marker := ""
		if key != "" {
			marker = "deploycp-" + key
		}
		args = append(args, "comment", marker)
	}
	_, err := firewallRun(ctx, ufwPath, args...)
	return err == nil
}

func (r FirewallRule) change(ctx context.Context, op string, previous *FirewallRule) response {
	msg := "Firewall registry unavailable or busy. Refresh and try again"
	err := withRegistry(func() error {
		if e := r.changeLocked(ctx, op, previous); e != nil {
			msg = e.Error()
			return denied
		}
		return nil
	})
	if err != nil {
		return response{Failed: true, Output: msg}
	}
	return response{}
}

func (r FirewallRule) changeLocked(ctx context.Context, op string, previous *FirewallRule) error {
	added, err := relayFirewall(ctx, false)
	if err != nil {
		return errors.New("Could not read the saved UFW rules")
	}
	unverified := errors.New("The firewall rule changed or its ownership could not be verified. Refresh and check UFW")
	var oldKey, skip string
	key := r.key()
	deleting, repair, adopting := op == "ufw-delete", op == "ufw-repair", op == "ufw-adopt"
	if deleting {
		previous = &r
	}
	if previous != nil {
		oldKey = previous.ownedKey()
		if oldKey == "" || !previous.unique(added, oldKey) {
			return unverified
		}
		skip = previous.command(oldKey)
	}
	if repair {
		key = r.ownedKey()
		if key == "" {
			return unverified
		}
		if r.unique(added, key) {
			return nil
		}
	}
	if adopting {
		if !r.unique(added, "") || r.ownedKey() != "" {
			return unverified
		}
		skip = r.command("")
	}
	ports := sshPortList(protectedSSHPorts(ctx))
	if previous != nil {
		if err := previous.protect(ctx, ports, false); err != nil {
			return err
		}
	}
	same := previous != nil && previous.Protocol == r.Protocol && previous.Port == r.Port && previous.Source == r.Source
	if !deleting {
		if err := r.protect(ctx, ports, r.Action == "allow" && !adopting); err != nil {
			return err
		}
		if strings.Contains(added, "'deploycp-"+key+"'") || r.conflict(added, skip) {
			return errors.New("An existing UFW rule covers this port, protocol and source. Check for duplicate or overlapping networks")
		}
		if !repair {
			if _, e := os.Lstat(ruleFile(key)); !os.IsNotExist(e) {
				return unverified
			}
		}
		if !repair && publish(ruleFile(key), r.record(), 0600, 0) != nil {
			return unverified
		}
	}

	// Install and verify the new entry first. UFW changes the action of an
	// identical selector in place, so deleting the previous selector would
	// also remove the replacement.
	ok := true
	if !deleting {
		ok = r.write(ctx, key, false)
		current, e := relayFirewall(ctx, false)
		ok = ok && e == nil && r.unique(current, key)
		if previous != nil && !same {
			ok = ok && previous.unique(current, oldKey)
		}
	}
	if ok && previous != nil && (deleting || !same) {
		ok = previous.write(ctx, oldKey, true)
	}
	if ok && previous != nil {
		current, e := relayFirewall(ctx, false)
		ok = e == nil && !strings.Contains(current, "'deploycp-"+oldKey+"'") &&
			previous.commandCount(current) == 0 &&
			(deleting || r.unique(current, key))
		if ok {
			ok = os.Remove(ruleFile(oldKey)) == nil
		}
	}
	if ok {
		return nil
	}

	// Only undo an exact command we wrote. Never delete an operator's rule
	// or replace a concurrent edit. Verify the original state before reporting.
	undo, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	failed := errors.New("Could not verify firewall recovery. Check UFW and the saved rule before retrying")
	current, e := relayFirewall(undo, false)
	if e != nil {
		return failed
	}
	if !deleting && r.unique(current, key) {
		switch {
		case adopting:
			r.write(undo, "", false)
		case same:
			previous.write(undo, oldKey, false)
		default:
			r.write(undo, key, true)
		}
	}
	current, e = relayFirewall(undo, false)
	if e != nil || !deleting && strings.Contains(current, "'deploycp-"+key+"'") {
		return failed
	}
	if previous != nil && !previous.unique(current, oldKey) {
		if previous.conflict(current, "") {
			return failed
		}
		previous.write(undo, oldKey, false)
		current, e = relayFirewall(undo, false)
		if e != nil || !previous.unique(current, oldKey) {
			return failed
		}
	}
	if (adopting && !r.unique(current, "")) || (!adopting && !deleting && r.commandCount(current) != 0) {
		return failed
	}
	if !deleting && !repair && removeKnown(ruleFile(key)) != nil {
		return failed
	}
	return errors.New("UFW could not apply the change. The original rule state was preserved")
}
