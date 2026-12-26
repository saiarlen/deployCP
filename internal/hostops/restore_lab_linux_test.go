//go:build restorelab

package hostops

import (
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"os/user"
	"strings"
	"syscall"
	"testing"

	"deploycp/internal/panelidentity"
)

// Only used by tests/restore-lab.sh inside a private, disposable lab.
func TestRestoreLabHost(t *testing.T) {
	cmdline, _ := os.ReadFile("/proc/cmdline")
	guest := strings.Contains(string(cmdline), "deploycp_restore_lab=1")
	if _, err := os.Stat("/.dockerenv"); (!guest && err != nil) || os.Getenv("DEPLOYCP_RESTORE_LAB") != "1" || os.Geteuid() != 0 {
		t.Fatal("requires disposable lab")
	}
	routes, err := os.ReadFile("/proc/net/route")
	if err != nil || len(strings.Split(strings.TrimSpace(string(routes)), "\n")) != 1 {
		t.Fatal("requires disabled networking")
	}
	uid, err := panelidentity.UID()
	if err != nil {
		t.Fatal(err)
	}
	s := siteRecord{SiteRef: SiteRef{ID: 57, Domain: "lab.test"}, Kind: "static", User: "dcp57", UID: 1057, GID: 1057}
	err = withRegistry(func() error {
		if err := publish(s.record(), s.encode(), 0600, 0); err != nil {
			return err
		}
		return publish(s.config(), s.nginx(), 0644, 0)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.load(); err != nil {
		t.Fatal("site record", err)
	}
	for _, engine := range []string{"mariadb", "postgres"} {
		d := Database{Engine: engine, Name: "fixturedb", User: "fixtureuser", Password: "fixture-pass"}
		if err := d.apply(context.Background(), "db-create"); err != nil {
			t.Fatal(engine, err)
		}
	}
	if guest {
		cache := Redis{ID: 57, Port: 16389, DB: 2, Password: "fixture-pass"}
		if err := cache.apply(context.Background(), "redis-create"); err != nil {
			t.Fatal("dedicated Redis", err)
		}
	}
	// Mirror systemd Accept=yes. Every connection runs the real host binary.
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socketPath, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if os.Chown(socketPath, int(uid), -1) != nil || os.Chmod(socketPath, 0600) != nil {
		t.Fatal("socket access")
	}
	go func() {
		for {
			c, err := listener.AcceptUnix()
			if err != nil {
				return
			}
			f, err := c.File()
			c.Close()
			if err != nil {
				return
			}
			worker := exec.Command("/opt/deploycp/bin/deploycp", "host-action")
			worker.Stdin = f
			worker.Stderr = os.Stderr
			_ = worker.Run()
			f.Close()
		}
	}()
	test := exec.Command("/usr/sbin/runuser", "-u", "deploycp-panel", "--", "/tmp/services.test", "-test.run", "^TestRestoreLab", "-test.v")
	if guest {
		test.Env = append(os.Environ(), "DEPLOYCP_LAB_FULL=1")
	}
	test.Stdout = os.Stdout
	test.Stderr = os.Stderr
	if err := test.Run(); err != nil {
		t.Fatal(err)
	}

	if guest {
		data, err := os.ReadFile(s.Home() + "/htdocs/index.html")
		if err != nil || string(data) != "original\n" {
			t.Fatalf("website after full restore: %q %v", data, err)
		}
		t.Run("unprivileged-inspection", func(t *testing.T) {
			checkLabInspection(t, s, int(uid))
		})
	}
}

func checkLabInspection(t *testing.T, site siteRecord, uid int) {
	const db = "/var/lib/deploycp/db/inspection.sqlite"
	initial, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	run := func(ok bool, want string, args ...string) {
		t.Helper()
		cmd := exec.Command("/opt/deploycp/bin/deploycp", args...)
		cmd.Dir = "/"
		out, err := cmd.CombinedOutput()
		if (err == nil) != ok || !strings.Contains(string(out), want) {
			t.Fatalf("%v: %v, output %q", args, err, out)
		}
	}
	run(true, "references=1 platform=57", "inventory")
	if os.Getenv("DEPLOYCP_LAB_REPAIR") == "1" {
		run(true, "legacy SCP launched successfully for 1 SSH user", "verify-host")
	}
	run(true, "lab.test", "reconcile-managed", "--preview")
	run(true, "lab.test", "reconcile-managed", "--preview", "--platform", "57")
	run(false, "does not exist", "reconcile-managed", "--preview", "--platform", "58")
	// A root launcher must not retry the query with its own credentials.
	if os.Chmod(db, 0600) != nil || os.Chown(db, 0, 0) != nil {
		t.Fatal("could not restrict fixture")
	}
	run(false, "read-only", "inventory")
	if os.Getenv("DEPLOYCP_LAB_REPAIR") == "1" {
		run(false, "read-only", "verify-host")
		run(false, "open host operation lock", "bootstrap-host")
		if _, err := os.Lstat(db + ".operations.lock"); !os.IsNotExist(err) {
			t.Fatal("bootstrap created a private lock")
		}
		if err := exec.Command("install", "-o", "root", "-g", "deploycp-panel", "-m", "0660", "/dev/null", db+".operations.lock").Run(); err != nil {
			t.Fatal(err)
		}
		run(false, "read-only", "bootstrap-host")
		t.Run("scheduled-sql-export", func(t *testing.T) {
			dest := t.TempDir() + "/dumps"
			run(false, "invalid controller privileges", "panel-export")
			run(true, "", "backup-databases", "/etc/deploycp/config.env", db, dest)
			run(false, "file exists", "backup-databases", "/etc/deploycp/config.env", db, dest)
			for _, name := range []string{"1.sql", "2.sql"} {
				path := dest + "/" + name
				st, err := os.Lstat(path)
				if err != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || int(st.Sys().(*syscall.Stat_t).Uid) != uid {
					t.Fatal("incorrect SQL dump ownership or permissions", name, err)
				}
				data, err := os.ReadFile(path)
				if err != nil || !bytes.Contains(data, []byte("later")) || !bytes.Contains(data, []byte("messages")) || bytes.Contains(data, []byte("fixture-pass")) {
					t.Fatal("missing data or leaked password", name, err)
				}
				mysql := bytes.Contains(data, []byte("MariaDB dump")) || bytes.Contains(data, []byte("MySQL dump"))
				cmd := exec.Command("psql", "-XAtw", "-v", "ON_ERROR_STOP=1", "-h", "127.0.0.1", "-U", "fixtureuser", "-d", "fixturedb")
				// pg_dump clears search_path in its import session. Query the
				// exact schema that the fixture used when creating the table.
				table := "public.messages"
				if mysql {
					table = "messages"
					cmd = exec.Command("mariadb", "--no-defaults", "--host=127.0.0.1", "--user=fixtureuser", "-BN", "fixturedb")
				}
				cmd.Env = append(os.Environ(), "MYSQL_PWD=fixture-pass", "PGPASSWORD=fixture-pass")
				cmd.Stdin = bytes.NewReader(append(append([]byte("DROP TABLE messages;\n"), data...), []byte("\nSELECT body FROM "+table+";\n")...))
				if out, err := cmd.CombinedOutput(); err != nil || !strings.HasSuffix(strings.TrimSpace(string(out)), "later") {
					t.Fatalf("import %s: %v %s", name, err, out)
				}
			}
		})
	}
	if err := os.Chown(db, uid, -1); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("DEPLOYCP_LAB_REPAIR") == "1" {
		if err := os.WriteFile(ftpSettings, []byte("# operator edit\n"), 0644); err != nil {
			t.Fatal(err)
		}
		run(false, "operator edits", "bootstrap-host")
		if !matchesConfig(ftpSettings, "# operator edit\n", false) {
			t.Fatal("overwrote FTP edit")
		}
		if err := os.Remove(ftpSettings); err != nil {
			t.Fatal(err)
		}
		if err := exec.Command("usermod", "-G", "", "--", site.User).Run(); err != nil {
			t.Fatal(err)
		}
		shadow, err := os.ReadFile("/etc/shadow")
		if err != nil {
			t.Fatal(err)
		}
		run(true, "registered SSH transfer groups checked", "bootstrap-host")
		now, err := os.ReadFile("/etc/shadow")
		if err != nil || !bytes.Equal(shadow, now) || !matchesConfig(ftpSettings, ftpServerConfig(""), false) {
			t.Fatal("changed account state or failed to restore FTP settings")
		}
		run(true, "legacy SCP launched successfully for 1 SSH user", "verify-host")
		const catchall = "/etc/nginx/sites-available/00-deploycp-catchall.conf"
		original, err := os.ReadFile(catchall)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(catchall, append(original, []byte("# operator edit\n")...), 0644); err != nil {
			t.Fatal(err)
		}
		run(false, "operator edits", "bootstrap-host")
		if !matchesConfig(catchall, string(original)+"# operator edit\n", false) {
			t.Fatal("overwrote custom catch-all")
		}
		if err = os.WriteFile(catchall, original, 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(site.config(), []byte("# operator edit\n"), 0644); err != nil {
		t.Fatal(err)
	}
	run(false, "operator edits", "reconcile-managed", "--preview")
	if !matchesConfig(site.config(), "# operator edit\n", false) {
		t.Fatal("preview overwrote operator change")
	}
	if err := os.Remove(site.config()); err != nil {
		t.Fatal(err)
	}
	run(true, "lab.test", "reconcile-managed", "--preview")
	if _, err := os.Lstat(site.config()); !os.IsNotExist(err) {
		t.Fatal("preview published missing configuration")
	}
	after, err := os.ReadFile(db)
	if err != nil || !bytes.Equal(initial, after) {
		t.Fatal("inspection changed SQLite")
	}
	if os.Getenv("DEPLOYCP_LAB_REPAIR") == "1" {
		t.Run("managed-repair", func(t *testing.T) { checkLabRepair(t, site) })
		if !t.Failed() {
			t.Run("managed-retirement", func(t *testing.T) { checkLabRetirement(t, site) })
		}
	}
}

func checkLabRepair(t *testing.T, site siteRecord) {
	const db = "/var/lib/deploycp/db/inspection.sqlite"
	const entry = "/etc/cron.d/deploycp-website-57-1"
	const script = "/var/lib/deploycp/cron/deploycp-website-57-1.sh"
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	call := func(bin string, args ...string) string {
		t.Helper()
		out, err := exec.Command(bin, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v: %s", bin, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	initial := read(db)
	pid := func() string {
		return call("systemctl", "show", "--property=MainPID", "--value", "deploycp-redis-57.service")
	}
	originalPID := pid()
	rule := FirewallRule{Protocol: "tcp", Port: "15579", Source: "192.0.2.12", Action: "allow"}
	if rule.apply(context.Background(), "ufw-add").Failed {
		t.Fatal("failed to provision fixture firewall rule")
	}
	repair := func() {
		t.Helper()
		result := call("/opt/deploycp/bin/deploycp", "reconcile-managed")
		if !strings.Contains(result, "Finished 6 managed operations") {
			t.Fatalf("incomplete repair: %s", result)
		}
	}
	repair()
	if !matchesConfig(site.config(), site.nginx(), false) || !strings.Contains(read(entry), "5 2 * * * dcp57 /bin/bash "+script) || !strings.HasSuffix(read(script), "/bin/true\n") {
		t.Fatal("managed files not recovered")
	}
	if !strings.Contains(read(cacheFile), "lab[.]test") {
		t.Fatal("cache policy absent")
	}
	passwd := read(ftpUsers)
	if _, err := user.Lookup("labftp57"); err == nil || !strings.Contains(passwd, ":1057:1057:dcp-57:/home/deploycp-sites/lab.test/htdocs:") {
		t.Fatal("expected isolated virtual FTP user")
	}
	if err := os.Remove(entry); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove("/etc/systemd/system/deploycp-redis-57.service"); err != nil {
		t.Fatal(err)
	}
	call("ufw", "--force", "delete", "allow", "from", rule.Source, "to", "any", "port", rule.Port, "proto", rule.Protocol)
	repair()
	if call("systemctl", "is-enabled", "deploycp-redis-57.service") != "enabled" {
		t.Fatal("recovered Redis unit not enabled")
	}
	repair()
	if !strings.Contains(read(entry), "dcp57 /bin/bash") || strings.Count(call("ufw", "show", "added"), "deploycp-tcp-15579") != 1 || read(ftpUsers) != passwd || originalPID == "0" || pid() != originalPID {
		t.Fatal("repair duplicated rules, rotated a login or interrupted Redis")
	}
	if err := os.WriteFile(entry, []byte("# retain operator edit\n"), 0644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("/opt/deploycp/bin/deploycp", "reconcile-managed").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "cron job") || read(entry) != "# retain operator edit\n" || read(db) != initial {
		t.Fatalf("unsafe repair: %v %s", err, out)
	}
	if rule.apply(context.Background(), "ufw-delete").Failed || strings.Contains(call("ufw", "show", "added"), "deploycp-tcp-15579") {
		t.Fatal("managed rule removal failed")
	}
}

func checkLabRetirement(t *testing.T, keep siteRecord) {
	t.Helper()
	const cfg = "/etc/deploycp/config.env"
	const bin = "/opt/deploycp/bin/deploycp"
	const db = "/var/lib/deploycp/db/retire.sqlite"
	env, err := os.ReadFile(cfg)
	if err != nil || !bytes.Contains(env, []byte("inspection.sqlite")) {
		t.Fatal("unexpected fixture settings")
	}
	if err = os.WriteFile(cfg, bytes.ReplaceAll(env, []byte("inspection.sqlite"), []byte("retire.sqlite")), 0600); err != nil {
		t.Fatal(err)
	}
	fixture := func(step string) {
		t.Helper()
		c := exec.Command("runuser", "-u", "deploycp-panel", "--", "/tmp/bootstrap.test", "-test.run", "^TestRetireLabFixture$")
		c.Env = append(os.Environ(), "DEPLOYCP_RETIRE_STEP="+step)
		if out, e := c.CombinedOutput(); e != nil {
			t.Fatalf("%s: %s %v", step, out, e)
		}
	}
	fixture("create")
	if err = exec.Command("install", "-m0660", "-g", "deploycp-panel", "/dev/null", db+".operations.lock").Run(); err != nil {
		t.Fatal(err)
	}
	ref := SiteRef{ID: 64, Domain: "retire.test"}
	content := ref.Home() + "/htdocs/keep.txt"
	if err = os.WriteFile(content, []byte("retain"), 0600); err != nil {
		t.Fatal(err)
	}
	assertRefusal := func(reason string, args ...string) {
		t.Helper()
		out, e := exec.Command(bin, args...).CombinedOutput()
		if e == nil || !strings.Contains(string(out), reason) {
			t.Fatalf("expected %s: %v %s", reason, e, out)
		}
		if data, e := os.ReadFile(content); e != nil || string(data) != "retain" {
			t.Fatal("changed a blocked platform")
		}
	}
	assertRefusal("usage", "teardown-managed")
	if out, e := exec.Command(bin, "teardown-managed", "--preview").CombinedOutput(); e != nil || !strings.Contains(string(out), "Inventory only") {
		t.Fatalf("retirement preview: %v %s", e, out)
	}
	assertRefusal("invalid controller privileges", "retire-managed-resources")
	if err := os.Chmod(db, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(db, 0, 0); err != nil {
		t.Fatal(err)
	}
	assertRefusal("read-only", "teardown-managed", "--confirm")
	uid, err := panelidentity.UID()
	if err != nil || os.Chown(db, int(uid), -1) != nil {
		t.Fatal("restore database ownership")
	}
	assertRefusal("remove linked", "teardown-managed", "--confirm")
	fixture("unlink")
	config, err := os.ReadFile(ref.config())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(ref.config(), []byte("# operator edit\n"), 0644); err != nil {
		t.Fatal(err)
	}
	assertRefusal("cannot be retired", "teardown-managed", "--confirm")
	if err = os.WriteFile(ref.config(), config, 0644); err != nil {
		t.Fatal(err)
	}
	if out, e := exec.Command(bin, "teardown-managed", "--confirm").CombinedOutput(); e != nil || !strings.Contains(string(out), "deleted 1 managed") {
		t.Fatalf("retirement: %s %v", out, e)
	}
	fixture("verify")
	if data, e := os.ReadFile("/home/deploycp-sites/.retired/dcp-64/htdocs/keep.txt"); e != nil || string(data) != "retain" {
		t.Fatal("missing archived content")
	}
	if data, e := os.ReadFile(keep.Home() + "/htdocs/index.html"); e != nil || string(data) != "original\n" {
		t.Fatal("changed unrelated recovered site")
	}
	if _, e := os.Lstat(ref.config()); !os.IsNotExist(e) {
		t.Fatal("retired configuration still present")
	}
	if u, e := user.Lookup("dcp64"); e != nil || u.HomeDir != "/home/deploycp-sites/.retired/dcp-64" {
		t.Fatal("retired identity not reserved")
	}
}
