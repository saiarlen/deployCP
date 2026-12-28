package hostops

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"unicode/utf8"
)

// Local database administration uses fixed Unix sockets. No connection
// string, host, SQL statement or executable is taken from the controller.
type Database struct{ Engine, Name, User, Password string }

var identifier = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]{0,62}$")

func allowedIdentifier(id string) bool {
	v := strings.ToLower(id)
	switch v {
	case "root", "postgres", "mysql", "sys", "template0", "template1", "public", "information_schema", "performance_schema", "mariadb", "debian_sys_maint", "admin", "deploycp", "current_user", "current_role", "session_user":
		return false
	}
	return identifier.MatchString(id) && !strings.HasPrefix(v, "pg_")
}
func (d Database) validate(action string) error {
	if d.Engine != "mariadb" && d.Engine != "postgres" || !allowedIdentifier(d.Name) || !allowedIdentifier(d.User) {
		return denied
	}
	if action == "db-delete" && d.Password == "" {
		return nil
	}
	if (action != "db-create" && action != "db-password") || len(d.Password) > 256 || strings.TrimSpace(d.Password) == "" || !utf8.ValidString(d.Password) || strings.ContainsAny(d.Password, "\x00\r\n\\") {
		return denied
	}
	return nil
}

const recordsDir = "/var/lib/deploycp/registry"

func withRegistry(f func() error) error {
	if err := os.Mkdir(recordsDir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if rootDir(recordsDir) != nil {
		return denied
	}
	dir, err := os.Open(recordsDir)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	return f()
}

func (d Database) apply(ctx context.Context, action string) error {
	if err := d.validate(action); err != nil {
		return err
	}
	return withRegistry(func() error {
		file := recordsDir + "/db-" + d.Engine + "-" + d.Name
		owner, err := os.ReadFile(file)
		if action == "db-create" {
			if !os.IsNotExist(err) {
				return denied
			}
		} else if err != nil || string(owner) != d.User {
			return denied
		}
		// Pin one distribution socket for the whole operation, including cleanup.
		// Never fall back to TCP or a socket in a shared temporary directory.
		var socket string
		if d.Engine == "mariadb" {
			for _, path := range []string{"/run/mysqld/mysqld.sock", "/var/lib/mysql/mysql.sock"} {
				st, e := os.Lstat(path)
				if os.IsNotExist(e) {
					continue
				}
				if e != nil || st.Mode()&os.ModeSocket == 0 {
					return denied
				}
				socket = path
				break
			}
			if socket == "" {
				return denied
			}
		}
		run := func(statement string) error {
			var cmd *exec.Cmd
			if d.Engine == "postgres" {
				cmd = exec.CommandContext(ctx, "/usr/sbin/runuser", "-u", "postgres", "--", "/usr/bin/psql", "-X", "-w", "-v", "ON_ERROR_STOP=1", "-h", "/var/run/postgresql", "-p", "5432", "-d", "postgres")
				statement = "SET standard_conforming_strings=on;\n" + statement
			} else {
				cmd = exec.CommandContext(ctx, "/usr/bin/mariadb", "--no-defaults", "--protocol=socket", "--socket="+socket, "--user=root", "--batch", "--binary-mode", "--default-character-set=utf8mb4")
				statement = "SET SESSION sql_mode='NO_BACKSLASH_ESCAPES';\n" + statement
			}
			cmd.Dir = "/"
			cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C.UTF-8"}
			cmd.Stdin = strings.NewReader(statement + ";\n")
			return cmd.Run() // Never return client diagnostics containing credentials.
		}
		create, grant, rotate, dropUser, dropDB := d.statements()
		switch action {
		case "db-password":
			return run(rotate)
		case "db-delete":
			if err := revokeForwards(ctx, func(g ForwardRequest, t ForwardTarget) bool { return t.Kind == d.Engine && t.Name == d.Name }); err != nil {
				return err
			}
			if err = run(dropDB); err != nil {
				return err
			}
			if err = run(dropUser); err != nil {
				return err
			}
			return os.Remove(file)
		}
		// CREATE without IF NOT EXISTS means a collision never grants access
		// to a pre-existing database. Only unwind resources created by this call.
		if err = run(create); err != nil {
			return err
		}
		// MariaDB may partially succeed on multi-account CREATE USER.
		// Handle the localhost account separately and undo only our first user.
		if d.Engine == "mariadb" {
			if err = run("CREATE USER '" + d.User + "'@'localhost' IDENTIFIED BY '" + strings.ReplaceAll(d.Password, "'", "''") + "'"); err != nil {
				_ = run("DROP USER '" + d.User + "'@'127.0.0.1'")
				return err
			}
		}
		if err = run(grant[0]); err != nil {
			_ = run(dropUser)
			return err
		}
		for _, stmt := range grant[1:] {
			if err = run(stmt); err != nil {
				break
			}
		}
		if err == nil {
			err = publish(file, d.User, 0600, 0)
		}
		if err != nil {
			_ = run(dropDB)
			_ = run(dropUser)
		}
		return err
	})
}

func (d Database) statements() (string, []string, string, string, string) {
	pass := "'" + strings.ReplaceAll(d.Password, "'", "''") + "'"
	if d.Engine == "postgres" {
		role := "\"" + d.User + "\""
		name := "\"" + d.Name + "\""
		return "CREATE ROLE " + role + " LOGIN PASSWORD " + pass, []string{"CREATE DATABASE " + name + " OWNER " + role}, "ALTER ROLE " + role + " PASSWORD " + pass, "DROP ROLE IF EXISTS " + role, "DROP DATABASE IF EXISTS " + name
	}
	account := "'" + d.User + "'@'127.0.0.1'"
	local := "'" + d.User + "'@'localhost'"
	name := "`" + d.Name + "`"
	// Escape underscores in database-level grants, where they act as wildcards.
	grantName := "`" + strings.ReplaceAll(d.Name, "_", "\\_") + "`"
	pair := account + " IDENTIFIED BY " + pass + ", " + local + " IDENTIFIED BY " + pass
	return "CREATE USER " + account + " IDENTIFIED BY " + pass, []string{"CREATE DATABASE " + name, "GRANT ALL ON " + grantName + ".* TO " + account + ", " + local}, "ALTER USER " + pair, "DROP USER IF EXISTS " + account + ", " + local, "DROP DATABASE IF EXISTS " + name
}
