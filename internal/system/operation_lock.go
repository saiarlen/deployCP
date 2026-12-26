package system

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

var ErrPendingUpdate = errors.New("unfinished DeployCP update, run update.sh --recover-only")
var ErrOperationBusy = errors.New("another DeployCP operation is running, retry when it finishes")

// LockOperations uses the same advisory lock as the Linux backup and update
// scripts. Close releases it, including after a process exit. Never unlink it.
func LockOperations(database string) (*os.File, error) {
	return lockOperations(database, os.O_CREATE)
}

// Installed host maintenance must never create a root-private replacement
// for the shared file reserved by the installer.
func LockExistingOperations(database string) (*os.File, error) {
	return lockOperations(database, 0)
}

func lockOperations(database string, create int) (*os.File, error) {
	if real, err := filepath.EvalSymlinks(database); err == nil {
		database = real
	}
	f, err := os.OpenFile(database+".operations.lock", create|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, fmt.Errorf("open host operation lock: %w", err)
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrOperationBusy
		}
		return nil, fmt.Errorf("lock host operations: %w", err)
	}
	if _, err := os.Stat(database + ".update-pending"); !os.IsNotExist(err) {
		f.Close()
		return nil, ErrPendingUpdate
	}
	return f, nil
}

// RetainOperations lets a detached worker keep the same flock when the
// HTTP handler returns. Prevent unrelated child processes inheriting it.
func RetainOperations(lock *os.File) (*os.File, error) {
	if lock == nil {
		return nil, os.ErrInvalid
	}
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	fd, err := syscall.Dup(int(lock.Fd()))
	if err != nil {
		return nil, err
	}
	syscall.CloseOnExec(fd)
	return os.NewFile(uintptr(fd), "job-lock"), nil
}
