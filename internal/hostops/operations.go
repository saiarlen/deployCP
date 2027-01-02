// Package hostops is the closed protocol between the non-root controller and
// the socket-activated host helper. It has no HTTP, ORM or session dependencies.
package hostops

import (
	"bytes"
	"context"
	"deploycp/internal/panelidentity"
	"deploycp/internal/utils"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	linuxscripts "deploycp/scripts/linux"
)

const (
	Controller = panelidentity.Controller
	socketPath = "/run/deploycp/host.sock"
	lockPath   = "/var/lib/deploycp/db/deploycp.sqlite.operations.lock"
	maxRequest = 48 << 10
	maxOutput  = 256 << 10
)

type Request struct {
	LogExport  *utils.LogWindow `json:",omitempty"`
	Timezone   string           `json:",omitempty"`
	Relay      *RelayRequest    `json:",omitempty"`
	Docker     *DockerRequest   `json:",omitempty"`
	Data       *DataTarget      `json:",omitempty"`
	LogName    string           `json:",omitempty"`
	Log        *SiteRef         `json:",omitempty"`
	Access     *PanelAccess     `json:",omitempty"`
	Panel      *PanelDomain     `json:",omitempty"`
	Cache      *CacheChange     `json:",omitempty"`
	Masquerade *FTPMasquerade   `json:",omitempty"`
	Rule       *RuleChange      `json:",omitempty"`
	SSH        *SSHAccount      `json:",omitempty"`
	Alias      *Alias           `json:",omitempty"`
	Update     *Release         `json:",omitempty"`
	Retire     *Retire          `json:",omitempty"`
	Edit       *SiteEdit        `json:",omitempty"`
	Package    *Package         `json:",omitempty"`
	Restore    *Restore         `json:",omitempty"`
	FTP        *FTP             `json:",omitempty"`
	Repair     *SiteRef         `json:",omitempty"`
	Git        *Git             `json:",omitempty"`
	TLS        *Certificate     `json:",omitempty"`
	Runtime    *Runtime         `json:",omitempty"`
	Site       *Provision       `json:",omitempty"`
	Archive    *SiteArchive     `json:",omitempty"`
	Account    *SitePassword    `json:",omitempty"`
	Redis      *Redis           `json:",omitempty"`
	Firewall   *FirewallRule    `json:",omitempty"`
	DB         *Database        `json:",omitempty"`
	Operation  string
	Unit       string
	Lines      int
	Profile    string
	Components string
	Cron       *CronJob `json:",omitempty"`

	PreviousFirewall *FirewallRule   `json:",omitempty"`
	Forward          *ForwardRequest `json:",omitempty"`
}

var service = regexp.MustCompile("^(nginx|mariadb|mysql|mysqld|postgresql|redis-server|redis|(deploycp-)?php[0-9]{1,2}[.][0-9]{1,2}-fpm|php-fpm|varnish|proftpd|fail2ban|cron|crond)$")
var appUnit = regexp.MustCompile("^deploycp-app-[a-z0-9][a-z0-9-]{0,120}$")
var denied = errors.New("unsupported host operation")

// Check validates a planned request before any host changes. The socket
// worker independently repeats validation and checks live ownership.
func (r Request) Check() error {
	if err := r.validate(); err != nil {
		return err
	}
	data, err := r.wireData()
	if err != nil || len(data) > maxRequest {
		return denied
	}
	return nil
}

