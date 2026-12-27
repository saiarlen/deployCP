package hostops

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type Restore struct{ SiteRef }

func (r Restore) validate(op string) error {
	if op == "site-restore" && r.valid() {
		return nil
	}
	return denied
}
func (r Restore) apply(ctx context.Context, in *os.File) response {
	st, err := in.Stat()
	if err != nil || st.Mode()&os.ModeNamedPipe == 0 {
		return response{Failed: true}
	}
	err = withRegistry(func() error {
		s, err := r.SiteRef.load()
		if err != nil {
			return err
		}
		if s.Port == 0 {
			if !s.canRestoreWithoutService() {
				return denied
			}
		} else if !s.ownsUnit(ctx) || system(ctx, "is-active", "--quiet", s.unit()) != nil {
			return denied
		}
		return r.restore(ctx, in, s)
	})
	return response{Failed: err != nil}
}

// A provisioned or detached app can have a pinned version without a
// process. There is no unit to restart. Never skip checks for a linked unit.
func (s siteRecord) canRestoreWithoutService() bool {
	if s.Port != 0 || s.Runtime != nil {
		return false
	}
	switch s.Kind {
	case "static", "php", "go", "node", "python", "binary", "docker":
		return true
	}
	return false
}

func (r Restore) restore(ctx context.Context, in *os.File, s siteRecord) error {
	cmd := exec.CommandContext(ctx, "/usr/bin/bwrap", "--unshare-all", "--die-with-parent", "--new-session", "--cap-drop", "ALL",
		"--ro-bind-try", "/usr/bin/find", "/usr/bin/find", "--ro-bind-try", "/usr/bin/setfacl", "/usr/bin/setfacl", "--ro-bind", "/usr/lib", "/usr/lib", "--symlink", "usr/lib", "/lib", "--symlink", "usr/lib64", "/lib64", "--ro-bind-try", "/usr/lib64", "/usr/lib64",
		"--ro-bind", "/opt/deploycp/bin/deploycp", "/worker", "--dev", "/dev", "--tmpfs", "/tmp", "--bind", s.Home(), "/site", "--chdir", "/site", "/worker", "site-restore")
	data, _ := json.Marshal(r)
	cmd.Dir = "/"
	cmd.Stdin = in
	cmd.Env = []string{"HOME=/site", "LANG=C", "SITE_REF=" + string(data)}
	if len(s.Logins) > 0 {
		cmd.Env = append(cmd.Env, "DCP_SHARE_TREE=1")
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(s.UID), Gid: uint32(s.GID), Groups: []uint32{}}}
	if s.Port == 0 {
		return cmd.Run()
	}

	// The worker keeps the old tree until the registered service is listening.
	// Only a single-byte status crosses back. Never accept paths or commands.
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		return err
	}
	unix.CloseOnExec(pair[0])
	unix.CloseOnExec(pair[1])
	parent := os.NewFile(uintptr(pair[0]), "restore-parent")
	child := os.NewFile(uintptr(pair[1]), "restore-child")
	defer parent.Close()
	defer child.Close()
	cmd.Stdout = child
	cmd.Env = append(cmd.Env, "DCP_RESTORE_APP=1")
	if err = cmd.Start(); err != nil {
		return err
	}
	child.Close()
	if !restoreSignal(parent, 'R') {
		_ = cmd.Wait()
		return denied
	}
	probe, cancel := context.WithTimeout(ctx, 15*time.Second)
	err = s.restartAs(probe, *s.Runtime)
	cancel()
	if err == nil {
		if _, err = parent.Write([]byte{'Y'}); err == nil {
			return cmd.Wait()
		}
	}
	// EOF also tells the worker to roll back. Only restart the previous
	// service once the worker confirms the old tree is back in place.
	if _, err = parent.Write([]byte{'N'}); err != nil {
		parent.Close()
		_ = cmd.Wait()
		return denied
	}
	reverted := restoreSignal(parent, 'B')
	_ = cmd.Wait()
	if reverted {
		rollback(func(c context.Context) { _ = s.restartAs(c, *s.Runtime) })
	}
	return denied
}

func restoreSignal(src io.Reader, expected byte) bool {
	var b [1]byte
	_, err := io.ReadFull(src, b[:])
	return err == nil && b[0] == expected

}

// Unpack only a file-only website backup into a new, private directory.
// Reject aliases, links, duplicate files and incomplete or foreign manifests
// before a single atomic exchange with the live document root.
func unpackWebsite(in io.Reader, dir string, ref SiteRef) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	gz, err := gzip.NewReader(in)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	manifest, htdocs := false, false
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if !filepath.IsLocal(h.Name) || filepath.Clean(h.Name) != h.Name {
			return denied
		}
		switch h.Name {
		case ".deploycp-backup/manifest.json":
			if manifest || h.Size > 65536 || h.Typeflag != tar.TypeReg {
				return denied
			}
			data, err := io.ReadAll(tr)
			var m struct {
				Version          int
				ID               uint   `json:"platform_id"`
				Home             string `json:"files_root"`
				Databases, Redis []json.RawMessage
			}
			if err != nil || json.Unmarshal(data, &m) != nil || m.Version != 1 || m.ID != ref.ID || m.Home != ref.Home() || len(m.Databases)+len(m.Redis) > 0 {
				return denied
			}
			manifest = true
		case "logs", ".deploycp", "htdocs":
			if h.Typeflag != tar.TypeDir {
				return denied
			}
			if h.Name == "htdocs" {
				htdocs = true
			}
		default:
			rel, ok := strings.CutPrefix(h.Name, "htdocs/")
			if !ok || !filepath.IsLocal(rel) {
				return denied
			}
			switch h.Typeflag {
			case tar.TypeDir:
				if err = root.Mkdir(rel, os.FileMode(h.Mode)&0777); err != nil {
					return err
				}
			case tar.TypeReg:
				f, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, os.FileMode(h.Mode)&0777)
				if err != nil {
					return err
				}
				_, err = io.Copy(f, tr)
				if closeErr := f.Close(); err != nil || closeErr != nil {
					return denied
				}
			default:
				return denied
			}
		}
	}
	if !manifest || !htdocs {
		return denied
	}
	_, err = io.Copy(io.Discard, gz)
	return err
}
