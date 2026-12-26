package hostops

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Distribution PHP keeps its own directories, packaging and service.
// Additional series live entirely inside the managed slot, apart from
// the unit file. Never switch alternatives or change the native RPM stream.
func phpSlot(v string) string         { return runtimeRoot + "/php/" + v }
func privateUnit(v string) string     { return "deploycp-php" + v + "-fpm" }
func privateUnitFile(v string) string { return "/etc/systemd/system/" + privateUnit(v) + ".service" }

func emptyPHPPools(path string) bool {
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() {
		return false
	}
	entries, err := os.ReadDir(path)
	return err == nil && len(entries) == 0
}

func PrivatePHP(v string) bool {
	if !phpVersion.MatchString(v) {
		return false
	}
	path := phpSlot(v) + "/.deploycp-fpm"
	return trustedReleaseFile(path) && matchesConfig(path, v+"\n", false)
}
func PHPUnit(v string) string {
	if PrivatePHP(v) {
		return privateUnit(v)
	}
	if rpmHost() {
		return "php-fpm"
	}
	return "php" + v + "-fpm"
}

func (p Package) privatePHP(ctx context.Context) bool {
	return p.RequiresPHPBuild(ctx, func() bool {
		if rpmHost() {
			list, _ := RPMVersions(ctx)
			return len(list["php"]) == 1 && list["php"][0] == p.Version
		}
		out, err := command(ctx, "/usr/bin/apt-cache", "show", "--no-all-versions", "php"+p.Version+"-fpm").Output()
		return err == nil && strings.Contains(string(out), "\nFilename: ")
	})
}

// RequiresPHPBuild shares the native CLI protection rules with the catalog.
// The panel reuses its package index. The worker always queries its own.
func (p Package) RequiresPHPBuild(ctx context.Context, nativeCandidate func() bool) bool {
	if p.Kind != "php" || !phpVersion.MatchString(p.Version) {
		return false
	}
	if PrivatePHP(p.Version) {
		return true
	}
	if rpmHost() {
		if _, err := os.Lstat("/usr/sbin/php-fpm"); !os.IsNotExist(err) {
			return !rpmFPMMatches(ctx, p.Version)
		}
		return !nativeCandidate()
	}
	if _, err := os.Stat("/usr/sbin/php-fpm" + p.Version); err == nil {
		if _, e := os.Stat("/usr/bin/php" + p.Version); e == nil {
			return false
		}
	}
	if _, err := os.Lstat("/usr/bin/php"); !os.IsNotExist(err) {
		current, _ := filepath.EvalSymlinks("/usr/bin/php")
		return current != "/usr/bin/php"+p.Version
	}
	return !nativeCandidate()
}

func phpUnitText(v string) string {
	return fmt.Sprintf(`[Unit]
Description=DeployCP PHP %s FastCGI
After=network.target
[Service]
Type=simple
ExecStart=%s/bin/php-fpm -F -y %s/etc/fpm.conf
ExecReload=/bin/kill -USR2 $MAINPID
Restart=on-failure
PrivateTmp=true
NoNewPrivileges=true
[Install]
WantedBy=multi-user.target
`, v, phpSlot(v), phpSlot(v))
}

// Build as a dedicated, locked system user. Only copy the two executables,
// never run make install or a downloaded install script as root.
func phpBuilder(ctx context.Context) (*syscall.Credential, error) {
	const name = "deploycp-build"
	u, err := user.Lookup(name)
	if _, absent := err.(user.UnknownUserError); absent {
		if e := command(ctx, "/usr/sbin/useradd", "--system", "--user-group", "--no-create-home", "--home-dir", "/nonexistent", "--shell", "/usr/sbin/nologin", "--comment", "DeployCP PHP compiler", name).Run(); e != nil {
			return nil, e
		}
		u, err = user.Lookup(name)
	}
	if err != nil || u.HomeDir != "/nonexistent" || u.Name != "DeployCP PHP compiler" {
		return nil, denied
	}
	uid, e := strconv.ParseUint(u.Uid, 10, 32)
	gid, g := strconv.ParseUint(u.Gid, 10, 32)
	if e != nil || g != nil || uid == 0 || gid == 0 {
		return nil, denied
	}
	return &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: []uint32{}}, nil
}