// The helper socket carries JSON, never HTML. Avoid inflating literal
// environment values past the framing limit during transport.
func (r Request) wireData() ([]byte, error) {
	if r.Docker == nil {
		return json.Marshal(r)
	}
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(r); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func singleComponent(target string) bool {
	switch target {
	case "php", "mariadb", "postgres", "redis", "ftp", "varnish":
		return true
	}
	return false
}
func (r Request) validate() error {
	if r.LogExport != nil {
		if !r.LogExport.Valid() || r.Lines != 0 {
			return denied
		}
		switch r.Operation {
		case "logs", "site-access", "site-error", "site-journal", "site-journal-errors", "site-journal-other", "site-custom-log":
		default:
			return denied
		}
		// Apply the exact same unit, site and filename checks as the preview.
		r.LogExport = nil
		r.Lines = 1
		return r.validate()
	}
	if r.Timezone != "" || r.Operation == "timezone" {
		if r != (Request{Operation: "timezone", Timezone: r.Timezone}) || !validTimezone(r.Timezone) {
			return denied
		}
		return nil
	}
	if r.Relay != nil {
		if r != (Request{Operation: r.Operation, Relay: r.Relay}) {
			return denied
		}
		return r.Relay.validate(r.Operation)
	}
	if r.Docker != nil {
		if r != (Request{Operation: "docker", Docker: r.Docker}) {
			return denied
		}
		return r.Docker.validate()
	}
	if r.LogName != "" && (r.Log == nil || r.Operation != "site-custom-log") {
		return denied
	}
	if r.Data != nil {
		if r != (Request{Operation: r.Operation, Data: r.Data}) {
			return denied
		}
		return r.Data.validate(r.Operation)
	}
	if r.Log != nil {
		if r != (Request{Operation: r.Operation, Log: r.Log, LogName: r.LogName, Lines: r.Lines}) || !r.Log.valid() || r.Lines < 1 || r.Lines > 2000 {
			return denied
		}
		switch r.Operation {
		case "site-runtime-size":
			if r.Lines != 1 {
				return denied
			}
			return nil
		case "site-custom-log":
			if customLogName.MatchString(r.LogName) {
				return nil
			}
			return denied
		case "site-custom-logs", "site-journal-errors", "site-journal-other", "site-access", "site-error", "site-journal", "site-runtime-info", "site-vhost", "site-unit":
			return nil
		}
		return denied
	}
	if r.Access != nil {
		if r != (Request{Operation: r.Operation, Access: r.Access}) {
			return denied
		}
		return r.Access.validate(r.Operation)
	}
	if r.Panel != nil {
		if r != (Request{Operation: r.Operation, Panel: r.Panel}) {
			return denied
		}
		return r.Panel.validate(r.Operation)
	}
	if r.Cache != nil {
		if r != (Request{Operation: r.Operation, Cache: r.Cache}) {
			return denied
		}
		return r.Cache.validate(r.Operation)
	}
	if r.Masquerade != nil {
		if r != (Request{Operation: r.Operation, Masquerade: r.Masquerade}) {
			return denied
		}
		return r.Masquerade.validate(r.Operation)
	}
	if r.Rule != nil {
		if r != (Request{Operation: r.Operation, Rule: r.Rule}) {
			return denied
		}
		return r.Rule.validate(r.Operation)
	}
	if r.Forward != nil {
		if r != (Request{Operation: r.Operation, Forward: r.Forward}) {
			return denied
		}
		return r.Forward.validate(r.Operation)
	}
	if r.SSH != nil {
		if r != (Request{Operation: r.Operation, SSH: r.SSH}) {
			return denied
		}
		return r.SSH.validate(r.Operation)
	}
	if r.Alias != nil {
		if r != (Request{Operation: r.Operation, Alias: r.Alias}) {
			return denied
		}
		return r.Alias.validate(r.Operation)
	}
	if r.Update != nil {
		if r != (Request{Operation: r.Operation, Update: r.Update}) {
			return denied
		}
		return r.Update.validate(r.Operation)
	}
	if r.Retire != nil {
		if r != (Request{Operation: r.Operation, Retire: r.Retire}) {
			return denied
		}
		return r.Retire.validate(r.Operation)
	}
	if r.Edit != nil {
		if r != (Request{Operation: r.Operation, Edit: r.Edit}) {
			return denied
		}
		return r.Edit.validate(r.Operation)
	}
	if r.Package != nil {
		if r != (Request{Operation: r.Operation, Package: r.Package}) {
			return denied
		}
		return r.Package.validate(r.Operation)
	}
	if r.Restore != nil {
		if r != (Request{Operation: r.Operation, Restore: r.Restore}) {
			return denied
		}
		return r.Restore.validate(r.Operation)
	}
	if r.FTP != nil {
		if r != (Request{Operation: r.Operation, FTP: r.FTP}) {
			return denied
		}
		return r.FTP.validate(r.Operation)
	}
	if r.Repair != nil {
		if r != (Request{Operation: r.Operation, Repair: r.Repair}) {
			return denied
		}
		return r.Repair.validate(r.Operation)
	}
	if r.Git != nil {
		if r != (Request{Operation: r.Operation, Git: r.Git}) {
			return denied
		}
		return r.Git.validate(r.Operation)
	}
	if r.TLS != nil {
		if r != (Request{Operation: r.Operation, TLS: r.TLS}) {
			return denied
		}
		return r.TLS.validate(r.Operation)
	}
	if r.Runtime != nil {
		if r != (Request{Operation: r.Operation, Runtime: r.Runtime}) {
			return denied
		}
		return r.Runtime.validate(r.Operation)
	}
	if r.Site != nil {
		if r != (Request{Operation: r.Operation, Site: r.Site}) {
			return denied
		}
		return r.Site.validate(r.Operation)
	}
	if r.Archive != nil {
		if r != (Request{Operation: r.Operation, Archive: r.Archive}) {
			return denied
		}
		return r.Archive.validate(r.Operation)
	}
	if r.Account != nil {
		if r != (Request{Operation: r.Operation, Account: r.Account}) {
			return denied
		}
		return r.Account.validate(r.Operation)
	}
	if r.Redis != nil {
		if r != (Request{Operation: r.Operation, Redis: r.Redis}) {
			return denied
		}
		return r.Redis.validate(r.Operation)
	}
	if r.PreviousFirewall != nil || r.Operation == "ufw-replace" {
		if r.Operation != "ufw-replace" || r.Firewall == nil || r.PreviousFirewall == nil ||
			r != (Request{Operation: r.Operation, Firewall: r.Firewall, PreviousFirewall: r.PreviousFirewall}) ||
			r.PreviousFirewall.validate("ufw-delete") != nil || *r.PreviousFirewall == *r.Firewall {
			return denied
		}
		return r.Firewall.validate("ufw-add")
	}
	if r.Firewall != nil {
		if r != (Request{Operation: r.Operation, Firewall: r.Firewall}) {
			return denied
		}
		return r.Firewall.validate(r.Operation)
	}
	if r.DB != nil {
		if r != (Request{Operation: r.Operation, DB: r.DB}) {
			return denied
		}
		return r.DB.validate(r.Operation)
	}
	if r.Cron != nil {
		if r != (Request{Operation: r.Operation, Cron: r.Cron}) {
			return denied
		}
		return r.Cron.validate(r.Operation)
	}
	if r == (Request{Operation: "adminer"}) || r == (Request{Operation: "adminer-stop"}) {
		return nil
	}
	if r.Operation == "preview" && (r.Profile == "standard" || r.Profile == "full" || singleComponent(r.Profile)) && r.Unit == "" && r.Components == "" && r.Lines == 0 {
		return nil
	}
	if r.Operation == "expand" {
		if singleComponent(r.Profile) && r.Profile == r.Components && r.Unit == "" && r.Lines == 0 {
			return nil
		}
		if r.Unit != "" || r.Lines != 0 || (r.Profile != "standard" && r.Profile != "full") || r.Components == "" {
			return denied
		}
		catalog := " php mariadb "
		if r.Profile == "full" {
			catalog += "postgres redis ftp varnish "
		}
		for _, name := range strings.Split(r.Components, " ") {
			i := strings.Index(catalog, " "+name+" ")
			if i < 0 {
				return denied
			}
			catalog = catalog[i+len(name)+1:]
		}
		return nil
	}
	if r.Profile != "" || r.Components != "" || (!ApprovedService(r.Unit) && !appUnit.MatchString(r.Unit) && RedisUnitID(r.Unit) == 0) {
		return denied
	}
	switch r.Operation {
	case "status":
		if r.Lines == 0 {
			return nil
		}
	case "logs":
		if r.Lines > 0 && r.Lines <= 1000 {
			return nil
		}
	case "start", "stop", "restart", "reload", "enable", "disable":
		if (r.Operation == "stop" || r.Operation == "disable") && (r.Unit == "fail2ban" || RedisUnitID(r.Unit) != 0) {
			return denied
		}
		if r.Lines == 0 {
			return nil
		}
	}
	return denied
}

func decode(b []byte) (Request, error) {
	var r Request
	if len(b) == 0 || len(b) > maxRequest {
		return r, denied
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&r) != nil || d.Decode(new(any)) != io.EOF {
		return r, denied
	}
	if len(b) > 8192 && r.TLS == nil && r.Docker == nil {
		return r, denied
	}
	return r, r.validate()
}

type limited struct{ buf bytes.Buffer }

func (w *limited) Write(b []byte) (int, error) {
	n := len(b)
	if left := maxOutput - w.buf.Len(); n > left {
		b = b[:left]
	}
	w.buf.Write(b)
	return n, nil
}

type response struct {
	Output string
	Failed bool
}

func (r Request) needsDescriptor() bool {
	return r.LogExport != nil || r.Package != nil || r.Operation == "expand" || r.Operation == "site-archive" || r.Operation == "site-files" || r.Operation == "site-restore" || r.Operation == "site-import" || r.Docker != nil && r.Docker.Job.TransferPipe()
}

func execute(r Request, lock *os.File) response {
	if r.validate() != nil || r.needsDescriptor() != (lock != nil) {
		return response{Failed: true}
	}
	timeout := 45 * time.Second
	if r.Docker != nil {
		timeout = 41 * time.Minute
	}
	if r.Operation == "site-purge" {
		timeout = 5 * time.Minute
	}
	if r.Access != nil || r.Operation == "panel-domain" || r.Operation == "tls-issue" || r.Operation == "tls-renew" || r.Operation == "site-git" {
		timeout = 3 * time.Minute
	}
	if r.Operation == "runtime-prepare" || r.Operation == "site-git" && r.Git != nil && r.Git.BuildPreset != "" {
		timeout = 10 * time.Minute
	}
	if lock != nil {
		timeout = time.Hour
	}
	if r.LogExport != nil || r.Docker != nil && r.Docker.Job.Download {
		timeout = 95 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if r.Operation == "timezone" {
		return syncTimezone(ctx, r.Timezone)
	}
	if r.Relay != nil {
		return r.Relay.apply(ctx, r.Operation)
	}
	if r.Docker != nil {
		return r.Docker.apply(ctx, lock)
	}
	if r.LogExport != nil {
		info, err := lock.Stat()
		if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
			return response{Failed: true}
		}
		if r.Log != nil {
			return r.exportSiteLog(ctx, lock)
		}
	}
	if r.Log != nil {
		return r.siteLog(ctx)
	}
	if r.Unit != "" && !service.MatchString(r.Unit) && !appUnit.MatchString(r.Unit) {
		if !verifiedUnit(ctx, r.Unit, RedisUnitID(r.Unit)) {
			return response{Failed: true}
		}
	}
	if strings.HasPrefix(r.Unit, "deploycp-php") {
		v := strings.TrimSuffix(strings.TrimPrefix(r.Unit, "deploycp-php"), "-fpm")
		if !PrivatePHP(v) || !matchesConfig(privateUnitFile(v), phpUnitText(v), false) {
			return response{Failed: true}
		}
	}
	if appUnit.MatchString(r.Unit) && !managedApp(ctx, r.Unit) {
		return response{Failed: true}
	}
	if r.LogExport != nil {
		return response{Failed: ExportJournal(ctx, lock, *r.LogExport, "-u", r.Unit+".service") != nil}
	}
	if r.Cron != nil {
		return response{Failed: withRegistry(func() error { return applyCron(r.Operation, *r.Cron) }) != nil}
	}
	if r.DB != nil {
		return response{Failed: r.DB.apply(ctx, r.Operation) != nil}
	}
	if r.Firewall != nil {
		if r.Operation == "ufw-replace" {
			return r.Firewall.change(ctx, r.Operation, r.PreviousFirewall)
		}
		return r.Firewall.apply(ctx, r.Operation)
	}
	if r.Redis != nil {
		return response{Failed: r.Redis.apply(ctx, r.Operation) != nil}
	}
	if r.Account != nil {
		return response{Failed: r.Account.apply(ctx) != nil}
	}
	if r.Archive != nil {
		return response{Failed: r.Archive.worker(ctx, lock, r.Operation) != nil}
	}
	if r.Site != nil {
		return r.Site.apply(ctx)
	}
	if r.Runtime != nil {
		if r.Operation == "runtime-prepare" {
			return r.Runtime.prepareManager(ctx)
		}
		if r.Operation == "runtime-edit" || r.Operation == "runtime-reset" {
			return r.Runtime.replace(ctx, r.Operation == "runtime-reset")
		}
		return r.Runtime.apply(ctx)
	}
	if r.TLS != nil {
		return r.TLS.apply(ctx, r.Operation)
	}
	if r.Git != nil {
		return r.Git.apply(ctx, r.Operation)
	}
	if r.Repair != nil {
		if r.Operation == "site-repair-check" {
			_, err := r.Repair.repairRecord()
			return response{Failed: err != nil}
		}
		return r.Repair.repair(ctx, r.Operation == "site-repair")
	}
	if r.FTP != nil {
		return r.FTP.apply(ctx, r.Operation)
	}
	if r.Data != nil {
		return response{Failed: r.Data.apply(ctx, lock) != nil}
	}
	if r.Restore != nil {
		return r.Restore.apply(ctx, lock)
	}
	if r.Package != nil {
		return r.Package.apply(ctx, r.Operation)
	}
	if r.Edit != nil {
		return r.Edit.apply(ctx, r.Operation)
	}
	if r.Retire != nil {
		return r.Retire.apply(ctx, r.Operation)
	}
	if r.Update != nil {
		return r.Update.apply(ctx)
	}
	if r.Alias != nil {
		return r.Alias.apply(ctx, r.Operation)
	}
	if r.SSH != nil {
		return r.SSH.apply(ctx, r.Operation)
	}
	if r.Forward != nil {
		return r.Forward.apply(ctx, r.Operation)
	}
	if r.Rule != nil {
		return r.Rule.apply(ctx, r.Operation)
	}
	if r.Masquerade != nil {
		if r.Operation == "ftp-config-repair" {
			return response{Failed: r.Masquerade.repair(ctx) != nil}
		}
		return response{Failed: r.Masquerade.apply(ctx) != nil}
	}
	if r.Cache != nil {
		return r.Cache.apply(ctx)
	}
	if r.Panel != nil {
		return response{Failed: r.Panel.apply(ctx) != nil}
	}
	if r.Access != nil {
		return r.Access.apply(ctx, r.Operation)
	}
	var cmd *exec.Cmd
	switch r.Operation {
	case "adminer-stop":
		cmd = exec.CommandContext(ctx, "/usr/bin/systemctl", "stop", "deploycp-dbui.service")
	case "adminer":
		cmd = exec.CommandContext(ctx, "/usr/bin/systemctl", "start", "deploycp-dbui.service")
	case "preview":
		script := "set -euo pipefail\n" + linuxscripts.Profiles + "\n" + `units="$(systemctl list-unit-files --type=service --no-legend --no-pager)"
[[ -n "$units" ]]
profile_select "$1"
profile_missing
echo "${missing[*]}"
profile_review`
		cmd = exec.CommandContext(ctx, "/bin/bash", "-c", script, "deploycp-preview", r.Profile)
	case "expand":
		// Only compiled-in code is executed. profile_expand rechecks the installed
		// package inventory and the entire approved component list before writes.
		script := "set -euo pipefail\n" + linuxscripts.Profiles + "\n" + `(profile_expand "$1" "$2") 3>&-`
		cmd = exec.CommandContext(ctx, "/bin/bash", "-c", script, "deploycp-profile", r.Profile, r.Components)
		cmd.ExtraFiles = []*os.File{lock}
	case "status":
		cmd = exec.CommandContext(ctx, "/usr/bin/systemctl", "show", "--property=ActiveState,UnitFileState,SubState,LoadState,FragmentPath", "--", r.Unit+".service")
	case "logs":
		cmd = exec.CommandContext(ctx, "/usr/bin/journalctl", "-u", r.Unit+".service", "-n", strconv.Itoa(r.Lines), "--no-pager")
	default:
		cmd = exec.CommandContext(ctx, "/usr/bin/systemctl", r.Operation, "--", r.Unit+".service")
	}
	cmd.Env = []string{"HOME=/root", "PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C", "SYSTEMD_PAGER=cat", "DEBIAN_FRONTEND=noninteractive"}
	cmd.Dir = "/"
	var out limited
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return response{Output: out.buf.String(), Failed: err != nil}
}
