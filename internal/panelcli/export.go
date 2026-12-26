package panelcli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"deploycp/internal/panelidentity"
	"deploycp/internal/panellistener"
)

const ExportWorker = "panel-export"

// The backup script owns the private archive tree. Give the worker only a
// read-only descriptor for its snapshot and an empty working directory.
// The controller secret travels over stdin and never enters client env.
func Export(secret, snapshot, dest string) error {
	if os.Geteuid() != 0 || secret == "" || len(secret) > maxPayload {
		return errors.New("invalid backup launcher or secret")
	}
	uid, err := panelidentity.UID()
	if err != nil {
		return err
	}
	in, err := os.Open(snapshot)
	if err != nil {
		return err
	}
	defer in.Close()
	if st, e := in.Stat(); e != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return errors.New("invalid SQLite snapshot")
	}
	if err = os.Mkdir(dest, 0700); err != nil {
		return err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(dest)
		}
	}()
	work := filepath.Join(dest, ".work")
	if err = os.Mkdir(work, 0700); err != nil {
		return err
	}
	if err = os.Chown(work, int(uid), -1); err != nil {
		return err
	}
	c := workerCommand([]byte(secret), uid, ExportWorker)
	c.Dir = work
	c.ExtraFiles = []*os.File{in}
	if err = c.Run(); err != nil {
		return err
	}
	if err = os.Chown(work, 0, 0); err != nil {
		return err
	}
	if err = collectExports(dest, uid); err != nil {
		return err
	}
	if err = os.Remove(work); err != nil {
		return err
	}
	complete = true
	return nil
}

func collectExports(dest string, uid uint32) error {
	dir := filepath.Join(dest, ".work", "sql")
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || st.Sys().(*syscall.Stat_t).Uid != uid {
		return errors.New("missing database export directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		extension := ".sql"
		if strings.HasSuffix(name, ".redis.json") {
			extension = ".redis.json"
		}
		id, e := strconv.ParseUint(strings.TrimSuffix(name, extension), 10, 64)
		info, err := entry.Info()
		if e != nil || id == 0 || strconv.FormatUint(id, 10)+extension != name || err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Mode().Perm() != 0600 {
			return errors.New("unexpected database export")
		}
		stat := info.Sys().(*syscall.Stat_t)
		if stat.Uid != uid || stat.Nlink != 1 {
			return errors.New("unexpected database export ownership")
		}
		if err = os.Rename(filepath.Join(dir, name), filepath.Join(dest, name)); err != nil {
			return err
		}
	}
	return os.Remove(dir)
}

func ReceiveExport(dump func(context.Context, string, string, string) error) error {
	if err := panellistener.CheckController(); err != nil {
		return err
	}
	syscall.Umask(0077)
	secret, err := io.ReadAll(io.LimitReader(os.Stdin, maxPayload+1))
	if err != nil || len(secret) == 0 || len(secret) > maxPayload {
		return errors.New("invalid export settings")
	}
	in := os.NewFile(3, "snapshot")
	if in == nil {
		return errors.New("missing snapshot")
	}
	// SQLite canonicalizes paths. Its private copy needs to be reachable
	// without traversing any part of the root-owned backup tree.
	f, err := os.CreateTemp("/var/lib/deploycp/panel-backups", ".snapshot-")
	if err != nil {
		in.Close()
		return err
	}
	defer os.Remove(f.Name())
	_, err = io.Copy(f, in)
	readCloseErr := in.Close()
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if readCloseErr != nil {
		return readCloseErr
	}
	return dump(context.Background(), string(secret), f.Name(), "sql")
}
