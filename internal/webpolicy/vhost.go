package webpolicy

import (
	"fmt"
	"regexp"
	"strings"
)

// VhostDraft is a small site policy, never a raw Nginx include. Basic remains
// compatible with the original editor. Only the worker resolves @app.
type VhostDraft struct {
	Limit, Basic, Extra, Server string
	Locations                   []Location
}

type Location struct{ Path, Rules string }

var bodySize = regexp.MustCompile("^[1-9][0-9]{0,5}[KMG]?$")
var origin = regexp.MustCompile("^https://([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?[.])+[a-z]{2,63}$")

func (v VhostDraft) Text() string {
	sections := []string{"client_max_body_size " + v.Limit + ";"}
	if v.Basic != "" {
		sections = append(sections, v.Basic)
	}
	if v.Extra != "" {
		sections = append(sections, v.Extra)
	}
	return strings.Join(sections, "\n")
}

// Each token is validated before it can reach the generated configuration.
func ParseVhost(input, kind string) (VhostDraft, error) {
	var v VhostDraft
	if len(input) > 4096 {
		return v, fmt.Errorf("configuration exceeds 4096 bytes")
	}
	switch kind {
	case "php", "static", "proxy", "go", "node", "python", "binary", "docker":
	default:
		return v, fmt.Errorf("unsupported platform type")
	}
	proxy := kind != "php" && kind != "static"
	seen := map[string]bool{}
	var block *Location
	var assetCache bool
	var basic, extra, server []string
	for n, line := range strings.Split(input, "\n") {
		invalid := func(msg string) error { return fmt.Errorf("line %d: %s", n+1, msg) }
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if line == "}" && block != nil {
			if block.Rules == "" && !seen[block.Path+"proxy_pass"] {
				return v, invalid("add a location rule or remove this block")
			}
			extra = append(extra, "}")
			block = nil
			continue
		}
		f := strings.Fields(line)
		if f[0] == "location" {
			if kind == "php" || block != nil || len(f) != 3 || f[2] != "{" || !strings.HasSuffix(f[1], "/") || !localRoute.MatchString(strings.TrimSuffix(f[1], "/")) || seen["location"+f[1]] || len(v.Locations) >= 12 {
				return v, invalid("use up to 12 distinct location /path/ blocks on static or proxy sites")
			}
			seen["location"+f[1]] = true
			v.Locations = append(v.Locations, Location{Path: f[1]})
			block = &v.Locations[len(v.Locations)-1]
			extra = append(extra, "location "+block.Path+" {")
			continue
		}
		if !strings.HasSuffix(line, ";") {
			return v, invalid("end the directive with a semicolon")
		}
		f = strings.Fields(strings.TrimSuffix(line, ";"))
		if len(f) < 2 || len(f) > 3 {
			return v, invalid("use one directive per line")
		}
		key, value := f[0], f[1]
		if block == nil && key == "client_max_body_size" {
			if v.Limit != "" || len(f) != 2 || !bodySize.MatchString(strings.ToUpper(value)) {
				return v, invalid("set one positive upload limit such as 25M")
			}
			v.Limit = strings.ToUpper(value)
			continue
		}
		if block == nil && key != "gzip_comp_level" && key != "gzip_vary" && key != "proxy_buffering" && key != "proxy_request_buffering" && !strings.HasPrefix(key, "fastcgi_") && !(key == "add_header" && value == "Access-Control-Allow-Origin") {
			if _, err := Compile(line, kind); err != nil {
				return v, invalid("unsupported or invalid site rule. Check the examples and protected settings")
			}
			assetCache = assetCache || key == "asset_cache"
			basic = append(basic, line)
			continue
		}
		valid := false
		switch key {
		case "add_header":
			valid = block == nil && len(f) == 3 && value == "Access-Control-Allow-Origin" && len(f[2]) <= 253 && origin.MatchString(f[2])
		case "gzip_comp_level":
			valid = block == nil && len(value) == 1 && value >= "1" && value <= "9"
		case "gzip_vary":
			valid = block == nil && (value == "on" || value == "off")
		case "proxy_buffering", "proxy_request_buffering":
			valid = proxy && (value == "on" || value == "off")
		case "fastcgi_buffering", "fastcgi_request_buffering":
			valid = kind == "php" && (value == "on" || value == "off")
		case "fastcgi_read_timeout", "fastcgi_send_timeout", "fastcgi_connect_timeout":
			valid = kind == "php" && seconds.MatchString(value)
		case "proxy_read_timeout", "proxy_send_timeout", "proxy_connect_timeout":
			valid = proxy && block != nil && seconds.MatchString(value)
		case "proxy_pass":
			valid = proxy && block != nil && value == "@app"
		case "expires":
			valid = kind == "static" && block != nil && (value == "1h" || value == "1d" || value == "7d" || value == "30d" || value == "off")
		}
		if !valid || key != "add_header" && len(f) != 2 {
			return v, invalid("unsupported rule, value or location for this platform")
		}
		scope := key
		if block != nil {
			scope = block.Path + key
		}
		if seen[scope] {
			return v, invalid("duplicate " + key)
		}
		seen[scope] = true
		rule := strings.Join(f, " ") + ";"
		if block != nil {
			extra = append(extra, "  "+rule)
			if key != "proxy_pass" {
				block.Rules += rule + " "
			}
		} else {
			extra = append(extra, rule)
			if key == "add_header" {
				rule = strings.TrimSuffix(rule, ";") + " always;"
			}
			server = append(server, rule)
		}
	}
	if block != nil {
		return v, fmt.Errorf("close the location block with }")
	}
	if v.Limit == "" {
		return v, fmt.Errorf("include client_max_body_size, for example 5M")
	}
	for _, loc := range v.Locations {
		if proxy && !seen[loc.Path+"proxy_pass"] {
			return v, fmt.Errorf("location %s needs proxy_pass @app; for this platform", loc.Path)
		}
	}
	var err error
	// Individual lines have passed Compile for the site kind. Check duplicates,
	// route chains and the aggregate Basic limit once for the complete list.
	v.Basic, err = Directives(strings.Join(basic, "\n"))
	if err != nil {
		return v, err
	}
	if len(v.Locations) > 0 && assetCache {
		return v, fmt.Errorf("choose either asset_cache or per-location caching")
	}
	v.Extra = strings.Join(extra, "\n")
	v.Server = strings.Join(server, "\n ")
	if len(v.Extra) > 2700 || len(v.Text()) > 4096 {
		return v, fmt.Errorf("use at most 2700 bytes of advanced rules and 1024 bytes of Basic rules")
	}
	return v, nil
}
