package restrictedtransfer

import (
	"bytes"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"deploycp/internal/hostops"

	"github.com/pkg/sftp"
)

func TestBubblewrapShellOnlyMountsPlatformHomeWritable(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "platforms", "sites", "example")
	runtimeRoot := filepath.Join(root, "core", "storage", "runtimes")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(runtimeRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	args := buildBubblewrapArgs(&user.User{Username: "siteuser"}, home, SandboxConfig{RuntimeRoot: runtimeRoot}, hostops.ShellRuntime{}, "/run/test-control", "/run/test-control/control.sock")
	joined := strings.Join(args, " ")
	for _, want := range append([]string{
		"--dir /etc",
		"--unshare-user --cap-drop ALL",
		"--chdir " + home + " /bin/bash",
		"--ro-bind /run/test-control /run/test-control",
		"--bind " + home + " " + home,
		"--ro-bind " + runtimeRoot + " " + runtimeRoot,
		"--symlink ../run /var/run",
	}, prefixedDirArgs(sandboxHomeParents(home))...) {
		if !strings.Contains(joined, want) {
			t.Fatalf("sandbox arguments do not contain %q:\n%s", want, joined)
		}
	}
	for _, parent := range sandboxHomeParents(home) {
		if strings.Index(joined, "--dir "+parent) > strings.Index(joined, "--bind "+home+" "+home) {
			t.Fatalf("sandbox home ancestor %s must be created before the home bind:\n%s", parent, joined)
		}
		if !strings.Contains(joined, "--chmod 0755 "+parent) {
			t.Fatalf("sandbox home ancestor %s must be explicitly traversable:\n%s", parent, joined)
		}
	}
	if strings.Index(joined, "--dir /etc") > strings.Index(joined, "--ro-bind /etc/passwd /etc/passwd") {
		t.Fatalf("sandbox /etc must be created before individual account-file binds:\n%s", joined)
	}
	if strings.Contains(joined, "--bind / /") || strings.Contains(joined, "--ro-bind / /") {
		t.Fatalf("sandbox must not expose the host root: %s", joined)
	}
	for _, unsafe := range []string{"--cap-add", "setpriv", "/etc/shadow", "/etc/sudoers", "/run/dbus", "/run/systemd"} {
		if strings.Contains(joined, unsafe) {
			t.Fatalf("unexpected privileged shell option %q", unsafe)
		}
	}
}

func TestSandboxHomeParentsIncludesEveryAncestorInOrder(t *testing.T) {
	got := sandboxHomeParents("/home/deploycp-sites/example.test")
	want := []string{"/home", "/home/deploycp-sites"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sandbox home parents = %#v, want %#v", got, want)
	}
}

func prefixedDirArgs(paths []string) []string {
	args := make([]string, 0, len(paths))
	for _, path := range paths {
		args = append(args, "--dir "+path)
	}
	return args
}

func TestShellCredentialsRejectRootOrWrongAccount(t *testing.T) {
	for _, id := range []int64{-1, 0, 1<<32 - 1, 1 << 32, 1<<32 + 100} {
		if int64(int(id)) == id && validRestrictedID(int(id)) {
			t.Fatal("accepted invalid ID", id)
		}
	}
	for _, pair := range [][2]int{{0, 101}, {101, 0}, {102, 101}, {101, 102}} {
		if _, err := shellCredentials(&user.User{Uid: "101", Gid: "101"}, pair[0], pair[1]); err == nil {
			t.Fatal("accepted invalid credentials", pair)
		}
	}
}

func TestRuntimeControlRequestAllowsOnlySafeOwnServiceActions(t *testing.T) {
	for _, request := range []runtimeControlRequest{{Action: "restart", Unit: "deploycp-app-example-com"}, {Action: "status", Unit: "deploycp-app-example-com"}} {
		if !validRuntimeControlRequest(request) {
			t.Fatalf("request %#v should be allowed", request)
		}
	}
	for _, request := range []runtimeControlRequest{{Action: "enable", Unit: "deploycp-app-example-com"}, {Action: "restart", Unit: "ssh.service"}, {Action: "restart", Unit: "deploycp-app-x;id"}} {
		if validRuntimeControlRequest(request) {
			t.Fatalf("request %#v should be rejected", request)
		}
	}
}

func TestSplitShellCommandPreservesQuotedSCPPath(t *testing.T) {
	got, err := splitShellCommand(`scp -pt 'folder/file with spaces.txt'`)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"scp", "-pt", "folder/file with spaces.txt"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens = %#v, want %#v", got, want)
	}
}

func TestChrootSCPPathCannotEscapeRoot(t *testing.T) {
	for _, input := range []string{"/etc/passwd", "../../etc/passwd", "/srv/sites/example/../../other"} {
		got := chrootSCPPath(input, "/srv/sites/example")
		if !strings.HasPrefix(got, "/") || strings.Contains(got, "..") {
			t.Fatalf("unsafe chroot path %q from %q", got, input)
		}
	}
	if got := chrootSCPPath("/srv/sites/example/htdocs/app.txt", "/srv/sites/example"); got != "/htdocs/app.txt" {
		t.Fatalf("home-relative path = %q", got)
	}
}

