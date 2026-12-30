package hostops

import (
	"context"
	"os"
	"os/user"
	"strconv"
	"strings"
	"syscall"
)

// The registry lock serializes allocation and release. Never let a later
// DeployCP account inherit numeric ownership or ACLs from a deleted login.
const idFloor = recordsDir + "/next-login-id"

func nextLoginID() (int, error) {
	b, err := os.ReadFile(idFloor)
	if os.IsNotExist(err) {
		return 0, nil
	}
	n, e := strconv.Atoi(string(b))
	if err != nil || e != nil || n < 1001 {
		return 0, denied
	}
	return n, nil
}

func cleanLoginState(name string) bool {
	// A name-bound job or lingering user manager could run as the next owner.
	for _, path := range []string{"/var/spool/cron/" + name, "/var/spool/cron/crontabs/" + name, "/var/lib/systemd/linger/" + name} {
		if !missing(path) {
			return false
		}
	}
	return true
}

func availableLogin(name string) bool {
	if !(Login{User: name}).validName() || !cleanLoginState(name) || !unusedForwardName(name) || !missing("/var/mail/"+name) || !missing("/var/spool/mail/"+name) {
		return false
	}
	_, err := user.Lookup(name)
	_, absent := err.(user.UnknownUserError)
	return absent
}

// Also clear the empty mail spool created by useradd on RPM systems.
func rollbackLogin(name, home string) {
	rollback(func(ctx context.Context) {
		u, err := user.Lookup(name)
		if err != nil || u.HomeDir != home {
			return
		}
		uid, _ := strconv.Atoi(u.Uid)
		gid, _ := strconv.Atoi(u.Gid)
		l := Login{name, uid, gid}
		if l.drain(ctx, home) == nil {
			_ = l.release(ctx, home)
		}
	})
}

func createLogin(ctx context.Context, args ...string) error {
	n, err := nextLoginID()
	if err != nil {
		return err
	}
	if n != 0 {
		v := strconv.Itoa(n)
		args = append([]string{"-K", "UID_MIN=" + v, "-K", "GID_MIN=" + v}, args...)
	}
	return command(ctx, "/usr/sbin/useradd", args...).Run()
}

// Validate the local account as well as NSS before sending a signal. A
// duplicate UID or a private group that acquired other members is unsafe.
func (l Login) exclusive(home string) bool {
	if !l.validName() || l.UID < 1000 || l.GID < 1000 || l.UID >= 65534 || l.GID >= 65534 {
		return false
	}
	if !cleanLoginState(l.User) {
		return false
	}
	uid, gid := strconv.Itoa(l.UID), strconv.Itoa(l.GID)
	u, e := user.Lookup(l.User)
	if e != nil || u.Username != l.User || u.Uid != uid || u.Gid != gid || u.HomeDir != home {
		return false
	}
	data, e := os.ReadFile("/etc/passwd")
	if e != nil {
		return false
	}
	count := 0
	for _, line := range strings.Split(string(data), "\n") {
		p := strings.Split(line, ":")
		if len(p) == 7 && (p[0] == l.User || p[2] == uid || p[3] == gid) {
			if p[0] != l.User || p[2] != uid || p[3] != gid || p[5] != home || (p[6] != restricted && p[6] != "/usr/sbin/nologin") {
				return false
			}
			count++
		}
	}
	return count == 1 && l.private() && l.mailbox(false)
}

func (l Login) private() bool {
	data, e := os.ReadFile("/etc/group")
	if e != nil {
		return false
	}
	gid := strconv.Itoa(l.GID)
	count := 0
	for _, line := range strings.Split(string(data), "\n") {
		p := strings.Split(line, ":")
		if len(p) == 4 && (p[0] == l.User || p[2] == gid) {
			if p[0] != l.User || p[2] != gid || (p[3] != "" && p[3] != l.User) {
				return false
			}
			count++
		}
	}
	return count == 1
}

func (l Login) drain(ctx context.Context, home string) error {
	if !l.exclusive(home) {
		return denied
	}
	// Expire the account before stopping sessions so a reconnect cannot race
	// the drain. Do not change its home until usermod can verify it is idle.
	if command(ctx, "/usr/sbin/usermod", "-L", "-e", "1", "--", l.User).Run() != nil {
		return denied
	}
	return stopLoginProcesses(ctx, l.UID)
}

func (l Login) release(ctx context.Context, home string) error {
	if !l.exclusive(home) || stopLoginProcesses(ctx, l.UID) != nil {
		return denied
	}
	n, err := nextLoginID()
	if err != nil {
		return err
	}
	if next := max(l.UID, l.GID) + 1; next > n {
		if err = replaceFile(idFloor, strconv.Itoa(next), 0600); err != nil {
			return err
		}
	}
	if !l.mailbox(true) {
		return denied
	}
	// Never use -r (additional logins share the site home) or -f.
	if err = command(ctx, "/usr/sbin/userdel", "--", l.User).Run(); err != nil {
		return err
	}
	return l.finishRelease(ctx)
}

func (l Login) finishRelease(ctx context.Context) error {
	n, e := nextLoginID()
	if e != nil || n <= max(l.UID, l.GID) || !l.absent() {
		return denied
	}
	if _, err := user.LookupGroup(l.User); err == nil {
		if !l.private() || command(ctx, "/usr/sbin/groupdel", "--", l.User).Run() != nil {
			return denied
		}
	}
	if !l.released() {
		return denied
	}
	return nil
}

func (l Login) absent() bool {
	_, nameErr := user.Lookup(l.User)
	_, idErr := user.LookupId(strconv.Itoa(l.UID))
	_, nameGone := nameErr.(user.UnknownUserError)
	_, idGone := idErr.(user.UnknownUserIdError)
	return nameGone && idGone
}

func (l Login) released() bool {
	_, err := user.LookupGroup(l.User)
	_, gone := err.(user.UnknownGroupError)
	return gone && l.absent() && unusedForwardName(l.User)
}

// Older RPM installations may have created a mailbox. Only an empty,
// single-link file owned by the verified login is safe to discard.
func (l Login) mailbox(remove bool) bool {
	for _, dir := range []string{"/var/mail/", "/var/spool/mail/"} {
		path := dir + l.User
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
			return false
		}
		st := info.Sys().(*syscall.Stat_t)
		if st.Uid != uint32(l.UID) || st.Nlink != 1 || remove && os.Remove(path) != nil {
			return false
		}
	}
	return true
}
