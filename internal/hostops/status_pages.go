package hostops

import (
	"fmt"
	"html"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The message is public plain text. Cap the worst-case escaped size as well:
// Nginx parses each quoted return argument in a 4 KiB buffer.
func ValidMaintenanceMessage(message string) bool {
	return utf8.ValidString(message) && utf8.RuneCountInString(message) <= 200 &&
		strings.IndexFunc(message, unicode.IsControl) == -1
}

type statusPage struct {
	title, description, color, art string
}

var pendingPage = statusPage{
	"Awaiting deployment",
	"This site is ready for its first deployment. If you own this site, upload your application and start its service.",
	"#2852bd",
	`<path d="M22 63 124 17 90 99 68 73 47 91 48 68Z" fill="white"/><path d="m48 68 76-51-56 56m-21 18 13-28" fill="#baceff"/><path d="M35 82Q6 101 31 105Q50 105 61 95" stroke-dasharray="3 6" stroke-width="2"/>`,
}

var unavailablePage = statusPage{
	"Application unavailable",
	"The application isn’t responding right now. Please try again in a moment.",
	"#a44218",
	`<path d="M5 102h11q13 0 23-13m67-57q10-14 24-14h9"/><g transform="rotate(-42 72 60)"><path fill="#ffcf9b" d="M15 40h29v40H15q-17-20 0-40Z"/><path fill="white" d="M104 40h27q15 20 0 40h-27Z"/><path d="M44 49h15M44 71h15M96 46v28M68 23l5 11M82 20l-1 12M66 88l-1 12M78 87l6 10"/></g>`,
}

var maintenancePage = statusPage{
	"Scheduled maintenance",
	"We’re making some updates. Please check back in a few minutes.",
	"#076957",
	`<path fill="white" d="M79 48a27 27 0 0 1 34-30L96 35l12 12 17-17a27 27 0 0 1-34 34l-40 40a11 11 0 0 1-16-16Z"/><path fill="#8bdec7" d="M26 20l10-6 13 14-1 8 20 21-9 9-21-20-8 1-12-15Z"/><path d="m73 83 13-13 25 25a9 9 0 0 1-13 13Z" fill="#8bdec7"/><circle cx="44" cy="95" r="2"/>`,
}

// No files under the site's document root, external requests, script, or
// dependency on the controller. Never interpolate a hostname or request URI.
func (p statusPage) html() string {
	return `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>` + p.title + `</title><style>
*{box-sizing:border-box}body{--ink:` + p.color + `;margin:0;color:#192235;background:#fafbfd;font:17px/1.6 system-ui,sans-serif;text-align:center}
main{display:grid;align-content:center;justify-items:center;min-height:100vh;min-height:100svh;padding:40px 24px}
svg{width:180px;max-width:65vw;color:var(--ink)}
h1{margin:28px 0 14px;font-size:clamp(30px,5vw,46px);letter-spacing:-.04em;line-height:1.12;text-wrap:balance}
p{max-width:46ch;margin:0;color:#536077;overflow-wrap:anywhere;text-wrap:pretty}
a{display:inline-block;margin-top:30px;padding:11px 23px;background:var(--ink);color:white;border-radius:9px;text-decoration:none;font-size:15px;font-weight:600}
a:hover{filter:brightness(.87)}a:focus-visible{outline:3px solid var(--ink);outline-offset:4px}
</style><main><svg viewBox="-18 -18 180 156" aria-hidden="true" fill="none" stroke="currentColor" stroke-linejoin="round" stroke-linecap="round" stroke-width="4"><circle cx="72" cy="60" r="76" fill="currentColor" opacity=".08" stroke="none"/><path d="M6 48h12m-6-6v12m114 26h14m-7-7v14M57 9v7m-4-3h8" stroke-width="2"/>` + p.art + `</svg><h1>` + p.title + `</h1><p>` + html.EscapeString(p.description) + `</p><a href="">Try again</a></main></html>`
}

func (p statusPage) response(code int) string {
	// Quoting alone does not disable Nginx variable expansion. Encode both
	// variable markers and escape characters without altering displayed text.
	page := strings.NewReplacer("$", "&#36;", "\\", "&#92;").Replace(p.html())
	return fmt.Sprintf(`types {} default_type text/html; charset utf-8; add_header X-Content-Type-Options nosniff always; add_header Cache-Control "no-store" always; add_header X-Robots-Tag "noindex" always; return %d '%s';`, code, page)
}

func (s siteRecord) errorPages() string {
	// Without "=" Nginx keeps the original client-facing error status even
	// though the named location supplies its body with return 200.
	var config string
	if s.Disabled {
		p := maintenancePage
		if s.MaintenanceMessage != "" {
			p.description = s.MaintenanceMessage
		}
		config += "\n error_page 503 @dcp_maintenance;\n location @dcp_maintenance { " + p.response(200) + " }"
	}
	proxy := s.Port != 0 || s.Kind == "docker" && s.ContainerProxy
	if (proxy || s.Kind == "php") && (!s.Disabled || s.MaintenanceIPs != "") {
		if proxy {
			config += "\n proxy_intercept_errors off;"
		} else {
			config += "\n fastcgi_intercept_errors off;"
		}
		config += "\n error_page 502 504 @dcp_unavailable;\n location @dcp_unavailable { " + unavailablePage.response(200) + " }"
	}
	return config
}
