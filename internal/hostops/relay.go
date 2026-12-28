package hostops

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"deploycp/internal/containers"
)

// One root-owned record per reserved host port. Disabled records survive
// container replacement. A pending change is never authorized at boot.
type RelayRecord struct {
	containers.Relay
	Domain   string
	Enabled  bool
	Pending  bool
	Revision string `json:",omitempty"`
	Status   string `json:",omitempty"`
}

type RelayRequest struct {
	SiteRef
	Revision     string
	Active       string
	Service      string
	Target, Port int
	Sources      []string
	Local        bool
}

func (q RelayRequest) config() RelayRecord {
	return RelayRecord{Relay: containers.Relay{ID: q.ID, Service: q.Service, Port: q.Port, Target: q.Target, Sources: q.Sources, Local: q.Local}, Domain: q.Domain}
}

func (q RelayRequest) validate(op string) error {
	if q.Local && op != "relay-add" && op != "relay-edit" && op != "relay-check" {
		return denied
	}
	switch op {
	case "relay-add", "relay-enable", "relay-edit":
		if len(q.Active) < 10 || len(q.Active) > 20 || strings.Trim(q.Active, "0123456789") != "" {
			return denied
		}
	default:
		if q.Active != "" {
			return denied
		}
	}
	switch op {
	case "relay-enable", "relay-disable", "relay-edit", "relay-remove":
		if q.Revision == "" || len(q.Revision) > 64 {
			return denied
		}
	default:
		if q.Revision != "" {
			return denied
		}
	}
	if op == "relay-reservation" && q.SiteRef == (SiteRef{}) && q.Port > 0 && q.Port <= 65535 && q.Service == "" && q.Target == 0 && len(q.Sources) == 0 {
		return nil
	}
	if op == "relay-list" && (q.SiteRef == (SiteRef{}) || q.valid()) && q.Service == "" && q.Target == 0 && q.Port == 0 && len(q.Sources) == 0 {
		return nil
	}
	if !q.valid() || q.Port < 1024 || q.Port > 65535 || q.Port == 2024 {
		return denied
	}
	switch op {
	case "relay-add", "relay-edit":
		if q.config().Valid() {
			return nil
		}
	case "relay-disable", "relay-enable", "relay-remove", "relay-check":
		if q.Service == "" && q.Target == 0 && len(q.Sources) == 0 {
			return nil
		}
	}
	return denied
}

func relayFile(port int) string      { return fmt.Sprintf("%s/relay-%d.json", recordsDir, port) }
func relayReserved(port int) bool    { _, e := os.Lstat(relayFile(port)); return !os.IsNotExist(e) }
func (r RelayRecord) name() string   { return fmt.Sprintf("deploycp-relay-%d", r.Port) }
func (r RelayRecord) file() string   { return "/etc/systemd/system/" + r.name() + ".service" }
func (r RelayRecord) encode() string { r.Status = ""; b, _ := json.Marshal(r); return string(b) }

// Every write changes the revision, including removal followed by reuse
// of the same port. Compare under the registry lock before any side effects.
func (r RelayRecord) revision() string {
	if r.Revision == "" {
		return "initial"
	}
	return r.Revision
}
func (r RelayRecord) save() error {
	r.Revision = rand.Text()
	return replaceFile(relayFile(r.Port), r.encode(), 0600)
}
func (r RelayRecord) ref() SiteRef { return SiteRef{ID: r.ID, Domain: r.Domain} }

func loadRelay(path string) (RelayRecord, error) {
	var r RelayRecord
	b, e := os.ReadFile(path)
	if e != nil || json.Unmarshal(b, &r) != nil || !r.Valid() || !r.ref().valid() || path != relayFile(r.Port) || !matchesConfig(path, r.encode(), false) {
		return RelayRecord{}, denied
	}
	return r, nil
}

func relayRecords(ref SiteRef) ([]RelayRecord, error) {
	records := []RelayRecord{}
	files, e := filepath.Glob(recordsDir + "/relay-*.json")
	if e != nil {
		return nil, e
	}
	for _, path := range files {
		r, e := loadRelay(path)
		if e != nil {
			return nil, e
		}
		if ref.ID == 0 || ref == r.ref() {
			records = append(records, r)
		}
	}
	return records, nil
}

