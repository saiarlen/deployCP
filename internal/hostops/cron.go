package hostops

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

type CronJob struct {
	Site, ID                      uint
	User, Home, Schedule, Command string
}

var siteUserName = regexp.MustCompile("^[a-z_][a-z0-9_-]{0,31}$")
var sitePath = regexp.MustCompile("^/home/deploycp-sites/[A-Za-z0-9][A-Za-z0-9._-]{0,127}$")
var numericSchedule = regexp.MustCompile("^([0-9*/,-]+ ){4}[0-9*/,-]+$")
var specialSchedule = regexp.MustCompile("^@(reboot|yearly|annually|monthly|weekly|daily|midnight|hourly)$")

func (j CronJob) validate(op string) error {
	if j.Site == 0 || j.ID == 0 {
		return denied
	}
	if op == "cron-delete" && j == (CronJob{ID: j.ID, Site: j.Site}) {
		return nil
	}
	if (op != "cron-create" && op != "cron-repair") || !sitePath.MatchString(j.Home) || !siteUserName.MatchString(j.User) || j.User == "root" || strings.HasPrefix(j.User, "deploycp") || len(j.Command) > 4096 || strings.TrimSpace(j.Command) == "" || strings.ContainsRune(j.Command, 0) {
		return denied
	}
	if len(j.Schedule) > 128 || (!numericSchedule.MatchString(j.Schedule) && !specialSchedule.MatchString(j.Schedule)) {
		return denied
	}
	return nil
}

func rootDir(path string) error {
	fi, err := os.Lstat(path)
	if err != nil || !fi.IsDir() || fi.Mode().Perm()&0022 != 0 || fi.Sys().(*syscall.Stat_t).Uid != 0 {
		return denied
	}
	return nil
}

// Only publish complete files, and never replace a pre-existing entry.
func publish(path string, data string, mode os.FileMode, gid int) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".dcp-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.WriteString(data); err != nil {
		return err
	}
	if err = f.Chown(0, gid); err != nil {
		return err
	}
	if err = f.Chmod(mode); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	return os.Link(f.Name(), path)
}

func removeKnown(path string) error {
	err := os.Remove(path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// Cron launches the job as the account from passwd. The command never
// appears in the scheduler's syntax or in any privileged shell invocation.
func applyCron(op string, j CronJob) error {
	if j.validate(op) != nil || rootDir("/etc/cron.d") != nil {
		return denied
	}
	const dir = "/var/lib/deploycp/cron"
	if err := os.Mkdir(dir, 0755); err != nil && !os.IsExist(err) {
		return err
	}
	if rootDir(dir) != nil {
		return denied
	}
	name := fmt.Sprintf("deploycp-website-%d-%d", j.Site, j.ID)
	entry := "/etc/cron.d/" + name
	script := dir + "/" + name + ".sh"
	if op == "cron-delete" {
		// A pre-separation cron file has different ownership and layout.
		if _, err := os.Lstat(entry + ".cron"); !os.IsNotExist(err) {
			return denied
		}
		if err := removeKnown(entry); err != nil {
			return err
		}
		return removeKnown(script)
	}
	u, err := user.Lookup(j.User)
	if err != nil || u.Username != j.User || u.HomeDir != j.Home || u.Uid == "0" || u.Gid == "0" {
		return denied
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil || gid <= 0 {
		return denied
	}
	grp, err := user.LookupGroupId(u.Gid)
	if err != nil || grp.Name != j.User {
		return denied
	}
	real, err := filepath.EvalSymlinks(j.Home)
	fi, statErr := os.Lstat(j.Home)
	if err != nil || real != j.Home || statErr != nil || !fi.IsDir() || fmt.Sprint(fi.Sys().(*syscall.Stat_t).Uid) != u.Uid {
		return denied
	}
	text := "#!/bin/bash\nset -euo pipefail\ncd -- " + j.Home + "\nif [ -f .deploycp/runtime.env ]; then . .deploycp/runtime.env; fi\n" + j.Command + "\n"
	line := "SHELL=/bin/bash\nMAILTO=\"\"\nPATH=/usr/local/bin:/usr/bin:/bin\n" + j.Schedule + " " + u.Username + " /bin/bash " + script + "\n"
	if op == "cron-repair" {
		ref := SiteRef{ID: j.Site, Domain: filepath.Base(j.Home)}
		s, err := ref.load()
		if err != nil || s.User != j.User || s.Home() != j.Home || !matchesConfig(script, text, true) || !matchesConfig(entry, line, true) {
			return denied
		}
		if st, err := os.Lstat(script); err == nil {
			if st.Mode().Perm() != 0640 || st.Sys().(*syscall.Stat_t).Gid != uint32(gid) {
				return denied
			}
			if _, err := os.Lstat(entry); os.IsNotExist(err) {
				return publish(entry, line, 0644, 0)
			}
			return nil
		}
		if _, err := os.Lstat(entry); err == nil {
			return publish(script, text, 0640, gid)
		}
	}
	if err := publish(script, text, 0640, gid); err != nil {
		return err
	}
	if err := publish(entry, line, 0644, 0); err != nil {
		return errors.Join(err, removeKnown(script))
	}
	return nil
}
