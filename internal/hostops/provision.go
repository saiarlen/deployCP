package hostops

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"deploycp/internal/webpolicy"
)

const sites = "/home/deploycp-sites/"
const restricted = "/usr/local/bin/deploycp-rshell"
const enabled = "/etc/nginx/sites-enabled"

type SiteRef struct {
	ID     uint
	Domain string
}
type Provision struct {
	MaintenanceIPs     string
	MaintenanceMessage string
	WordPress          bool
	SiteRef
	Kind, PHP, User, Password, Version string
}
type siteRecord struct {
	ContainerProxy          bool   `json:",omitempty"`
	PublicSubpath           string `json:",omitempty"`
	LogID                   string `json:",omitempty"`
	StateLogs               bool   `json:",omitempty"`
	WordPress               bool
	Cache                   *CachePolicy
	Rules                   WebRules
	Logins                  []Login
	Aliases, PendingTLS     []string
	Disabled, VersionedPool bool
	MaintenanceIPs          string `json:",omitempty"`
	MaintenanceMessage      string `json:",omitempty"`
	Limit, Directives       string
	Extra                   string          `json:",omitempty"`
	VhostAt                 time.Time       `json:",omitzero"`
	VhostActor              uint            `json:",omitempty"`
	History                 []VhostRevision `json:",omitempty"`
	Settings                *PHPOptions
	DefaultTimezone         string       `json:",omitempty"`
	PHPOverrides            PHPOverrides `json:",omitzero"`
	SiteRef
	User, Kind, PHP, Version string
	UID, GID                 int
	Port                     int
	TLS                      string
	Runtime                  *Runtime
}

var dnsName = regexp.MustCompile("^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?[.])+[a-z]([a-z0-9-]{0,61}[a-z0-9])?$")
var phpVersion = regexp.MustCompile("^([7-9]|[1-9][0-9])[.](0|[1-9][0-9]?)$")

func (s SiteRef) Home() string { return sites + s.Domain }
func (s SiteRef) valid() bool {
	return s.ID > 0 && len(s.Domain) <= 120 && dnsName.MatchString(s.Domain)
}
func (s SiteRef) name() string   { return "dcp-" + strconv.FormatUint(uint64(s.ID), 10) }
func (s SiteRef) record() string { return recordsDir + "/" + s.name() + ".json" }
func (s SiteRef) config() string { return enabled + "/" + s.name() + ".conf" }
func (s SiteRef) unit() string {
	return "deploycp-app-" + dashRun.ReplaceAllString(strings.ReplaceAll(s.Domain, ".", "-"), "-")
}
func (p Provision) validate(op string) error {
	if !validMaintenanceList(p.MaintenanceIPs) || !ValidMaintenanceMessage(p.MaintenanceMessage) {
		return denied
	}
	if p.WordPress && p.Kind != "php" {
		return denied
	}
	if op != "site-create" || !p.valid() || !siteUserName.MatchString(p.User) || strings.HasPrefix(p.User, "deploycp") || p.User == "root" {
		return denied
	}
	if p.Password != "" && !ValidSitePassword(p.Password) {
		return denied
	}
	if p.Version != "" {
		if _, err := (Package{Kind: p.Kind, Version: p.Version}).plan(); err != nil {
			return denied
		}
	}
	switch p.Kind {
	case "php":
		if phpVersion.MatchString(p.PHP) {
			return nil
		}
	case "static", "go", "python", "node", "binary", "docker":
		if p.PHP == "" {
			return nil
		}
	}
	return denied
}

func trustedParent(path string) error {
	for dir := filepath.Dir(path); dir != "/"; dir = filepath.Dir(dir) {
		if rootDir(dir) != nil {
			return denied
		}
	}
	return nil
}
func command(ctx context.Context, bin string, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, bin, args...)
	c.Dir = "/"
	c.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C", "SYSTEMD_PAGER=cat"}
	return c
}
func system(ctx context.Context, args ...string) error {
	return command(ctx, "/usr/bin/systemctl", args...).Run()
}
func reloadWeb(ctx context.Context) error {
	if checkWeb(ctx) != nil {
		return denied
	}
	return system(ctx, "reload", "nginx")
}

// No raw paths, directives or unit fragments cross the privilege boundary.
func (s siteRecord) nginx() string { return s.nginxConfig(true) }

