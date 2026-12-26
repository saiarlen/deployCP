package hostops

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestDataOperationBoundary(t *testing.T) {
	ref := SiteRef{ID: 3, Domain: "website.test"}
	sql := Database{Engine: "mariadb", Name: "project", User: "developer", Password: "private-pass"}
	cache := Redis{ID: 7, Port: 6400, Password: "secret"}
	for _, tc := range []struct {
		op     string
		target DataTarget
		ok     bool
	}{
		{"site-import", DataTarget{SiteRef: ref, SQL: &sql}, true},
		{"site-data-check", DataTarget{SiteRef: ref, SQL: &sql}, true},
		{"site-data-check", DataTarget{SiteRef: ref, Cache: &cache}, true},
		{"site-import", DataTarget{SiteRef: ref, Cache: &cache}, false},
		{"site-import", DataTarget{SiteRef: ref, SQL: &sql, Cache: &cache}, false},
		{"site-import", DataTarget{SQL: &sql}, false},
		{"site-import", DataTarget{SiteRef: ref}, false},
		{"site-data-check", DataTarget{SiteRef: ref, Cache: &Redis{ID: 1, Port: 6379, Password: "secret"}}, false},
		{"db-create", DataTarget{SiteRef: ref, SQL: &sql}, false},
	} {
		r := Request{Operation: tc.op, Data: &tc.target}
		if (r.validate() == nil) != tc.ok {
			t.Errorf("unexpected %s validation", tc.op)
		}
		r.DB = &sql
		if r.validate() == nil {
			t.Fatal("mixed request accepted")
		}
	}
	valid := DataTarget{SiteRef: ref, SQL: &sql}
	if !execute(Request{Operation: "site-import", Data: &valid}, nil).Failed {
		t.Fatal("missing pipe accepted")
	}
	sql.Name = "postgres"
	if valid.validate("site-import") == nil {
		t.Fatal("system database accepted")
	}
}
func TestSQLImportIdentity(t *testing.T) {
	for _, engine := range []string{"postgres", "mariadb"} {
		d := Database{Engine: engine, User: "appuser", Name: "appdata", Password: "private-pass"}
		cmd := d.importClient(context.Background(), siteRecord{UID: 1003, GID: 1004})
		cred := cmd.SysProcAttr.Credential
		if cred.Uid != 1003 || cred.Gid != 1004 || len(cred.Groups) > 0 || cred.NoSetGroups || cmd.Dir != "/" || strings.Contains(strings.Join(cmd.Args, " "), d.Password) {
			t.Fatal("unsafe import client")
		}
		path, pass, flags := "/usr/bin/pg_restore", "PGPASSWORD=", []string{"--single-transaction", "--no-owner", "--no-privileges", "--no-password"}
		if engine == "mariadb" {
			path, pass, flags = "/usr/bin/mariadb", "MYSQL_PWD=", []string{"--binary-mode", "--no-defaults", "--local-infile=0", "--batch"}
		}
		if cmd.Path != path || !slices.Contains(cmd.Env, pass+d.Password) || !slices.Contains(cmd.Args, "--host=127.0.0.1") {
			t.Fatal("wrong database client")
		}
		for _, flag := range flags {
			if !slices.Contains(cmd.Args, flag) {
				t.Fatal("missing", flag)
			}
		}
	}
}
