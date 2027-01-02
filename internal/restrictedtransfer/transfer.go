package restrictedtransfer

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"deploycp/internal/hostops"

	"github.com/pkg/sftp"
)

const (
	SFTPCommand           = "restricted-sftp"
	SCPCommand            = "restricted-scp"
	ShellCommand          = "restricted-shell"
	RuntimeControlCommand = "runtime-control"
	SandboxConfigPath     = "/etc/deploycp/restricted-shell.json"
	ShellRCPath           = "/usr/local/libexec/deploycp-shell.rc"
)

type runtimeControlRequest struct {
	Docker *dockerRead `json:"docker,omitempty"`
	Action string      `json:"action"`
	Unit   string      `json:"unit"`
}
type runtimeControlResponse struct {
	Output string `json:"output"`
	Error  string `json:"error,omitempty"`
}

func runRuntimeControlClient(args []string, stdout, stderr io.Writer) error {
	if len(args) < 3 {
		return errors.New("usage: runtime-control <socket> <action> <service>")
	}
	conn, err := net.Dial("unix", args[0])
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := json.NewEncoder(conn).Encode(runtimeControlRequest{Action: args[1], Unit: args[2]}); err != nil {
		return err
	}
	var response runtimeControlResponse
	if err := json.NewDecoder(conn).Decode(&response); err != nil {
		return err
	}
	if response.Output != "" {
		_, _ = io.WriteString(stdout, response.Output)
	}
	if response.Error != "" {
		return errors.New(response.Error)
	}
	return nil
}

func serveRuntimeControl(listener net.Listener, username string, done <-chan struct{}, docker hostops.ShellDocker) {
	slots := make(chan struct{}, 4)
	for {
		if unixListener, ok := listener.(*net.UnixListener); ok {
			_ = unixListener.SetDeadline(time.Now().Add(time.Second))
		}
		conn, err := listener.Accept()
		if err != nil {
			select {
			case <-done:
				return
			default:
				continue
			}
		}
		select {
		case slots <- struct{}{}:
			go func() { defer func() { <-slots }(); handleRuntimeControl(conn, username, docker) }()
		default:
			conn.Close()
		}
	}
}

func handleRuntimeControl(conn net.Conn, username string, docker hostops.ShellDocker) {
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	defer conn.Close()
	var request runtimeControlRequest
	if err := json.NewDecoder(io.LimitReader(conn, 4096)).Decode(&request); err != nil {
		return
	}
	response := runtimeControlResponse{}
	if request.Docker != nil {
		r := request.Docker
		if request.Action != "" || request.Unit != "" || !r.valid() {
			return
		}
		out, err := docker.Read(r.Status, r.Service, r.Since, r.Lines)
		if err != nil {
			response.Error = "Docker read unavailable. Check the service, deployment and SSH permissions."
		} else {
			response.Output = out
		}
	} else if !validRuntimeControlRequest(request) {
		response.Error = "only start, stop, restart, status, and is-active are allowed for DeployCP app services"
	} else if !runtimeServiceOwnedBy(request.Unit, username) {
		response.Error = "service is not assigned to this platform user"
	} else {
		binary, _ := exec.LookPath("systemctl")
		if binary == "" {
			binary = "/bin/systemctl"
		}
		output, err := exec.Command(binary, request.Action, request.Unit).CombinedOutput()
		response.Output = string(output)
		if err != nil {
			response.Error = strings.TrimSpace(err.Error())
		}
	}
	_ = json.NewEncoder(conn).Encode(response)
}

