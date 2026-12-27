package hostops

import (
	"strings"
	"testing"
)

func TestServiceApprovals(t *testing.T) {
	list := "# operator\nworker\nqueue@one\n*\n"
	if !listedService(list, "worker") || !listedService(list, "queue@one") || listedService(list, "work") || listedService(list, "other") {
		t.Fatal("expected exact service names")
	}
	for _, bad := range []string{"", "../worker", "worker.service", "ssh", "sshd", "systemd-logind", "deploycp", "deploycp-app-a", "deploycp-redis-2", "queue@", "--now", "a*", "a\nb"} {
		if listedService(bad, bad) {
			t.Errorf("unsafe custom unit %q", bad)
		}
	}
	props := "Id=worker.service\nFragmentPath=/etc/systemd/system/worker.service\nDropInPaths=\nNeedDaemonReload=no\nLoadState=loaded\n"
	if verifiedFragment("worker", props) == "" {
		t.Fatal("rejected canonical fragment")
	}
	for _, oldNew := range [][2]string{{"Id=worker", "Id=other"}, {"/etc/systemd", "/tmp/systemd"}, {"DropInPaths=", "DropInPaths=/etc/override"}, {"=no", "=yes"}, {"=loaded", "=not-found"}} {
		if verifiedFragment("worker", strings.Replace(props, oldNew[0], oldNew[1], 1)) != "" {
			t.Fatal(oldNew)
		}
	}
}
func TestRestrictedServiceRequests(t *testing.T) {
	for _, unit := range []string{"cron", "crond", "proftpd", "fail2ban", "deploycp-redis-23", "mysqld"} {
		for _, op := range []string{"status", "logs", "start", "restart", "enable", "stop", "disable"} {
			r := Request{Operation: op, Unit: unit}
			if op == "logs" {
				r.Lines = 200
			}
			blocked := (unit == "fail2ban" || unit == "deploycp-redis-23") && (op == "stop" || op == "disable")
			if (r.Check() != nil) != blocked {
				t.Errorf("wrong permission for %s %s", op, unit)
			}
		}
	}
	for _, unit := range []string{"deploycp-redis-0", "deploycp-redis-01", "deploycp-redis-1.service", "deploycp-redis-+1", "deploycp-redis-1/other", "deploycp-redis-18446744073709551616"} {
		if (Request{Operation: "start", Unit: unit}).Check() == nil {
			t.Fatal(unit)
		}
	}
}
