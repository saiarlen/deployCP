package hostops

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

type Login struct {
	User     string
	UID, GID int
}

type SSHAccount struct {
	SiteRef
	Login
	Password string
}

const transferGroup = "deploycp-site-users"

func (l Login) validName() bool {
	return siteUserName.MatchString(l.User) && !strings.HasPrefix(l.User, "deploycp") && l.User != "root"
}

func (a SSHAccount) validate(op string) error {
	if !a.valid() || !a.validName() {
		return denied
	}
	switch op {
	case "ssh-create":
		if a.UID != 0 || a.GID != 0 {
			return denied
		}
	case "ssh-password", "ssh-delete":
		if a.UID < 1000 || a.GID < 1000 {
			return denied
		}
		if op == "ssh-delete" && a.Password == "" {
			return nil
		}
		if op == "ssh-delete" {
			return denied
		}
	default:
		return denied
	}
	if !ValidSitePassword(a.Password) {
		return denied
	}
	return nil
}

func (s siteRecord) loginMatches(a Login) bool {
	if a.User == s.User || a.UID == s.UID || a.GID == s.GID || a.UID < 1000 || a.GID < 1000 {
		return false
	}
	u, e := user.Lookup(a.User)
	if e != nil || u.Username != a.User || u.Uid != strconv.Itoa(a.UID) || u.Gid != strconv.Itoa(a.GID) || u.HomeDir != s.Home() {
		return false
	}
	group, e := user.LookupGroup(transferGroup)
	if e != nil {
		return false
	}
	ids, e := u.GroupIds()
	if e != nil || len(ids) != 3 || !slices.Contains(ids, group.Gid) || !slices.Contains(ids, strconv.Itoa(s.GID)) || !slices.Contains(ids, u.Gid) {
		return false
	}
	data, e := os.ReadFile("/etc/passwd")
	if e != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Split(line, ":")
		if len(f) == 7 && f[0] == a.User && f[2] == u.Uid && f[3] == u.Gid && f[5] == s.Home() && f[6] == restricted {
			return true
		}
	}
	return false
}

func (a SSHAccount) apply(ctx context.Context, op string) response {
	var result string
	err := withRegistry(func() error {
		s, err := a.SiteRef.load()
		if err != nil || a.User == s.User {
			return denied
		}
		if op == "ssh-create" {
			login, err := s.addLogin(ctx, a)
			if err != nil {
				return err
			}
			data, _ := json.Marshal(login)
			result = string(data)
			return nil
		}
		i := slices.Index(s.Logins, a.Login)
		if i < 0 || !s.loginMatches(a.Login) {
			return denied
		}
		if op == "ssh-password" {
			return (SitePassword{User: a.User, UID: a.UID, GID: a.GID, Home: s.Home(), Password: a.Password}).rotate(ctx)
		}
		if err := revokeForwards(ctx, func(g ForwardRequest, t ForwardTarget) bool { return g.SiteRef == s.SiteRef && g.Login == a.Login }); err != nil {
			return err
		}
		next := s
		next.Logins = slices.Delete(slices.Clone(s.Logins), i, i+1)
		if err = replaceFile(s.record(), next.encode(), 0600); err != nil {
			return err
		}
		// Never remove a shared home or recycle a UID that may still own files.
		err = command(ctx, "/usr/sbin/usermod", "-L", "-e", "1", "-d", "/nonexistent", "-s", "/usr/sbin/nologin", "-G", "", "--", a.User).Run()
		if err != nil {
			_ = replaceFile(s.record(), s.encode(), 0600)
		}
		return err
	})
	return response{Output: result, Failed: err != nil}
}

