package containers

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const MaxSQL = 3 << 20
const MaxDump = 256 << 20

// Record the engine before images are pinned to revision-local tags. Never
// infer it from a service name, exposed port or arbitrary registry basename.
func databaseImage(image string) string {
	name, _, _ := strings.Cut(image, "@")
	name, _, _ = strings.Cut(name, ":")
	name = strings.TrimPrefix(strings.TrimPrefix(name, "docker.io/"), "library/")
	switch name {
	case "postgres", "mysql", "mariadb", "redis":
		return name
	}
	return ""
}

type Database struct {
	Engine, Mode, Name, User, Password, Table string
}

var dbIdentifier = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_-]{0,62}$")

func (r Request) TransferPipe() bool { return r.DatabasePipe() || r.Action == "logs" && r.Download }
func (r Request) DatabasePipe() bool {
	return r.Action == "database" && (r.DB.Mode == "import" || r.DB.Mode == "query" || r.DB.Mode == "export")
}

func (d Database) valid() bool {
	if !utf8.ValidString(d.Password) || len(d.Password) > 1024 || strings.ContainsAny(d.Password, "\x00\r\n") {
		return false
	}
	if d.Engine == "redis" {
		return d.Mode == "info" && d.Name == "" && d.Table == "" && (d.User == "" || dbIdentifier.MatchString(d.User))
	}
	if d.Engine != "postgres" && d.Engine != "mariadb" && d.Engine != "mysql" || !dbIdentifier.MatchString(d.User) || !dbIdentifier.MatchString(d.Name) || d.Password == "" {
		return false
	}
	switch d.Mode {
	case "tables", "query", "import", "export":
		return d.Table == ""
	case "preview":
		return dbIdentifier.MatchString(d.Table)
	}
	return false
}

var badDB = errors.New("database client failed. Check credentials, permissions and the client version in the container")

// Replace only a complete pg_dump wrapper. Guard-like lines can also
// occur in multiline SQL data and must survive a round trip.
var pgHeader = regexp.MustCompile(`\A--\r?\n-- PostgreSQL database dump\r?\n--\r?\n\r?\n\\restrict ([A-Za-z0-9]+)\r?\n`)
var pgFooter = regexp.MustCompile(`(?m)^-- PostgreSQL database dump complete\r?\n--\r?\n\r?\n\\unrestrict ([A-Za-z0-9]+)[\r\n]*\z`)

func pgImport(sql string) string {
	head := pgHeader.FindStringSubmatchIndex(sql)
	tail := pgFooter.FindStringSubmatchIndex(sql)
	if head == nil || tail == nil || head[1] > tail[0] || sql[head[2]:head[3]] != sql[tail[2]:tail[3]] {
		return sql
	}
	return sql[head[1]:tail[0]]
}

// A fixed client and loopback endpoint run inside the verified container.
// Passwords and SQL travel over stdin, never shell source, argv or action logs.
func (d Database) client() ([]string, string) {
	host := "127.0.0.1"
	switch d.Engine {
	case "redis":
		args := []string{"redis-cli", "-e", "--raw", "-h", host, "-p", "6379"}
		if d.User != "" {
			args = append(args, "--user", d.User)
		}
		return append(args, "INFO"), "REDISCLI_AUTH"
	case "postgres":
		args := []string{"--host=" + host, "--port=5432", "--no-password", "--username=" + d.User, "--dbname=" + d.Name}
		if d.Mode == "export" {
			return append([]string{"pg_dump", "--clean", "--if-exists", "--no-owner", "--no-privileges", "--inserts"}, args...), "PGPASSWORD"
		}
		if d.Mode == "tables" {
			args = append(args, "-A", "-t")
		}
		return append([]string{"psql", "-X", "-q", "-v", "ON_ERROR_STOP=1", "-P", "pager=off", "-f", "-"}, args...), "PGPASSWORD"
	}
	args := []string{"--no-defaults", "--protocol=tcp", "--host=" + host, "--port=3306", "--user=" + d.User}
	if d.Mode == "export" {
		binary := "mysqldump"
		if d.Engine == "mariadb" {
			binary = "mariadb-dump"
		}
		return append(append([]string{binary}, args...), "--single-transaction", "--quick", "--no-tablespaces", d.Name), "MYSQL_PWD"
	}
	if d.Mode == "tables" {
		args = append(args, "--skip-column-names")
	}
	return append(append([]string{d.Engine}, args...), "--binary-mode", "--local-infile=0", "--batch", "--default-character-set=utf8mb4", d.Name), "MYSQL_PWD"
}

