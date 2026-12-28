package hostops

import (
	"context"
	"os"
	"os/user"
	"slices"
	"strconv"
	"strings"
)

type SitePassword struct {
	User, Home, Password string
	UID, GID             int
}

// ValidSitePassword enforces one policy for primary and additional logins.
// An empty field requesting automatic generation is handled before validation.
func ValidSitePassword(password string) bool {
	return len(password) >= 12 && len(password) <= 256 && strings.TrimSpace(password) != "" && !strings.ContainsAny(password, "\x00:\n\r")
}

func (s SitePassword) validate(op string) error {
	if op != "site-password" || !siteUserName.MatchString(s.User) || s.User == "root" || strings.HasPrefix(s.User, "deploycp") ||
		!sitePath.MatchString(s.Home) || s.UID < 1000 || s.GID < 1000 || !ValidSitePassword(s.Password) {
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
		if !passwordActive(ctx, u.Username) {
			return denied
		}
		// A password reset can transfer access to a different person.
		if err := revokeForwards(ctx, func(g ForwardRequest, _ ForwardTarget) bool { return g.User == s.User && g.UID == s.UID }); err != nil {
			return err
		}
		cmd := command(ctx, "/usr/sbin/chpasswd")
		cmd.Stdin = strings.NewReader(u.Username + ":" + s.Password + "\n")
		return cmd.Run()
	}
	return denied
}

// Minimal RPM hosts may ship shadow-utils and util-linux without passwd.
// Fall back only for a missing utility, never for a failed or locked result.
func passwordActive(ctx context.Context, username string) bool {
	const passwd = "/usr/bin/passwd"
	if _, err := os.Stat(passwd); os.IsNotExist(err) {
		out, err := command(ctx, "/usr/bin/lslogins", "--noheadings", "--raw", "--notruncate",
			"-o", "USER,PWD-LOCK,PWD-EMPTY,PWD-DENY", "-l", username).Output()
		return err == nil && strings.TrimSpace(string(out)) == username+" 0 0 0"
	}
	out, err := command(ctx, passwd, "-S", username).Output()
	return err == nil && activePasswordStatus(username, string(out))
}

func activePasswordStatus(username, status string) bool {
	status = strings.TrimSpace(status)
	fields := strings.Fields(status)
	return !strings.ContainsAny(status, "\r\n") && len(fields) >= 2 && fields[0] == username && (fields[1] == "P" || fields[1] == "PS")
}
