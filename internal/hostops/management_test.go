package hostops

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestUFWOwnership(t *testing.T) {
	rule := FirewallRule{Action: "allow", Protocol: "tcp", Port: "18443", Source: "192.0.2.10"}
	line := "ufw allow from 192.0.2.10 to any port 18443 proto tcp comment 'deploycp-tcp-18443'"
	list := strings.Join([]string{"ufw allow 22/tcp", line, strings.Replace(line, "deploycp-tcp", "other", 1)}, "\n")
	if len(managedFirewallRules(line+"\n"+line, func(FirewallRule) bool { return true })) != 0 {
		t.Fatal("ambiguous marker")
	}
	if found := managedFirewallRules(list, func(r FirewallRule) bool { return r == rule }); len(found) != 1 || found[0] != rule {
		t.Fatal(found)
	}
	if len(managedFirewallRules(line, func(FirewallRule) bool { return false })) != 0 {
		t.Fatal("matched unowned rule")
	}
}

func TestManagementCatalog(t *testing.T) {
	db := Database{Engine: "mariadb", Name: "sample_db", User: "dbuser", Password: "sample's pass"}
	fw := FirewallRule{Action: "allow", Port: "12500", Protocol: "tcp", Source: "192.0.2.4"}
	account := SitePassword{User: "site", Home: "/home/deploycp-sites/sample", UID: 1022, GID: 1022, Password: "fixture-site-password"}
	archive := SiteArchive{User: account.User, Home: account.Home}
	redis := Redis{ID: 1, DB: 3, Port: 16379, Password: "abc\"\\"}
	if (Request{Operation: "ssh-protect", Firewall: &fw}).validate() == nil || (Request{Operation: "ssh-ports", Firewall: &fw}).validate() == nil {
		t.Fatal("SSH protection accepted a user-supplied port")
	}
	for _, r := range []Request{
		{Operation: "ssh-protect", Firewall: &FirewallRule{}},
		{Operation: "ssh-ports", Firewall: &FirewallRule{}},
		{Operation: "ufw-repair", Firewall: &fw}, {Operation: "redis-repair", Redis: &redis},
		{Operation: "ftp-repair", FTP: &FTP{SiteRef: SiteRef{ID: 12, Domain: "lab.test"}, User: "ftpuser", Password: "fixture-pass"}},
		{Operation: "cron-repair", Cron: &CronJob{Site: 12, ID: 2, User: "demo", Home: "/home/deploycp-sites/lab.test", Schedule: "@daily", Command: "true"}},
		{Operation: "db-create", DB: &db}, {Operation: "db-password", DB: &db},
		{Operation: "ufw-add", Firewall: &fw}, {Operation: "ufw-delete", Firewall: &fw},
		{Operation: "site-password", Account: &account}, {Operation: "site-archive", Archive: &archive},
		{Operation: "redis-create", Redis: &redis}, {Operation: "redis-password", Redis: &redis},
	} {
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := decode(data); err != nil {
			t.Fatal(r.Operation, err)
		}
		extra := r
		extra.Unit = "nginx"
		if extra.validate() == nil {
			t.Fatal("extraneous target", r.Operation)
		}
		extra = r
		extra.Operation = "restart"
		if extra.validate() == nil {
			t.Fatal("wrong method", r.Operation)
		}
	}
	if !execute(Request{Operation: "site-archive", Archive: &archive}, nil).Failed {
		t.Fatal("archive accepted without a pipe")
	}
	f, err := os.CreateTemp(t.TempDir(), "regular")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if archive.worker(context.Background(), f, "site-archive") == nil {
		t.Fatal("archive accepted an ordinary file")
	}
	if strings.Contains(redis.unit(), redis.Password) || !strings.Contains(redis.unit(), "DynamicUser=yes") || !strings.Contains(redis.unit(), "LoadCredential=") {
		t.Fatal("invalid Redis service boundary")
	}
	for _, bad := range []string{"root", "mysql", "postgres", "pg_monitor", "db-name", "a/b", strings.Repeat("a", 64)} {
		x := db
		x.User = bad
		if x.validate("db-create") == nil {
			t.Fatal(bad)
		}
	}
	for _, bad := range []string{"0", "65536", "22", "2024", "1245:1250", "--force"} {
		x := fw
		x.Port = bad
		if x.validate("ufw-add") == nil {
			t.Fatal(bad)
		}
	}
	for _, bad := range []string{"", "0.0.0.0/0", "all", "any", "192.0.2.1 include"} {
		x := fw
		x.Source = bad
		if x.validate("ufw-add") == nil {
			t.Fatal(bad)
		}
	}
	if db.validate("db-delete") == nil || redis.validate("redis-delete") == nil {
		t.Fatal("extra secret accepted")
	}
	for _, pass := range []string{"", "one\ntwo", "one\rtwo", "pass\x00word"} {
		account.Password = pass
		db.Password = pass
		redis.Password = pass
		if db.validate("db-create") == nil || redis.validate("redis-create") == nil || account.validate("site-password") == nil {
			t.Fatal("invalid password accepted")
		}
	}
}

func TestSitePasswordPolicy(t *testing.T) {
	for _, bad := range []string{"", "short", "embedded:colon", "line break\nhere", strings.Repeat("a", 257)} {
		if ValidSitePassword(bad) {
			t.Fatal("accepted invalid site password")
		}
	}
	for _, good := range []string{"sample P 2026-10-01", "sample PS 2026-10-01\n"} {
		if !activePasswordStatus("sample", good) {
			t.Fatal(good)
		}
	}
	for _, bad := range []string{"", "other P", "sample L", "sample LK", "sample NP", "sample P\nother L", "sample PSX"} {
		if activePasswordStatus("sample", bad) {
			t.Fatal(bad)
		}
	}
}