// Only the upgrade path compares against the pre-v1.2.8 format.
func (s siteRecord) nginxConfig(pages bool) string {
	proxy := s.Port != 0 || s.Kind == "docker" && s.ContainerProxy
	body := "location / { try_files $uri $uri/ =404; }"
	switch {
	case proxy:
		target := fmt.Sprintf("127.0.0.1:%d", s.Port)
		if s.Kind == "docker" {
			target = fmt.Sprintf("unix:/run/deploycp-containers/%d.sock", s.ID)
		}
		body = fmt.Sprintf("location / { proxy_pass http://%s; proxy_set_header Host $host; proxy_set_header X-Forwarded-Proto $scheme; proxy_set_header X-Forwarded-For $remote_addr; }", target)
		if s.Rules.AuthFile != "" {
			body = strings.Replace(body, "proxy_set_header Host", "proxy_set_header Authorization \"\"; proxy_set_header Host", 1)
		}
	case s.Kind == "php":
		if s.WordPress {
			body = `location / { try_files $uri $uri/ /index.php?$args; }
 location ~* ^/wp-config[.]php { satisfy all; deny all; }
 location ~* ^/wp-content/uploads/.*[.]php { satisfy all; deny all; }`
		}
		body += "\n location ~ \\.php$ { try_files $uri =404; include /etc/nginx/fastcgi.conf; fastcgi_pass unix:" + s.socketPath() + "; }"
	case s.Kind != "static":
		// Source code must never be served while waiting for runtime attachment.
		body = "location / { return 503; }"
		if pages {
			body = "location / { @pending }"
		}
	}
	opts, _ := webpolicy.Compile(s.Directives, s.Kind)
	if opts.SPA {
		body = "location / { try_files $uri $uri/ /index.html =404; }"
	}
	if opts.Websocket && proxy {
		body = strings.Replace(body, "proxy_pass ", "proxy_http_version 1.1; proxy_set_header Upgrade $http_upgrade; proxy_set_header Connection $dcp_upgrade_"+strconv.FormatUint(uint64(s.ID), 10)+"; proxy_pass ", 1)
	}
	proxyBody := body
	if s.Extra != "" {
		advanced, _ := s.checkedDraft()
		if advanced.Server != "" {
			body = advanced.Server + "\n " + body
		}
		// Derive each location from the same managed proxy, including auth
		// stripping, forwarding headers and WebSocket handling. Never serve
		// runtime files if a process or container is detached.
		if proxy || s.Kind == "static" {
			for _, loc := range advanced.Locations {
				content := "try_files $uri =404; }"
				if proxy {
					content = strings.TrimPrefix(proxyBody, "location / { ")
				}
				body += "\n location " + loc.Path + " { " + loc.Rules + content
			}
		}
	}
	if proxy || s.Kind == "static" || s.Kind == "php" {
		body += opts.Locations
	}
	var maintenance string
	if s.Disabled {
		if s.MaintenanceIPs == "" || !validMaintenanceList(s.MaintenanceIPs) {
			body = "location / { return 503; }"
		} else {
			key := fmt.Sprintf("$dcp_maintenance_%d", s.ID)
			maintenance = "geo " + key + " {\n default 1;\n"
			for _, ip := range strings.Split(s.MaintenanceIPs, "\n") {
				maintenance += " " + ip + " 0;\n"
			}
			maintenance += "}\n"
			// Limit the exemption to maintenance. Existing auth and deny rules
			// still run, and the separate certificate challenge stays available.
			body = strings.ReplaceAll(body, "{ ", "{ if ("+key+") { return 503; } ")
		}
	}
	if pages {
		if strings.Contains(body, "@pending") {
			body = strings.Replace(body, "@pending", pendingPage.response(503), 1)
		}
		body += s.errorPages()
	}
	if opts.Websocket && proxy {
		maintenance += fmt.Sprintf("map $http_upgrade $dcp_upgrade_%d { default upgrade; '' close; }\n", s.ID)
	}
	if opts.Server != "" {
		body = opts.Server + "\n " + body
	}
	// Legacy vhosts inherited nginx's global limit even though the panel
	// advertised 5M. Keep their exact bytes available for upgrade rollback.
	if pages && s.Limit == "" {
		s.Limit = webpolicy.DefaultClientMaxBodySize
	}
	if s.Limit != "" {
		body = "client_max_body_size " + s.Limit + ";\n " + body
	}
	if logToken.MatchString(s.LogID) {
		body = "access_log " + s.logFile("access") + ";\n error_log " + s.logFile("error") + ";\n " + body
	}
	tls := ""
	if s.TLS != "" {
		tls = "listen 443 ssl; ssl_certificate " + s.TLS + "/fullchain.pem; ssl_certificate_key " + s.TLS + "/privkey.pem;"
	}
	root := s.Home() + "/htdocs"
	if s.PublicSubpath != "" {
		root += "/" + s.PublicSubpath
	}
	render := func(names, listener string) string {
		server := fmt.Sprintf("server {\n listen 80;\n server_name %s;\n %s\n root %s;\n disable_symlinks on;\n index index.php index.html;\n location ^~ /.well-known/acme-challenge/ { root /var/lib/deploycp/acme; }\n location ~ /\\. { deny all; }\n %s\n}\n", names, listener, root, body)
		if s.Rules.AuthFile != "" {
			server = strings.Replace(server, "acme-challenge/ { root", "acme-challenge/ { auth_basic off; satisfy all; allow all; root", 1)
			server = strings.Replace(server, "{ deny all; }", "{ satisfy all; deny all; }", 1)
		}
		return server
	}
	prefix, rules := s.securityConfig()
	body = rules + body
	text := maintenance + prefix + render(s.serverNames(), tls)
	if len(s.PendingTLS) > 0 {
		text += render(strings.Join(s.PendingTLS, " "), "listen 443 ssl; ssl_reject_handshake on;")
	}
	return text
}
func (s siteRecord) encode() string           { data, _ := json.Marshal(s); return string(data) }
func (ref SiteRef) load() (siteRecord, error) { return ref.read(false) }
func (ref SiteRef) read(allowMissing bool) (siteRecord, error) {
	s, err := ref.ownedRecord()
	if err != nil || !matchesConfig(ref.config(), s.nginx(), allowMissing) {
		return s, denied
	}
	return s, nil
}

