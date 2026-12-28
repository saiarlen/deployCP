package webpolicy

import (
	"crypto/sha256"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// An empty block list is public. An empty allowlist is never a valid update.
type IPAccess struct {
	AllowOnly bool
	IPs       []string
}

func (a IPAccess) Mode() string {
	if a.AllowOnly {
		return "allow"
	}
	if len(a.IPs) > 0 {
		return "block"
	}
	return "public"
}

func (a IPAccess) Revision() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(a.Mode()+"\n"+strings.Join(a.IPs, "\n"))))
}

func ParseIPAccess(mode, raw string) (IPAccess, error) {
	var a IPAccess
	if mode == "public" && strings.TrimSpace(raw) == "" {
		return a, nil
	}
	if mode != "allow" && mode != "block" {
		return a, fmt.Errorf("choose an IP access mode")
	}
	a.AllowOnly = mode == "allow"
	if len(raw) > 8192 {
		return a, fmt.Errorf("IP list is too long")
	}
	seen := make(map[netip.Prefix]bool)
	for _, line := range strings.Split(raw, "\n") {
		value := strings.TrimSpace(line)
		if value == "" {
			continue
		}
		p, err := netip.ParsePrefix(value)
		if err != nil {
			addr, e := netip.ParseAddr(value)
			if e != nil || addr.Zone() != "" {
				return a, fmt.Errorf("enter one IPv4 or IPv6 address or CIDR network per line")
			}
			p = netip.PrefixFrom(addr, addr.BitLen())
		}
		if p.Addr().Is4In6() || p != p.Masked() || (a.AllowOnly && p.Bits() == 0) {
			return a, fmt.Errorf("use a network address with host bits cleared, no IPv4-mapped IPv6 and no /0 allow rules")
		}
		if seen[p] {
			return a, fmt.Errorf("duplicate address or network %s", p)
		}
		seen[p] = true
		if len(seen) > 128 {
			return a, fmt.Errorf("use at most 128 IP addresses or networks")
		}
		if p.IsSingleIP() {
			value = p.Addr().String()
		} else {
			value = p.String()
		}
		a.IPs = append(a.IPs, value)
	}
	if len(a.IPs) == 0 {
		return a, fmt.Errorf("add at least one address or choose Public")
	}
	return a, nil
}

// The privileged helper accepts only the canonical form, never raw directives.
func (a IPAccess) Valid() bool {
	if len(a.IPs) > 128 {
		return false
	}
	parsed, err := ParseIPAccess(a.Mode(), strings.Join(a.IPs, "\n"))
	return err == nil && slices.Equal(a.IPs, parsed.IPs)
}
