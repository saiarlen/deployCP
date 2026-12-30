package hostops

import (
	"context"
	"deploycp/internal/panelidentity"
	"deploycp/internal/webpolicy"
	"fmt"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"time"
)

func validMaintenanceList(list string) bool {
	if list == "" {
		return true
	}
	lines := strings.Split(list, "\n")
	if len(lines) > 64 {
		return false
	}
	for _, line := range lines {
		if ip, e := netip.ParseAddr(line); e == nil && ip.Zone() == "" && ip.String() == line {
			continue
		}
		if prefix, e := netip.ParsePrefix(line); e != nil || prefix.Masked().String() != line {
			return false
		}
	}
	return true
}

type SiteEdit struct {
	MaintenanceIPs     string
	MaintenanceMessage string
	SiteRef
	PublicSubpath                   string
	Limit, Version, PHP, Directives string
	Extra, Revision                 string `json:",omitempty"`
	Actor                           uint   `json:",omitempty"`
	Enabled                         bool
	Settings                        *PHPOptions
	PHPOverrides                    PHPOverrides
}
type PHPOptions struct {
	Memory, Execution, Input, Variables, Post, Upload string
}

// DefaultPHPOptions is shared by the settings form and untouched site pools.
func DefaultPHPOptions() PHPOptions {
	return PHPOptions{Memory: "256M", Execution: "60", Input: "60", Variables: "1000", Post: "64M", Upload: "64M"}
}

// The worker only receives typed options. Never copy submitted INI text into
// a pool file, where it could also configure the FPM service itself.
type PHPOverrides struct {
	HideErrors                                           bool
	LogErrors, HideVersion, CookieHTTPOnly, CookieSecure bool
	Timezone                                             string
}

var phpZone = regexp.MustCompile(`^(UTC|[A-Za-z_]+(/[A-Za-z0-9_+-]+)+)$`)

func (p PHPOverrides) Valid() bool {
	if p.Timezone == "" {
		return true
	}
	if len(p.Timezone) > 100 || !phpZone.MatchString(p.Timezone) {
		return false
	}
	_, err := time.LoadLocation(p.Timezone)
	return err == nil
}

var vhostRevision = regexp.MustCompile("^[0-9a-f]{64}$")
var sizeValue = regexp.MustCompile("^[1-9][0-9]{0,5}[KMG]?$")
var numericValue = regexp.MustCompile("^[0-9]{1,7}$")

func (p PHPOptions) valid() bool {
	return sizeValue.MatchString(p.Memory) && sizeValue.MatchString(p.Post) && sizeValue.MatchString(p.Upload) && numericValue.MatchString(p.Execution) && numericValue.MatchString(p.Input) && numericValue.MatchString(p.Variables)
}
func (e SiteEdit) validate(op string) error {
	if !e.valid() {
		return denied
	}
	base := SiteEdit{SiteRef: e.SiteRef}
	switch op {
	case "site-edit":
		if !webpolicy.ValidPublicSubpath(e.PublicSubpath) {
			return denied
		}
		if !ValidMaintenanceMessage(e.MaintenanceMessage) || !validMaintenanceList(e.MaintenanceIPs) {
			return denied
		}
		base.MaintenanceIPs = e.MaintenanceIPs
		base.MaintenanceMessage = e.MaintenanceMessage
		base.PublicSubpath = e.PublicSubpath
		base.Enabled = e.Enabled
		base.PHP = e.PHP
		if e.PHP != "" && !phpVersion.MatchString(e.PHP) {
			return denied
		}
	case "site-vhost-view":
	case "site-vhost-test", "site-vhost-save":
		if !vhostRevision.MatchString(e.Revision) || !sizeValue.MatchString(e.Limit) || len(e.Extra) > 2700 || len(e.Directives) > 1024 || e.Actor == 0 {
			return denied
		}
		base.Revision, base.Extra, base.Limit, base.Directives, base.Actor = e.Revision, e.Extra, e.Limit, e.Directives, e.Actor
	case "site-vhost":
		base.Actor = e.Actor
		normalized, err := webpolicy.Directives(e.Directives)
		if err != nil || normalized != e.Directives {
			return denied
		}
		base.Directives = normalized
	case "site-limit":
		if !sizeValue.MatchString(e.Limit) {
			return denied
		}
		base.Limit = e.Limit
		base.Actor = e.Actor
	case "site-php":
		if !phpVersion.MatchString(e.PHP) || e.Settings == nil || !e.Settings.valid() || !e.PHPOverrides.Valid() {
			return denied
		}
		base.PHP = e.PHP
		base.Settings = e.Settings
		base.PHPOverrides = e.PHPOverrides
	case "site-version":
		if !versionSelector.MatchString(e.Version) {
			return denied
		}
		base.Version = e.Version
	default:
		return denied
	}
	if e != base {
		return denied
	}
	return nil
}

var versionSelector = regexp.MustCompile("^(python|go|node)[0-9]{1,3}([.][0-9]{1,3}){0,2}$")

