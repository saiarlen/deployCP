package hostops

import (
	"slices"
	"strings"
	"testing"
)

func TestFirewallConflicts(t *testing.T) {
	r := FirewallRule{Action: "allow", Protocol: "tcp", Port: "3306", Source: "192.0.2.0/24"}
	for line, want := range map[string]bool{
		"ufw allow 13306/tcp":                                    false,
		"ufw allow 3306/udp":                                     false,
		"ufw deny 3306":                                          true,
		"ufw allow 3300:3400/tcp":                                true,
		"ufw deny 22,443,3306/tcp":                               true,
		"ufw allow 8080/tcp comment '3306'":                      false,
		"ufw allow from 192.0.2.1":                               true,
		"ufw allow from 198.51.100.1":                            false,
		"ufw deny from 192.0.2.1 to any port 3306 proto udp":     false,
		"ufw deny from 192.0.2.1 to any port 3306 proto tcp":     true,
		"ufw allow from 192.0.0.0/16 to any port 3306 proto tcp": true,
		"ufw allow from 192.0.3.0/24 to any port 3306 proto tcp": false,
		"ufw allow from 192.0.3.2 to any port 3306 proto tcp comment 'deploycp-relay-1-3306-1'": true,
	} {
		if r.conflict(line, "") != want {
			t.Errorf("wrong conflict for %s", line)
		}
	}
	second := r
	second.Source = "198.51.100.1"
	if second.key() == r.key() || strings.Contains(r.key(), "/") || r.conflict(r.command(r.key()), r.command(r.key())) {
		t.Fatal("unsafe source identity or stale edit")
	}
}
func TestFirewallReviewAndSSH(t *testing.T) {
	cfg := combineSSHPorts("port 22\nlistenaddress [::]:7723", "7722,7724")
	r := FirewallRule{Action: "allow", Protocol: "tcp", Port: "18080", Source: "192.0.2.1"}
	inventory := firewallInventory("", strings.Join([]string{"ufw allow 7722/tcp", "ufw allow 2024/tcp", "ufw allow 443/tcp", r.command(""), "ufw deny 9900/tcp"}, "\n"), cfg)
	if !slices.Equal(inventory.SSHPorts, []string{"22", "7723", "7722", "7724"}) || len(inventory.Entries) != 5 {
		t.Fatal(inventory)
	}
	for i, label := range []string{"SSH", "Panel", "System", "External", "External"} {
		e := inventory.Entries[i]
		if e.Label != label || e.Adoptable != (i == 3) {
			t.Fatal(e)
		}
	}
	for _, line := range []string{r.command("") + " comment 'owner'", r.command("") + "\n" + r.command(""), strings.Replace(r.command(""), "18080", "7722", 1), strings.Replace(r.command(""), "18080", "7723", 1), r.command("") + "\nufw allow 18080/tcp"} {
		for _, e := range firewallInventory("", line, cfg).Entries {
			if e.Adoptable {
				t.Fatal("unsafe adoption", line)
			}
		}
	}
	if firewallInventory("", r.command(""), "").Entries[0].Adoptable || r.protect(t.Context(), nil, false) == nil {
		t.Fatal("missing SSH detection was accepted")
	}
	for _, port := range inventory.SSHPorts {
		r.Port = port
		if err := r.protect(t.Context(), inventory.SSHPorts, false); err == nil || !strings.Contains(err.Error(), "SSH") {
			t.Fatal("protected", port, err)
		}
	}
}
func TestFirewallReplaceProtocol(t *testing.T) {
	old := FirewallRule{Action: "allow", Protocol: "tcp", Port: "18443", Source: "192.0.2.1"}
	next := old
	next.Action = "deny"
	valid := Request{Operation: "ufw-replace", Firewall: &next, PreviousFirewall: &old}
	if valid.Check() != nil || (Request{Operation: "ufw-adopt", Firewall: &old}).Check() != nil {
		t.Fatal("valid operation rejected")
	}
	for _, bad := range []Request{
		{Operation: "ufw-replace", Firewall: &next},
		{Operation: "ufw-replace", PreviousFirewall: &old},
		{Operation: "ufw-replace", Firewall: &old, PreviousFirewall: &old},
		{Operation: "ufw-add", Firewall: &next, PreviousFirewall: &old},
		{Operation: "ufw-replace", Firewall: &next, PreviousFirewall: &old, Unit: "nginx"},
	} {
		if bad.Check() == nil {
			t.Fatal("unexpected request accepted", bad)
		}
	}
	old.Port = "2024"
	if valid.Check() == nil {
		t.Fatal("protected previous port")
	}
}
