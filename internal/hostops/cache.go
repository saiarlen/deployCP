package hostops

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

const cacheFile = "/etc/varnish/deploycp.d/deploycp.vcl"
const cacheMain = "/etc/varnish/default.vcl"

type CachePolicy struct {
	Seconds       int
	Tag           string
	Params, Paths []string
}

type CacheChange struct {
	SiteRef
	Policy *CachePolicy
	Purge  string `json:",omitempty"`
}

var cacheToken = regexp.MustCompile("^[A-Za-z0-9_-]{1,60}$")
var cachePath = regexp.MustCompile("^/[a-zA-Z0-9/._-]{0,119}$")

func (c CacheChange) validate(op string) error {
	if op == "site-cache-purge" && c.valid() && c.Policy == nil && (c.Purge == "*" || cachePath.MatchString(c.Purge) && !strings.Contains(c.Purge, "//") && !strings.Contains(c.Purge, "..")) {
		return nil
	}
	if op != "site-cache" || c.Purge != "" || !c.valid() {
		return denied
	}
	p := c.Policy
	if p == nil {
		return nil
	}
	if p.Seconds < 1 || p.Seconds > 31536000 || p.Tag != "" && !cacheToken.MatchString(p.Tag) || len(p.Params) > 32 || len(p.Paths) > 32 {
		return denied
	}
	for _, key := range p.Params {
		if !cacheToken.MatchString(key) {
			return denied
		}
	}
	for _, path := range p.Paths {
		if !cachePath.MatchString(path) {
			return denied
		}
	}
	return nil
}

func hostPattern(domain string) string {
	return "(?i)^" + strings.ReplaceAll(domain, ".", "[.]") + "(:[0-9]+)?$"
}

// Generate only the existing installer hooks. Never select a backend,
// raise the origin's TTL or trust client-supplied routing headers.
func renderCache(sites []siteRecord) string {
	var recv, backend strings.Builder
	recv.WriteString("sub deploycp_recv {\n")
	backend.WriteString("sub deploycp_backend_response {\n")
	for _, s := range sites {
		p := s.Cache
		if p == nil {
			continue
		}
		for _, domain := range append([]string{s.Domain}, s.Aliases...) {
			pattern := hostPattern(domain)
			fmt.Fprintf(&recv, "    if (req.http.host ~ %q) {\n", pattern)
			recv.WriteString("        if ((req.method != \"GET\" && req.method != \"HEAD\") || req.http.Authorization || req.http.Cookie) { return (pass); }\n")
			if len(p.Params) > 0 {
				fmt.Fprintf(&recv, "        if (req.url ~ %q) { return (pass); }\n", "[?&]("+strings.Join(p.Params, "|")+")=")
			}
			for _, path := range p.Paths {
				fmt.Fprintf(&recv, "        if (req.url ~ %q) { return (pass); }\n", "^"+strings.ReplaceAll(path, ".", "[.]"))
			}
			recv.WriteString("    }\n")
			fmt.Fprintf(&backend, "    if (bereq.http.host ~ %q) {\n", pattern)
			backend.WriteString("        if (beresp.http.Set-Cookie || beresp.http.Cache-Control ~ \"(?i)(private|no-store|no-cache)\") { set beresp.uncacheable = true; set beresp.ttl = 0s; return (deliver); }\n")
			fmt.Fprintf(&backend, "        if (beresp.ttl > %ds) { set beresp.ttl = %ds; }\n", p.Seconds, p.Seconds)
			if p.Tag != "" {
				fmt.Fprintf(&backend, "        set beresp.http.X-DeployCP-Cache-Tag-Prefix = %q;\n", p.Tag)
			}
			backend.WriteString("    }\n")
		}
	}
	return recv.String() + "}\n\n" + backend.String() + "}\n"
}

func (c CacheChange) apply(ctx context.Context) response {
	err := withRegistry(func() error {
		current, err := c.SiteRef.load()
		if err != nil || trustedParent(cacheFile) != nil || !trustedReleaseFile(cacheMain) {
			return denied
		}
		if c.Policy != nil && (current.Disabled || current.Rules.AuthFile != "" || len(current.Rules.IPs)+len(current.Rules.Bots) > 0) {
			return denied
		}
		main, err := os.ReadFile(cacheMain)
		if err != nil || !strings.Contains(string(main), "include \""+cacheFile+"\";") || !strings.Contains(string(main), "call deploycp_recv;") || !strings.Contains(string(main), "call deploycp_backend_response;") {
			return denied
		}
		var sites []siteRecord
		if !recordsAllow(func(s siteRecord) bool {
			if s.Cache != nil || s.ID == current.ID {
				sites = append(sites, s)
			}
			return (CacheChange{SiteRef: s.SiteRef, Policy: s.Cache}).validate("site-cache") == nil
		}) {
			return denied
		}
		index := slices.IndexFunc(sites, func(s siteRecord) bool { return s.SiteRef == current.SiteRef })
		old := renderCache(sites)
		if index < 0 || !matchesConfig(cacheFile, old, false) {
			return denied
		}
		state, e := command(ctx, "/usr/bin/systemctl", "show", "--property=ActiveState", "--value", "varnish.service").Output()
		active := strings.TrimSpace(string(state)) == "active"
		if e != nil || !cacheActionAllowed(strings.TrimSpace(string(state)), c) {
			return denied
		}
		if c.Purge != "" {
			if current.Cache == nil {
				return denied
			}
			return purgeCache(ctx, current, c.Purge)
		}
		sites[index].Cache = c.Policy
		next := renderCache(sites)
		if old == next {
			return nil
		}
		if err := replaceFile(cacheFile, next, 0644); err != nil {
			return err
		}
		ok := command(ctx, "/usr/sbin/varnishd", "-C", "-f", cacheMain).Run() == nil
		if ok && !active {
			// If Varnish started while the file was changing it may hold the old policy.
			state, e = command(ctx, "/usr/bin/systemctl", "show", "--property=ActiveState", "--value", "varnish.service").Output()
			active = strings.TrimSpace(string(state)) == "active"
			ok = e == nil && cacheActionAllowed(strings.TrimSpace(string(state)), c)
		}
		if ok && active {
			ok = system(ctx, "reload", "varnish") == nil && purgeCache(ctx, current, "*") == nil
		}
		if ok && replaceFile(current.record(), sites[index].encode(), 0600) == nil {
			return nil
		}
		if replaceFile(cacheFile, old, 0644) == nil && active {
			rollback(func(c context.Context) { _ = system(c, "reload", "varnish") })
		}
		return denied
	})
	return response{Failed: err != nil}
}

func cacheActionAllowed(state string, c CacheChange) bool {
	return state == "active" || (state == "inactive" || state == "failed") && c.Policy == nil && c.Purge == ""
}

func banArgs(domain, path string) []string {
	args := []string{"ban", "req.http.host", "~", hostPattern(domain)}
	if path != "*" {
		args = append(args, "&&", "req.url", "~", "^"+strings.ReplaceAll(path, ".", "[.]")+"([?].*)?$")
	}
	return args
}
func purgeCache(ctx context.Context, s siteRecord, path string) error {
	for _, name := range append([]string{s.Domain}, s.Aliases...) {
		if command(ctx, "/usr/bin/varnishadm", banArgs(name, path)...).Run() != nil {
			return denied
		}
	}
	return nil
}