func webAccount() string {
	return panelidentity.NginxAccount()
}

func (s siteRecord) poolService() string {
	return PHPUnit(s.PHP)
}

func (s siteRecord) socketPath() string {
	if PrivatePHP(s.PHP) {
		return "/run/" + privateUnit(s.PHP) + "-" + s.socketName() + ".sock"
	}
	if rpmHost() {
		return "/run/php-fpm/" + s.socketName() + ".sock"
	}
	return "/run/php/" + s.socketName() + ".sock"
}

// The first pool uses the site name. After migration it also includes
// the PHP series. Inspect the active vhost instead of guessing from the CLI.
func (ref SiteRef) HasPHPListener(version string, enabled bool) bool {
	if ref.ID == 0 || !phpVersion.MatchString(version) {
		return false
	}
	data, err := os.ReadFile(ref.config())
	if err != nil {
		return false
	}
	for _, migrated := range []bool{true, false} {
		s := siteRecord{SiteRef: ref, PHP: version, VersionedPool: migrated}
		path := s.socketPath()
		if enabled && !strings.Contains(string(data), "fastcgi_pass unix:"+path+";") {
			continue
		}
		if st, e := os.Stat(path); e == nil && st.Mode()&os.ModeSocket != 0 {
			return true
		}
	}
	return false
}

func (s siteRecord) poolFile() string {
	if PrivatePHP(s.PHP) {
		return phpSlot(s.PHP) + "/etc/pool.d/" + s.name() + ".conf"
	}
	if rpmHost() {
		return "/etc/php-fpm.d/" + s.name() + ".conf"
	}
	return "/etc/php/" + s.PHP + "/fpm/pool.d/" + s.name() + ".conf"
}
func (s siteRecord) socketName() string {
	if s.VersionedPool {
		return s.name() + "-" + s.PHP
	}
	return s.name()
}
func (s siteRecord) poolText() string { return s.poolConfig(true) }

// Only update preparation needs the pre-v1.2.8 pool without defaults.
func (s siteRecord) poolConfig(defaults bool) string {
	text := fmt.Sprintf("[%s]\nuser = %s\ngroup = %s\nlisten = %s\nlisten.owner = %s\nlisten.mode = 0600\npm = ondemand\npm.max_children = 4\npm.process_idle_timeout = 10s\n", s.name(), s.User, s.User, s.socketPath(), webAccount())
	p, key := s.Settings, "php_admin_value"
	if p == nil && defaults {
		// Preserve application overrides until the administrator saves explicit limits.
		values := DefaultPHPOptions()
		p, key = &values, "php_value"
	}
	if p != nil {
		text += fmt.Sprintf("%s[memory_limit] = %s\n%s[max_execution_time] = %s\n%s[max_input_time] = %s\n%s[max_input_vars] = %s\n%s[post_max_size] = %s\n%s[upload_max_filesize] = %s\n", key, p.Memory, key, p.Execution, key, p.Input, key, p.Variables, key, p.Post, key, p.Upload)
	}
	if s.PHPOverrides.HideErrors {
		text += "php_admin_flag[display_errors] = off\n"
	}
	if s.PHPOverrides.LogErrors {
		text += "php_admin_flag[log_errors] = on\n"
	}
	if s.PHPOverrides.HideVersion {
		text += "php_admin_flag[expose_php] = off\n"
	}
	if s.PHPOverrides.CookieHTTPOnly {
		text += "php_admin_flag[session.cookie_httponly] = on\n"
	}
	if s.PHPOverrides.CookieSecure {
		text += "php_admin_flag[session.cookie_secure] = on\n"
	}
	if s.PHPOverrides.Timezone != "" {
		text += "php_admin_value[date.timezone] = " + s.PHPOverrides.Timezone + "\n"
	} else if s.DefaultTimezone != "" {
		text += "php_value[date.timezone] = " + s.DefaultTimezone + "\n"
	}
	return text
}
func (s siteRecord) reloadPool(ctx context.Context) error {
	if err := s.checkPool(ctx); err != nil {
		return err
	}
	return system(ctx, "reload", s.poolService())
}

func (s siteRecord) checkPool(ctx context.Context) error {
	if PrivatePHP(s.PHP) {
		return command(ctx, phpSlot(s.PHP)+"/bin/php-fpm", "-t", "-y", phpSlot(s.PHP)+"/etc/fpm.conf").Run()
	}
	bin := "/usr/sbin/php-fpm" + s.PHP
	if rpmHost() {
		bin = "/usr/sbin/php-fpm"
		if !rpmFPMMatches(ctx, s.PHP) {
			return denied
		}
	}
	return command(ctx, bin, "-t").Run()
}

func (s siteRecord) ownsPool() bool {
	return s.Kind == "php" && phpVersion.MatchString(s.PHP) && trustedParent(s.poolFile()) == nil && matchesConfig(s.poolFile(), s.poolText(), false)
}