func validRuntimeControlRequest(request runtimeControlRequest) bool {
	if !strings.HasPrefix(request.Unit, "deploycp-app-") || strings.ContainsAny(request.Unit, " \t\r\n/") {
		return false
	}
	for _, r := range request.Unit {
		if !(r == '-' || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	switch request.Action {
	case "start", "stop", "restart", "status", "is-active":
		return true
	}
	return false
}

func runtimeServiceOwnedBy(unit, username string) bool {
	binary, _ := exec.LookPath("systemctl")
	if binary == "" {
		binary = "/bin/systemctl"
	}
	output, err := exec.Command(binary, "show", "--property=User", "--value", unit).Output()
	return err == nil && strings.TrimSpace(string(output)) == username
}

// Run handles the privileged transfer-only commands before the main
// application is initialized. The caller must be the managed sudo rule.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) (bool, error) {
	if len(args) > 0 && args[0] == "docker-read" {
		return true, runDockerRead(args[1:], stdout)
	}
	if len(args) == 0 || (args[0] != SFTPCommand && args[0] != SCPCommand && args[0] != ShellCommand && args[0] != RuntimeControlCommand) {
		return false, nil
	}
	if args[0] == RuntimeControlCommand {
		return true, runRuntimeControlClient(args[1:], stdout, stderr)
	}
	account, uid, gid, err := lookupSudoAccount()
	if err != nil {
		return true, err
	}
	if args[0] == ShellCommand {
		return true, serveRestrictedShell(account, uid, gid, stdin, stdout, stderr)
	}
	if err := enterUserChroot(account, uid, gid); err != nil {
		return true, err
	}
	switch args[0] {
	case SFTPCommand:
		return true, serveSFTP(account.HomeDir, stdin, stdout)
	case SCPCommand:
		if len(args) < 2 {
			return true, errors.New("missing SCP server command")
		}
		return true, serveSCP(strings.Join(args[1:], " "), account.HomeDir, stdin, stdout)
	default:
		return false, nil
	}
}

// A credential must fit Linux uid_t/gid_t and cannot be root or the
// all-ones sentinel used to leave an ID unchanged.
func validRestrictedID(id int) bool {
	return id > 0 && uint64(id) < 1<<32-1
}

func lookupSudoAccount() (*user.User, int, int, error) {
	if os.Geteuid() != 0 {
		return nil, 0, 0, errors.New("restricted access helper must run through sudo")
	}
	username := strings.TrimSpace(os.Getenv("SUDO_USER"))
	if username == "" || username == "root" {
		return nil, 0, 0, errors.New("restricted access user is unavailable")
	}
	account, err := user.Lookup(username)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("lookup restricted access user: %w", err)
	}
	uid, err := strconv.Atoi(account.Uid)
	if err != nil || !validRestrictedID(uid) {
		return nil, 0, 0, errors.New("invalid restricted access uid")
	}
	gid, err := strconv.Atoi(account.Gid)
	if err != nil || !validRestrictedID(gid) {
		return nil, 0, 0, errors.New("invalid restricted access gid")
	}
	return account, uid, gid, nil
}

func enterUserChroot(account *user.User, uid, gid int) error {
	root, err := filepath.EvalSymlinks(filepath.Clean(account.HomeDir))
	if err != nil {
		return fmt.Errorf("resolve restricted transfer root: %w", err)
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return errors.New("restricted transfer root is not a directory")
	}

	groups, err := restrictedGroups(account)
	if err != nil {
		return err
	}
	if err := syscall.Chroot(root); err != nil {
		return fmt.Errorf("chroot restricted transfer: %w", err)
	}
	if err := os.Chdir("/"); err != nil {
		return fmt.Errorf("enter restricted transfer root: %w", err)
	}
	if err := syscall.Setgroups(groups); err != nil {
		return fmt.Errorf("drop restricted transfer groups: %w", err)
	}
	if err := syscall.Setgid(gid); err != nil {
		return fmt.Errorf("drop restricted transfer gid: %w", err)
	}
	if err := syscall.Setuid(uid); err != nil {
		return fmt.Errorf("drop restricted transfer uid: %w", err)
	}
	if os.Geteuid() != uid || os.Getegid() != gid {
		return errors.New("restricted transfer privilege drop failed")
	}
	return nil
}

type SandboxConfig struct {
	Managed     bool   `json:"managed"`
	RuntimeRoot string `json:"runtime_root"`
}

