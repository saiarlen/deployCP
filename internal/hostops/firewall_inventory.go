package hostops

import (
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

type FirewallEntry struct {
	FirewallRule
	Label     string
	Adoptable bool
	Relay     bool
}

func (r FirewallRule) legacyKey() string { return r.Protocol + "-" + r.Port }
func (r FirewallRule) key() string {
	return r.legacyKey() + "-" + strings.ReplaceAll(r.Source, "/", "-") + "-" + r.Action
}
func ruleFile(key string) string { return recordsDir + "/ufw-" + key }
func (r FirewallRule) command(key string) string {
	cmd := "ufw " + r.record()
	if key != "" {
		cmd += " comment 'deploycp-" + key + "'"
	}
	return cmd
}

// UFW matches deletes by rule, without a comment. Reject ambiguous commands
// even when one of them has the expected marker.
func (r FirewallRule) commandCount(added string) int {
	count := 0
	cmd := r.command("")
	for line := range strings.Lines(added) {
		body, _, _ := strings.Cut(strings.TrimSpace(line), " comment ")
		if body == cmd {
			count++
		}
	}
	return count
}

func (r FirewallRule) unique(added, key string) bool {
	return r.commandCount(added) == 1 && strings.Contains("\n"+added+"\n", "\n"+r.command(key)+"\n") &&
		(key == "" || strings.Count(added, "'deploycp-"+key+"'") == 1)
}

// v1.3.1 used one record per port. Preserve its exact ownership checks on
// upgrade, including during repair, without renaming files on page loads.
func (r FirewallRule) ownedKey() string {
	for _, key := range []string{r.key(), r.legacyKey()} {
		if matchesConfig(ruleFile(key), r.record(), false) {
			return key
		}
	}
	// Legacy registry files retain the submitted /32 even though UFW
	// prints the exact same address without it. Accept no broader prefix.
	if ip, err := netip.ParseAddr(r.Source); err == nil && ip.Is4() {
		r.Source += "/32"
		if matchesConfig(ruleFile(r.legacyKey()), r.record(), false) {
			return r.legacyKey()
		}
	}
	return ""
}

func sourcePrefix(s string) netip.Prefix {
	if addr, e := netip.ParseAddr(s); e == nil {
		return netip.PrefixFrom(addr, addr.BitLen())
	}
	p, _ := netip.ParsePrefix(s)
	return p
}

// Parse the saved command instead of reconstructing an editable rule from
// localized display columns. Unrecognized forms are for display only.
func firewallEntry(line string) FirewallEntry {
	body, comment, _ := strings.Cut(line, " comment ")
	fields := strings.Fields(body)
	var e FirewallEntry
	if len(fields) < 3 || fields[0] != "ufw" {
		return e
	}
	e.Label = "External"
	e.Action = fields[1]
	e.Source = "Anywhere"
	e.Protocol = "any"
	e.Port = strings.Join(fields[2:], " ")
	if fields[2] == "from" {
		e.Port = "Any port"
	}
	if len(fields) == 3 {
		if p, proto, ok := strings.Cut(fields[2], "/"); ok && (proto == "tcp" || proto == "udp") {
			e.Port, e.Protocol = p, proto
		}
	} else {
		for i := 2; i+1 < len(fields); i++ {
			switch fields[i] {
			case "from":
				e.Source = fields[i+1]
			case "proto":
				e.Protocol = fields[i+1]
			case "port":
				e.Port = fields[i+1]
			}
		}
	}
	e.Relay = strings.HasPrefix(comment, "'deploycp-relay-")
	if e.Relay {
		e.Label = "Docker"
	}
	if strings.HasPrefix(comment, "'deploycp-") && !e.Relay {
		e.Label = "Unverified"
	}
	e.Adoptable = e.validate("ufw-add") == nil && line == e.command("")
	return e
}

func sshPortList(config string) []string {
	if !sshPortFree(config, "0") {
		return nil
	}
	var ports []string
	for line := range strings.Lines(config) {
		f := strings.Fields(line)
		if len(f) < 2 || (f[0] != "port" && f[0] != "listenaddress") {
			continue
		}
		p := f[1]
		if f[0] == "listenaddress" {
			_, p, _ = net.SplitHostPort(p)
		}
		n, e := strconv.Atoi(p)
		if e != nil || n < 1 || n > 65535 || strconv.Itoa(n) != p {
			return nil
		}
		if !slices.Contains(ports, p) {
			ports = append(ports, p)
		}
	}
	return ports
}

func firewallInventory(report, added, config string) FirewallStatus {
	status := FirewallStatus{Report: report, SSHPorts: sshPortList(config)}
	for line := range strings.Lines(added) {
		line = strings.TrimSpace(line)
		e := firewallEntry(line)
		if e.Label == "" {
			continue
		}
		r := e.FirewallRule
		if r.validate("ufw-add") == nil {
			if key := r.ownedKey(); key != "" && line == r.command(key) && r.unique(added, key) {
				status.Managed = append(status.Managed, r)
				e.Label = "Managed"
			}
		}
		n, _ := strconv.Atoi(e.Port)
		switch {
		case slices.Contains(status.SSHPorts, e.Port) || e.Port == "22":
			e.Label = "SSH"
		case e.Port == "2024" || n > 0 && e.Protocol == "tcp" && panelIPReserved(n):
			e.Label = "Panel"
		case n > 0 && n < 1024:
			e.Label = "System"
		case e.Protocol == "tcp" && n > 0 && relayReserved(n):
			e.Label = "Docker"
		}
		e.Adoptable = e.Adoptable && e.Label == "External" && len(status.SSHPorts) > 0 && r.unique(added, "") && !r.conflict(added, line)
		status.Entries = append(status.Entries, e)
	}
	return status
}

// Only non-overlapping source networks may share a destination. Ignore
// comments and match whole ports, lists and inclusive ranges.
func (r FirewallRule) conflict(added, skip string) bool {
	n, _ := strconv.Atoi(r.Port)
	for line := range strings.Lines(added) {
		line = strings.TrimSpace(line)
		if line == skip || !strings.HasPrefix(line, "ufw ") {
			continue
		}
		if !mentionsPort(line, r.Protocol, n) {
			body, _, _ := strings.Cut(line, " comment ")
			if !strings.Contains(body, " from ") || strings.Contains(body, " port ") || strings.Contains(body, " proto ") && !strings.Contains(body, " proto "+r.Protocol) {
				continue
			}
		}
		e := firewallEntry(line)
		src := sourcePrefix(e.Source)
		if e.Relay || !src.IsValid() || src.Overlaps(sourcePrefix(r.Source)) {
			return true
		}
	}
	return false
}