func (e SiteEdit) apply(ctx context.Context, op string) response {
	var output string
	err := withRegistry(func() error {
		s, err := e.SiteRef.load()
		if err != nil {
			return err
		}
		next := s
		switch op {
		case "site-edit":
			if s.Cache != nil && (!e.Enabled || s.PublicSubpath != e.PublicSubpath) {
				return denied
			}
			if e.PublicSubpath != "" && s.Kind != "static" && s.Kind != "php" {
				return denied
			}
			next.PublicSubpath = e.PublicSubpath
			next.Disabled = !e.Enabled
			if next.Disabled {
				if err := revokeForwards(ctx, func(g ForwardRequest, t ForwardTarget) bool { return g.SiteRef == s.SiteRef }); err != nil {
					return err
				}
			}
			if s.Kind == "docker" && next.Disabled {
				if err := changeSiteRelays(ctx, s.SiteRef, false, ""); err != nil {
					return err
				}
			}
			next.MaintenanceIPs = e.MaintenanceIPs
			next.MaintenanceMessage = e.MaintenanceMessage
		case "site-vhost-view":
			output = s.vhostView()
			return nil
		case "site-vhost-save", "site-vhost-test":
			if e.Revision != s.vhostVersion() {
				output = "changed"
				return denied
			}
			next.Directives, next.Limit, next.Extra = e.Directives, e.Limit, e.Extra
		case "site-vhost":
			if _, err := webpolicy.Compile(e.Directives, s.Kind); err != nil {
				return err
			}
			next.Directives = e.Directives
		case "site-limit":
			next.Limit = e.Limit
		case "site-version":
			if s.Runtime != nil || !installedSelector(s.Kind, e.Version) {
				return denied
			}
			next.Version = e.Version
		case "site-php":
			next.Settings = e.Settings
			next.PHPOverrides = e.PHPOverrides
			next.DefaultTimezone = hostTimezone()
		}
		if op == "site-vhost" || op == "site-limit" || op == "site-vhost-save" || op == "site-vhost-test" {
			if _, err := next.checkedDraft(); err != nil {
				output = "invalid"
				return denied
			}
			// Test again on save, even for requests sent outside the editor.
			if op == "site-vhost-test" || op == "site-vhost-save" {
				if next.testVhost(ctx) != nil {
					output = "test"
					return denied
				}
				// An operator can change the file outside the registry lock while
				// Nginx tests the candidate. Never overwrite such changes.
				if !matchesConfig(s.config(), s.nginx(), false) {
					output = "changed"
					return denied
				}
				if op == "site-vhost-test" {
					output = next.vhostView()
					return nil
				}
			}
			s.remember(&next, e.Actor)
		}
		if e.PHP != "" {
			next.PHP = e.PHP
		}
		if s.PHP != next.PHP || s.Settings != next.Settings || s.PHPOverrides != next.PHPOverrides || s.DefaultTimezone != next.DefaultTimezone {
			if !s.ownsPool() {
				return denied
			}
			return s.switchPool(ctx, next)
		}
		err = s.change(ctx, next)
		if op == "site-vhost-save" {
			if err == errWebRestored {
				output = "restored"
			}
			if err == errWebRollback {
				output = "rollback"
			}
		}
		return err
	})
	return response{Output: output, Failed: err != nil}
}

func installedSelector(kind, version string) bool {
	plan, err := (Package{Kind: kind, Version: version}).plan()
	if err != nil || kind == "php" {
		return false
	}
	path := runtimeRoot + "/" + kind + "/" + version + "/bin/" + plan.command
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0111 != 0 && trustedParent(path) == nil
}

// Publish and validate a new FPM listener before changing the live vhost.
func (s siteRecord) switchPool(ctx context.Context, next siteRecord) (err error) {
	migrate := s.PHP != next.PHP
	if migrate {
		next.VersionedPool = true
		if trustedParent(next.poolFile()) != nil {
			return denied
		}
		err = publish(next.poolFile(), next.poolText(), 0644, 0)
	} else {
		err = replaceFile(next.poolFile(), next.poolText(), 0644)
	}
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			rollback(func(c context.Context) {
				if migrate {
					_ = os.Remove(next.poolFile())
				} else {
					_ = replaceFile(s.poolFile(), s.poolText(), 0644)
				}
				_ = next.reloadPool(c)
			})
		}
	}()
	if err = next.reloadPool(ctx); err != nil {
		return err
	}
	if migrate {
		// A reload request can return before FPM has bound the new listener.
		for attempt := 0; ; attempt++ {
			info, e := os.Lstat(next.socketPath())
			if e == nil && info.Mode()&os.ModeSocket != 0 {
				break
			}
			if attempt >= 50 {
				return denied
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	if err = s.change(ctx, next); err != nil {
		return err
	}
	if migrate {
		if err = os.Remove(s.poolFile()); err == nil {
			err = s.reloadPool(ctx)
		}
		if err != nil {
			rollback(func(c context.Context) {
				_ = publish(s.poolFile(), s.poolText(), 0644, 0)
				_ = s.reloadPool(c)
				_ = next.change(c, s)
			})
			return err
		}
	}
	return nil
}