func TestReceiveSCPSupportsFilenameWithSpaces(t *testing.T) {
	target := t.TempDir()
	input := bytes.NewBufferString("C0644 5 file with spaces.txt\nhello\x00")
	var output bytes.Buffer
	err := receiveSCP(scpServerOptions{mode: 't', targetDir: true, path: target}, input, &output)
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(target, "file with spaces.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "hello" {
		t.Fatalf("content = %q", content)
	}
	if got := output.Bytes(); !bytes.Equal(got, []byte{0, 0, 0}) {
		t.Fatalf("acks = %v", got)
	}
}

func TestReceiveSCPRecursiveDirectory(t *testing.T) {
	target := t.TempDir()
	input := bytes.NewBufferString("D0755 0 folder\nC0644 6 nested.txt\nnested\x00E\n")
	var output bytes.Buffer
	err := receiveSCP(scpServerOptions{mode: 't', targetDir: true, recursive: true, path: target}, input, &output)
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(target, "folder", "nested.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "nested" {
		t.Fatalf("content = %q", content)
	}
}

func TestSendSCPFileProtocol(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "download.txt")
	if err := os.WriteFile(filePath, []byte("download"), 0o640); err != nil {
		t.Fatal(err)
	}
	input := bytes.NewReader([]byte{0, 0, 0})
	var output bytes.Buffer
	if err := sendSCP(scpServerOptions{mode: 'f', path: filePath}, input, &output); err != nil {
		t.Fatal(err)
	}
	if got := output.String(); !strings.HasPrefix(got, "C0640 8 download.txt\n") || !strings.Contains(got, "download\x00") {
		t.Fatalf("unexpected SCP source protocol: %q", got)
	}
}

func TestVirtualPathUsesChrootNamespace(t *testing.T) {
	if got := filepath.ToSlash(virtualPath("../../etc/passwd")); got != "/etc/passwd" {
		t.Fatalf("virtual path = %q", got)
	}
}

func TestSFTPServerConfinesTraversalToVirtualRoot(t *testing.T) {
	root := t.TempDir()
	serverConn, clientConn := net.Pipe()
	fs := &chrootFS{originalHome: "/srv/sites/example", root: root}
	server := sftp.NewRequestServer(serverConn, sftp.Handlers{FileGet: fs, FilePut: fs, FileCmd: fs, FileList: fs})
	serverDone := make(chan error, 1)
	go func() { serverDone <- server.Serve() }()

	client, err := sftp.NewClientPipe(clientConn, clientConn)
	if err != nil {
		t.Fatal(err)
	}
	file, err := client.Create("../../outside.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("confined")); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "outside.txt")); err != nil {
		t.Fatalf("traversal path was not confined inside root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "outside.txt")); !os.IsNotExist(err) {
		t.Fatalf("SFTP traversal created a file outside the virtual root: %v", err)
	}

	_ = client.Close()
	_ = server.Close()
	_ = clientConn.Close()
	<-serverDone
}

func TestRestrictedGroups(t *testing.T) {
	groups, err := parseRestrictedGroups([]string{"1001", "1002"})
	if err != nil || !reflect.DeepEqual(groups, []int{1001, 1002}) {
		t.Fatal(groups, err)
	}
	for _, id := range []string{"0", "", "invalid", "-1", "4294967295", "4294967296"} {
		if _, err := parseRestrictedGroups([]string{"1001", id}); err == nil {
			t.Fatal("accepted invalid group", id)
		}
	}
}

func TestManagedShellEnvironment(t *testing.T) {
	const base = "/usr/local/bin:/usr/bin:/bin"
	for _, tc := range []struct{ kind, version, bin, path string }{
		{"php", "8.5", "/usr/bin/php8.5", "/run/deploycp-bin"},
		{"php", "8.0", "/slots/php/8.0/bin/php", "/slots/php/8.0/bin"},
		{"go", "go1.27.5", "/slots/go/go1.27.5/bin/go", "/slots/go/go1.27.5/bin"},
		{"node", "node24", "/slots/node/node24/bin/node", "/slots/node/node24/bin"},
		{"python", "python3.12", "/slots/python/python3.12/bin/python3", "/run/deploycp-bin:/slots/python/python3.12/bin"},
	} {
		args := strings.Join(shellEnvironment(true, hostops.ShellRuntime{Package: hostops.Package{Kind: tc.kind, Version: tc.version}, Binary: tc.bin}, "/run/control"), " ")
		for _, want := range []string{"--setenv DEPLOYCP_RUNTIME_VERSION " + tc.version, "--setenv DEPLOYCP_RUNTIME_BINARY " + tc.bin, "--setenv PATH " + tc.path + ":" + base, "--setenv DEPLOYCP_MANAGED_SITE 1"} {
			if !strings.Contains(args, want) {
				t.Errorf("missing %s in %s", want, args)
			}
		}
		if strings.Contains(args, "/fpm") || strings.Contains(args, "/registry") {
			t.Errorf("sensitive paths in %s", args)
		}
	}
	if got := strings.Join(shellEnvironment(false, hostops.ShellRuntime{}, "/run/control"), " "); got != "--setenv PATH "+base {
		t.Fatal(got)
	}
}