func serveRestrictedShell(account *user.User, uid, gid int, stdin io.Reader, stdout, stderr io.Writer) error {
	if account == nil {
		return errors.New("restricted shell account is unavailable")
	}
	home, err := filepath.EvalSymlinks(filepath.Clean(account.HomeDir))
	if err != nil {
		return fmt.Errorf("resolve restricted shell home: %w", err)
	}
	if info, statErr := os.Stat(home); statErr != nil || !info.IsDir() {
		return errors.New("restricted shell home is not a directory")
	}
	rawConfig, err := os.ReadFile(SandboxConfigPath)
	if err != nil {
		return fmt.Errorf("read restricted shell configuration: %w", err)
	}
	var cfg SandboxConfig
	if err := json.Unmarshal(rawConfig, &cfg); err != nil {
		return fmt.Errorf("parse restricted shell configuration: %w", err)
	}
	runtimeRoot := filepath.Clean(strings.TrimSpace(cfg.RuntimeRoot))
	if runtimeRoot == "/" || !filepath.IsAbs(runtimeRoot) {
		return errors.New("restricted shell runtime root is invalid")
	}
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		return errors.New("bubblewrap is required for interactive platform SSH")
	}
	cred, err := shellCredentials(account, uid, gid)
	if err != nil {
		return err
	}
	var pin hostops.ShellRuntime
	if cfg.Managed {
		pin, err = hostops.RestrictedRuntime(home, hostops.Login{User: account.Username, UID: uid, GID: gid})
		if err != nil {
			return err
		}
	}
	controlDir, err := os.MkdirTemp("/run", "deploycp-runtime-")
	if err != nil {
		return fmt.Errorf("create runtime control directory: %w", err)
	}
	defer os.RemoveAll(controlDir)
	if err := os.Chmod(controlDir, 0o711); err != nil {
		return err
	}
	if pin.Kind == "python" {
		// venv records the directory of argv[0] as its home. Use the real
		// interpreter, never a temporary alias or the relocated Debian bin link.
		real, err := filepath.EvalSymlinks(pin.Binary)
		if err != nil {
			return err
		}
		launcher := filepath.Join(controlDir, "python")
		script := "#!/bin/sh\nexec '" + strings.ReplaceAll(real, "'", "'\\''") + "' \"$@\"\n"
		if err := os.WriteFile(launcher, []byte(script), 0700); err != nil {
			return err
		}
		if err := os.Chmod(launcher, 0755); err != nil {
			return err
		}
	}
	controlPath := filepath.Join(controlDir, "control.sock")
	listener, err := net.Listen("unix", controlPath)
	if err != nil {
		return fmt.Errorf("create runtime control socket: %w", err)
	}
	defer listener.Close()
	if err := os.Chown(controlPath, uid, gid); err != nil {
		return err
	}
	if err := os.Chmod(controlPath, 0o600); err != nil {
		return err
	}
	done := make(chan struct{})
	defer close(done)
	var docker hostops.ShellDocker
	if cfg.Managed {
		docker = hostops.RestrictedDocker(home, hostops.Login{User: account.Username, UID: uid, GID: gid})
	}
	go serveRuntimeControl(listener, account.Username, done, docker)
	args := buildBubblewrapArgs(account, home, cfg, pin, controlDir, controlPath)
	command := exec.Command(bwrap, args...)
	// Enter the user namespace as the login itself. Inside a single-ID
	// namespace a subsequent setresuid to the host UID can fail with EPERM.
	// Keep privileged service actions in the separately checked socket broker.
	command.Dir = "/"
	command.SysProcAttr = &syscall.SysProcAttr{Credential: cred}
	command.Stdin = stdin
	command.Stdout = stdout
	command.Stderr = stderr
	command.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin"}
	if err := command.Run(); err != nil {
		return fmt.Errorf("restricted shell sandbox: %w", err)
	}
	return nil
}

// Apply the same group policy to the shell, SFTP and legacy SCP.
func restrictedGroups(account *user.User) ([]int, error) {
	raw, err := account.GroupIds()
	if err != nil {
		return nil, fmt.Errorf("resolve restricted access groups: %w", err)
	}
	return parseRestrictedGroups(raw)
}

func parseRestrictedGroups(raw []string) ([]int, error) {
	groups := make([]int, 0, len(raw))
	for _, id := range raw {
		group, err := strconv.Atoi(id)
		if err != nil || !validRestrictedID(group) {
			return nil, errors.New("invalid restricted access group")
		}
		groups = append(groups, group)
	}
	return groups, nil
}

func shellCredentials(account *user.User, uid, gid int) (*syscall.Credential, error) {
	if account == nil || !validRestrictedID(uid) || !validRestrictedID(gid) || account.Uid != strconv.Itoa(uid) || account.Gid != strconv.Itoa(gid) {
		return nil, errors.New("invalid restricted shell identity")
	}
	groups, err := restrictedGroups(account)
	if err != nil {
		return nil, err
	}
	cred := &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}
	for _, group := range groups {
		cred.Groups = append(cred.Groups, uint32(group))
	}
	return cred, nil
}