func (r RelayRecord) unit() string {
	return fmt.Sprintf(`[Unit]
Description=DeployCP Docker TCP relay %d
After=network.target ufw.service
StartLimitIntervalSec=0
[Service]
Type=notify
NotifyAccess=all
FileDescriptorStoreMax=1
User=deploycp-docker
Group=deploycp-docker
Environment=HOME=/var/lib/deploycp-docker
LoadCredential=relay:%s
ExecStartPre=+/opt/deploycp/bin/deploycp docker-relay-verify %d
ExecStart=/opt/deploycp/bin/deploycp docker-relay
Restart=on-failure
RestartSec=15
TimeoutStartSec=20
TimeoutStopSec=5
NoNewPrivileges=yes
PrivateTmp=yes
ProtectSystem=strict
CapabilityBoundingSet=
UMask=0077
[Install]
WantedBy=multi-user.target
`, r.Port, relayFile(r.Port), r.Port)
}

func (r RelayRecord) ownsUnit(ctx context.Context) bool {
	return matchesConfig(r.file(), r.unit(), false) && verifiedUnit(ctx, r.name(), 0)
}

// systemd invokes this before every start, including boot and recovery.
// No listener runs as root. Refuse stale units, sites or firewall state.
func VerifyRelay(value string) error {
	port, e := strconv.Atoi(value)
	if e != nil || os.Geteuid() != 0 || strconv.Itoa(port) != value || rootDir(recordsDir) != nil {
		return denied
	}
	r, e := loadRelay(relayFile(port))
	if e != nil || !r.Enabled || r.Pending {
		return denied
	}
	s, e := r.ref().load()
	if e != nil || s.Disabled || s.Kind != "docker" || !s.ContainerProxy {
		return denied
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if !r.ownsUnit(ctx) || checkRelayReservations(ctx, port) != nil {
		return denied
	}
	if r.Local {
		return nil
	}
	added, e := relayFirewall(ctx, true)
	if e != nil {
		return e
	}
	_, e = r.ownedRules(added, true)
	return e
}

// A removed unit file can leave a process running in systemd's cached
// unit. Never treat ENOENT alone as proof that its port can be released.
func relayUnitAbsent(info string) bool {
	props := map[string]string{}
	for line := range strings.Lines(info) {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		props[k] = v
	}
	return props["LoadState"] == "not-found" && props["ActiveState"] == "inactive" && props["MainPID"] == "0" && props["FragmentPath"] == "" && props["DropInPaths"] == ""
}

func (r RelayRecord) unitAbsent(ctx context.Context) bool {
	if _, err := os.Lstat(r.file()); !os.IsNotExist(err) || trustedParent(r.file()) != nil {
		return false
	}
	out, err := command(ctx, "/usr/bin/systemctl", "show", "--property=LoadState,ActiveState,MainPID,FragmentPath,DropInPaths", "--", r.name()+".service").Output()
	return err == nil && relayUnitAbsent(string(out))
}

func (r RelayRecord) stop(ctx context.Context, remove bool) error {
	if r.Local {
		if err := revokeForwards(ctx, func(g ForwardRequest, t ForwardTarget) bool {
			return g.SiteRef == r.ref() && t.Kind == "relay" && t.Port == r.Port
		}); err != nil {
			return err
		}
	}
	if !r.Enabled && !r.Pending {
		// Disabled reservations own no rules or units. An operator may have
		// added an unrelated rule since the relay was disabled.
		if remove {
			return os.Remove(relayFile(r.Port))
		}
		return nil
	}
	r.Pending = true
	r.Enabled = false
	if e := r.save(); e != nil {
		return e
	}
	if _, err := os.Lstat(r.file()); !os.IsNotExist(err) {
		if !matchesConfig(r.file(), r.unit(), false) {
			return denied
		}
		if !r.ownsUnit(ctx) && (system(ctx, "daemon-reload") != nil || !r.ownsUnit(ctx)) {
			return denied
		}
		if system(ctx, "stop", r.name()+".service") != nil || system(ctx, "disable", r.name()+".service") != nil {
			return denied
		}
		if os.Remove(r.file()) != nil || system(ctx, "daemon-reload") != nil {
			return denied
		}
	}
	if !r.unitAbsent(ctx) {
		return errors.New("relay service is still loaded. Verify its unit and stop it before retrying cleanup")
	}
	if err := r.policy(ctx, false); err != nil {
		return err
	}
	if remove {
		return os.Remove(relayFile(r.Port))
	}
	r.Pending = false
	return r.save()
}

// Bind without listening so neither preflight nor rule installation can
// complete a client handshake. Leave the final authoritative bind to systemd's worker.
func reserveRelayPort(port int) (*os.File, error) {
	syscall.ForkLock.RLock()
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err == nil {
		syscall.CloseOnExec(fd)
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), "relay-port")
	if syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1) != nil || syscall.Bind(fd, &syscall.SockaddrInet4{Port: port}) != nil {
		file.Close()
		return nil, errRelayBusy
	}
	return file, nil
}