// ownedRecord validates the site identity only. Callers must also verify the vhost.
func (ref SiteRef) ownedRecord() (siteRecord, error) {
	var s siteRecord
	if !ref.valid() || trustedParent(ref.Home()) != nil || trustedParent(ref.config()) != nil {
		return s, denied
	}
	data, err := os.ReadFile(ref.record())
	if err != nil || json.Unmarshal(data, &s) != nil || s.SiteRef != ref || s.UID < 1000 || s.GID < 1000 {
		return s, denied
	}
	if s.Rules.AllowOnly && !(webpolicy.IPAccess{AllowOnly: true, IPs: s.Rules.IPs}).Valid() {
		return s, denied
	}
	if !ValidMaintenanceMessage(s.MaintenanceMessage) || !validMaintenanceList(s.MaintenanceIPs) || !webpolicy.ValidPublicSubpath(s.PublicSubpath) || s.PublicSubpath != "" && s.Kind != "static" && s.Kind != "php" {
		return s, denied
	}
	if s.Extra != "" {
		if _, err := s.checkedDraft(); err != nil {
			return s, denied
		}
	}
	if _, err := webpolicy.Compile(s.Directives, s.Kind); err != nil {
		return s, denied
	}
	if !s.PHPOverrides.Valid() || s.DefaultTimezone != "" && !validTimezone(s.DefaultTimezone) {
		return s, denied
	}
	u, err := user.Lookup(s.User)
	if err != nil || u.Username != s.User || u.Uid != strconv.Itoa(s.UID) || u.Gid != strconv.Itoa(s.GID) || u.HomeDir != s.Home() {
		return s, denied
	}
	st, err := os.Lstat(s.Home())
	if err != nil || !st.IsDir() || st.Sys().(*syscall.Stat_t).Uid != uint32(s.UID) {
		return s, denied
	}
	if s.LogID != "" && !logToken.MatchString(s.LogID) {
		return s, denied
	}
	return s, nil
}
func replaceFile(path, data string, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".deploycp-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.WriteString(data); err != nil {
		return err
	}
	if err = f.Chmod(mode); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

var errWebRestored = fmt.Errorf("previous configuration restored")
var errWebRollback = fmt.Errorf("restore unconfirmed")

func (s siteRecord) change(ctx context.Context, next siteRecord) (err error) {
	undo, err := s.syncCron(next, false)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			undo()
		}
	}()
	if err := replaceFile(s.config(), next.nginx(), 0644); err != nil {
		return err
	}
	if reloadWeb(ctx) == nil && replaceFile(s.record(), next.encode(), 0600) == nil {
		return nil
	}
	if replaceFile(s.config(), s.nginx(), 0644) == nil {
		var restored bool
		rollback(func(c context.Context) { restored = reloadWeb(c) == nil })
		if restored {
			return errWebRestored
		}
	}
	return errWebRollback
}