func shellEnvironment(managed bool, pin hostops.ShellRuntime, controlDir string) []string {
	const systemPath = "/usr/local/bin:/usr/bin:/bin"
	var args []string
	path := systemPath
	if managed {
		args = append(args, "--setenv", "DEPLOYCP_MANAGED_SITE", "1")
	}
	if pin.Binary != "" {
		dir := filepath.Dir(pin.Binary)
		const aliases = "/run/deploycp-bin"
		// Distribution Python slots can contain only python3. A versioned
		// PHP CLI can exist without an unversioned executable in the slot.
		if pin.Kind == "php" && filepath.Base(pin.Binary) != "php" {
			args = append(args, "--dir", aliases, "--symlink", pin.Binary, aliases+"/php")
			dir = aliases
		} else if pin.Kind == "python" {
			wheels := filepath.Join(filepath.Dir(dir), "usr/share/python-wheels")
			if st, err := os.Lstat(wheels); err == nil && st.IsDir() {
				args = append(args, "--ro-bind", wheels, hostops.PythonWheels)
			}
			args = append(args, "--dir", aliases, "--symlink", controlDir+"/python", aliases+"/python", "--symlink", controlDir+"/python", aliases+"/python3")
			dir = aliases + ":" + dir
		}
		if pin.Kind == "php" {
			// Load CLI extensions without exposing FPM pool configurations.
			base := "/etc/php/" + pin.Version
			for _, file := range []string{base + "/cli", base + "/mods-available", "/etc/php.ini", "/etc/php.d"} {
				if st, err := os.Lstat(file); err == nil && (st.IsDir() || st.Mode().IsRegular()) {
					args = append(args, "--ro-bind", file, file)
				}
			}
		}
		path = dir + ":" + systemPath
		args = append(args, "--setenv", "DEPLOYCP_RUNTIME", pin.Kind, "--setenv", "DEPLOYCP_RUNTIME_VERSION", pin.Version, "--setenv", "DEPLOYCP_RUNTIME_BINARY", pin.Binary)
	}
	return append(args, "--setenv", "PATH", path)
}

func buildBubblewrapArgs(account *user.User, home string, cfg SandboxConfig, pin hostops.ShellRuntime, controlDir, controlPath string) []string {
	runtimeRoot := filepath.Clean(cfg.RuntimeRoot)
	term := strings.TrimSpace(os.Getenv("TERM"))
	if term == "" || strings.ContainsAny(term, " \t\r\n/") {
		term = "xterm-256color"
	}
	args := []string{
		"--die-with-parent",
		"--unshare-user",
		"--cap-drop", "ALL",
		"--unshare-ipc",
		"--unshare-pid",
		"--unshare-uts",
		"--unshare-cgroup-try",
		"--hostname", "deploycp-sandbox",
		"--proc", "/proc",
		"--dev", "/dev",
		"--tmpfs", "/tmp",
		// Create shared namespace parents explicitly before mounting private
		// files or directories below them. Bubblewrap derives automatically
		// created parent permissions from the mounted source; a 0640 passwd
		// file or 2770 platform home can therefore produce a root-only 0750
		// parent that the site account cannot traverse for the login.
		"--dir", "/etc",
		"--dir", "/run",
		"--dir", "/var",
		"--symlink", "../run", "/var/run",
		"--clearenv",
		"--setenv", "HOME", home,
		"--setenv", "USER", account.Username,
		"--setenv", "LOGNAME", account.Username,
		"--setenv", "SHELL", "/bin/bash",
		"--setenv", "TERM", term,
		"--setenv", "LANG", "C.UTF-8",
	}
	args = append(args, "--setenv", "DEPLOYCP_RUNTIME_CONTROL_SOCKET", controlPath, "--ro-bind", controlDir, controlDir)
	for _, source := range []string{"/usr", "/bin", "/sbin", "/lib", "/lib64"} {
		if _, err := os.Stat(source); err == nil {
			args = append(args, "--ro-bind", source, source)
		}
	}
	for _, source := range []string{
		"/etc/passwd", "/etc/group", "/etc/login.defs", "/etc/bash.bashrc",
		"/etc/nsswitch.conf", "/etc/resolv.conf", "/etc/hosts",
		"/etc/ssl", "/etc/pki", "/etc/ca-certificates", "/etc/localtime", "/etc/ld.so.cache",
		"/etc/gitconfig", "/etc/machine-id",
	} {
		if _, err := os.Stat(source); err == nil {
			args = append(args, "--ro-bind", source, source)
		}
	}
	if info, err := os.Stat(runtimeRoot); err == nil && info.IsDir() {
		args = append(args, "--ro-bind", runtimeRoot, runtimeRoot)
	}
	args = append(args, shellEnvironment(cfg.Managed, pin, controlDir)...)
	// Bubblewrap creates missing intermediate target directories itself. Those
	// implicit ancestors can be non-traversable after credentials change even
	// when the mounted home itself is correctly owned. Declare every ancestor
	// explicitly before binding the home and force it to be traversable so a
	// site user can resolve $HOME even if the privileged helper has umask 0077.
	for _, parent := range sandboxHomeParents(home) {
		args = append(args, "--dir", parent, "--chmod", "0755", parent)
	}
	return append(args,
		"--bind", home, home, "--chdir", home,
		"/bin/bash", "--noprofile", "--rcfile", ShellRCPath, "-i",
	)
}

