package hostops

import (
	"context"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

func restrictedAccount(name, home string, uid, gid int) bool {
	if uid < 1000 || gid < 1000 || !siteUserName.MatchString(name) || strings.HasPrefix(name, "deploycp") || name == "root" || !sitePath.MatchString(home) || filepath.Clean(home) != home {
		return false
	}
	u, err := user.Lookup(name)
	return err == nil && u.Username == name && u.Uid == strconv.Itoa(uid) && u.Gid == strconv.Itoa(gid) && u.HomeDir == home
}

// The unprivileged verifier checks the panel's active login references.
// No paths, usernames or command arguments are passed back to the root process.
func RestrictedLogin(name, home string, uid, gid int) bool {
	if !restrictedAccount(name, home, uid, gid) {
		return false
	}
	data, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Split(line, ":")
		if len(f) == 7 && f[0] == name && f[2] == strconv.Itoa(uid) && f[3] == strconv.Itoa(gid) && f[5] == home && f[6] == restricted {
			return true
		}
	}
	return false
}

// Only local accounts assigned the installed restricted shell and recorded
// under a managed site may be selected by the privileged SSH smoke test.
func RestrictedAccounts() ([]SSHAccount, error) {
	data, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return nil, err
	}
	var accounts []SSHAccount
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Split(line, ":")
		if len(f) != 7 || f[6] != restricted {
			continue
		}
		uid, e1 := strconv.Atoi(f[2])
		gid, e2 := strconv.Atoi(f[3])
		if e1 != nil || e2 != nil || !restrictedAccount(f[0], f[5], uid, gid) {
			return nil, fmt.Errorf("invalid restricted account %q", f[0])
		}
		accounts = append(accounts, SSHAccount{SiteRef: SiteRef{Domain: filepath.Base(f[5])}, Login: Login{User: f[0], UID: uid, GID: gid}})
	}
	if len(accounts) == 0 {
		return nil, nil
	}
	if rootDir(recordsDir) != nil {
		return nil, denied
	}
	sites := map[string]siteRecord{}
	if !recordsAllow(func(s siteRecord) bool {
		if _, exists := sites[s.Domain]; exists || !s.valid() {
			return false
		}
		sites[s.Domain] = s
		return true
	}) {
		return nil, denied
	}
	for i, a := range accounts {
		s, ok := sites[a.Domain]
		if !ok {
			return nil, denied
		}
		st, err := os.Lstat(s.Home())
		if err != nil || !st.IsDir() || trustedParent(s.Home()) != nil || s.UID < 1000 || st.Sys().(*syscall.Stat_t).Uid != uint32(s.UID) {
			return nil, denied
		}
		if s.User == a.User && s.UID == a.UID && s.GID == a.GID {
			accounts[i].SiteRef = s.SiteRef
			continue
		}
		found := false
		for _, l := range s.Logins {
			if l == a.Login && s.loginMatches(l) {
				found = true
				break
			}
		}
		if !found {
			return nil, denied
		}
		accounts[i].SiteRef = s.SiteRef
	}
	return accounts, nil
}

// Never change home, shell, password or lock state based on a panel row.
func RepairTransferGroups(ctx context.Context) error {
	return withRegistry(func() error {
		accounts, err := RestrictedAccounts()
		if err != nil {
			return err
		}
		group, err := user.LookupGroup(transferGroup)
		if err != nil {
			return err
		}
		for _, a := range accounts {
			u, err := user.Lookup(a.User)
			if err != nil {
				return err
			}
			groups, err := u.GroupIds()
			if err != nil {
				return err
			}
			if !slices.Contains(groups, group.Gid) {
				if err = command(ctx, "/usr/sbin/usermod", "-a", "-G", transferGroup, "--", a.User).Run(); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
