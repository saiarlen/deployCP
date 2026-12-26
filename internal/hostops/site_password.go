package hostops

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"slices"
	"strconv"
	"strings"
)

type SitePassword struct {
	User, Home, Password string
	UID, GID             int
}

func (s SitePassword) validate(op string) error {
	if op != "site-password" || !siteUserName.MatchString(s.User) || s.User == "root" || strings.HasPrefix(s.User, "deploycp") ||
		!sitePath.MatchString(s.Home) || s.UID < 1000 || s.GID < 1000 || len(s.Password) > 256 ||
		strings.TrimSpace(s.Password) == "" || strings.ContainsAny(s.Password, "\x00:\n\r") {
		return denied
	}
	return nil
}

// Only rotate a currently active restricted account. Never create or
// unlock an account, alter its groups, or install a new login shell here.
func (s SitePassword) apply(ctx context.Context) error {
	return withRegistry(func() error {
		// Shared logins must use ssh-password and its stricter group, site
		// and password checks. Keep the legacy route for imported owners.
		if !recordsAllow(func(site siteRecord) bool {
			return !slices.ContainsFunc(site.Logins, func(l Login) bool {
				return l.User == s.User || l.UID == s.UID
			})
		}) {
			return denied
		}
		return s.rotate(ctx)
	})
}

func (s SitePassword) rotate(ctx context.Context) error {
	if s.validate("site-password") != nil {
		return denied
	}
	u, err := user.Lookup(s.User)
	if err != nil || u.Username != s.User || u.Uid != strconv.Itoa(s.UID) || u.Gid != strconv.Itoa(s.GID) || u.HomeDir != s.Home {
		return denied
	}
	grp, err := user.LookupGroup("deploycp-site-users")
	if err != nil {
		return denied
	}
	groups, err := u.GroupIds()
	if err != nil || !slices.Contains(groups, grp.Gid) {
		return denied
	}
	data, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(data), "\n") {
		parts := strings.Split(line, ":")
		if len(parts) != 7 || parts[0] != s.User || parts[2] != u.Uid || parts[3] != u.Gid || parts[5] != u.HomeDir || parts[6] != "/usr/local/bin/deploycp-rshell" {
			continue
		}
		status := exec.CommandContext(ctx, "/usr/bin/passwd", "-S", u.Username)
		status.Env = []string{"LANG=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
		out, err := status.Output()
		if err != nil || !strings.HasPrefix(string(out), u.Username+" P ") {
			return denied
		}
		cmd := exec.CommandContext(ctx, "/usr/sbin/chpasswd")
		cmd.Env = status.Env
		cmd.Stdin = strings.NewReader(u.Username + ":" + s.Password + "\n")
		return cmd.Run()
	}
	return denied
}