func (p Package) buildPHP(ctx context.Context, stage string, d distribution) error {
	v := p.Version
	if trustedParent(privateUnitFile(v)) != nil || !matchesConfig(privateUnitFile(v), phpUnitText(v), true) {
		return denied
	}
	archive, err := d.archive(ctx)
	if err != nil {
		return err
	}
	defer archive.Close()
	if rpmHost() {
		err = installRPM(ctx, strings.Fields("gcc gcc-c++ diffutils make pkgconf-pkg-config libxml2-devel sqlite-devel openssl-devel libcurl-devel libpng-devel libjpeg-turbo-devel libicu-devel zlib-devel libpq-devel"))
	} else {
		err = installAPT(ctx, strings.Fields("gcc g++ make pkg-config libxml2-dev libsqlite3-dev libssl-dev libcurl4-openssl-dev libonig-dev libpng-dev libjpeg-dev libzip-dev libicu-dev zlib1g-dev libpq-dev"))
	}
	if err != nil {
		return fmt.Errorf("build prerequisites: %w", err)
	}
	cred, err := phpBuilder(ctx)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp(runtimeRoot, ".build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err = os.Chown(dir, int(cred.Uid), int(cred.Gid)); err != nil {
		return err
	}
	run := func(in io.Reader, bin string, args ...string) error {
		c := command(ctx, bin, args...)
		c.Dir = dir
		c.Stdin = in
		c.Env = append(c.Env, "HOME="+dir, "CFLAGS=-O2 -g0", "CXXFLAGS=-O2 -g0")
		c.SysProcAttr = &syscall.SysProcAttr{Credential: cred, Setpgid: true}
		c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
		c.Stderr = os.Stderr
		return c.Run()
	}
	if err = run(archive, "/usr/bin/tar", "-xzf", "-", "--strip-components=1", "--no-same-owner", "--no-same-permissions"); err != nil {
		return err
	}
	args := []string{"--prefix=" + phpSlot(v), "--with-config-file-path=" + phpSlot(v) + "/etc", "--disable-cgi", "--disable-phpdbg", "--enable-fpm", "--with-openssl", "--with-zlib", "--with-curl", "--enable-mbstring", "--enable-bcmath", "--enable-intl", "--enable-gd", "--with-jpeg", "--with-mysqli=mysqlnd", "--with-pdo-mysql=mysqlnd", "--with-pgsql", "--with-pdo-pgsql", "--with-fpm-user=nobody", "--with-fpm-group=" + webAccount()}
	if rpmHost() {
		// CRB development headers aren't available in stock AppStream.
		if command(ctx, "/usr/bin/pkg-config", "--exists", "oniguruma").Run() != nil {
			args = append(args, "--disable-mbregex")
		}
		if command(ctx, "/usr/bin/pkg-config", "--exists", "libzip").Run() == nil {
			args = append(args, "--with-zip")
		}
	} else {
		args = append(args, "--with-zip")
	}
	if err = run(nil, dir+"/configure", args...); err != nil {
		return fmt.Errorf("PHP configure: %w", err)
	}
	if err = run(nil, "/usr/bin/make", "-j2", "sapi/cli/php", "sapi/fpm/php-fpm"); err != nil {
		return fmt.Errorf("PHP make: %w", err)
	}
	if err = os.Chown(dir, 0, 0); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, part := range []string{"bin", "etc", "etc/pool.d"} {
		if err = os.Mkdir(stage+"/"+part, 0755); err != nil {
			return err
		}
	}
	for _, path := range []string{"sapi/cli/php", "sapi/fpm/php-fpm"} {
		src, e := root.Open(path)
		if e != nil {
			return e
		}
		defer src.Close()
		st, e := src.Stat()
		if e != nil || !st.Mode().IsRegular() || st.Size() > maxRuntimeArchive {
			return denied
		}
		dst, e := os.OpenFile(stage+"/bin/"+filepath.Base(path), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0755)
		if e != nil {
			return e
		}
		n, e := io.Copy(dst, io.LimitReader(src, maxRuntimeArchive))
		if dst.Close() != nil || e != nil || n != st.Size() {
			return denied
		}
	}
	if os.Chmod(stage, 0755) != nil || p.verifyAsNobody(ctx, stage+"/bin/php", "-v") != nil || p.verifyTool(ctx, stage+"/bin/php", "-r", `foreach(["pdo_mysql","mysqli","pgsql","curl","gd","mbstring","dom","intl","bcmath","openssl","sqlite3"] as $m) if (!extension_loaded($m)) exit(1);`) != nil {
		return denied
	}
	// FPM requires a pool even before the first site. The idle socket is
	// accessible only to root and has no network listener.
	cfg := fmt.Sprintf("[global]\nerror_log = /var/log/%s.log\n[standby]\nuser = nobody\ngroup = %s\nlisten = /run/%s.sock\nlisten.owner = root\nlisten.mode = 0600\npm = ondemand\npm.max_children = 1\ninclude = %s/etc/pool.d/*.conf\n", privateUnit(v), webAccount(), privateUnit(v), phpSlot(v))
	if publish(stage+"/etc/fpm.conf", cfg, 0644, 0) != nil || publish(stage+"/etc/php.ini", "expose_php=Off\ndisplay_errors=Off\nlog_errors=On\n", 0644, 0) != nil {
		return denied
	}
	return publish(stage+"/.deploycp-fpm", v+"\n", 0644, 0)
}

func startPrivatePHP(ctx context.Context, v string) error {
	file := privateUnitFile(v)
	if !matchesConfig(file, phpUnitText(v), false) {
		if err := publish(file, phpUnitText(v), 0644, 0); err != nil {
			return err
		}
	}
	if command(ctx, phpSlot(v)+"/bin/php-fpm", "-t", "-y", phpSlot(v)+"/etc/fpm.conf").Run() != nil || system(ctx, "daemon-reload") != nil || system(ctx, "enable", "--now", privateUnit(v)) != nil {
		return denied
	}
	return system(ctx, "is-active", "--quiet", privateUnit(v))
}
func stopPrivatePHP(ctx context.Context, v string) error {
	file := privateUnitFile(v)
	if !matchesConfig(file, phpUnitText(v), false) || system(ctx, "disable", "--now", privateUnit(v)) != nil {
		return denied
	}
	if err := os.Remove(file); err != nil {
		return err
	}
	return system(ctx, "daemon-reload")
}