func sandboxHomeParents(home string) []string {
	parent := filepath.Dir(filepath.Clean(home))
	if parent == "." || parent == "/" || !filepath.IsAbs(parent) {
		return nil
	}
	parents := make([]string, 0, 4)
	for parent != "/" && parent != "." {
		parents = append(parents, parent)
		parent = filepath.Dir(parent)
	}
	for left, right := 0, len(parents)-1; left < right; left, right = left+1, right-1 {
		parents[left], parents[right] = parents[right], parents[left]
	}
	return parents
}

type stdioReadWriteCloser struct {
	io.Reader
	io.Writer
}

func (stdioReadWriteCloser) Close() error { return nil }

func serveSFTP(originalHome string, stdin io.Reader, stdout io.Writer) error {
	fs := &chrootFS{originalHome: originalHome, root: "/"}
	handlers := sftp.Handlers{FileGet: fs, FilePut: fs, FileCmd: fs, FileList: fs}
	server := sftp.NewRequestServer(stdioReadWriteCloser{Reader: stdin, Writer: stdout}, handlers)
	defer server.Close()
	if err := server.Serve(); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("serve restricted SFTP: %w", err)
	}
	return nil
}

type chrootFS struct {
	originalHome string
	root         string
}

type fileInfoLister []os.FileInfo

func (items fileInfoLister) ListAt(dst []os.FileInfo, offset int64) (int, error) {
	if offset >= int64(len(items)) {
		return 0, io.EOF
	}
	n := copy(dst, items[offset:])
	if n < len(dst) {
		return n, io.EOF
	}
	return n, nil
}

func virtualPath(raw string) string {
	clean := path.Clean("/" + strings.TrimPrefix(raw, "/"))
	return filepath.FromSlash(clean)
}

func (fs *chrootFS) path(raw string) string {
	virtual := chrootSCPPath(raw, fs.originalHome)
	if fs.root == "" || fs.root == "/" {
		return virtual
	}
	return filepath.Join(fs.root, strings.TrimPrefix(virtual, "/"))
}

func (fs *chrootFS) Fileread(request *sftp.Request) (io.ReaderAt, error) {
	return os.Open(fs.path(request.Filepath))
}

func (fs *chrootFS) Filewrite(request *sftp.Request) (io.WriterAt, error) {
	flags := request.Pflags()
	osFlags := 0
	switch {
	case flags.Read && flags.Write:
		osFlags |= os.O_RDWR
	case flags.Write:
		osFlags |= os.O_WRONLY
	default:
		return nil, os.ErrPermission
	}
	if flags.Creat {
		osFlags |= os.O_CREATE
	}
	if flags.Trunc {
		osFlags |= os.O_TRUNC
	}
	if flags.Excl {
		osFlags |= os.O_EXCL
	}
	// WriterAt and O_APPEND are incompatible. SFTP supplies explicit offsets,
	// so append requests safely use the normal writable descriptor.
	return os.OpenFile(fs.path(request.Filepath), osFlags, 0o666)
}