// Check the deployment the administrator saw before taking down a working
// relay for an edit. The connector checks the project again on every restart.
func (r *RelayRecord) prepare(ctx context.Context, active string) error {
	job := DockerRequest{SiteRef: r.ref(), Job: containers.Request{Action: "check", ID: r.ID}}
	return r.bindDeployment(job.apply(ctx, nil), active)
}

func (r *RelayRecord) bindDeployment(result response, active string) error {
	var summary containers.Summary
	if result.Failed || json.Unmarshal([]byte(result.Output), &summary) != nil || summary.Active == "" || summary.Active != active {
		return errors.New("the deployment changed or is unavailable. Refresh and review the service before retrying")
	}
	if !slices.ContainsFunc(summary.Rows, func(row containers.Row) bool {
		return row.Name == r.Service && !row.Job && row.Desired && row.State == "running" && row.Health != "unhealthy"
	}) {
		return errors.New("the selected Docker service must be running and healthy. Refresh and retry")
	}
	r.Project = summary.Options.RelayProject()
	return nil
}

func (r RelayRecord) start(ctx context.Context, create bool) (err error) {
	if err = checkRelayPort(ctx, r.Port, r.Local); err != nil {
		return err
	}
	if !r.unitAbsent(ctx) {
		return errRelayBusy
	}
	// Hold the wildcard bind during rule installation. The service must
	// independently bind the same port and prove a live target before READY.
	ln, e := reserveRelayPort(r.Port)
	if e != nil {
		return errRelayBusy
	}
	defer ln.Close()
	r.Pending = true
	r.Enabled = false
	if create {
		r.Revision = rand.Text()
		err = publish(relayFile(r.Port), r.encode(), 0600, 0)
	} else {
		err = r.save()
	}
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			rollback(func(c context.Context) {
				if r.stop(c, create) != nil {
					err = errors.New("relay setup failed and cleanup is pending. Check service status and retry removal")
				}
			})
		}
	}()
	if err = r.policy(ctx, true); err != nil {
		return err
	}
	if publish(r.file(), r.unit(), 0644, 0) != nil || system(ctx, "daemon-reload") != nil || !r.ownsUnit(ctx) {
		return errors.New("could not verify the managed relay service")
	}
	r.Enabled = true
	r.Pending = false
	if err = r.save(); err != nil {
		return err
	}
	ln.Close()
	if system(ctx, "enable", "--now", r.name()+".service") != nil || system(ctx, "is-active", "--quiet", r.name()) != nil {
		return errors.New("could not start relay. Check the running service, TCP port and rootless Docker namespace")
	}
	return nil
}

func changeSiteRelays(ctx context.Context, ref SiteRef, remove bool, keepProject string) error {
	rs, e := relayRecords(ref)
	if e != nil {
		return e
	}
	for _, r := range rs {
		if keepProject != "" && r.Project == keepProject {
			continue
		}
		if remove || r.Enabled || r.Pending {
			if e = r.stop(ctx, remove); e != nil {
				return e
			}
		}
	}
	return nil
}

