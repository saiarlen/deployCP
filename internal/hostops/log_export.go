package hostops

import (
	"context"
	"io"
	"strconv"

	"deploycp/internal/utils"
)

// Only the verified site record supplies the journal unit and UID, including
// for retired domains that were recreated with the same service name.
func (r Request) exportSiteLog(ctx context.Context, w io.Writer) response {
	fail := response{Failed: true}
	s, err := r.Log.load()
	if err != nil {
		return fail
	}
	window := *r.LogExport
	switch r.Operation {
	case "site-access", "site-error":
		kind := "access"
		if r.Operation == "site-error" {
			kind = "error"
		}
		path := s.logFile(kind)
		if !logToken.MatchString(s.LogID) || trustedParent(path) != nil {
			return fail
		}
		err = window.Files(ctx, w, path, -1)
	case "site-custom-log":
		err = window.Files(ctx, w, s.Home()+"/logs/"+r.LogName, s.UID)
	case "site-journal", "site-journal-errors", "site-journal-other":
		if !s.ownsUnit(ctx) {
			return fail
		}
		args := []string{"_SYSTEMD_UNIT=" + s.unit() + ".service", "_UID=" + strconv.Itoa(s.UID)}
		if r.Operation == "site-journal-errors" {
			args = append(args, "--priority=0..3")
		}
		if r.Operation == "site-journal-other" {
			args = append(args, "--priority=4..7")
		}
		err = ExportJournal(ctx, w, window, args...)
	default:
		return fail
	}
	if err == utils.ErrLogDates || err == utils.ErrLogChanged {
		fail.Output = err.Error()
	}
	if err != nil {
		return fail
	}
	return response{}
}

// Callers supply only registered service names or verified journal matches.
func ExportJournal(ctx context.Context, w io.Writer, window utils.LogWindow, match ...string) error {
	args := []string{"--no-pager", "--quiet", "--utc", "--output=short-iso-precise"}
	if window.Since != 0 {
		args = append(args, "--since=@"+strconv.FormatInt(window.Since, 10))
	}
	if window.Until != 0 {
		args = append(args, "--until=@"+strconv.FormatInt(window.Until-1, 10)+".999999")
	}
	cmd := command(ctx, "/usr/bin/journalctl", append(args, match...)...)
	cmd.Stdout = w
	return cmd.Run()
}