func (fs *chrootFS) Filecmd(request *sftp.Request) error {
	filePath := fs.path(request.Filepath)
	targetPath := fs.path(request.Target)
	switch request.Method {
	case "Setstat":
		attrs := request.Attributes()
		flags := request.AttrFlags()
		if flags.Size {
			if err := os.Truncate(filePath, int64(attrs.Size)); err != nil {
				return err
			}
		}
		if flags.Permissions {
			if err := os.Chmod(filePath, attrs.FileMode()); err != nil {
				return err
			}
		}
		if flags.UidGid {
			if err := os.Chown(filePath, int(attrs.UID), int(attrs.GID)); err != nil {
				return err
			}
		}
		if flags.Acmodtime {
			return os.Chtimes(filePath, attrs.AccessTime(), attrs.ModTime())
		}
		return nil
	case "Rename":
		return os.Rename(filePath, targetPath)
	case "Rmdir":
		return os.Remove(filePath)
	case "Mkdir":
		return os.Mkdir(filePath, 0o777)
	case "Remove":
		return os.Remove(filePath)
	case "Link", "Symlink":
		// Links are deliberately disabled: they are unnecessary for SCP and
		// complicate the virtual-root contract presented to SFTP clients.
		return os.ErrPermission
	default:
		return fmt.Errorf("unsupported SFTP command %q", request.Method)
	}
}

func (fs *chrootFS) Filelist(request *sftp.Request) (sftp.ListerAt, error) {
	filePath := fs.path(request.Filepath)
	switch request.Method {
	case "List":
		entries, err := os.ReadDir(filePath)
		if err != nil {
			return nil, err
		}
		items := make(fileInfoLister, 0, len(entries))
		for _, entry := range entries {
			info, infoErr := entry.Info()
			if infoErr != nil {
				return nil, infoErr
			}
			items = append(items, info)
		}
		return items, nil
	case "Stat":
		info, err := os.Stat(filePath)
		if err != nil {
			return nil, err
		}
		return fileInfoLister{info}, nil
	case "Readlink":
		return nil, os.ErrPermission
	default:
		return nil, fmt.Errorf("unsupported SFTP list command %q", request.Method)
	}
}

func (fs *chrootFS) Lstat(request *sftp.Request) (sftp.ListerAt, error) {
	info, err := os.Lstat(fs.path(request.Filepath))
	if err != nil {
		return nil, err
	}
	return fileInfoLister{info}, nil
}

func (fs *chrootFS) RealPath(raw string) (string, error) {
	return filepath.ToSlash(chrootSCPPath(raw, fs.originalHome)), nil
}

type scpServerOptions struct {
	mode      byte
	targetDir bool
	preserve  bool
	recursive bool
	path      string
}

func serveSCP(command, originalHome string, stdin io.Reader, stdout io.Writer) error {
	tokens, err := splitShellCommand(command)
	if err != nil {
		return err
	}
	opts, err := parseSCPServerOptions(tokens)
	if err != nil {
		return err
	}
	opts.path = chrootSCPPath(opts.path, originalHome)
	switch opts.mode {
	case 'f':
		return sendSCP(opts, stdin, stdout)
	case 't':
		return receiveSCP(opts, stdin, stdout)
	default:
		return errors.New("invalid SCP server mode")
	}
}

func splitShellCommand(input string) ([]string, error) {
	var tokens []string
	var current strings.Builder
	quote := rune(0)
	escaped := false
	started := false
	flush := func() {
		if started {
			tokens = append(tokens, current.String())
			current.Reset()
			started = false
		}
	}
	for _, char := range input {
		if escaped {
			current.WriteRune(char)
			escaped = false
			started = true
			continue
		}
		if quote == '\'' {
			if char == '\'' {
				quote = 0
			} else {
				current.WriteRune(char)
			}
			started = true
			continue
		}
		if quote == '"' {
			switch char {
			case '"':
				quote = 0
			case '\\':
				escaped = true
			default:
				current.WriteRune(char)
			}
			started = true
			continue
		}
		switch char {
		case '\\':
			escaped = true
			started = true
		case '\'', '"':
			quote = char
			started = true
		case ' ', '\t', '\r', '\n':
			flush()
		default:
			current.WriteRune(char)
			started = true
		}
	}
	if escaped || quote != 0 {
		return nil, errors.New("invalid quoted SCP command")
	}
	flush()
	return tokens, nil
}

func parseSCPServerOptions(tokens []string) (scpServerOptions, error) {
	opts := scpServerOptions{}
	if len(tokens) < 3 || filepath.Base(tokens[0]) != "scp" {
		return opts, errors.New("invalid SCP server command")
	}
	endOptions := false
	for _, token := range tokens[1:] {
		if token == "--" && !endOptions {
			endOptions = true
			continue
		}
		if !endOptions && strings.HasPrefix(token, "-") && token != "-" {
			for _, flag := range strings.TrimPrefix(token, "-") {
				switch flag {
				case 't', 'f':
					if opts.mode != 0 && opts.mode != byte(flag) {
						return opts, errors.New("conflicting SCP server modes")
					}
					opts.mode = byte(flag)
				case 'd':
					opts.targetDir = true
				case 'p':
					opts.preserve = true
				case 'r':
					opts.recursive = true
				case 'v':
				default:
					return opts, fmt.Errorf("restricted SCP option -%c is not allowed", flag)
				}
			}
			continue
		}
		if opts.path != "" {
			return opts, errors.New("only one SCP path is allowed")
		}
		opts.path = token
	}
	if opts.mode == 0 || opts.path == "" {
		return opts, errors.New("SCP transfer mode and path are required")
	}
	return opts, nil
}

