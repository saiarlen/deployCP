package hostops

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// GitWorker runs inside bubblewrap under the site UID. Never use the
// controller's environment, SSH agent, credentials, templates or hooks.
func GitWorker(mode string) error {
	var g Git
	if os.Geteuid() == 0 || os.Getuid() == 0 || json.NewDecoder(io.LimitReader(os.Stdin, 8192)).Decode(&g) != nil || g.validate("site-git") != nil {
		return denied
	}
	if dir, err := os.Getwd(); err != nil || dir != "/site" {
		return denied
	}
	const live = "/site/htdocs"
	const stage = "/site/.deploycp-checkout"
	lock, err := os.Open("/site")
	if err != nil {
		return err
	}
	defer lock.Close()
	if unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		return denied
	}
	manageNode := os.Getenv("DCP_NODE_DEPENDENCIES") == "1"
	if mode == "site-git-revert" {
		if err := exchangeDirs(live, stage); err != nil {
			return err
		}
		if manageNode {
			return revertNodeModules("/site", stage)
		}
		return nil
	}
	if mode == "site-git-clean" {
		return os.RemoveAll(stage)
	}
	publishing := mode == "site-git-publish" && g.BuildPreset != ""
	if mode != "site-git" && !publishing {
		return denied
	}
	st, err := os.Lstat(live)
	if err != nil || !st.IsDir() {
		return denied
	}
	if !publishing {
		if err = os.Mkdir(stage, 0755); err != nil {
			return err
		}
	} else if st, e := os.Lstat(stage); e != nil || !st.IsDir() {
		return denied
	}
	keepStage := false
	defer func() {
		if !keepStage {
			_ = os.RemoveAll(stage)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	git := func(dir string, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "/usr/bin/git", append([]string{"-c", "core.hooksPath=/dev/null", "-c", "http.followRedirects=false", "-c", "core.fsmonitor=false", "-c", "credential.helper="}, args...)...)
		cmd.Dir = dir
		cmd.Env = []string{"HOME=/tmp", "PATH=/usr/bin:/bin", "LANG=C", "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL=https", "GIT_SSL_CAINFO=/etc/ssl/certs/ca-certificates.crt"}
		if g.Key != "" {
			cmd.Env = append(cmd.Env, "GIT_ALLOW_PROTOCOL=ssh", "GIT_SSH_VARIANT=ssh", "GIT_SSH_COMMAND=/usr/bin/ssh -F /dev/null -o BatchMode=yes -o IdentitiesOnly=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile=/known_hosts -o GlobalKnownHostsFile=/dev/null -o ConnectTimeout=15 -i /tmp/identity")
		}
		out := &limited{}
		cmd.Stdout = out
		err := cmd.Run()
		return strings.TrimSpace(out.buf.String()), err
	}
	if !publishing {
		// A private key exists only on the sandbox tmpfs during the fetch.
		if g.Key != "" {
			if err = os.WriteFile("/tmp/identity", []byte(strings.TrimSpace(g.Key)+"\n"), 0600); err != nil {
				return err
			}
		}
		if _, err = git("/site", "clone", "--no-tags", "--single-branch", "--branch", g.Branch, "--", g.Remote, stage); err != nil {
			return denied
		}
		if g.Key != "" {
			if err = os.Remove("/tmp/identity"); err != nil {
				return err
			}
			g.Key = ""
		}
	} else if g.installsModules() {
		root, e := os.OpenRoot(stage)
		if e != nil {
			return e
		}
		defer root.Close()
		if e = root.RemoveAll(filepath.Join(g.BuildSubdir, "node_modules")); e != nil {
			return e
		}
	}
	if branch, err := git(stage, "symbolic-ref", "HEAD"); err != nil || branch != "refs/heads/"+g.Branch {
		return denied
	}
	if err = filepath.WalkDir(stage, func(path string, d fs.DirEntry, e error) error {
		if e != nil || d.Type()&os.ModeSymlink != 0 || d.Name() == ".gitmodules" {
			return denied
		}
		return nil
	}); err != nil {
		return denied
	}
	// An initial sync requires an empty directory. On subsequent syncs
	// include ignored and untracked files in the dirty-tree check.
	entries, err := os.ReadDir(live)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		if info, e := os.Lstat(live + "/.git"); e != nil || !info.IsDir() {
			return denied
		}
		if marker, e := os.ReadFile(live + "/.git/deploycp-origin"); e != nil || string(marker) != g.Remote {
			return denied
		}
		if prior, e := os.ReadFile(live + "/.git/deploycp-build"); e == nil {
			if !cleanBuild(live, string(prior), git) {
				return denied
			}
		} else if !os.IsNotExist(e) {
			return denied
		} else if status, e := git(live, "status", "--porcelain", "--untracked-files=all", "--ignored"); e != nil || status != "" {
			return denied
		}
		head, e := git(live, "rev-parse", "--verify", "HEAD")
		if e != nil || len(head) != 40 {
			return denied
		}
		if _, err = git(stage, "merge-base", "--is-ancestor", head, "HEAD"); err != nil {
			return denied
		}
	}
	if g.BuildPreset != "" && !publishing {
		dir := filepath.Join(stage, g.BuildSubdir)
		if st, e := os.Stat(dir); e != nil || !st.IsDir() {
			return denied
		}
		if g.installsModules() {
			if _, e := os.Lstat(dir + "/node_modules"); !os.IsNotExist(e) {
				return denied
			}
		}
		// Leave the staged checkout for the separate build namespace.
		keepStage = true
		return nil
	}
	if err = os.WriteFile(stage+"/.git/deploycp-origin", []byte(g.Remote), 0600); err != nil {
		return err
	}
	if manageNode {
		before, e := nodeMarker("/site/node_modules")
		if e != nil {
			return e
		}
		if err = os.WriteFile(stage+"/.git/deploycp-npm", []byte(before), 0600); err != nil {
			return err
		}
	}
	if err = prepareSharedTree(stage); err != nil {
		return err
	}
	if publishing {
		digest, e := buildDigest(stage)
		if e != nil || os.WriteFile(stage+"/.git/deploycp-build", []byte(digest), 0600) != nil {
			return denied
		}
	}
	if err = unix.Renameat2(unix.AT_FDCWD, live, unix.AT_FDCWD, stage, unix.RENAME_EXCHANGE); err != nil {
		return err
	}
	keepStage = true
	return nil
}
