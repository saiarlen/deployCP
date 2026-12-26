package hostops

import (
	"encoding/json"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

func RestoreWorker() error {
	var r Restore
	if os.Geteuid() == 0 || os.Getuid() == 0 || json.Unmarshal([]byte(os.Getenv("SITE_REF")), &r) != nil || r.validate("site-restore") != nil {
		return denied
	}
	if dir, err := os.Getwd(); err != nil || dir != "/site" {
		return denied
	}
	lock, err := os.Open("/site")
	if err != nil {
		return err
	}
	defer lock.Close()
	if unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		return denied
	}
	live := "/site/htdocs"
	st, err := os.Lstat(live)
	if err != nil || !st.IsDir() {
		return denied
	}
	dir, err := os.MkdirTemp("/site", ".incoming-")
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(dir)
		}
	}()
	if err = unpackWebsite(os.Stdin, dir, r.SiteRef); err != nil {
		return err
	}
	if err = os.Chmod(dir, st.Mode().Perm()); err != nil {
		return err
	}
	if err = prepareSharedTree(dir); err != nil {
		return err
	}
	if os.Getenv("DCP_RESTORE_APP") != "1" {
		return exchangeTree(dir, live)
	}
	// A disconnected peer on stdout can raise SIGPIPE instead of returning
	// an error. Use a separate descriptor so the worker can still roll back.
	fd, err := unix.FcntlInt(os.Stdout.Fd(), unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		return err
	}
	control := os.NewFile(uintptr(fd), "restore-control")
	defer control.Close()
	cleanup, err = publishApp(dir, live, control)
	return err
}

func exchangeTree(dir, live string) error {
	return unix.Renameat2(unix.AT_FDCWD, dir, unix.AT_FDCWD, live, unix.RENAME_EXCHANGE)
}

// Keep the old tree on disk if a second exchange fails. A lost or invalid
// acknowledgment is a refusal to commit, never permission to delete it.
func publishApp(dir, live string, control io.ReadWriter) (cleanup bool, err error) {
	if err = exchangeTree(dir, live); err != nil {
		return true, err
	}
	if _, err = control.Write([]byte{'R'}); err == nil && restoreSignal(control, 'Y') {
		return true, nil
	}
	if err = exchangeTree(dir, live); err != nil {
		return false, err
	}
	_, _ = control.Write([]byte{'B'})
	return true, denied
}