func chrootSCPPath(raw, originalHome string) string {
	if raw == "~" {
		return "/"
	}
	if strings.HasPrefix(raw, "~/") {
		raw = strings.TrimPrefix(raw, "~/")
	}
	cleanHome := path.Clean(filepath.ToSlash(originalHome))
	cleanRaw := path.Clean(filepath.ToSlash(raw))
	if cleanRaw == cleanHome {
		return "/"
	}
	if strings.HasPrefix(cleanRaw, cleanHome+"/") {
		cleanRaw = strings.TrimPrefix(cleanRaw, cleanHome+"/")
	}
	return virtualPath(cleanRaw)
}

func readSCPAck(reader *bufio.Reader) error {
	code, err := reader.ReadByte()
	if err != nil {
		return err
	}
	if code == 0 {
		return nil
	}
	message, _ := reader.ReadString('\n')
	if code == 1 || code == 2 {
		return errors.New(strings.TrimSpace(message))
	}
	return fmt.Errorf("invalid SCP acknowledgement %d", code)
}

func writeSCPAck(writer io.Writer) error {
	_, err := writer.Write([]byte{0})
	return err
}

func writeSCPError(writer io.Writer, err error) {
	message := strings.ReplaceAll(strings.TrimSpace(err.Error()), "\n", " ")
	_, _ = fmt.Fprintf(writer, "\x01%s\n", message)
}

func sendSCP(opts scpServerOptions, stdin io.Reader, stdout io.Writer) error {
	reader := bufio.NewReader(stdin)
	if err := readSCPAck(reader); err != nil {
		return err
	}
	info, err := os.Stat(opts.path)
	if err != nil {
		writeSCPError(stdout, err)
		return err
	}
	return sendSCPEntry(reader, stdout, opts.path, info, opts)
}

func sendSCPEntry(reader *bufio.Reader, writer io.Writer, filePath string, info os.FileInfo, opts scpServerOptions) error {
	name := info.Name()
	if strings.ContainsAny(name, "\r\n") {
		return errors.New("SCP filenames may not contain newlines")
	}
	if opts.preserve {
		mtime := info.ModTime().Unix()
		if _, err := fmt.Fprintf(writer, "T%d 0 %d 0\n", mtime, mtime); err != nil {
			return err
		}
		if err := readSCPAck(reader); err != nil {
			return err
		}
	}
	if info.IsDir() {
		if !opts.recursive {
			return errors.New("SCP directory transfer requires -r")
		}
		if _, err := fmt.Fprintf(writer, "D%04o 0 %s\n", info.Mode().Perm(), name); err != nil {
			return err
		}
		if err := readSCPAck(reader); err != nil {
			return err
		}
		entries, err := os.ReadDir(filePath)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			childPath := filepath.Join(filePath, entry.Name())
			childInfo, err := os.Stat(childPath)
			if err != nil {
				return err
			}
			if err := sendSCPEntry(reader, writer, childPath, childInfo, opts); err != nil {
				return err
			}
		}
		if _, err := io.WriteString(writer, "E\n"); err != nil {
			return err
		}
		return readSCPAck(reader)
	}
	file, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := fmt.Fprintf(writer, "C%04o %d %s\n", info.Mode().Perm(), info.Size(), name); err != nil {
		return err
	}
	if err := readSCPAck(reader); err != nil {
		return err
	}
	if _, err := io.CopyN(writer, file, info.Size()); err != nil {
		return err
	}
	if err := writeSCPAck(writer); err != nil {
		return err
	}
	return readSCPAck(reader)
}

type scpTimes struct {
	mtime time.Time
	atime time.Time
	set   bool
}