func (d Database) input(src io.Reader) (io.Reader, error) {
	var sql string
	switch d.Mode {
	case "tables":
		sql = "SHOW TABLES;"
		if d.Engine == "postgres" {
			sql = "SELECT tablename FROM pg_catalog.pg_tables WHERE schemaname='public' ORDER BY tablename;"
		}
	case "preview":
		sql = "SELECT * FROM `" + d.Table + "` LIMIT 100;"
		if d.Engine == "postgres" {
			sql = "SELECT * FROM public.\"" + d.Table + "\" LIMIT 100;"
		}
	case "query", "import":
		if src == nil {
			return nil, invalid
		}
		b, e := io.ReadAll(io.LimitReader(src, MaxSQL+1))
		if e != nil || len(b) > MaxSQL || len(bytes.TrimSpace(b)) == 0 || bytes.IndexByte(b, 0) >= 0 {
			return nil, errors.New("provide a nonempty SQL script of at most 3 MiB")
		}
		sql = string(b)
	}
	if d.Engine == "postgres" && d.Mode != "export" {
		// Wrap the script in our own unpredictable psql restricted session.
		// Older clients fail the first command with ON_ERROR_STOP enabled.
		if d.Mode == "import" {
			sql = pgImport(sql)
		}
		sql = "\\restrict " + rand.Text() + "\n" + sql
	}
	return strings.NewReader(d.Password + "\n" + sql + "\n"), nil
}

type resultBuffer struct{ buf bytes.Buffer }

func (w *resultBuffer) Write(b []byte) (int, error) {
	if remaining := (32 << 10) + 1 - w.buf.Len(); remaining > 0 {
		w.buf.Write(b[:min(len(b), remaining)])
	}
	return len(b), nil
}

func (p *project) database(req Request, stream io.Reader) (Summary, error) {
	var result Summary
	if req.Check() != nil || req.Action != "database" || p.state.Interrupted != "" || p.state.Active != req.Revision || p.name != "dcp-"+strconv.FormatUint(uint64(req.ID), 10) {
		return result, errors.New("deployment changed or unavailable. Reopen the database from the Docker tab")
	}
	r, e := p.load(req.Revision)
	if e != nil {
		return result, e
	}
	d := req.DB
	svc := r.Plan.Services[req.Service]
	if svc == nil || r.Databases[req.Service] != d.Engine || r.job(req.Service) || req.Service == r.Options.Primary || slices.Contains(p.state.Stopped, req.Service) {
		return result, invalid
	}
	objects, e := p.current()
	if e != nil {
		return result, e
	}
	obj := objects[req.Service]
	if obj.State.Status != "running" || !containerID.MatchString(obj.ID) {
		return result, errors.New("database service is not running")
	}
	// PostgreSQL images may trust local connections. Require the configured
	// application login as well as the client's authentication.
	if d.Engine == "postgres" {
		env, _ := svc.Environment.(map[string]any)
		username, _ := env["POSTGRES_USER"].(string)
		if username == "" {
			username = "postgres"
		}
		password, _ := env["POSTGRES_PASSWORD"].(string)
		if username != d.User || password == "" || subtle.ConstantTimeCompare([]byte(password), []byte(d.Password)) != 1 {
			return result, errors.New("use the configured PostgreSQL login and password")
		}
	}
	client, key := d.client()
	input, e := d.input(stream)
	if e != nil {
		return result, e
	}
	script := "IFS= read -r " + key + "; export " + key + "; exec \"$@\""
	if d.Engine == "redis" && d.Password == "" {
		script = "IFS= read -r unused; unset REDISCLI_AUTH; exec \"$@\""
	}
	account := d.Engine
	if account == "mariadb" {
		account = "mysql"
	}
	args := append([]string{"exec", "-i", "--user", account, obj.ID, "/bin/sh", "-ec", script, "deploycp"}, client...)
	var output resultBuffer
	var dst io.Writer = &output
	if d.Mode == "export" {
		var ok bool
		dst, ok = stream.(io.Writer)
		if !ok {
			return result, invalid
		}
	}
	if p.run(input, dst, args...) != nil {
		return result, badDB
	}
	if output.buf.Len() > 32<<10 {
		output.buf.Truncate(32 << 10)
		result.Truncated = true
	}
	result.Result = output.buf.String()
	return result, nil
}
