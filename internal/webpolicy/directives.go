package webpolicy

import (
	"fmt"
	"regexp"
	"strings"
)

var seconds = regexp.MustCompile("^(?:[1-9]|[1-9][0-9]|[12][0-9][0-9]|300)s$")

// Directives accepts one server-level setting per line. Reconstruct each
// directive from its validated parts before sending it to Nginx.
func Directives(input string) (string, error) {
	if len(input) > 1024 {
		return "", fmt.Errorf("directives exceed 1024 bytes")
	}
	var lines []string
	seen := map[string]bool{}
	for i, line := range strings.Split(input, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Fields(strings.TrimSuffix(line, ";"))
		invalid := fmt.Errorf("check the directive and value on line %d", i+1)
		if len(parts) != 2 || seen[parts[0]] {
			return "", invalid
		}
		key, value := parts[0], parts[1]
		switch key {
		case "gzip", "etag", "log_not_found", "tcp_nodelay":
			if value != "on" && value != "off" {
				return "", invalid
			}
		case "client_body_timeout", "send_timeout", "keepalive_timeout":
			if !seconds.MatchString(value) {
				return "", invalid
			}
		default:
			return "", invalid
		}
		seen[key] = true
		lines = append(lines, key+" "+value+";")
	}
	return strings.Join(lines, "\n"), nil
}
