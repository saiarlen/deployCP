package hostops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
)

var requirementDigest = regexp.MustCompile("^[a-f0-9]{64}$")
var wsgiEntry = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*(\.[a-zA-Z_][a-zA-Z0-9_]*)*:[a-zA-Z_][a-zA-Z0-9_]*$`)

// Empty denotes the original direct service. Keep its rendered unit identical
// so updates can still verify and operate existing v1.2 runtime records.
func (a Runtime) validManager(op string) bool {
	if a.ExecMode != "" && (a.Manager != "pm2" || a.ExecMode != "fork" && a.ExecMode != "cluster" || a.ExecMode == "fork" && a.Workers > 1) {
		return false
	}
	if a.Workers < 0 || a.Workers > 256 || a.Timeout < 0 || a.Timeout > 86400 {
		return false
	}
	if a.Requirements != "" && (a.Kind != "python" || !requirementDigest.MatchString(a.Requirements)) {
		return false
	}
	if op == "runtime-prepare" && (a.Kind != "node" && a.Kind != "python" || a.Requirements != "" || len(a.Vars) != 0) {
		return false
	}
	switch a.Manager {
	case "":
		return a.Workers == 0 && a.WorkerClass == "" && a.Timeout == 0 && safeEntry.MatchString(a.Entry)
	case "pm2":
		return a.Kind == "node" && a.Timeout == 0 && a.WorkerClass == "" && safeEntry.MatchString(a.Entry)
	case "gunicorn", "uwsgi":
		if a.Kind != "python" || len(a.Entry) > 240 || !wsgiEntry.MatchString(a.Entry) {
			return false
		}
		if a.Manager == "uwsgi" {
			return a.WorkerClass == ""
		}
		switch a.WorkerClass {
		case "", "sync", "gthread", "gevent", "uvicorn.workers.UvicornWorker":
			return true
		}
	}
	return false
}

func (a Runtime) tools() string {
	name := a.Manager
	if name == "" {
		name = "venv"
	}
	if a.Requirements != "" {
		name += "-" + a.Requirements
	}
	return a.Home() + "/.deploycp/managers/" + a.Version + "-" + name
}

func (a Runtime) managerCommand(bin, dir string) (string, string) {
	tools := a.tools()
	bind := "127.0.0.1:" + strconv.Itoa(a.Port)
	path := "Environment=PATH=" + bin + ":/usr/bin:/bin\n"
	var command string
	switch a.Manager {
	case "":
		command = tools + "/bin/python " + dir + "/" + a.Entry
	case "pm2":
		command = bin + "node " + tools + "/node_modules/pm2/bin/pm2-runtime start " + dir + "/" + a.Entry + " --name " + a.name()
		if a.ExecMode == "cluster" || a.ExecMode == "" && a.Workers > 0 {
			command += fmt.Sprintf(" -i %d", max(1, a.Workers))
		}
		if a.Memory != "" {
			command += " --max-memory-restart " + a.Memory
		}
		return command, path + "Environment=PM2_HOME=" + tools + "/run\n"
	case "gunicorn":
		command = tools + "/bin/python -m gunicorn --bind " + bind
		if a.Workers > 0 {
			command += fmt.Sprintf(" --workers %d", a.Workers)
		}
		if a.Timeout > 0 {
			command += fmt.Sprintf(" --timeout %d", a.Timeout)
		}
		if a.WorkerClass != "" {
			command += " --worker-class " + a.WorkerClass
		}
		command += " " + a.Entry
	case "uwsgi":
		command = tools + "/bin/uwsgi --master --need-app --die-on-term --virtualenv " + tools + " --http-socket " + bind + " --module " + a.Entry
		if a.Workers > 0 {
			command += fmt.Sprintf(" --processes %d", a.Workers)
		}
		if a.Timeout > 0 {
			command += fmt.Sprintf(" --harakiri %d", a.Timeout)
		}
	}
	return command, "Environment=VIRTUAL_ENV=" + tools + "\nEnvironment=PATH=" + tools + "/bin:/usr/bin:/bin\n"
}

// Package installation runs before any SQLite write transaction. The host
// never runs pip, npm or a program from a writable tenant directory as root.
func (a Runtime) prepareManager(ctx context.Context) response {
	var s siteRecord
	if withRegistry(func() error {
		var err error
		s, err = a.SiteRef.load()
		if err != nil || s.Kind != a.Kind || !installedSelector(a.Kind, a.Version) {
			return denied
		}
		if s.Port != 0 && (!s.ownsUnit(ctx) || system(ctx, "is-active", "--quiet", s.unit()) != nil) {
			return denied
		}
		return nil
	}) != nil {
		return response{Failed: true}
	}

	runtime := runtimeRoot + "/" + a.Kind + "/" + a.Version
	args := []string{"--unshare-all", "--share-net", "--die-with-parent", "--new-session", "--cap-drop", "ALL",
		"--ro-bind", "/usr", "/usr", "--symlink", "usr/bin", "/bin", "--symlink", "usr/lib", "/lib", "--symlink", "usr/lib64", "/lib64",
		"--ro-bind", "/etc/ssl/certs", "/etc/ssl/certs", "--ro-bind", "/etc/hosts", "/etc/hosts", "--ro-bind", "/etc/resolv.conf", "/etc/resolv.conf",
		"--dev", "/dev", "--proc", "/proc", "--tmpfs", "/tmp", "--ro-bind", runtime, runtime}
	args = append(args, "--ro-bind", "/opt/deploycp/bin/deploycp", "/worker", "--bind", s.Home(), s.Home(), "--chdir", s.Home(), "/worker", "site-prepare-manager")
	cmd := exec.CommandContext(ctx, "/usr/bin/bwrap", args...)
	payload, _ := json.Marshal(a)
	cmd.Stdin = bytes.NewReader(payload)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=" + runtime + "/bin:/usr/bin:/bin", "HOME=/tmp", "LANG=C.UTF-8", "PIP_DISABLE_PIP_VERSION_CHECK=1", "PIP_NO_INPUT=1"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(s.UID), Gid: uint32(s.GID), Groups: []uint32{}}}
	// Only a fixed-format requirements digest may cross the privilege boundary.
	var result limited
	cmd.Stdout = &result
	if cmd.Run() != nil {
		return response{Failed: true}
	}
	a.Requirements = result.buf.String()
	if !a.validManager("site-runtime") {
		return response{Failed: true}
	}
	return response{Output: a.Requirements}
}

func ManagerWorker() error {
	var a Runtime
	if os.Geteuid() == 0 || os.Getuid() == 0 || json.NewDecoder(io.LimitReader(os.Stdin, 8192)).Decode(&a) != nil || a.validate("runtime-prepare") != nil {
		return denied
	}
	home, err := os.Getwd()
	if err != nil || home != a.Home() {
		return denied
	}
	lock, err := os.Open(home)
	if err != nil {
		return err
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return denied
	}
	if real, e := filepath.EvalSymlinks(a.workPath()); e != nil || real != a.workPath() {
		return denied
	}
	if a.Kind == "node" {
		if a.Manager == "pm2" {
			if err := a.installManager(); err != nil {
				return err
			}
		}
		return a.installNodeDependencies()
	}
	a.Requirements, err = pythonRequirements(a.workPath())
	if err != nil {
		return err
	}
	if a.Manager == "" && a.Requirements == "" {
		return nil
	}
	if err := a.installManager(); err != nil {
		return err
	}
	_, err = io.WriteString(os.Stdout, a.Requirements)
	return err
}

func (a Runtime) installManager() (err error) {
	tools := a.tools()
	if err = os.MkdirAll(filepath.Dir(tools), 0700); err != nil {
		return err
	}
	if err = os.Mkdir(tools, 0700); os.IsExist(err) {
		info, e := os.Stat(tools + "/.ready")
		if e != nil || !info.Mode().IsRegular() {
			return denied
		}
		return nil
	} else if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(tools)
		}
	}()
	bin := runtimeRoot + "/" + a.Kind + "/" + a.Version + "/bin/"
	if a.Manager == "pm2" {
		// Resolve npm via the selected Node runtime first, then the host tool.
		if err = a.npm(tools, "install", "pm2"); err != nil {
			return err
		}
	} else {
		if err = createVenv(bin+"python3", tools); err != nil {
			return err
		}
		args := []string{"-I", "-m", "pip", "install", "--no-cache-dir"}
		wheels := a.Home() + "/.deploycp/wheels"
		if st, e := os.Stat(wheels); e == nil && st.IsDir() {
			args = append(args, "--no-index", "--find-links", wheels)
		}
		if a.Manager != "" {
			args = append(args, a.Manager)
		}
		if a.Requirements != "" {
			args = append(args, "-r", "requirements.txt")
		}
		cmd := exec.Command(tools+"/bin/python", args...)
		cmd.Dir = a.workPath()
		if err = cmd.Run(); err != nil {
			return err
		}
	}
	if a.Kind == "python" {
		digest, e := pythonRequirements(a.workPath())
		if e != nil || digest != a.Requirements {
			return denied
		}
	}
	return os.WriteFile(tools+"/.ready", []byte(a.Version+"\n"), 0600)
}
