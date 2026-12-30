package hostops

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Pin the process before checking its credentials. PID reuse must never
// redirect a signal to another site or a system service.
func signalLogin(pid int, uid string, sig unix.Signal) (bool, error) {
	fd, err := unix.PidfdOpen(pid, 0)
	if err == unix.ESRCH {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer unix.Close(fd)
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "State:\tZ") {
			return false, nil
		}
		if !strings.HasPrefix(line, "Uid:") {
			continue
		}
		ids := strings.Fields(line)
		if len(ids) != 5 {
			return false, denied
		}
		if ids[1] != uid && ids[2] != uid {
			return false, nil
		}
		if ids[1] != uid || ids[2] != uid {
			return false, denied
		}
		err = unix.PidfdSendSignal(fd, sig, nil, 0)
		if err == unix.ESRCH {
			return false, nil
		}
		return true, err
	}
	return false, denied
}

func stopLoginProcesses(ctx context.Context, uid int) error {
	if uid < 1000 {
		return denied
	}
	for i := 0; i < 31; i++ {
		entries, err := os.ReadDir("/proc")
		if err != nil {
			return err
		}
		busy := false
		sig := unix.SIGTERM
		if i >= 10 {
			sig = unix.SIGKILL
		}
		for _, entry := range entries {
			pid, e := strconv.Atoi(entry.Name())
			if e != nil || pid <= 1 {
				continue
			}
			found, e := signalLogin(pid, strconv.Itoa(uid), sig)
			if e != nil {
				return e
			}
			busy = busy || found
		}
		if !busy {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return denied
}
