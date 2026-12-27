package hostops

import (
	"context"
	"deploycp/internal/webpolicy"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

type Git struct {
	SiteRef
	Remote, Branch, Key      string
	BuildPreset, BuildSubdir string
	Restart                  bool
}

var gitBranch = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9._/-]{0,119}$")
var gitSSH = regexp.MustCompile("^(git@[a-z0-9][a-z0-9.-]*:|ssh://git@[a-z0-9][a-z0-9.-]*/)[a-zA-Z0-9_][a-zA-Z0-9_./-]*$")
var gitURL = regexp.MustCompile("^https://[a-zA-Z0-9.-]+(:[0-9]{1,5})?/[a-zA-Z0-9_./-]+$")

func (g Git) validate(op string) error {
	if !g.ValidBuild("node") && !g.ValidBuild("go") {
		return denied
	}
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
		if err != nil || !g.ValidBuild(s.Kind) || g.Restart && (s.Port == 0 || !s.ownsUnit(ctx)) {
			return denied
		}
		return nil
	}) != nil {
		return response{Failed: true}
	}
	if g.BuildPreset != "" {
		pin, e := s.shellRuntime()
		if e != nil || pin.Binary == "" || !pin.executable(pin.Binary) || s.Kind == "node" && !pin.executable(filepath.Join(filepath.Dir(pin.Binary), "npm")) {
			return response{Failed: true, Output: "toolchain"}
		}
	}
	if op == "git-check" {
		return response{}
	}
	// A deploy with restart selected must never bring up a stopped service.
	if g.Restart && system(ctx, "is-active", "--quiet", s.unit()) != nil {
		return response{Failed: true, Output: "stopped"}
	}
	// The application account owns the entire checkout operation, including
	// staging, inspection of the old tree and recovery. Only its home is writable.
	guard, err := os.OpenFile(recordsDir+"/"+s.name()+".git-lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return response{Failed: true}
	}
	defer guard.Close()
	if syscall.Flock(int(guard.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return response{Failed: true, Output: "busy"}
	}
	if g.worker(ctx, s, "site-git") != nil {
		return response{Failed: true, Output: "checkout"}
	}
	if g.BuildPreset != "" {
		if g.build(ctx, s) != nil {
			rollback(func(c context.Context) { _ = g.worker(c, s, "site-git-clean") })
			return response{Failed: true, Output: "build"}
		}
		// The worker owns cleanup after this point. A lost response following
		// the exchange must never cause the parent to delete the previous tree.
		if g.worker(ctx, s, "site-git-publish") != nil {
			return response{Failed: true, Output: "publish"}
		}
	}
	if g.Restart {
		updatedUnit := false
		if s.Runtime != nil && (s.Kind == "node" || s.Kind == "python") {
			setup := *s.Runtime
			setup.Vars = nil
			setup.Requirements = ""
			prepared := setup.prepareManager(ctx)
			replacing := !prepared.Failed && s.Kind == "python" && prepared.Output != s.Runtime.Requirements
			if replacing {
				setup.Vars = s.Runtime.Vars
				setup.Requirements = prepared.Output
				prepared = setup.replace(ctx, false)
				updatedUnit = !prepared.Failed
			}
			if prepared.Failed {
				rollback(func(c context.Context) {
					if g.worker(c, s, "site-git-revert") == nil {
						// A failed unit replacement may have restarted the old
						// interpreter while the new checkout was still live.
						if s.Kind == "python" && (replacing || system(c, "is-active", "--quiet", s.unit()) != nil) {
							_ = system(c, "restart", s.unit())
						}
						_ = g.worker(c, s, "site-git-clean")
					}
				})
				return response{Failed: true, Output: "dependencies"}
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
			return response{Failed: true, Output: "restart"}
		}
	}
	if g.worker(ctx, s, "site-git-clean") != nil {
		return response{Output: "Git checkout completed. Previous tree requires manual review."}
	}
	if g.BuildPreset != "" {
		return response{Output: "Git checkout and " + g.BuildPreset + " build completed"}
	}
	return response{Output: "Git checkout completed"}
}

func (g Git) worker(ctx context.Context, s siteRecord, mode string) error {
	return g.workerCommand(ctx, s, mode).Run()
}

func (g Git) workerCommand(ctx context.Context, s siteRecord, mode string) *exec.Cmd {
	args := []string{"--unshare-all"}
	if mode == "site-git" {
		args = append(args, "--share-net")
	}
	args = append(args, "--die-with-parent", "--new-session", "--cap-drop", "ALL",
		"--ro-bind", "/usr", "/usr", "--symlink", "usr/bin", "/bin",
		"--ro-bind", "/etc/passwd", "/etc/passwd", "--ro-bind-try", "/etc/ssh/ssh_known_hosts", "/known_hosts", "--symlink", "usr/lib", "/lib", "--symlink", "usr/lib64", "/lib64",
		"--ro-bind", "/etc/ssl/certs", "/etc/ssl/certs", "--ro-bind", "/etc/hosts", "/etc/hosts", "--ro-bind", "/etc/resolv.conf", "/etc/resolv.conf",
		"--ro-bind", "/opt/deploycp/bin/deploycp", "/worker", "--dev", "/dev", "--proc", "/proc", "--tmpfs", "/tmp",
		"--bind", s.Home(), "/site", "--chdir", "/site", "/worker", mode)
	cmd := exec.CommandContext(ctx, "/usr/bin/bwrap", args...)
	if mode != "site-git" && g.Key != "" {
		g.Key = "unused"
	}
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
	return cmd
}

func (g Git) installsModules() bool {
	return g.BuildPreset == "npm-ci-build" || g.BuildPreset == "npm-ci-test-build"
}

func (g Git) ValidBuild(kind string) bool {
	if !webpolicy.ValidPublicSubpath(g.BuildSubdir) {
		return false
	}
	switch g.BuildPreset {
	case "":
		return g.BuildSubdir == ""
	case "npm-build", "npm-ci-build", "npm-ci-test-build":
		return kind == "node"
	case "go-build", "go-test-build":
		return kind == "go"
	}
	return false
}

// Only the explicit lockfile install has a network. No checkout credentials,
// service environment, real site home or live tree enter either process.
func (g Git) build(ctx context.Context, s siteRecord) error {
	pin, err := s.shellRuntime()
	if err != nil || !g.ValidBuild(pin.Kind) || pin.Binary == "" || g.BuildPreset == "" {
		return denied
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	run := func(fetch bool, argv ...string) error {
		return g.buildCommand(ctx, s, pin, fetch, argv...).Run()
	}
	if g.BuildPreset == "go-test-build" {
		if err := run(false, pin.Binary, "test", "-buildvcs=false", "./..."); err != nil {
			return err
		}
	}
	if pin.Kind == "go" {
		return run(false, pin.Binary, "build", "-buildvcs=false", "-o", "app", ".")
	}
	npm := filepath.Join(filepath.Dir(pin.Binary), "npm")
	if g.installsModules() {
		if err = run(true, npm, "ci", "--ignore-scripts", "--no-audit", "--no-fund"); err != nil {
			return err
		}
	}
	if g.BuildPreset == "npm-ci-test-build" {
		if err := run(false, npm, "--ignore-scripts", "test"); err != nil {
			return err
		}
	}
	return run(false, npm, "--ignore-scripts", "run", "build")
}

func (g Git) buildCommand(ctx context.Context, s siteRecord, pin ShellRuntime, fetch bool, argv ...string) *exec.Cmd {
	runtime := filepath.Dir(filepath.Dir(pin.Binary))
	args := []string{"--unshare-all", "--die-with-parent", "--new-session", "--cap-drop", "ALL",
		"--ro-bind", "/usr", "/usr", "--symlink", "usr/bin", "/bin", "--symlink", "usr/lib", "/lib", "--symlink", "usr/lib64", "/lib64",
		"--ro-bind", runtime, runtime, "--dev", "/dev", "--proc", "/proc", "--tmpfs", "/tmp",
		"--bind", s.Home() + "/.deploycp-checkout", "/src", "--tmpfs", "/src/.git", "--remount-ro", "/src/.git"}
	if fetch {
		args = append(args, "--share-net", "--ro-bind", "/etc/ssl/certs", "/etc/ssl/certs", "--ro-bind", "/etc/hosts", "/etc/hosts", "--ro-bind", "/etc/resolv.conf", "/etc/resolv.conf")
	}
	args = append(args, "--chdir", filepath.Join("/src", g.BuildSubdir), "/usr/bin/prlimit", "--cpu=180", "--nproc=256", "--fsize=536870912", "--nofile=1024", "--core=0", "--")
	cmd := exec.CommandContext(ctx, "/usr/bin/bwrap", append(args, argv...)...)
	cmd.Dir = "/"
	cmd.Env = []string{"HOME=/tmp", "PATH=" + runtime + "/bin:/usr/bin:/bin", "LANG=C.UTF-8", "CI=true", "GOMAXPROCS=4", "GOTOOLCHAIN=local", "GOPROXY=off", "CGO_ENABLED=0", "NODE_OPTIONS=--max-old-space-size=1024"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(s.UID), Gid: uint32(s.GID), Groups: []uint32{}}}
	return cmd
}
