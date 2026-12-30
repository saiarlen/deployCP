package hostops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const firewallCmd = "/usr/bin/firewall-cmd"
const iptablesCmd = "/usr/sbin/iptables"

func panelFirewallBackend(ctx context.Context) string {
	if _, e := os.Stat(ufwPath); e == nil {
		if _, e = relayFirewall(ctx, true); e == nil {
			return "ufw"
		}
	}
	if _, e := firewallRun(ctx, firewallCmd, "--state"); e == nil {
		return "firewalld"
	}
	for _, path := range []string{ufwPath, firewallCmd} {
		if _, e := os.Stat(path); !os.IsNotExist(e) {
			return ""
		}
	}
	if _, e := firewallRun(ctx, iptablesCmd, "-S", "INPUT"); e == nil {
		return "iptables"
	}
	return ""
}

// Pin the original zone. A later change of the default must not
// redirect a delete to another interface's administrator rules.
var validPanelZone = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,63}$`)

type panelRule struct {
	zone               string
	backend, port, src string
	permanent          bool
}

func (s PanelIPStatus) rules() []panelRule {
	var out []panelRule
	for _, src := range s.Sources {
		r := panelRule{backend: s.Backend, port: strconv.Itoa(s.Port), src: src, zone: s.Zone}
		out = append(out, r)
		if s.Backend == "firewalld" {
			r.permanent = true
			out = append(out, r)
		}
	}
	return out
}

func (r panelRule) ufw() string {
	if r.src == "any" {
		return "allow " + r.port + "/tcp"
	}
	return (FirewallRule{Port: r.port, Protocol: "tcp", Source: r.src, Action: "allow"}).record()
}
func (r panelRule) marker() string { return "deploycp-panel-ip-" + r.port }
func (r panelRule) firewalldArgs(action string) []string {
	source := ""
	if r.src != "any" {
		source = fmt.Sprintf(` source address="%s"`, r.src)
	}
	rule := fmt.Sprintf(`rule family="ipv4" priority="8103"%s port port="%s" protocol="tcp" accept`, source, r.port)
	args := []string{"--" + action + "-rich-rule=" + rule}
	if r.permanent {
		args = append(args, "--permanent")
	}
	if r.zone != "" {
		args = append(args, "--zone="+r.zone)
	}
	return args
}
func (r panelRule) iptablesArgs(action string) []string {
	args := []string{"-w", "3", action, "INPUT", "-p", "tcp", "--dport", r.port}
	if r.src != "any" {
		args = append(args, "-s", r.src)
	}
	return append(args, "-m", "comment", "--comment", r.marker(), "-j", "ACCEPT")
}

func (r panelRule) present(ctx context.Context) (bool, error) {
	switch r.backend {
	case "ufw":
		added, e := relayFirewall(ctx, false)
		if e != nil {
			return false, e
		}
		body := "ufw " + r.ufw()
		seen := false
		for line := range strings.Lines(added) {
			line = strings.TrimSpace(line)
			cmd, _, _ := strings.Cut(line, " comment ")
			if cmd != body {
				continue
			}
			if seen || line != body+" comment '"+r.marker()+"'" {
				return false, ipPolicyFailure
			}
			seen = true
		}
		return seen, nil
	case "firewalld":
		out, e := firewallRun(ctx, firewallCmd, r.firewalldArgs("query")...)
		if e == nil {
			return true, nil
		}
		if strings.TrimSpace(out) == "no" {
			return false, nil
		}
		return false, e
	default:
		_, e := firewallRun(ctx, iptablesCmd, r.iptablesArgs("-C")...)
		if e == nil {
			return true, nil
		}
		var exit *exec.ExitError
		if errors.As(e, &exit) && exit.ExitCode() == 1 {
			return false, nil
		}
		return false, e
	}
}

func (r panelRule) change(ctx context.Context, add bool) error {
	var e error
	switch r.backend {
	case "ufw":
		args := strings.Fields(r.ufw())
		// UFW serializes both forms as "allow PORT/tcp", but the short
		// command would also create or delete an IPv6 rule.
		if r.src == "any" {
			args = []string{"allow", "from", "0.0.0.0/0", "to", "any", "port", r.port, "proto", "tcp"}
		}
		if add {
			args = append(args, "comment", r.marker())
		} else {
			args = append([]string{"--force", "delete"}, args...)
		}
		_, e = firewallRun(ctx, ufwPath, args...)
	case "firewalld":
		action := "add"
		if !add {
			action = "remove"
		}
		_, e = firewallRun(ctx, firewallCmd, r.firewalldArgs(action)...)
	case "iptables":
		action := "-I"
		if !add {
			action = "-D"
		}
		_, e = firewallRun(ctx, iptablesCmd, r.iptablesArgs(action)...)
	default:
		return denied
	}
	return e
}

// Verify ownership before changing a rule. Reverse only this transaction's
// changes, including a partial runtime/permanent firewalld update.
func changePanelFirewall(ctx context.Context, old, next PanelIPStatus) (func(context.Context), error) {
	before, after := old.rules(), next.rules()
	var actions []func(context.Context)
	undo := func(c context.Context) {
		for i := len(actions) - 1; i >= 0; i-- {
			actions[i](c)
		}
	}
	apply := func(r panelRule, add bool) error {
		found, e := r.present(ctx)
		if e != nil || found == add {
			return ipPolicyFailure
		}
		if e = r.change(ctx, add); e != nil {
			return e
		}
		actions = append(actions, func(c context.Context) { _ = r.change(c, !add) })
		if found, e = r.present(ctx); e != nil || found != add {
			return ipPolicyFailure
		}
		return nil
	}
	for _, r := range after {
		if slices.Contains(before, r) {
			if present, err := r.present(ctx); err == nil && present {
				continue
			}
		}
		if apply(r, true) != nil {
			rollback(undo)
			return nil, ipPolicyFailure
		}
	}
	for _, r := range before {
		if slices.Contains(after, r) {
			continue
		}
		// An already absent rule needs no deletion. Refuse ambiguous ownership.
		if ok, e := r.present(ctx); e == nil && !ok {
			continue
		}
		if apply(r, false) != nil {
			rollback(undo)
			return nil, ipPolicyFailure
		}
	}
	return undo, nil
}

// Refuse conflicting administrator rules before requesting a certificate
// or publishing a new endpoint. Only the previous exact UFW rules may overlap.
func checkPanelUFW(ctx context.Context, old, next PanelIPStatus) error {
	added, e := relayFirewall(ctx, true)
	if e != nil {
		return ipPolicyFailure
	}
	prior := map[string]bool{}
	for _, r := range old.rules() {
		prior["ufw "+r.ufw()+" comment '"+r.marker()+"'"] = true
	}
	for line := range strings.Lines(added) {
		line = strings.TrimSpace(line)
		if !mentionsTCPPort(line, next.Port) {
			continue
		}
		if !prior[line] {
			return ipPolicyFailure
		}
		delete(prior, line)
	}
	return nil
}
