package hostops

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/netip"
	"os"
	"os/user"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"deploycp/internal/webpolicy"
)

type WebRules struct {
	AllowOnly         bool `json:",omitempty"`
	IPs, Bots, Exempt []string
	AuthFile          string
	Cloudflare        bool
}

type RuleChange struct {
	Access   *webpolicy.IPAccess `json:",omitempty"`
	Revision string              `json:",omitempty"`
	SiteRef
	Value, Hash string
	Enabled     bool
	Exempt      []string
}

var botName = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_. /+-]{0,95}$")
var authName = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,63}$")
var authHash = regexp.MustCompile(`^\$2[aby]\$10\$[./A-Za-z0-9]{53}$`)

const authRoot = "/etc/nginx/deploycp-auth"

func validAddress(value string) bool {
	if ip, e := netip.ParseAddr(value); e == nil {
		return ip.Zone() == "" && !ip.Is4In6() && ip.String() == value
	}
	p, e := netip.ParsePrefix(value)
	return e == nil && !p.Addr().Is4In6() && p.Masked().String() == value
}

func (a RuleChange) validate(op string) error {
	if !a.valid() {
		return denied
	}
	if op == "web-ip-access" {
		if a.Access == nil || !a.Access.Valid() || len(a.Revision) != 64 || a.Hash != "" || a.Value != "" || a.Enabled || len(a.Exempt) != 0 {
			return denied
		}
		return nil
	}
	if a.Access != nil || a.Revision != "" {
		return denied
	}
	if op == "web-auth" && a.Enabled {
		if !authName.MatchString(a.Value) || !authHash.MatchString(a.Hash) || len(a.Exempt) > 64 {
			return denied
		}
		for _, ip := range a.Exempt {
			if !validAddress(ip) {
				return denied
			}
		}
		return nil
	}
	if a.Hash != "" || len(a.Exempt) > 0 {
		return denied
	}
	switch op {
	case "web-ip-add", "web-ip-delete":
		if !a.Enabled && validAddress(a.Value) {
			return nil
		}
	case "web-bot-add", "web-bot-delete":
		if !a.Enabled && botName.MatchString(a.Value) {
			return nil
		}
	case "web-cloudflare", "web-auth":
		if a.Value == "" {
			return nil
		}
	}
	return denied
}

func (a RuleChange) apply(ctx context.Context, op string) response {
	err := withRegistry(func() error {
		s, err := a.SiteRef.load()
		if err != nil {
			return err
		}
		if s.Cache != nil {
			return denied
		}
		next := s
		switch op {
		case "web-ip-access":
			current := webpolicy.IPAccess{AllowOnly: s.Rules.AllowOnly, IPs: s.Rules.IPs}
			if current.Revision() != a.Revision {
				return denied
			}
			next.Rules.IPs = a.Access.IPs
			next.Rules.AllowOnly = a.Access.AllowOnly
		case "web-cloudflare":
			next.Rules.Cloudflare = a.Enabled
		case "web-auth":
			next.Rules.Exempt = a.Exempt
			next.Rules.AuthFile = ""
			if a.Enabled {
				if trustedParent(authRoot) != nil {
					return denied
				}
				if e := os.Mkdir(authRoot, 0755); e != nil && !os.IsExist(e) {
					return e
				}
				if rootDir(authRoot) != nil {
					return denied
				}
				grp, e := user.LookupGroup(webAccount())
				if e != nil {
					return e
				}
				gid, e := strconv.Atoi(grp.Gid)
				if e != nil || gid <= 0 {
					return denied
				}
				path := authRoot + "/" + s.name() + "-" + rand.Text()
				if e = publish(path, a.Value+":"+a.Hash+"\n", 0640, gid); e != nil {
					return e
				}
				next.Rules.AuthFile = path
			}
		default:
			list := &next.Rules.IPs
			if strings.HasPrefix(op, "web-bot-") {
				list = &next.Rules.Bots
			} else if s.Rules.AllowOnly {
				// Older block-only forms must never mutate an allowlist.
				return denied
			}
			i := slices.Index(*list, a.Value)
			if strings.HasSuffix(op, "-add") {
				if i >= 0 || len(*list) >= 128 {
					return denied
				}
				*list = append(slices.Clone(*list), a.Value)
			} else {
				if i < 0 {
					return denied
				}
				*list = slices.Delete(slices.Clone(*list), i, i+1)
			}
		}
		err = s.change(ctx, next)
		if op == "web-auth" {
			discard := s.Rules.AuthFile
			if err != nil {
				discard = next.Rules.AuthFile
			}
			if discard != "" {
				_ = os.Remove(discard)
			}
		}
		return err
	})
	return response{Failed: err != nil}
}

// Keep explicit IP blocks independent of Basic Auth's allow list. Bot rules
// are literal strings. No controller-provided Nginx fragments are accepted.
func (s siteRecord) securityConfig() (string, string) {
	var before, rules strings.Builder
	if s.Rules.Cloudflare {
		for _, ip := range webpolicy.CloudflareIPs() {
			fmt.Fprintf(&rules, "set_real_ip_from %s;\n ", ip)
		}
		rules.WriteString("real_ip_header CF-Connecting-IP;\n real_ip_recursive on;\n ")
	}
	if s.Rules.AllowOnly {
		// Check before redirects, maintenance, auth exemptions and app routing.
		// Only the static ACME token location remains available to other clients.
		fmt.Fprintf(&before, "geo $dcp_private_%d { default 1;\n", s.ID)
		for _, ip := range s.Rules.IPs {
			fmt.Fprintf(&before, " %s 0;\n", ip)
		}
		fmt.Fprintf(&before, "}\nmap $uri $dcp_block_%d { default $dcp_private_%d; ~^/[.]well-known/acme-challenge/[A-Za-z0-9_-]+$ 0; }\n", s.ID, s.ID)
		fmt.Fprintf(&rules, "if ($dcp_block_%d) { return 403; }\n ", s.ID)
	} else if len(s.Rules.IPs) > 0 {
		fmt.Fprintf(&before, "geo $dcp_block_%d { default 0;\n", s.ID)
		for _, ip := range s.Rules.IPs {
			fmt.Fprintf(&before, " %s 1;\n", ip)
		}
		before.WriteString("}\n")
		fmt.Fprintf(&rules, "if ($dcp_block_%d) { return 403; }\n ", s.ID)
	}
	for _, bot := range s.Rules.Bots {
		fmt.Fprintf(&rules, "if ($http_user_agent ~* \"%s\") { return 403; }\n ", regexp.QuoteMeta(bot))
	}
	if s.Rules.AuthFile != "" {
		if len(s.Rules.Exempt) > 0 {
			rules.WriteString("satisfy any;\n ")
			for _, ip := range s.Rules.Exempt {
				fmt.Fprintf(&rules, "allow %s;\n ", ip)
			}
			rules.WriteString("deny all;\n ")
		}
		fmt.Fprintf(&rules, "auth_basic \"Restricted\";\n auth_basic_user_file %s;\n ", s.Rules.AuthFile)
	}
	return before.String(), rules.String()
}
