package hostops

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// A restore never accepts a server address, shell command or local file path.
// Only the site's non-root account can read the dump sent down the pipe.
type DataTarget struct {
	SiteRef
	SQL   *Database
	Cache *Redis
}

func (t DataTarget) validate(op string) error {
	if !t.valid() || (t.SQL == nil) == (t.Cache == nil) || op != "site-data-check" && op != "site-import" {
		return denied
	}
	if t.SQL != nil {
		return t.SQL.validate("db-password")
	}
	if op != "site-data-check" {
		return denied
	}
	return t.Cache.validate("redis-password")
}

func (t DataTarget) apply(ctx context.Context, dump *os.File) error {
	return withRegistry(func() error {
		s, err := t.load()
		if err != nil {
			return denied
		}
		if s.Port != 0 && (!s.ownsUnit(ctx) || system(ctx, "is-active", "--quiet", s.unit()) != nil) {
			return denied
		}
		if t.Cache != nil {
			name := fmt.Sprintf("deploycp-redis-%d", t.Cache.ID)
			if !matchesConfig(recordsDir+"/"+name+".conf", t.Cache.config(), false) ||
				!matchesConfig("/etc/systemd/system/"+name+".service", t.Cache.unit(), false) ||
				system(ctx, "is-active", "--quiet", name) != nil {
				return denied
			}
			return nil
		}
		d := t.SQL
		if !matchesConfig(recordsDir+"/db-"+d.Engine+"-"+d.Name, d.User, false) {
			return denied
		}
		cmd := d.importClient(ctx, s)
		if dump == nil {
			_, err := exec.LookPath(cmd.Path)
			return err
		}
		st, err := dump.Stat()
		if err != nil || st.Mode()&os.ModeNamedPipe == 0 {
			return denied
		}
		cmd.Stdin = dump
		return cmd.Run()
	})
}

// PostgreSQL uses the custom dump format so input is never interpreted by
// the psql command language. MariaDB binary mode disables local commands.
func (d Database) importClient(ctx context.Context, s siteRecord) *exec.Cmd {
	var cmd *exec.Cmd
	var password string
	if d.Engine == "postgres" {
		cmd = exec.CommandContext(ctx, "/usr/bin/pg_restore", "--no-password", "--host=127.0.0.1", "--port=5432", "--username="+d.User, "--dbname="+d.Name, "--single-transaction", "--clean", "--if-exists", "--no-owner", "--no-privileges")
		password = "PGPASSWORD=" + d.Password
	} else {
		cmd = exec.CommandContext(ctx, "/usr/bin/mariadb", "--no-defaults", "--protocol=tcp", "--host=127.0.0.1", "--port=3306", "--user="+d.User, "--binary-mode", "--local-infile=0", "--batch", "--default-character-set=utf8mb4", "--database="+d.Name)
		password = "MYSQL_PWD=" + d.Password
	}
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8", "HOME=/nonexistent", password}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(s.UID), Gid: uint32(s.GID), Groups: []uint32{}}}
	return cmd
}
