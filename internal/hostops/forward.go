package hostops

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const forwardDir = "/etc/ssh/deploycp-forwarding.d"

type ForwardTarget struct {
	Kind     string
	Port     int
	Name     string
	Resource uint
	Revision string
}

type ForwardRequest struct {
	SiteRef
	Login
	Targets  []ForwardTarget
	Previous string `json:",omitempty"`
}

// Revision binds the reviewed policy to the actual site and Linux login.
// The write precondition is never part of the persisted OpenSSH snippet.
func (q ForwardRequest) Revision() string {
	q.Previous = ""
	if len(q.Targets) == 0 {
		q.Targets = nil
	}
	b, _ := json.Marshal(q)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func (t ForwardTarget) Valid() bool {
	if t.Port < 1024 || t.Port > 65535 || t.Port == 2024 {
		return false
	}
	switch t.Kind {
	case "relay":
		return t.Name == "" && t.Resource == 0 && len(t.Revision) > 0 && len(t.Revision) <= 64 && !strings.ContainsAny(t.Revision, "\n\r")
	case "runtime":
		return t.Name == "" && t.Resource == 0 && t.Revision == ""
	case "redis":
		return t.Port >= 6380 && t.Resource != 0 && t.Name == "" && t.Revision == ""
	case "mariadb", "postgres":
		return t.Resource != 0 && allowedIdentifier(t.Name) && t.Revision == "" && (t.Kind == "mariadb" && t.Port == 3306 || t.Kind == "postgres" && t.Port == 5432)
	}
	return false
}

func (q ForwardRequest) validate(op string) error {
	if !q.validGrant() {
		return denied
	}
	if op == "ssh-forward-list" && len(q.Targets) == 0 && q.Previous == "" {
		return nil
	}
	if op != "ssh-forward-set" || len(q.Previous) != 64 {
		return denied
	}
	return nil
}

func (q ForwardRequest) validGrant() bool {
	if !q.valid() || !q.validName() || q.UID < 1000 || q.GID < 1000 || len(q.Targets) > 16 {
		return false
	}
	seen := map[int]bool{}
	for _, t := range q.Targets {
		if !t.Valid() || seen[t.Port] {
			return false
		}
		seen[t.Port] = true
	}
	return true
}

// Resolve managed resources again under the same lock as removal and port changes.
func (t ForwardTarget) available(s siteRecord) bool {
	if s.Disabled || !t.Valid() {
		return false
	}
	switch t.Kind {
	case "runtime":
		return s.Runtime != nil && s.Runtime.SiteRef == s.SiteRef && s.Kind == s.Runtime.Kind && s.Port == t.Port && s.Runtime.Port == t.Port
	case "relay":
		r, e := loadRelay(relayFile(t.Port))
		return e == nil && s.ContainerProxy && s.Kind == "docker" && r.ref() == s.SiteRef && r.Local && r.Enabled && !r.Pending && r.revision() == t.Revision
	case "redis":
		b, e := os.ReadFile(fmt.Sprintf("%s/deploycp-redis-%d.conf", recordsDir, t.Resource))
		return e == nil && strings.HasPrefix(string(b), fmt.Sprintf("bind 127.0.0.1\nprotected-mode yes\nport %d\n", t.Port))
	case "mariadb", "postgres":
		b, e := os.ReadFile(recordsDir + "/db-" + t.Kind + "-" + t.Name)
		return e == nil && allowedIdentifier(string(b))
	}
	return false
}

func forwardFile(name string) string { return forwardDir + "/" + name + ".conf" }

// A pre-existing conflict must never turn into access to another app.
func (t ForwardTarget) conflicts(site SiteRef) bool {
	if panelIPReserved(t.Port) || t.Kind != "relay" && relayReserved(t.Port) {
		return true
	}
	if t.Kind != "mariadb" && t.Kind != "postgres" && managedSQLPort(t.Port) {
		return true
	}
	var runtimeOwner SiteRef
	var redisID uint
	if t.Kind == "runtime" {
		runtimeOwner = site
	}
	if t.Kind == "redis" {
		redisID = t.Resource
	}
	return otherServiceOwnsPort(t.Port, runtimeOwner, redisID)
}

func (q ForwardRequest) path() string { return forwardFile(q.User) }

// OpenSSH matches by username. Never let a recreated login inherit a
// leftover exception, even before the account is unlocked.
func unusedForwardName(name string) bool {
	_, err := os.Lstat(forwardFile(name))
	return os.IsNotExist(err)
}
func (q ForwardRequest) destinations() string {
	var values []string
	for _, t := range q.Targets {
		values = append(values, "127.0.0.1:"+strconv.Itoa(t.Port))
	}
	return strings.Join(values, " ")
}

// Keep ownership metadata and the effective grant in a single atomic file.
func (q ForwardRequest) config() string {
	data, _ := json.Marshal(q)
	return fmt.Sprintf(`# %s
Match User %s Group %s
	DisableForwarding no
	AllowTcpForwarding local
	PermitOpen %s
	AllowStreamLocalForwarding no
	AllowAgentForwarding no
	PermitTunnel no
	X11Forwarding no
Match all
`, data, q.User, transferGroup, q.destinations())
}

func readForward(path string) (ForwardRequest, error) {
	var q ForwardRequest
	if !trustedReleaseFile(path) {
		return q, denied
	}
	b, e := os.ReadFile(path)
	line, _, _ := strings.Cut(string(b), "\n")
	if e != nil || !strings.HasPrefix(line, "# ") || json.Unmarshal([]byte(line[2:]), &q) != nil || q.Previous != "" || len(q.Targets) == 0 || path != q.path() || !matchesConfig(path, q.config(), false) {
		return q, denied
	}
	if !q.validGrant() {
		return q, denied
	}
	return q, nil
}

func eachForward(fn func(ForwardRequest) error) error {
	_, e := os.Lstat(forwardDir)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil || rootDir(forwardDir) != nil {
		return denied
	}
	entries, e := os.ReadDir(forwardDir)
	if e != nil {
		return e
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".conf") {
			continue
		}
		q, e := readForward(filepath.Join(forwardDir, entry.Name()))
		if e != nil {
			return e
		}
		if e = fn(q); e != nil {
			return e
		}
	}
	return nil
}

