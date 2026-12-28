package hostops

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

// Only the root worker selects log paths and journal match fields.
const siteLogDir = "/var/log/deploycp/system/sites"
const stateLogDir = "/var/lib/deploycp/site-logs"

var logToken = regexp.MustCompile("^[A-Z2-7]{26}$")

func (s siteRecord) logDir() string {
	if s.StateLogs {
		return stateLogDir
	}
	return siteLogDir
}

func (s *siteRecord) prepareLogs() error {
	// Ubuntu's syslog group can write /var/log. Never relax trustedParent
	// or chmod a shared system directory. Pin the choice at creation so
	// later permission changes cannot alter a registered Nginx config.
	if st, err := os.Lstat("/var/log"); err == nil && st.IsDir() && st.Mode().Perm()&0020 != 0 {
		s.StateLogs = true
	}
	dir := s.logDir()
	if trustedParent(dir) != nil {
		return denied
	}
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil || rootDir(dir) != nil || info.Mode().Perm() != 0700 {
		return denied
	}
	s.LogID = rand.Text()
	for _, kind := range []string{"access", "error"} {
		if _, err := os.Lstat(s.logFile(kind)); !os.IsNotExist(err) {
			return denied
		}
	}
	return nil
}

func (s siteRecord) logFile(kind string) string {
	return fmt.Sprintf("%s/%s-%s-%s.log", s.logDir(), s.name(), s.LogID, kind)
}

func (r Request) siteLog(ctx context.Context) response {
	s, err := r.Log.load()
	if err != nil {
		return response{Failed: true}
	}
	if r.Operation == "site-custom-log" || r.Operation == "site-custom-logs" {
		return customLogs(s.Home()+"/logs", s.UID, r.LogName, r.Lines)
	}
	if r.Operation == "site-runtime-size" {
		return s.runtimeSize(ctx)
	}
	if r.Operation == "site-runtime-info" {
		info, e := s.runtimeInfo()
		if e != nil {
			return response{Failed: true}
		}
		info.UnitVerified = s.Runtime != nil && s.ownsUnit(ctx)
		data, _ := json.MarshalIndent(info, "", "  ")
		return response{Output: string(data)}
	}
	if r.Operation == "site-vhost" {
		return response{Output: s.nginx()}
	}
	if strings.HasPrefix(r.Operation, "site-journal") || r.Operation == "site-unit" {
		if !s.ownsUnit(ctx) {
			return response{Failed: true}
		}
		if r.Operation == "site-unit" {
			return response{Output: s.Runtime.service(s.User)}
		}
		// A domain can be retired and re-created with the same unit name.
		// The site UID must also match the trusted journal metadata.
		cmd := command(ctx, "/usr/bin/journalctl", "--no-pager", "--quiet", "-n", strconv.Itoa(r.Lines), "_SYSTEMD_UNIT="+s.unit()+".service", "_UID="+strconv.Itoa(s.UID))
		switch r.Operation {
		case "site-journal-errors":
			cmd.Args = append(cmd.Args, "--priority=0..3")
		case "site-journal-other":
			cmd.Args = append(cmd.Args, "--priority=4..7")
		}
		var data journalTail
		cmd.Stdout = &data
		if cmd.Run() != nil {
			return response{Failed: true}
		}
		return response{Output: string(data)}
	}
	kind := "access"
	if r.Operation == "site-error" {
		kind = "error"
	}
	path := s.logFile(kind)
	if !logToken.MatchString(s.LogID) || trustedParent(path) != nil {
		return response{Failed: true}
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return response{Failed: true}
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Sys().(*syscall.Stat_t).Nlink != 1 {
		return response{Failed: true}
	}
	out, err := siteLogTail(f, st.Size(), r.Lines)
	return response{Failed: err != nil, Output: out}
}

// Retain the newest bytes even if the requested number of lines is large.
type journalTail []byte

func (w *journalTail) Write(data []byte) (int, error) {
	n := len(data)
	if n >= maxOutput {
		*w = append((*w)[:0], data[n-maxOutput:]...)
	} else {
		*w = append(*w, data...)
		if len(*w) > maxOutput {
			*w = (*w)[len(*w)-maxOutput:]
		}
	}
	return n, nil
}

var customLogName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,99}\.log$`)

// Pin the real logs directory. Both discovery and reading check file ownership
// on the descriptor, including after a rename or log rotation.
func customLogs(path string, uid int, name string, lines int) response {
	fail := response{Failed: true}
	d, err := os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return fail
	}
	defer d.Close()
	names := []string{name}
	if name == "" {
		names, err = d.Readdirnames(512)
		if err != nil && err != io.EOF {
			return fail
		}
		sort.Strings(names)
	}
	out := []string{}
	for _, n := range names {
		if !customLogName.MatchString(n) {
			continue
		}
		fd, e := unix.Openat(int(d.Fd()), n, unix.O_NOFOLLOW|unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if e != nil {
			continue
		}
		f := os.NewFile(uintptr(fd), n)
		st, e := f.Stat()
		if e == nil && st.Mode().IsRegular() && int(st.Sys().(*syscall.Stat_t).Uid) == uid && st.Sys().(*syscall.Stat_t).Nlink == 1 {
			if name != "" {
				data, e := siteLogTail(f, st.Size(), lines)
				f.Close()
				return response{Output: data, Failed: e != nil}
			}
			out = append(out, n)
		}
		f.Close()
		if len(out) >= 64 {
			break
		}
	}
	if name != "" {
		return fail
	}
	data, _ := json.Marshal(out)
	return response{Output: string(data)}
}

func siteLogTail(f io.ReaderAt, size int64, lines int) (string, error) {
	start := max(int64(0), size-maxOutput)
	data, err := io.ReadAll(io.NewSectionReader(f, start, size-start))
	if err != nil {
		return "", err
	}
	end := len(bytes.TrimSuffix(data, []byte("\n")))
	for range lines {
		i := bytes.LastIndexByte(data[:end], '\n')
		if i < 0 {
			return string(data), nil
		}
		end = i
	}
	return string(data[end+1:]), nil
}

// RuntimeInfo deliberately omits environment variables, arguments and credentials.
type RuntimeInfo struct {
	PortEnv                                          string
	UnitVerified, TLS                                bool
	PendingTLS, TLSNames                             []string
	Kind, Version, Manager, PythonEnv, WorkDir, Mode string
	Workers, Timeout, Port                           int
}

func (s siteRecord) runtimeInfo() (RuntimeInfo, error) {
	pin, err := s.shellRuntime()
	if err != nil {
		return RuntimeInfo{}, err
	}
	info := RuntimeInfo{Kind: s.Kind, Version: pin.Version, TLS: s.TLS != "", PendingTLS: s.PendingTLS}
	if info.TLS {
		info.TLSNames = strings.Fields(s.serverNames())
	}
	if a := s.Runtime; a != nil {
		if a.SiteRef != s.SiteRef || a.validate("site-runtime") != nil {
			return RuntimeInfo{}, denied
		}
		info.PortEnv = a.portEnv()
		info.PythonEnv = s.pythonEnvironment()
		info.WorkDir = a.workPath()
		info.Manager = a.Manager
		if info.Manager == "" {
			info.Manager = "systemd"
		}
		info.Mode = a.ExecMode
		if a.Manager == "pm2" && info.Mode == "" {
			info.Mode = "fork"
			if a.Workers > 0 {
				info.Mode = "cluster"
			}
		}
		info.Workers = a.Workers
		info.Timeout = a.Timeout
		info.Port = a.Port
	}
	return info, nil
}
