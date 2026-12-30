package views

import (
	"strconv"
	"strings"
	"time"

	"deploycp/internal/hostops"
	"deploycp/internal/utils"
	"github.com/robfig/cron/v3"
)

func serverClock() time.Time {
	if name := utils.HostZone(); name != "" {
		if loc, e := time.LoadLocation(name); e == nil {
			return time.Now().In(loc)
		}
	}
	return time.Now()
}

func nextCron(spec string, now time.Time) string {
	if !hostops.ValidCronSchedule(spec) {
		return "Check schedule"
	}
	if spec == "@reboot" {
		return "At server startup"
	}
	// The Linux scheduler also accepts Sunday as 7. The preview library
	// uses 0, including for the end of a numeric range.
	f := strings.Fields(spec)
	if len(f) == 5 && strings.Contains(f[4], "7") {
		var days []string
		for _, term := range strings.Split(f[4], ",") {
			base, step, hasStep := strings.Cut(term, "/")
			start, end, ranged := strings.Cut(base, "-")
			if strings.TrimLeft(base, "0") == "7" {
				days = append(days, "0")
				continue
			}
			if !ranged || strings.TrimLeft(end, "0") != "7" {
				days = append(days, term)
				continue
			}
			first, e := strconv.Atoi(start)
			if e != nil || first < 0 || first > 7 {
				return "Check schedule"
			}
			n := 1
			if hasStep {
				n, e = strconv.Atoi(step)
				if e != nil || n < 1 || n > 8 {
					return "Check schedule"
				}
			}
			for i := first; i <= 7; i += n {
				days = append(days, strconv.Itoa(i%7))
			}
		}
		f[4] = strings.Join(days, ",")
		spec = strings.Join(f, " ")
	}
	schedule, e := cron.ParseStandard(spec)
	if e != nil {
		return "Check schedule"
	}
	next := schedule.Next(now)
	if next.IsZero() {
		return "No date in the next five years"
	}
	return next.Format("02 Jan 2006 · 15:04 MST")
}