func rollback(f func(context.Context)) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	f(ctx)
}
func (p Provision) apply(ctx context.Context) response {
	var result string
	err := withRegistry(func() error {
		s := siteRecord{
			WordPress: p.WordPress, SiteRef: p.SiteRef, User: p.User, Kind: p.Kind, PHP: p.PHP, Version: p.Version,
			MaintenanceIPs: p.MaintenanceIPs, MaintenanceMessage: p.MaintenanceMessage,
		}
		if s.Kind == "php" {
			s.DefaultTimezone = hostTimezone()
		}
		if err := s.create(ctx, p.Password); err != nil {
			return err
		}
		encoded, _ := json.Marshal(struct{ UID, GID int }{s.UID, s.GID})
		result = string(encoded)
		return nil
	})
	return response{Output: result, Failed: err != nil}
}

func (s *siteRecord) create(ctx context.Context, password string) (err error) {
	if trustedParent(s.Home()) != nil || trustedParent(s.config()) != nil || !nameAvailable(s.Domain) {
		return denied
	}
	for _, path := range []string{s.record(), s.record() + ".purge", s.record() + ".retired", s.config(), s.Home()} {
		if _, e := os.Lstat(path); !os.IsNotExist(e) {
			return denied
		}
	}
	if ftp, err := os.ReadFile(ftpUsers); err == nil && strings.Contains("\n"+string(ftp), "\n"+s.User+":") || err != nil && !os.IsNotExist(err) {
		return denied
	}
	if !availableLogin(s.User) {
		return denied
	}
	shell := "/usr/sbin/nologin"
	args := []string{"-M", "-U", "-d", s.Home()}
	if password != "" {
		st, e := os.Lstat(restricted)
		if e != nil || !st.Mode().IsRegular() || st.Sys().(*syscall.Stat_t).Uid != 0 || st.Mode().Perm()&0022 != 0 || trustedParent(restricted) != nil {
			return denied
		}
		shell = restricted
		args = append(args, "-G", "deploycp-site-users")
	}
	if err = os.Mkdir(s.Home(), 0700); err != nil {
		return err
	}
	// Keep the home inaccessible until all root filesystem work has finished.
	defer func() {
		if err != nil {
			_ = os.RemoveAll(s.Home())
		}
	}()
	if err = createLogin(ctx, append(args, "-s", shell, "--", s.User)...); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			rollbackLogin(s.User, s.Home())
		}
	}()
	u, e := user.Lookup(s.User)
	if e != nil || u.HomeDir != s.Home() {
		return denied
	}
	s.UID, _ = strconv.Atoi(u.Uid)
	s.GID, _ = strconv.Atoi(u.Gid)
	if s.UID < 1000 || s.GID < 1000 {
		return denied
	}
	for _, dir := range []string{"htdocs", "logs", ".deploycp"} {
		path := s.Home() + "/" + dir
		mode := os.FileMode(0700)
		if dir == "htdocs" {
			mode = 0755
		}
		if os.Mkdir(path, mode) != nil || os.Chown(path, s.UID, s.GID) != nil || os.Chmod(path, mode) != nil {
			return denied
		}
	}
	if s.Kind == "php" {
		pool := s.poolFile()
		if trustedParent(pool) != nil {
			return denied
		}
		data := s.poolText()
		if err = publish(pool, data, 0644, 0); err != nil {
			return err
		}
		service := s.poolService()
		defer func() {
			if err != nil {
				_ = os.Remove(pool)
				rollback(func(c context.Context) { _ = system(c, "reload", service) })
			}
		}()
		if s.reloadPool(ctx) != nil {
			return denied
		}
	}
	if err = s.prepareLogs(); err != nil {
		return err
	}
	if err = publish(s.config(), s.nginx(), 0644, 0); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(s.config())
			rollback(func(c context.Context) { _ = reloadWeb(c) })
		}
	}()
	if err = reloadWeb(ctx); err != nil {
		return err
	}
	if err = publish(s.record(), s.encode(), 0600, 0); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(s.record())
		}
	}()
	if password != "" {
		cmd := command(ctx, "/usr/sbin/chpasswd")
		cmd.Stdin = strings.NewReader(s.User + ":" + password + "\n")
		if err = cmd.Run(); err != nil {
			return err
		}
	}
	// PHP and application users must not be able to traverse another home.
	if err = command(ctx, "/usr/bin/setfacl", "--set", "u::rwx,u:"+webAccount()+":--x,g::r-x,m::r-x,o::---", s.Home()).Run(); err != nil {
		return err
	}
	return os.Chown(s.Home(), s.UID, s.GID)
}
