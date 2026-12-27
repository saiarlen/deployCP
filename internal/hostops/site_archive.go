package hostops

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

type SiteArchive struct{ User, Home string }

func (s SiteArchive) validate(op string) error {
	if (op != "site-archive" && op != "site-files") || !sitePath.MatchString(s.Home) || !siteUserName.MatchString(s.User) || s.User == "root" || strings.HasPrefix(s.User, "deploycp") {
		return denied
	}
	return nil
}

// Only the site process reads tenant content. The descriptor is a pipe
// for an archive or a connected Unix socket for the file manager.
func (s SiteArchive) worker(ctx context.Context, pipe *os.File, op string) error {
	if s.validate(op) != nil || pipe == nil {
		return denied
	}
	st, err := pipe.Stat()
	if err != nil || (op == "site-archive" && st.Mode()&os.ModeNamedPipe == 0) || (op == "site-files" && st.Mode()&os.ModeSocket == 0) {
		return denied
	}
	u, err := user.Lookup(s.User)
	if err != nil || u.Username != s.User || u.HomeDir != s.Home {
		return denied
	}
	uid, e := strconv.ParseUint(u.Uid, 10, 32)
	gid, g := strconv.ParseUint(u.Gid, 10, 32)
	if e != nil || g != nil || uid == 0 || gid == 0 {
		return denied
	}
	resolved, err := filepath.EvalSymlinks(s.Home)
	info, statErr := os.Lstat(s.Home)
	if err != nil || resolved != s.Home || statErr != nil || !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != uint32(uid) {
		return denied
	}
	// Independent SSH logins own private 0700 state. Do not walk their
	// history or caches, or weaken the site UID's archive permissions.
	cmd := exec.CommandContext(ctx, "/usr/bin/tar", "--create", "--file=-", "--hard-dereference",
		"--exclude=./.deploycp-uploads", "--exclude=./.deploycp-user-state", "--exclude=./.deploycp/deploy/id_deploy*",
		"--exclude=./.deploycp/managers", "--exclude=./.deploycp/npm-cache",
		"--exclude=./.deploycp/npm-previous", "--exclude=./.deploycp/.npm-*",
		"--exclude=./.deploycp-backup", "--directory", s.Home, ".")
	if op == "site-files" {
		// Set the site's UID before exec. The only writable host mount is
		// the verified home. A host without bubblewrap/userns fails closed.
		cmd = exec.CommandContext(ctx, "/usr/bin/bwrap", "--unshare-all", "--die-with-parent", "--new-session", "--cap-drop", "ALL",
			"--ro-bind", "/usr/lib", "/usr/lib", "--symlink", "usr/lib", "/lib",
			"--symlink", "usr/lib64", "/lib64", "--ro-bind-try", "/usr/lib64", "/usr/lib64",
			"--ro-bind", "/opt/deploycp/bin/deploycp", "/worker",
			"--dev", "/dev", "--tmpfs", "/tmp", "--bind", s.Home, "/site", "--chdir", "/site", "/worker", "site-files")
		cmd.Stdin = pipe
		cmd.Stderr = os.Stderr
	} else {
		cmd.Stdout = pipe
	}
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "HOME=" + u.HomeDir}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: []uint32{}}}
	return cmd.Run()
}
