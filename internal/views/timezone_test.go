package views

import (
	"testing"
	"time"
)

func TestNextCronHostTime(t *testing.T) {
	loc, e := time.LoadLocation("Asia/Kolkata")
	if e != nil {
		t.Fatal(e)
	}
	now := time.Date(2026, 12, 30, 3, 29, 0, 0, time.UTC).In(loc)
	for spec, want := range map[string]string{
		"0 9 * * *":     "30 Dec 2026 · 09:00 IST",
		"@daily":        "31 Dec 2026 · 00:00 IST",
		"@reboot":       "At server startup",
		"0 9 * * 7":     "03 Jan 2027 · 09:00 IST",
		"0 9 * * 5-7/2": "01 Jan 2027 · 09:00 IST",
		"0 9 31 2 *":    "No date in the next five years",
		"not valid":     "Check schedule",
	} {
		if got := nextCron(spec, now); got != want {
			t.Errorf("%s got %q expected %q", spec, got, want)
		}
	}
}

func TestNextCronPaddedSunday(t *testing.T) {
	now := time.Date(2026, 12, 30, 8, 0, 0, 0, time.UTC)
	for _, spec := range []string{"0 09 * * 07", "0 09 * * 07-07"} {
		if got := nextCron(spec, now); got != "03 Jan 2027 · 09:00 UTC" {
			t.Errorf("%s: %s", spec, got)
		}
	}
}
