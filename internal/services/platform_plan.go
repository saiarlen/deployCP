package services

import (
	"deploycp/internal/feedback"
	"fmt"
	"strings"
)

// All supported stacks reserve the same platform, home and primary domain.
// Application source stays unavailable until a managed runtime is attached.
type PlatformPlan struct {
	Kind, Category, Domain, Name, Root, PHP, Version string
}

func (p PlatformPlan) Input(base string, phpVersions []string) (WebsiteInput, error) {
	var empty WebsiteInput
	domain := strings.ToLower(strings.TrimSpace(p.Domain))
	if domain == "" {
		return empty, feedback.Field("application_domain", "application domain is required")
	}
	if category := strings.ToLower(strings.TrimSpace(p.Category)); category != "" && category != "site" {
		return empty, feedback.Field("create_kind", "selected category does not match the chosen stack")
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = appNameFromDomain(domain)
	}
	root := strings.TrimSpace(p.Root)
	if root == "" {
		root = strings.TrimSuffix(base, "/") + "/" + strings.ReplaceAll(domain, "*.", "wildcard-") + "/htdocs"
	}
	in := WebsiteInput{Name: name, Domains: []string{domain}, RootPath: root, Type: "static", Enabled: true}
	switch p.Kind {
	case "static":
	case "docker":
		in.Type = "docker"
	case "php", "wordpress":
		in.Type = "php"
		in.WordPress = p.Kind == "wordpress"
		in.PHPVersion = strings.TrimSpace(p.PHP)
		if len(phpVersions) == 0 {
			return empty, feedback.Field("php_version", "no PHP-FPM versions are available on this server")
		}
		if in.PHPVersion == "" {
			in.PHPVersion = phpVersions[0]
		}
		for _, v := range phpVersions {
			if strings.EqualFold(v, in.PHPVersion) {
				return in, nil
			}
		}
		return empty, feedback.Field("php_version", "selected PHP-FPM version is not available on this server")
	case "go", "node", "python", "binary":
		in.ShellRuntime = p.Kind
		if p.Kind != "binary" {
			in.ShellRuntimeVersion = strings.TrimSpace(p.Version)
			if in.ShellRuntimeVersion == "" {
				label := map[string]string{"go": "Go", "node": "Node.js", "python": "Python"}[p.Kind]
				return empty, feedback.Field("runtime_version", fmt.Sprintf("%s version is required", label))
			}
		}
	default:
		return empty, feedback.Field("create_kind", "select a valid platform tile")
	}
	return in, nil
}

func appNameFromDomain(domain string) string {
	raw := strings.ToLower(strings.TrimSpace(domain))
	raw = strings.TrimPrefix(raw, "*.")
	raw = strings.TrimPrefix(raw, "www.")
	var b strings.Builder
	lastDash := false
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if (r == '.' || r == '-') && b.Len() > 0 && !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	name := strings.Trim(b.String(), "-")
	if name == "" {
		return "site"
	}
	return name
}