func (q RelayRequest) change(ctx context.Context, op string) error {
	s, e := q.SiteRef.load()
	if e != nil || s.Kind != "docker" {
		return denied
	}
	exists := relayReserved(q.Port)
	if op == "relay-add" || op == "relay-check" {
		if exists {
			return errRelayBusy
		}
		if s.Disabled || !s.ContainerProxy {
			return errors.New("deploy and enable the Docker application first")
		}
		if op == "relay-check" {
			if err := checkRelayPort(ctx, q.Port, q.Local); err != nil {
				return err
			}
			ln, err := reserveRelayPort(q.Port)
			if err != nil {
				return errRelayBusy
			}
			return ln.Close()
		}
		next := q.config()
		if err := next.prepare(ctx, q.Active); err != nil {
			return err
		}
		return next.start(ctx, true)
	}
	old, e := loadRelay(relayFile(q.Port))
	if !exists || e != nil || old.ref() != q.SiteRef {
		return denied
	}
	if old.revision() != q.Revision {
		return errors.New("the relay changed. Refresh and review the current settings before retrying")
	}
	if op == "relay-disable" || op == "relay-remove" {
		return old.stop(ctx, op == "relay-remove")
	}
	if s.Disabled || !s.ContainerProxy {
		return errors.New("deploy and enable the Docker application first")
	}
	if op == "relay-enable" && old.Enabled && !old.Pending {
		return denied
	}
	if old.Pending {
		return errors.New("finish removing the interrupted relay before changing it")
	}
	if op == "relay-edit" && (old.Service != q.Service || old.Local != q.Local) {
		return denied
	}
	next := old
	if op == "relay-edit" {
		// An unchanged edit must preserve the revision, listener and SSH grants.
		if old.Target == q.Target && slices.Equal(old.Sources, q.Sources) {
			return nil
		}
		next.Target, next.Sources = q.Target, q.Sources
		if !old.Enabled {
			return next.save()
		}
	}
	if err := next.prepare(ctx, q.Active); err != nil {
		return err
	}
	if old.Enabled {
		if old.Project != next.Project {
			return errors.New("the project changed. Disable the relay before enabling it on this project")
		}
		if err := old.stop(ctx, false); err != nil {
			return err
		}
	}
	if err := next.start(ctx, false); err != nil {
		return fmt.Errorf("%w. Check relay status before enabling it again", err)
	}
	return nil
}

func (q RelayRequest) apply(ctx context.Context, op string) response {
	if op == "relay-reservation" {
		if !relayReserved(q.Port) {
			return response{Output: "[]"}
		}
		r, e := loadRelay(relayFile(q.Port))
		if e != nil {
			return response{Failed: true}
		}
		r.Sources = nil
		b, _ := json.Marshal([]RelayRecord{r})
		return response{Output: string(b)}
	}
	if op == "relay-list" {
		rows, e := relayRecords(q.SiteRef)
		if e != nil {
			return response{Failed: true}
		}
		var added string
		var policyErr error
		for i, r := range rows {
			status := "Disabled"
			if r.Pending {
				status = "Cleanup pending"
			} else if r.Enabled {
				status = "Suspended"
				if !r.Local && added == "" && policyErr == nil {
					added, policyErr = relayFirewall(ctx, true)
				}
				var ruleErr error
				if !r.Local {
					_, ruleErr = r.ownedRules(added, true)
				}
				if !r.Local && (ruleErr != nil || policyErr != nil) {
					status = "Check firewall"
				} else if system(ctx, "is-active", "--quiet", r.name()) == nil {
					status = "Active"
				}
			}
			rows[i].Revision = r.revision()
			rows[i].Status = status
		}
		b, e := json.Marshal(rows)
		if e != nil || len(b) >= maxOutput {
			return response{Failed: true}
		}
		return response{Output: string(b)}
	}
	err := withRegistry(func() error { return q.change(ctx, op) })
	if err != nil {
		msg := "could not verify relay ownership or host state. Refresh and retry"
		if !errors.Is(err, denied) && !strings.ContainsAny(err.Error(), "/\n") {
			msg = err.Error()
		}
		return response{Failed: true, Output: msg}
	}
	return response{}
}
