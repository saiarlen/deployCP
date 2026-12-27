package webpolicy

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

const DefaultClientMaxBodySize = "5M"

var localRoute = regexp.MustCompile("^/([A-Za-z0-9_-][A-Za-z0-9_.-]*/)*[A-Za-z0-9_-][A-Za-z0-9_.-]*$")

// Options are compiled only after validation. Pseudo-directives are never
// interpolated as raw Nginx configuration.
type Options struct {
	Server, Locations string
	SPA, Websocket    bool
}

func Compile(input, kind string) (Options, error) {
	var opt Options
	value, err := Directives(input)
	if err != nil {
		return opt, err
	}
	var server []string
	for _, line := range strings.Split(value, "\n") {
		fields := strings.Fields(strings.TrimSuffix(line, ";"))
		if len(fields) == 0 {
			continue
		}
		k, v := fields[0], fields[1]
		if (k == "spa_fallback" || k == "asset_cache") && kind != "static" {
			return opt, fmt.Errorf("%s requires a static site", k)
		}
		if (k == "websocket" || strings.HasPrefix(k, "proxy_")) && (kind == "static" || kind == "php") {
			return opt, fmt.Errorf("%s requires a proxy site", k)
		}
		switch k {
		case "websocket":
			opt.Websocket = v == "on"
		case "spa_fallback":
			opt.SPA = v == "on"
		case "asset_cache":
			opt.Locations += "\n location ~* [.](css|js|png|jpe?g|webp|gif|svg|woff2?)$ { try_files $uri =404; expires " + v + "; }"
		case "redirect", "rewrite":
			// Directory requests internally select index.php or index.html.
			// Sending that file back to its parent would repeat the lookup.
			if (kind == "static" || kind == "php") && (path.Base(v) == "index.php" || path.Base(v) == "index.html") && fields[2] == path.Dir(v) {
				return opt, fmt.Errorf("cannot route %s back to its own directory", v)
			}
			action := "return 301 " + fields[2]
			if k == "rewrite" {
				action = "rewrite ^ " + fields[2] + " last"
			}
			opt.Locations += "\n location = " + v + " { " + action + "; }"
		case "add_header":
			server = append(server, strings.TrimSuffix(line, ";")+" always;")
		default:
			server = append(server, line)
		}
	}
	opt.Server = strings.Join(server, "\n ")
	return opt, nil
}

var seconds = regexp.MustCompile("^(?:[1-9]|[1-9][0-9]|[12][0-9][0-9]|300)s$")

// Directives accepts one server-level setting per line. Reconstruct each
// directive from its validated parts before sending it to Nginx.
func Directives(input string) (string, error) {
	if len(input) > 1024 {
		return "", fmt.Errorf("directives exceed 1024 bytes")
	}
	var lines []string
	seen := map[string]bool{}
	routes := map[string]string{}
	for i, line := range strings.Split(input, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Fields(strings.TrimSuffix(line, ";"))
		invalid := fmt.Errorf("check the directive and value on line %d", i+1)
		if len(parts) == 3 {
			k, from, to := parts[0], parts[1], parts[2]
			switch k {
			case "redirect", "rewrite":
				if !localRoute.MatchString(from) || to != "/" && !localRoute.MatchString(to) || routes[from] != "" {
					return "", invalid
				}
				routes[from] = to
			case "add_header":
				if seen[from] {
					return "", invalid
				}
				switch from + " " + to {
				case "X-Content-Type-Options nosniff", "X-Frame-Options DENY", "X-Frame-Options SAMEORIGIN", "Referrer-Policy no-referrer", "Referrer-Policy strict-origin-when-cross-origin":
				default:
					return "", invalid
				}
				seen[from] = true
			default:
				return "", invalid
			}
			lines = append(lines, strings.Join(parts, " ")+";")
			continue
		}
		if len(parts) != 2 || seen[parts[0]] {
			return "", invalid
		}
		key, value := parts[0], parts[1]
		switch key {
		case "asset_cache":
			switch value {
			case "1h", "1d", "7d", "30d":
			default:
				return "", invalid
			}
		case "spa_fallback", "websocket", "gzip", "etag", "log_not_found", "tcp_nodelay":
			if value != "on" && value != "off" {
				return "", invalid
			}
		case "proxy_read_timeout", "proxy_connect_timeout", "proxy_send_timeout", "client_body_timeout", "send_timeout", "keepalive_timeout":
			if !seconds.MatchString(value) {
				return "", invalid
			}
		default:
			return "", invalid
		}
		seen[key] = true
		lines = append(lines, key+" "+value+";")
	}
	for _, dest := range routes {
		if routes[dest] != "" {
			return "", fmt.Errorf("redirect and rewrite chains are not supported")
		}
	}
	out := strings.Join(lines, "\n")
	if len(out) > 1024 {
		return "", fmt.Errorf("directives exceed 1024 bytes")
	}
	return out, nil
}
