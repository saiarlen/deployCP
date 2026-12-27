package hostops

import (
	"context"
	"deploycp/internal/webpolicy"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Runtime struct {
	// Persist the unit format so older records can still be checked and
	// restored byte for byte until the next successful runtime edit.
	ExecMode                           string `json:",omitempty"`
	PinPath                            bool   `json:",omitempty"`
	WorkDir                            string `json:",omitempty"`
	Vars                               map[string]string
	Manager, WorkerClass, Requirements string
	Workers, Timeout                   int
	SiteRef
	Kind, Version, Entry, Args, Memory, Restart string
	Port, CPU                                   int
}

var versionNumber = regexp.MustCompile("^[0-9]{1,3}([.][0-9]{1,3}){0,2}$")
var safeEntry = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_./-]{0,239}$")
var safeArgs = regexp.MustCompile("^[a-zA-Z0-9_.,=:/+ -]{0,512}$")
var memoryLimit = regexp.MustCompile("^[1-9][0-9]{0,9}[KMG]?$")
var dashRun = regexp.MustCompile("-+")

func (a Runtime) validate(op string) error {
	if !webpolicy.ValidPublicSubpath(a.WorkDir) {
		return denied
	}
	if _, err := a.envData(); err != nil {
		return err
	}
	if (op != "site-runtime" && op != "runtime-reset" && op != "runtime-edit" && op != "runtime-prepare") || !a.valid() || !a.validManager(op) || filepath.Clean(a.Entry) != a.Entry || !safeArgs.MatchString(a.Args) || a.Port < 1024 || a.Port > 65535 || a.CPU < 0 || a.CPU > 1000000 {
		return denied
	}
	if a.Memory != "" && !memoryLimit.MatchString(a.Memory) {
		return denied
	}
	switch a.Restart {
	case "", "on-failure", "always", "no":
	default:
		return denied
	}
	switch a.Kind {
	case "node", "python", "go":
		if strings.HasPrefix(a.Version, a.Kind) && versionNumber.MatchString(strings.TrimPrefix(a.Version, a.Kind)) {
			return nil
		}
	case "binary":
		return nil
	}
	return denied
}
func (a Runtime) workPath() string { return filepath.Join(a.Home(), "htdocs", a.WorkDir) }
func (a Runtime) validWorkingDirectory() bool {
	dir := a.workPath()
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || real != dir {
		return false
	}
	st, err := os.Stat(dir)
	return err == nil && st.IsDir()
}
func (a Runtime) service(user string) string {
	dir := a.workPath()
	start := dir + "/" + a.Entry
	bin := "/var/lib/deploycp/runtimes/" + a.Kind + "/" + a.Version + "/bin/"
	switch a.Kind {
	case "node":
		start = bin + "node " + start
	case "python":
		start = bin + "python3 " + start
	}
	limits := ""
	if a.Manager != "" || a.Requirements != "" {
		start, limits = a.managerCommand(bin, dir)
	} else if a.PinPath && a.Kind != "binary" {
		limits = "Environment=PATH=" + strings.TrimSuffix(bin, "/") + ":/usr/local/bin:/usr/bin:/bin\n"
	}
	if len(a.Vars) > 0 {
		limits += "EnvironmentFile=" + recordsDir + "/" + a.name() + ".env\n"
	}
	if a.CPU > 0 {
		limits += fmt.Sprintf("CPUQuota=%d%%\n", a.CPU)
	}
	if a.Memory != "" {
		limits += "MemoryMax=" + a.Memory + "\n"
	}
	if a.Restart == "" {
		a.Restart = "on-failure"
	}
	return fmt.Sprintf(`[Unit]
Description=DeployCP %s
After=network.target
[Service]
User=%s
Group=%s
WorkingDirectory=%s
Environment=HOST=127.0.0.1 PORT=%d
ExecStart=%s %s
Restart=%s
RestartSec=3
NoNewPrivileges=yes
ProtectSystem=strict
ReadWritePaths=%s
CapabilityBoundingSet=
PrivateTmp=yes
PrivateDevices=yes
RestrictSUIDSGID=yes
UMask=0027
%s[Install]
WantedBy=multi-user.target
`, a.Domain, user, user, dir, a.Port, start, a.Args, a.Restart, a.Home(), limits)
}

func (a Runtime) apply(ctx context.Context) response {
	err := withRegistry(func() error {
		if relayReserved(a.Port) {
			return denied
		}
		s, err := a.SiteRef.load()
		if err != nil || !a.validWorkingDirectory() || s.Kind != a.Kind || s.Port != 0 || len(a.Vars) > 0 || a.Kind != "binary" && !installedSelector(a.Kind, a.Version) {
			return denied
		}
		unit := s.unit() + ".service"
		file := "/etc/systemd/system/" + unit
		// Refuse to shadow existing vendor units or accept existing overrides.
		out, err := command(ctx, "/usr/bin/systemctl", "show", "--property=LoadState", "--value", unit).Output()
		if err != nil || strings.TrimSpace(string(out)) != "not-found" || trustedParent(file) != nil {
			return denied
		}
		listener, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(a.Port))
		if err != nil {
			return denied
		}
		listener.Close()
		a.PinPath = a.Kind != "binary"
		if err = publish(file, a.service(s.User), 0644, 0); err != nil {
			return err
		}
		success := false
		defer func() {
			if !success {
				rollback(func(c context.Context) {
					_ = system(c, "disable", "--now", unit)
					_ = os.Remove(file)
					_ = system(c, "daemon-reload")
				})
			}
		}()
		if system(ctx, "daemon-reload") != nil || !managedApp(ctx, s.unit()) || system(ctx, "enable", "--now", unit) != nil {
			return denied
		}
		if !a.listening(ctx, s.UID) {
			return denied
		}
		next := s
		next.Port = a.Port
		next.Runtime = &a
		next.Version = a.Version
		if err = s.change(ctx, next); err != nil {
			return err
		}
		success = true
		return nil
	})
	return response{Failed: err != nil}
}

// Never connect a public proxy to an unrelated service on a busy port.
func (a Runtime) listening(ctx context.Context, uid int) bool {
	addr := fmt.Sprintf("0100007F:%04X", a.Port)
	// Some managers bind before loading workers. A socket briefly owned by
	// a worker that immediately exits is not a successful handover.
	previous, stable := "", 0
	for i := 0; i < 60; i++ {
		inode := ""
		data, err := os.ReadFile("/proc/net/tcp")
		if err != nil {
			return false
		}
		for _, line := range strings.Split(string(data), "\n") {
			f := strings.Fields(line)
			if len(f) > 9 && f[1] == addr && f[3] == "0A" {
				if f[7] != strconv.Itoa(uid) {
					return false
				}
				inode = f[9]
			}
		}
		if previous != inode {
			previous, stable = inode, 0
		}
		if inode != "" {
			stable++
			if a.Manager == "" || stable >= 11 {
				return system(ctx, "is-active", "--quiet", a.unit()) == nil
			}
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(100 * time.Millisecond):
		}
	}
	return false
}