// Check the entire wildcard include before an install or upgrade activates
// it. A restored file must still belong to the same restricted account.
func VerifyForwardingFiles() error {
	return eachForward(func(q ForwardRequest) error {
		s, err := q.SiteRef.ownedRecord()
		if err != nil || !s.ownsLogin(q.Login) || !RestrictedLogin(q.User, q.Home(), q.UID, q.GID) {
			return denied
		}
		for _, target := range q.Targets {
			if !target.available(s) || target.conflicts(q.SiteRef) {
				return denied
			}
		}
		return nil
	})
}

func (q ForwardRequest) effective(policy string) bool {
	if len(q.Targets) == 0 {
		return restrictedPolicy(policy)
	}
	lines := strings.Split(policy, "\n")
	for _, line := range []string{
		"forcecommand " + restricted, "passwordauthentication yes", "disableforwarding no",
		"allowtcpforwarding local", "permitopen " + q.destinations(),
		"allowstreamlocalforwarding no", "allowagentforwarding no", "permittunnel no", "x11forwarding no",
	} {
		if !slices.Contains(lines, line) {
			return false
		}
	}
	return true
}

func reloadForwarding(ctx context.Context) error {
	for _, name := range []string{"ssh", "sshd"} {
		if system(ctx, "reload", name+".service") == nil {
			return nil
		}
		state := func(unit string) string {
			b, e := command(ctx, "/usr/bin/systemctl", "show", unit, "-p", "SubState", "--value").Output()
			if e != nil {
				return ""
			}
			return strings.TrimSpace(string(b))
		}
		if state(name+".socket") == "listening" && state(name+".service") == "dead" {
			return nil
		}
	}
	return denied
}

// sshd keeps the original permissions for the lifetime of a multiplexed
// connection. Close only this login's SSH children, never a site service.
func disconnectSSH(ctx context.Context, uid int) error {
	err := command(ctx, "/usr/bin/pkill", "-KILL", "-u", strconv.Itoa(uid), "-x", "sshd|sshd-session").Run()
	if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() == 1 {
		return nil
	}
	return err
}

