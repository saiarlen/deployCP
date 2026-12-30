package hostops

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

func (r Retire) login() Login { return Login{r.User, r.UID, r.GID} }
func (r Retire) matches(s siteRecord) bool {
	return r.SiteRef == s.SiteRef && r.login() == (Login{s.User, s.UID, s.GID})
}
func (r Retire) stagedHome() string { return sites + ".retired/" + r.name() }
func missing(path string) bool      { _, e := os.Lstat(path); return os.IsNotExist(e) }

// A non-secret receipt survives a lost host response or a failed SQLite
// commit. Only the exact original request can resume a staged purge.
func (r Retire) receipt() string { return r.record() + ".purge" }

// A legacy CLI cleanup must never consume a web deletion's receipt.
type purgeMarker struct {
	Retire
	Legacy bool
}

func (r Retire) pending() bool { return r.matchesReceipt(false) }
func (r Retire) matchesReceipt(legacy bool) bool {
	b, e := os.ReadFile(r.receipt())
	var original purgeMarker
	return e == nil && json.Unmarshal(b, &original) == nil && original.Retire == r && original.Legacy == legacy
}
func (r Retire) begin(legacy bool) error {
	b, _ := json.Marshal(purgeMarker{r, legacy})
	return publish(r.receipt(), string(b), 0600, 0)
}

// Refuse a mounted subtree, including a bind mount on the same device.
// Site paths are generated from validated domains or numeric IDs.
func unmounted(path string) bool {
	b, e := os.ReadFile("/proc/self/mountinfo")
	if e != nil || len(b) == 0 {
		return false
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || f[4] == path || strings.HasPrefix(f[4], path+"/") {
			return false
		}
	}
	return true
}

func (r Retire) archived() (siteRecord, error) {
	var s siteRecord
	b, e := os.ReadFile(r.record() + ".retired")
	if e != nil || json.Unmarshal(b, &s) != nil || !r.matches(s) || len(s.Logins) != 0 || !missing(r.record()) || !missing(r.config()) || trustedParent(r.stagedHome()) != nil {
		return s, denied
	}
	return s, nil
}

func (r Retire) locked() bool { return r.expiredAt(r.stagedHome()) }

func (r Retire) expiredAt(home string) bool {
	u, err := user.Lookup(r.User)
	if err != nil || !r.login().exclusive(home) {
		return false
	}
	groups, err := u.GroupIds()
	if err != nil {
		return false
	}
	for _, gid := range groups {
		if gid != u.Gid {
			g, err := user.LookupGroupId(gid)
			if err != nil || g.Name != transferGroup {
				return false
			}
		}
	}
	shadow, e := os.ReadFile("/etc/shadow")
	if e != nil {
		return false
	}
	for _, line := range strings.Split(string(shadow), "\n") {
		f := strings.Split(line, ":")
		if len(f) == 9 && f[0] == r.User && strings.HasPrefix(f[1], "!") && f[7] == "1" {
			if home == r.Home() {
				// exclusive already checked the original restricted shell.
				return true
			}
			data, e := os.ReadFile("/etc/passwd")
			if e != nil {
				return false
			}
			for _, row := range strings.Split(string(data), "\n") {
				if strings.HasPrefix(row, r.User+":") {
					return strings.HasSuffix(row, ":"+r.stagedHome()+":/usr/sbin/nologin")
				}
			}
		}
	}
	return false
}

// A worker can exit between the home rename, registry rename and usermod.
// Only complete that transition for the exact expired account and staged tree.
func (r Retire) resumeStage(ctx context.Context, check bool) error {
	path := r.stagedHome()
	if !r.pending() || !missing(r.Home()) || !missing(r.config()) || trustedParent(path) != nil || !unmounted(path) {
		return denied
	}
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() || st.Sys().(*syscall.Stat_t).Uid != uint32(r.UID) {
		return denied
	}
	retired := r.record() + ".retired"
	if !missing(r.record()) {
		var s siteRecord
		data, err := os.ReadFile(r.record())
		if err != nil || json.Unmarshal(data, &s) != nil || !r.matches(s) || len(s.Logins) != 0 || !missing(retired) || !r.expiredAt(r.Home()) {
			return denied
		}
		if check {
			return nil
		}
		if err := os.Rename(r.record(), retired); err != nil {
			return err
		}
	}
	if _, err := r.archived(); err != nil {
		return err
	}
	if r.locked() {
		return nil
	}
	if !r.expiredAt(r.Home()) {
		return denied
	}
	if check {
		return nil
	}
	return command(ctx, "/usr/sbin/usermod", "-d", path, "-s", "/usr/sbin/nologin", "--", r.User).Run()
}

