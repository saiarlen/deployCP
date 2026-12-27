package hostops

import (
	"context"
	"deploycp/internal/panelidentity"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func peer(c *net.UnixConn, uid uint32) bool {
	raw, err := c.SyscallConn()
	if err != nil {
		return false
	}
	var cred *unix.Ucred
	err = raw.Control(func(fd uintptr) { cred, _ = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) })
	return err == nil && cred != nil && cred.Uid == uid && cred.Pid > 0
}

// Serve handles one systemd Accept=yes connection. It never reads a panel
// environment file, database, URL, command string or caller-specified path.
func Serve() error {
	if os.Geteuid() != 0 {
		return denied
	}
	uid, err := panelidentity.UID()
	if err != nil {
		return err
	}
	c, err := net.FileConn(os.Stdin)
	if err != nil {
		return err
	}
	defer c.Close()
	conn, ok := c.(*net.UnixConn)
	if !ok || !peer(conn, uid) {
		return denied
	}
	return serve(conn)
}

func serve(conn *net.UnixConn) error {
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var head [2]byte
	rights := make([]byte, unix.CmsgSpace(4))
	n, m, flags, _, err := conn.ReadMsgUnix(head[:], rights)
	if err != nil || n == 0 || flags&unix.MSG_CTRUNC != 0 {
		return denied
	}
	var lock *os.File
	if m > 0 {
		msgs, err := unix.ParseSocketControlMessage(rights[:m])
		if err != nil || len(msgs) != 1 {
			return denied
		}
		fds, err := unix.ParseUnixRights(&msgs[0])
		if err != nil || len(fds) != 1 {
			return denied
		}
		unix.CloseOnExec(fds[0])
		lock = os.NewFile(uintptr(fds[0]), "operation-lock")
		defer lock.Close()
	}
	if _, err = io.ReadFull(conn, head[n:]); err != nil {
		return err
	}
	size := binary.BigEndian.Uint16(head[:])
	if size > maxRequest {
		return denied
	}
	data := make([]byte, size)
	if _, err = io.ReadFull(conn, data); err != nil {
		return err
	}
	r, err := decode(data)
	if err != nil {
		return err
	}
	if _, err = os.Lstat(strings.TrimSuffix(lockPath, ".operations.lock") + ".update-pending"); !os.IsNotExist(err) {
		return denied
	}
	if lock != nil {
		if r.Operation == "expand" || r.Package != nil {
			info, err := lock.Stat()
			if err != nil || !info.Mode().IsRegular() {
				return denied
			}
			ref, err := os.Lstat(lockPath)
			if err != nil || !os.SameFile(info, ref) || unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
				return denied
			}
		} else if r.Operation == "site-files" {
			fd := int(lock.Fd())
			domain, e := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_DOMAIN)
			kind, k := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TYPE)
			other, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
			if e != nil || k != nil || err != nil || domain != unix.AF_UNIX || kind != unix.SOCK_STREAM || other.Uid == 0 || !peer(conn, other.Uid) {
				return denied
			}
		} else if r.Operation != "site-archive" && r.Operation != "site-restore" && r.Operation != "site-import" {
			return denied
		}
	}
	result := execute(r, lock)
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return json.NewEncoder(conn).Encode(result)
}

func Call(ctx context.Context, r Request, lock *os.File) (string, error) {
	if r.validate() != nil || (r.Package != nil || r.Operation == "expand" || r.Operation == "site-archive" || r.Operation == "site-files" || r.Operation == "site-restore" || r.Operation == "site-import") != (lock != nil) {
		return "", denied
	}
	timeout := time.Minute
	if r.Operation == "panel-domain" || r.Operation == "tls-issue" || r.Operation == "tls-renew" || r.Operation == "site-git" {
		timeout = 4 * time.Minute
	}
	if r.Operation == "runtime-prepare" || r.Operation == "site-git" && r.Git != nil && r.Git.BuildPreset != "" {
		timeout = 11 * time.Minute
	}
	if lock != nil {
		timeout = time.Hour + time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
	if err != nil {
		return "", err
	}
	defer c.Close()
	conn := c.(*net.UnixConn)
	if !peer(conn, 0) {
		return "", denied
	}
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	data, err := json.Marshal(r)
	if err != nil || len(data) > maxRequest {
		return "", denied
	}
	var head [2]byte
	binary.BigEndian.PutUint16(head[:], uint16(len(data)))
	var rights []byte
	if lock != nil {
		rights = unix.UnixRights(int(lock.Fd()))
	}
	if n, _, err := conn.WriteMsgUnix(head[:], rights, nil); err != nil || n != len(head) {
		return "", errors.New("host helper unavailable")
	}
	if _, err = conn.Write(data); err != nil {
		return "", err
	}
	var res response
	if err = json.NewDecoder(io.LimitReader(conn, 6*maxOutput+128)).Decode(&res); err != nil {
		return "", fmt.Errorf("host helper response: %w", err)
	}
	if res.Failed {
		return res.Output, errors.New("host operation failed")
	}
	return res.Output, nil
}

// Check systemd's effective unit, not the panel's mutable service record.
// Reject aliases, drop-ins and units that still run as root.
func managedApp(ctx context.Context, name string) bool {
	if !appUnit.MatchString(name) {
		return false
	}
	file := "/etc/systemd/system/" + name + ".service"
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Sys().(*syscall.Stat_t).Uid != 0 {
		return false
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/systemctl", "show", "--property=User,FragmentPath,DropInPaths,NeedDaemonReload", "--", name+".service")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "SYSTEMD_PAGER=cat"}
	output, err := cmd.Output()
	if err != nil {
		return false
	}
	properties := map[string]string{}
	for _, line := range strings.Split(string(output), "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			properties[key] = value
		}
	}
	if properties["FragmentPath"] != file || properties["DropInPaths"] != "" || properties["NeedDaemonReload"] != "no" || properties["User"] == "" {
		return false
	}
	u, err := user.Lookup(properties["User"])
	if err != nil || u.Uid == "0" || u.Gid == "0" {
		return false
	}
	return strings.HasPrefix(u.HomeDir, "/home/deploycp-sites/") && !strings.Contains(u.HomeDir, "..")
}