func (q ForwardRequest) save(ctx context.Context, old ForwardRequest) (err error) {
	if !RestrictedLogin(q.User, q.Home(), q.UID, q.GID) {
		return denied
	}
	if len(q.Targets) == 0 {
		if len(old.Targets) == 0 {
			return nil
		}
		err = os.Remove(q.path())
	} else {
		err = replaceFile(q.path(), q.config(), 0600)
	}
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			rollback(func(c context.Context) {
				if len(old.Targets) == 0 {
					_ = os.Remove(q.path())
				} else {
					_ = replaceFile(old.path(), old.config(), 0600)
				}
				_ = reloadForwarding(c)
			})
		}
	}()
	if command(ctx, "/usr/sbin/sshd", "-t").Run() != nil {
		return denied
	}
	policy, e := command(ctx, "/usr/sbin/sshd", "-T", "-C", "user="+q.User+",host=localhost,addr=127.0.0.1").Output()
	if e != nil || !q.effective(string(policy)) {
		return denied
	}
	if err = reloadForwarding(ctx); err != nil {
		return err
	}
	if len(old.Targets) > 0 {
		return disconnectSSH(ctx, q.UID)
	}
	return nil
}

func (q ForwardRequest) apply(ctx context.Context, op string) response {
	var result string
	err := withRegistry(func() error {
		s, e := q.SiteRef.ownedRecord()
		if e != nil {
			return denied
		}
		if !s.ownsLogin(q.Login) {
			return denied
		}
		if len(q.Targets) > 0 {
			if !matchesConfig(s.config(), s.nginx(), false) {
				return denied
			}
			ssh := protectedSSHPorts(ctx)
			for _, t := range q.Targets {
				if !sshPortFree(ssh, strconv.Itoa(t.Port)) || !t.available(s) || t.conflicts(s.SiteRef) {
					return denied
				}
			}
		}
		if rootDir("/etc/ssh") != nil {
			return denied
		}
		if len(q.Targets) > 0 {
			if e = os.Mkdir(forwardDir, 0700); e != nil && !os.IsExist(e) {
				return e
			}
		} else if _, e = os.Lstat(forwardDir); os.IsNotExist(e) {
			if op == "ssh-forward-set" && q.Previous != q.Revision() {
				return denied
			}
			result = "[]"
			return nil
		}
		if rootDir(forwardDir) != nil {
			return denied
		}
		old := ForwardRequest{SiteRef: q.SiteRef, Login: q.Login}
		if _, e = os.Lstat(q.path()); !os.IsNotExist(e) {
			old, e = readForward(q.path())
			if e != nil || old.SiteRef != q.SiteRef || old.Login != q.Login {
				return denied
			}
		}
		if op == "ssh-forward-list" {
			b, _ := json.Marshal(old.Targets)
			result = string(b)
			return nil
		}
		if q.Previous != old.Revision() {
			return denied
		}
		q.Previous = ""
		if slices.Equal(q.Targets, old.Targets) {
			return nil
		}
		// A reservation alone does not establish that a relay is serving
		// this port. Keep revocation available during a service outage.
		for _, target := range q.Targets {
			if target.Kind == "relay" && !slices.Contains(old.Targets, target) {
				relay, err := loadRelay(relayFile(target.Port))
				if err != nil || !relay.ownsUnit(ctx) || system(ctx, "is-active", "--quiet", relay.name()) != nil {
					return denied
				}
			}
		}
		return q.save(ctx, old)
	})
	return response{Output: result, Failed: err != nil}
}

// A stopped service may have no listener while SSH still permits the port.
// Do not let a newly assigned service inherit those permissions.
func forwardPortReserved(port int) bool {
	return eachForward(func(q ForwardRequest) error {
		for _, t := range q.Targets {
			if t.Port == port {
				return denied
			}
		}
		return nil
	}) != nil
}

// Call under withRegistry before releasing any destination or user.
func revokeForwards(ctx context.Context, match func(ForwardRequest, ForwardTarget) bool) error {
	return eachForward(func(old ForwardRequest) error {
		next := old
		next.Targets = slices.DeleteFunc(slices.Clone(old.Targets), func(t ForwardTarget) bool { return match(old, t) })
		if len(next.Targets) == len(old.Targets) {
			return nil
		}
		return next.save(ctx, old)
	})
}