func receiveSCP(opts scpServerOptions, stdin io.Reader, stdout io.Writer) error {
	reader := bufio.NewReader(stdin)
	targetIsDir := opts.targetDir
	if info, err := os.Stat(opts.path); err == nil && info.IsDir() {
		targetIsDir = true
	}
	if opts.targetDir {
		if info, err := os.Stat(opts.path); err != nil || !info.IsDir() {
			if err == nil {
				err = errors.New("SCP target is not a directory")
			}
			writeSCPError(stdout, err)
			return err
		}
	}
	if err := writeSCPAck(stdout); err != nil {
		return err
	}
	_, err := receiveSCPEntries(reader, stdout, opts.path, targetIsDir, opts)
	return err
}

func receiveSCPEntries(reader *bufio.Reader, writer io.Writer, target string, targetIsDir bool, opts scpServerOptions) (bool, error) {
	pendingTimes := scpTimes{}
	received := false
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) && received {
				return false, nil
			}
			return false, err
		}
		line = strings.TrimSuffix(line, "\n")
		if line == "E" {
			if err := writeSCPAck(writer); err != nil {
				return false, err
			}
			return true, nil
		}
		if line == "" {
			continue
		}
		switch line[0] {
		case 1, 2:
			return false, errors.New(strings.TrimSpace(line[1:]))
		case 'T':
			var mtime, mtimeMicros, atime, atimeMicros int64
			if _, err := fmt.Sscanf(line, "T%d %d %d %d", &mtime, &mtimeMicros, &atime, &atimeMicros); err != nil {
				writeSCPError(writer, err)
				return false, err
			}
			pendingTimes = scpTimes{
				mtime: time.Unix(mtime, mtimeMicros*1000),
				atime: time.Unix(atime, atimeMicros*1000),
				set:   true,
			}
			if err := writeSCPAck(writer); err != nil {
				return false, err
			}
			continue
		case 'C', 'D':
		default:
			err := errors.New("invalid SCP protocol command")
			writeSCPError(writer, err)
			return false, err
		}

		parts := strings.SplitN(line[1:], " ", 3)
		if len(parts) != 3 {
			err := errors.New("invalid SCP file command")
			writeSCPError(writer, err)
			return false, err
		}
		modeValue, err := strconv.ParseUint(parts[0], 8, 32)
		if err != nil {
			writeSCPError(writer, err)
			return false, err
		}
		size, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || size < 0 {
			if err == nil {
				err = errors.New("invalid SCP file size")
			}
			writeSCPError(writer, err)
			return false, err
		}
		name := parts[2]
		if name == "" || name == "." || name == ".." || filepath.Base(name) != name || strings.ContainsAny(name, "/\\\r\n") {
			err := errors.New("invalid SCP filename")
			writeSCPError(writer, err)
			return false, err
		}
		destination := target
		if targetIsDir || received {
			destination = filepath.Join(target, name)
		}
		mode := os.FileMode(modeValue) & os.ModePerm
		if line[0] == 'D' {
			if !opts.recursive {
				err := errors.New("SCP directory transfer requires -r")
				writeSCPError(writer, err)
				return false, err
			}
			if err := os.MkdirAll(destination, mode); err != nil {
				writeSCPError(writer, err)
				return false, err
			}
			if err := writeSCPAck(writer); err != nil {
				return false, err
			}
			if _, err := receiveSCPEntries(reader, writer, destination, true, opts); err != nil {
				return false, err
			}
			_ = os.Chmod(destination, mode)
			if pendingTimes.set {
				_ = os.Chtimes(destination, pendingTimes.atime, pendingTimes.mtime)
			}
		} else {
			file, err := os.OpenFile(destination, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				writeSCPError(writer, err)
				return false, err
			}
			if err := writeSCPAck(writer); err != nil {
				file.Close()
				return false, err
			}
			_, copyErr := io.CopyN(file, reader, size)
			closeErr := file.Close()
			if copyErr != nil {
				return false, copyErr
			}
			if closeErr != nil {
				return false, closeErr
			}
			terminator, err := reader.ReadByte()
			if err != nil || terminator != 0 {
				return false, errors.New("invalid SCP file terminator")
			}
			_ = os.Chmod(destination, mode)
			if pendingTimes.set {
				_ = os.Chtimes(destination, pendingTimes.atime, pendingTimes.mtime)
			}
			if err := writeSCPAck(writer); err != nil {
				return false, err
			}
		}
		pendingTimes = scpTimes{}
		received = true
		if !targetIsDir {
			return false, nil
		}
	}
}
