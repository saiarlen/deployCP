package hostops

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
)

type Git struct {
	SiteRef
	Remote, Branch, Key string
	Restart             bool
}

var gitBranch = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9._/-]{0,119}$")
var gitSSH = regexp.MustCompile("^(git@[a-z0-9][a-z0-9.-]*:|ssh://git@[a-z0-9][a-z0-9.-]*/)[a-zA-Z0-9_][a-zA-Z0-9_./-]*$")
var gitURL = regexp.MustCompile("^https://[a-zA-Z0-9.-]+(:[0-9]{1,5})?/[a-zA-Z0-9_./-]+$")

func (g Git) validate(op string) error {
	if (op != "site-git" && op != "git-check") || !g.valid() || !gitBranch.MatchString(g.Branch) || strings.Contains(g.Branch, "..") || strings.Contains(g.Branch, "//") || strings.Contains(g.Branch, "/.") || strings.HasSuffix(g.Branch, "/") || strings.HasSuffix(g.Branch, ".") || strings.HasSuffix(g.Branch, ".lock") {
		return denied
	}
	if len(g.Remote) > 500 || strings.Contains(g.Remote, "..") {
		return denied
	}
	if gitSSH.MatchString(g.Remote) && len(g.Key) > 0 && len(g.Key) <= 6144 {
		return nil
	}
	if g.Key != "" {
		return denied
	}
	u, err := url.Parse(g.Remote)
	if err != nil || len(g.Remote) > 500 || !gitURL.MatchString(g.Remote) || u.Hostname() == "" || u.User != nil || strings.Contains(g.Remote, "..") {
		return denied
	}
	return nil
}

func (g Git) apply(ctx context.Context, op string) response {
	var s siteRecord
	if withRegistry(func() error {
		var err error
		s, err = g.SiteRef.load()
		if err != nil || g.Restart && (s.Port == 0 || !managedApp(ctx, s.unit())) {
			return denied
		}
		return nil
	}) != nil {
		return response{Failed: true}
	}
	if op == "git-check" {
		return response{}
	}
	// The application account owns the entire checkout operation, including
	// staging, inspection of the old tree and recovery. Only its home is writable.
	guard, err := os.OpenFile(recordsDir+"/"+s.name()+".git-lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return response{Failed: true}
	}
	defer guard.Close()
	if syscall.Flock(int(guard.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return response{Failed: true}
	}
	if g.worker(ctx, s, "site-git") != nil {
		return response{Failed: true}
	}
	if g.Restart {
		updatedUnit := false
		if s.Runtime != nil && (s.Kind == "node" || s.Kind == "python") {
			setup := *s.Runtime
			setup.Vars = nil
			setup.Requirements = ""
			prepared := setup.prepareManager(ctx)
			if !prepared.Failed && s.Kind == "python" && prepared.Output != s.Runtime.Requirements {
				setup.Vars = s.Runtime.Vars
				setup.Requirements = prepared.Output
				prepared = setup.replace(ctx)
				updatedUnit = !prepared.Failed
			}
			if prepared.Failed {
				rollback(func(c context.Context) {
					if g.worker(c, s, "site-git-revert") == nil {
						if s.Kind == "python" && system(c, "is-active", "--quiet", s.unit()) != nil {
							_ = system(c, "restart", s.unit())
						}
						_ = g.worker(c, s, "site-git-clean")
					}
				})
				return response{Failed: true}
			}
		}
		a := Runtime{SiteRef: g.SiteRef, Port: s.Port}
		if !updatedUnit && (system(ctx, "restart", s.unit()) != nil || !a.listening(ctx, s.UID)) {
			rollback(func(c context.Context) {
				if g.worker(c, s, "site-git-revert") == nil {
					_ = system(c, "restart", s.unit())
					_ = g.worker(c, s, "site-git-clean")
				}
			})
			return response{Failed: true}
		}
	}
	if g.worker(ctx, s, "site-git-clean") != nil {
		return response{Output: "Git checkout completed. Previous tree requires manual review."}
	}
	return response{Output: "Git checkout completed"}
}

func (g Git) worker(ctx context.Context, s siteRecord, mode string) error {
	cmd := exec.CommandContext(ctx, "/usr/bin/bwrap", "--unshare-all", "--share-net", "--die-with-parent", "--new-session", "--cap-drop", "ALL",
		"--ro-bind", "/usr", "/usr", "--symlink", "usr/bin", "/bin",
		"--ro-bind", "/etc/passwd", "/etc/passwd", "--ro-bind-try", "/etc/ssh/ssh_known_hosts", "/known_hosts", "--symlink", "usr/lib", "/lib", "--symlink", "usr/lib64", "/lib64",
		"--ro-bind", "/etc/ssl/certs", "/etc/ssl/certs", "--ro-bind", "/etc/hosts", "/etc/hosts", "--ro-bind", "/etc/resolv.conf", "/etc/resolv.conf",
		"--ro-bind", "/opt/deploycp/bin/deploycp", "/worker", "--dev", "/dev", "--proc", "/proc", "--tmpfs", "/tmp",
		"--bind", s.Home(), "/site", "--chdir", "/site", "/worker", mode)
	data, _ := json.Marshal(g)
	cmd.Dir = "/"
	cmd.Stdin = strings.NewReader(string(data))
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/tmp", "LANG=C"}
	if g.Restart && s.Kind == "node" && s.Runtime != nil {
		cmd.Env = append(cmd.Env, "DCP_NODE_DEPENDENCIES=1")
	}
	if len(s.Logins) > 0 {
		cmd.Env = append(cmd.Env, "DCP_SHARE_TREE=1")
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(s.UID), Gid: uint32(s.GID), Groups: []uint32{}}}
	return cmd.Run()
}
