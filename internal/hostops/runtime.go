package hostops

import (
	"context"
	"deploycp/internal/webpolicy"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type Runtime struct {
	// Persist the unit format so older records can still be checked and
	// restored byte for byte until the next successful runtime edit.
	Guarded                            bool    `json:",omitempty"`
	PortEnv                            *string `json:",omitempty"`
	ExecMode                           string  `json:",omitempty"`
	PinPath                            bool    `json:",omitempty"`
	WorkDir                            string  `json:",omitempty"`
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
	limits, startLimit := "", ""
	if a.Manager != "" || a.Requirements != "" {
		start, limits = a.managerCommand(bin, dir)
	} else if a.PinPath && a.Kind != "binary" {
		limits = "Environment=PATH=" + strings.TrimSuffix(bin, "/") + ":/usr/local/bin:/usr/bin:/bin\n"
	}
	if a.Guarded {
		// A failed preflight or readiness check also counts as a failed start.
		startLimit = "StartLimitIntervalSec=90s\nStartLimitBurst=5\n"
		// Never pass site-controlled variables to the privileged pre-start command.
		limits += fmt.Sprintf("ExecStartPre=+/opt/deploycp/bin/deploycp runtime-guard %s %d\n", a.unit(), a.Port)
		limits += fmt.Sprintf("ExecStartPost=/opt/deploycp/bin/deploycp runtime-ready %s %d\n", a.Domain, a.Port)
		if len(a.Vars) > 0 || a.portEnv() != "" {
			limits += "LoadCredential=runtime.env:" + recordsDir + "/" + a.name() + ".env\n"
			start = "/opt/deploycp/bin/deploycp runtime-exec " + start
		}
	} else if len(a.Vars) > 0 {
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
%s[Service]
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
`, a.Domain, startLimit, user, user, dir, a.Port, start, a.Args, a.Restart, a.Home(), limits)
}

func (a Runtime) apply(ctx context.Context) response {
	err := withRegistry(func() error {
		s, err := a.SiteRef.load()
		if err != nil || !a.validWorkingDirectory() || s.Kind != a.Kind || s.Port != 0 || a.Kind != "binary" && !installedSelector(a.Kind, a.Version) {
			return denied
		}
		unit := s.unit() + ".service"
		file := "/etc/systemd/system/" + unit
		// Refuse to shadow existing vendor units or accept existing overrides.
		out, err := command(ctx, "/usr/bin/systemctl", "show", "--property=LoadState", "--value", unit).Output()
		if err != nil || strings.TrimSpace(string(out)) != "not-found" || trustedParent(file) != nil {
			return denied
		}
		if err := availableRuntimePort(ctx, a.Port); err != nil {
			return err
		}
		a.Guarded = true
		data, err := a.envData()
		if err != nil {
			return err
		}
		if data != "" {
			if err = publish(s.envFile(), data, 0600, 0); err != nil {
				return err
			}
		} else if _, e := os.Lstat(s.envFile()); !os.IsNotExist(e) {
			return denied
		}
		a.PinPath = a.Kind != "binary"
		if err = publish(file, a.service(s.User), 0644, 0); err != nil {
			if data != "" {
				_ = os.Remove(s.envFile())
			}
			return err
		}
		success := false
		defer func() {
			if !success {
				rollback(func(c context.Context) {
					_ = system(c, "disable", "--now", unit)
					_ = os.Remove(file)
					if data != "" {
						_ = os.Remove(s.envFile())
					}
					_ = system(c, "daemon-reload")
				})
			}
		}()
		if system(ctx, "daemon-reload") != nil || !managedApp(ctx, s.unit()) || system(ctx, "enable", "--now", unit) != nil {
			return errStartRuntime
		}
		if err := a.verifyListener(ctx, s.UID); err != nil {
			return err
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
	return runtimeResponse(err, a.Port)
}