func (s siteRecord) addLogin(ctx context.Context, a SSHAccount) (login Login, err error) {
	if !trustedReleaseFile(restricted) || !trustedReleaseFile("/usr/local/libexec/deploycp-transfer") {
		return login, denied
	}
	grp, e := user.LookupGroup(s.User)
	if e != nil || grp.Gid != strconv.Itoa(s.GID) || !s.privateGroup() {
		return login, denied
	}
	if _, e = user.Lookup(a.User); e == nil || !unusedForwardName(a.User) {
		return login, denied
	}
	if _, ok := e.(user.UnknownUserError); !ok {
		return login, denied
	}
	ftp, e := os.ReadFile(ftpUsers)
	if e != nil && !os.IsNotExist(e) || strings.Contains("\n"+string(ftp), "\n"+a.User+":") {
		return login, denied
	}
	for _, existing := range s.Logins {
		if existing.User == a.User {
			return login, denied
		}
	}
	// Start expired and password-locked. Verify the effective SSH policy for
	// this account before granting any access to the shared document tree.
	if err = command(ctx, "/usr/sbin/useradd", "-M", "-U", "-e", "1", "-d", s.Home(), "-s", restricted, "-G", transferGroup+","+s.User, "--", a.User).Run(); err != nil {
		return login, err
	}
	defer func() {
		if err != nil {
			rollback(func(c context.Context) { _ = command(c, "/usr/sbin/userdel", "--", a.User).Run() })
		}
	}()
	u, e := user.Lookup(a.User)
	if e != nil {
		return login, denied
	}
	login.User = a.User
	login.UID, _ = strconv.Atoi(u.Uid)
	login.GID, _ = strconv.Atoi(u.Gid)
	if !s.loginMatches(login) {
		return login, denied
	}
	policy, e := command(ctx, "/usr/sbin/sshd", "-T", "-C", "user="+a.User+",host=localhost,addr=127.0.0.1").Output()
	if e != nil || !restrictedPolicy(string(policy)) {
		return login, denied
	}
	next := s
	next.Logins = append(slices.Clone(s.Logins), login)
	if err = replaceFile(s.record(), next.encode(), 0600); err != nil {
		return login, err
	}
	defer func() {
		if err != nil {
			_ = replaceFile(s.record(), s.encode(), 0600)
		}
	}()
	change := command(ctx, "/usr/sbin/chpasswd")
	change.Stdin = strings.NewReader(a.User + ":" + a.Password + "\n")
	if err = change.Run(); err != nil {
		return login, err
	}
	if err = s.shareDocuments(ctx); err != nil {
		return login, err
	}
	err = command(ctx, "/usr/sbin/usermod", "-e", "", "--", a.User).Run()
	return login, err
}

func restrictedPolicy(text string) bool {
	lines := strings.Split(text, "\n")
	return slices.Contains(lines, "forcecommand "+restricted) && slices.Contains(lines, "disableforwarding yes") && slices.Contains(lines, "passwordauthentication yes")
}

// Only the site UID walks tenant content. No root chown, recursive chmod or
// symlink following. Keep the existing owner's private group for collaborators.
func (s siteRecord) shareDocuments(ctx context.Context) error {
	dir := s.Home() + "/htdocs"
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || st.Sys().(*syscall.Stat_t).Uid != uint32(s.UID) {
		return denied
	}
	cmd := sharingCommand(ctx, dir, s.UID, s.GID)
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(s.UID), Gid: uint32(s.GID), Groups: []uint32{}}}
	return cmd.Run()
}

func sharingCommand(ctx context.Context, dir string, uid, gid int) *exec.Cmd {
	group := "g:" + strconv.Itoa(gid) + ":rwX"
	return command(ctx, "/usr/bin/find", "-P", dir, "-xdev", "-uid", strconv.Itoa(uid), "(", "-type", "d", "-exec", "/usr/bin/setfacl", "-P", "-m", group+",d:"+group, "--", "{}", "+",
		"-o", "-type", "f", "-links", "1", "-exec", "/usr/bin/setfacl", "-P", "-m", group, "--", "{}", "+", ")")
}

// Git and restore publish a fresh tree by exchanging directories. Apply the
// same ACL to staging before publication so a failure leaves live files alone.
func prepareSharedTree(dir string) error {
	if os.Getenv("DCP_SHARE_TREE") != "1" {
		return nil
	}
	if os.Geteuid() < 1000 || os.Getegid() < 1000 {
		return denied
	}
	return sharingCommand(context.Background(), dir, os.Geteuid(), os.Getegid()).Run()
}

// Do not grant new ACLs to unrelated members of an operator-modified group.
func (s siteRecord) privateGroup() bool {
	gid := strconv.Itoa(s.GID)
	data, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Split(line, ":")
		if len(f) == 7 && f[3] == gid && f[0] != s.User {
			return false
		}
	}
	data, err = os.ReadFile("/etc/group")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Split(line, ":")
		if len(f) != 4 || f[2] != gid {
			continue
		}
		if f[0] != s.User {
			return false
		}
		for _, name := range strings.Split(f[3], ",") {
			if name == "" || name == s.User {
				continue
			}
			i := slices.IndexFunc(s.Logins, func(l Login) bool { return l.User == name })
			if i < 0 || !s.loginMatches(s.Logins[i]) {
				return false
			}
		}
		return true
	}
	return false
}
