package hostops

import (
	"context"
	"os"
	"strings"
	"time"
)

// Use only the same local, socket-authenticated instances as the database
// worker. Never walk website credentials, remote servers or container DBs.
func syncPostgresZone(ctx context.Context, zone string) bool {
	if !validTimezone(zone) {
		return false
	}
	const socket = "/var/run/postgresql/.s.PGSQL.5432"
	if missing(socket) {
		return missing("/usr/bin/psql") || missing("/var/lib/postgresql") && missing("/var/lib/pgsql/data/PG_VERSION")
	}
	if st, e := os.Lstat(socket); e != nil || st.Mode()&os.ModeSocket == 0 {
		return false
	}
	run := func(sql string) string {
		c := command(ctx, "/usr/sbin/runuser", "-u", "postgres", "--", "/usr/bin/psql", "-X", "-w", "-qAt", "-v", "ON_ERROR_STOP=1", "-h", "/var/run/postgresql", "-p", "5432", "-d", "postgres", "-c", sql)
		out, e := c.Output()
		if e != nil {
			return "error"
		}
		return strings.TrimSpace(string(out))
	}
	// SHOW can reflect a role or database override on the maintenance
	// connection. Verify the cluster default without rewriting that override.
	const current = `SELECT CASE WHEN source IN ('user','database','database user','client','session')
      THEN (SELECT setting FROM pg_file_settings WHERE lower(name)='timezone' AND applied ORDER BY seqno DESC LIMIT 1)
      ELSE setting END FROM pg_settings WHERE name='TimeZone'`
	if value := run(current); value == "error" {
		return false
	} else if value == zone {
		return true
	}
	if run("ALTER SYSTEM SET TimeZone = '"+zone+"'") != "" || run("SELECT pg_reload_conf()") != "t" {
		return false
	}
	for range 5 {
		if run(current) == zone {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

func syncMySQLZone(ctx context.Context, zone string) bool {
	if !validTimezone(zone) {
		return false
	}
	var socket string
	for _, path := range []string{"/run/mysqld/mysqld.sock", "/var/lib/mysql/mysql.sock"} {
		if missing(path) {
			continue
		}
		st, e := os.Lstat(path)
		if e != nil || st.Mode()&os.ModeSocket == 0 {
			return false
		}
		socket = path
		break
	}
	if socket == "" {
		return missing("/var/lib/mysql/mysql")
	}
	client, loader := "/usr/bin/mariadb", "/usr/bin/mariadb-tzinfo-to-sql"
	if missing(client) {
		client, loader = "/usr/bin/mysql", "/usr/bin/mysql_tzinfo_to_sql"
	}
	run := func(sql string) (string, error) {
		c := command(ctx, client, "--no-defaults", "--protocol=socket", "--socket="+socket, "--user=root", "--batch", "--skip-column-names", "--binary-mode", "mysql")
		c.Stdin = strings.NewReader(sql + ";\n")
		b, e := c.Output()
		return strings.TrimSpace(string(b)), e
	}
	// Never use a fixed offset for a region with daylight saving. Load only
	// the selected zone, without replacing the server's other zone tables.
	target := zone
	if zone == "UTC" || zone == "Etc/UTC" {
		target = "+00:00"
	}
	current, e := run("SELECT @@global.time_zone")
	if e != nil {
		return false
	}
	if current == target {
		return true
	}
	if target == zone {
		present, e := run("SELECT COUNT(*) FROM time_zone_name WHERE Name='" + zone + "'")
		if e != nil {
			return false
		}
		if present == "0" {
			sql, e := command(ctx, loader, "/usr/share/zoneinfo/"+zone, zone).Output()
			if e != nil || len(sql) == 0 {
				return false
			}
			if _, e = run(string(sql)); e != nil {
				return false
			}
		}
	}
	if _, e = run("SET GLOBAL time_zone='" + target + "'"); e != nil {
		return false
	}
	current, e = run("SELECT @@global.time_zone")
	return e == nil && current == target
}
