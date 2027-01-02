package handlers

import (
	"deploycp/internal/feedback"
	"deploycp/internal/utils"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDockerLogDates(t *testing.T) {
	loc, e := time.LoadLocation("America/New_York")
	if e != nil {
		t.Fatal(e)
	}
	defer utils.SetPanelLocation(utils.PanelLocation())
	utils.SetPanelLocation(loc)
	now := time.Date(2026, 3, 9, 1, 30, 0, 0, loc)
	start, end, e := logPeriod(now, "yesterday", "", "")
	if e != nil || end-start != 23*3600 || time.Unix(end, 0).In(loc).Hour() != 0 {
		t.Fatal(start, end, e)
	}
	a, b, e := logPeriod(now, "custom", "2026-03-08", "2026-03-08")
	if e != nil || a != start || b != end {
		t.Fatal("custom inclusive range")
	}
	a, b, e = logPeriod(now, "today", "", "")
	if e != nil || a != end || b != end+24*3600 {
		t.Fatal("today")
	}
	if _, _, e = logPeriod(now, "custom", "2026-03-09", "2026-03-07"); e == nil {
		t.Fatal("reversed period accepted")
	}
	if _, _, e = logPeriod(now, "invalid", "", ""); e == nil {
		t.Fatal("invalid period accepted")
	}
}
func TestDockerJobNotices(t *testing.T) {
	for _, msg := range []string{"Compose build failed", "Compose up failed", "could not pull the image", "application failed its readiness checks", "the live release changed", "project busy", "deployment and recovery failed", "declare a named volume", "Container action completed."} {
		n, ok := feedback.Known(dockerJobFailure(errors.New(msg + " sensitive-value")))
		if !ok || n.Hint == "" || strings.Contains(n.Title+n.Hint, "sensitive-value") {
			t.Fatal(msg)
		}
	}
}

func TestLogPeriodMidnightTransition(t *testing.T) {
	loc, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	defer utils.SetPanelLocation(utils.PanelLocation())
	utils.SetPanelLocation(loc)
	now := time.Date(2026, 9, 6, 12, 0, 0, 0, loc)
	for _, period := range []string{"today", "custom"} {
		date := ""
		if period == "custom" {
			date = "2026-09-06"
		}
		a, b, err := logPeriod(now, period, date, date)
		if err != nil || a != time.Date(2026, 9, 6, 1, 0, 0, 0, loc).Unix() || b != time.Date(2026, 9, 7, 0, 0, 0, 0, loc).Unix() {
			t.Errorf("%s: %s to %s %v", period, time.Unix(a, 0).In(loc), time.Unix(b, 0).In(loc), err)
		}
	}
}

func TestDockerRecoveryFeedback(t *testing.T) {
	for msg, code := range map[string]string{
		"volume restore incomplete. Keep traffic paused and restore the safety backup":                   "DOCKER_RESTORE_INCOMPLETE",
		"restore includes a detached volume. Roll back to its release first to protect its current data": "DOCKER_RECOVERY",
		"backup integrity check failed": "DOCKER_BACKUP_INVALID",
		"Remove the top-level name: field from the Compose file and validate again. DeployCP assigns the project name.": "DOCKER_CONFIG",
		"deployment changed or unavailable. Reopen the database from the Docker tab":                                    "DOCKER_DATABASE",
		"multiple Compose files found. Choose a file under Source":                                                      "DOCKER_CONFIG",
	} {
		err := dockerJobFailure(errors.New(msg))
		n, ok := feedback.Known(err)
		if !ok || n.Code != code || feedback.Public(dockerJobFailure(err)).Code != code {
			t.Fatalf("%s: %+v", msg, n)
		}
		if code == "DOCKER_RESTORE_INCOMPLETE" && n.Hint != "Keep traffic paused and restore the safety backup." {
			t.Fatal(n)
		}
	}
	if n := feedback.Public(dockerJobFailure(errors.New("backup integrity check failed: token=private"))); n.Code != "OPERATION_FAILED" {
		t.Fatal(n)
	}
}
