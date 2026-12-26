package hostops

import "testing"

func TestCronBoundary(t *testing.T) {
	job := CronJob{ID: 3, Site: 2, User: "site1", Home: "/home/deploycp-sites/one", Schedule: "*/5 * * * *", Command: "date"}
	if (Request{Operation: "cron-create", Cron: &job}).validate() != nil {
		t.Fatal("rejected scoped job")
	}
	if (Request{Operation: "cron-delete", Cron: &CronJob{ID: 3, Site: 2}}).validate() != nil {
		t.Fatal("rejected scoped delete")
	}
	for _, schedule := range []string{"@daily\n", "* * * * * root", "* * * * *\n* * * * *", "a * * * *", "@restart"} {
		j := job
		j.Schedule = schedule
		if j.validate("cron-create") == nil {
			t.Fatal(schedule)
		}
	}
	for _, op := range []string{"cron-delete", "adminer", "expand", "status"} {
		if (Request{Operation: op, Cron: &job}).validate() == nil {
			t.Fatal(op)
		}
	}
	job.User = "root"
	if job.validate("cron-create") == nil {
		t.Fatal("root accepted")
	}
	job.User = "site1"
	job.Home += "/../two"
	if job.validate("cron-create") == nil {
		t.Fatal("traversal accepted")
	}
}