func (r Retire) finish(ctx context.Context, legacy bool) error {
	if !r.matchesReceipt(legacy) || !missing(r.record()) {
		return denied
	}
	if missing(r.record()+".retired") && missing(r.stagedHome()) {
		return nil
	}
	s, e := r.archived()
	if e != nil {
		return e
	}
	path := r.stagedHome()
	if !missing(path) {
		st, err := os.Lstat(path)
		if err != nil || !st.IsDir() || st.Sys().(*syscall.Stat_t).Uid != uint32(r.UID) || !unmounted(path) || !r.locked() || stopLoginProcesses(ctx, r.UID) != nil {
			return denied
		}
		if err = os.RemoveAll(path); err != nil {
			return err
		}
	}
	if err := s.removeSiteArtifacts(); err != nil {
		return err
	}
	if _, e = user.Lookup(r.User); e == nil {
		if !r.locked() {
			return denied
		}
		if e = r.login().release(ctx, path); e != nil {
			return e
		}
	} else if e = r.login().finishRelease(ctx); e != nil {
		return e
	}
	return removeKnown(r.record() + ".retired")
}

var rotation = regexp.MustCompile(`^(\.[0-9]+|-[0-9]{8})?(\.gz)?$`)

func (s siteRecord) removeSiteArtifacts() error {
	if s.LogID != "" {
		if !logToken.MatchString(s.LogID) {
			return denied
		}
		if !missing(s.logDir()) {
			if trustedParent(s.logDir()) != nil || rootDir(s.logDir()) != nil {
				return denied
			}
			for _, kind := range []string{"access", "error"} {
				base := s.logFile(kind)
				files, e := filepath.Glob(base + "*")
				if e != nil {
					return e
				}
				for _, file := range files {
					if rotation.MatchString(strings.TrimPrefix(file, base)) && removeKnown(file) != nil {
						return denied
					}
				}
			}
		}
	}
	if path := s.Rules.AuthFile; path != "" && !missing(path) {
		if !strings.HasPrefix(path, authRoot+"/"+s.name()+"-") || !logToken.MatchString(strings.TrimPrefix(path, authRoot+"/"+s.name()+"-")) || trustedParent(path) != nil || removeKnown(path) != nil {
			return denied
		}
	}
	if path := s.TLS; path != "" && !missing(path) {
		if filepath.Dir(path) != recordsDir || (!strings.HasPrefix(path, recordsDir+"/"+s.name()+"-tls-") && !strings.HasPrefix(path, recordsDir+"/"+s.name()+"-le-")) || rootDir(path) != nil {
			return denied
		}
		for _, file := range []string{"/privkey.pem", "/fullchain.pem", ""} {
			if removeKnown(path+file) != nil {
				return denied
			}
		}
	}
	return removeKnown(recordsDir + "/" + s.name() + ".git-lock")
}

// PurgeRetired is a root-only, single-archive migration. An update never
// infers ownership from a username or removes an old archive automatically.
func PurgeRetired(ctx context.Context, id uint, domain string) error {
	ref := SiteRef{ID: id, Domain: domain}
	if !ref.valid() || os.Geteuid() != 0 || trustedParent(recordsDir) != nil {
		return denied
	}
	return withRegistry(func() error {
		var s siteRecord
		data, e := os.ReadFile(ref.record() + ".retired")
		if e != nil || json.Unmarshal(data, &s) != nil {
			return fmt.Errorf("no retired record for this ID")
		}
		r := Retire{ref, s.User, s.UID, s.GID}
		if r.validate("site-purge") != nil || !r.matchesReceipt(true) && (!missing(r.receipt()) || !r.locked()) {
			return denied
		}
		if _, e = r.archived(); e != nil {
			return e
		}
		if !r.matchesReceipt(true) {
			if e = r.begin(true); e != nil {
				return e
			}
		}
		if e = r.finish(ctx, true); e != nil {
			return e
		}
		return removeKnown(r.receipt())
	})
}
