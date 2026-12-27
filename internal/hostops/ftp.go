package hostops

import (
	"context"
	"deploycp/internal/webpolicy"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
)

// Virtual logins use the site's UID and are confined to its document root.
// There is no second Unix password, login shell or account to remove.
type FTP struct {
	SiteRef
	User, Password string
	Subdir         string `json:",omitempty"`
}

func FTPForHome(id uint, username, password, home string) (FTP, error) {
	domain, _, _ := strings.Cut(strings.TrimPrefix(home, sites), "/")
	f := FTP{SiteRef: SiteRef{ID: id, Domain: domain}, User: username, Password: password}
	base := f.Home() + "/htdocs"
	if home != base {
		f.Subdir = strings.TrimPrefix(home, base+"/")
	}
	if !f.valid() || !webpolicy.ValidPublicSubpath(f.Subdir) || home != f.directory() {
		return FTP{}, denied
	}
	return f, nil
}

func (f FTP) directory() string { return filepath.Join(f.Home(), "htdocs", f.Subdir) }

const ftpUsers = recordsDir + "/ftp.passwd"
const ftpConfig = "/etc/proftpd/conf.d/deploycp-virtual.conf"
const ftpInclude = "AuthUserFile " + ftpUsers + "\n"

func (f FTP) validate(op string) error {
	if !f.valid() || !webpolicy.ValidPublicSubpath(f.Subdir) || !siteUserName.MatchString(f.User) || f.User == "root" || strings.HasPrefix(f.User, "deploycp") {
		return denied
	}
	if op == "ftp-delete" && f.Password == "" {
		return nil
	}
	if (op == "ftp-create" || op == "ftp-password" || op == "ftp-repair") && len(f.Password) >= 12 && len(f.Password) <= 128 && !strings.ContainsAny(f.Password, "\x00\n\r:") && strings.TrimSpace(f.Password) != "" {
		return nil
	}
	return denied
}

func (f FTP) apply(ctx context.Context, op string) response {
	err := withRegistry(func() error {
		s, err := f.SiteRef.load()
		if err != nil || trustedParent(ftpConfig) != nil || system(ctx, "is-active", "--quiet", "proftpd") != nil {
			return denied
		}
		conf, e := os.ReadFile("/etc/proftpd/conf.d/deploycp.conf")
		if e != nil || !strings.Contains(string(conf), "\nDefaultRoot ~\n") || !strings.Contains(string(conf), "\nRequireValidShell off\n") {
			return denied
		}
		if op != "ftp-delete" {
			dir := f.directory()
			real, e := filepath.EvalSymlinks(dir)
			if e != nil || real != dir {
				return denied
			}
			if st, e := os.Stat(dir); e != nil || !st.IsDir() {
				return denied
			}
			tls, err := os.ReadFile("/etc/proftpd/conf.d/deploycp-tls.conf")
			if err != nil || !strings.Contains(string(tls), "\nTLSEngine on\nTLSRequired on\n") {
				return denied
			}
		}
		if _, e = user.Lookup(f.User); e == nil {
			return denied
		}
		if _, ok := e.(user.UnknownUserError); !ok {
			return denied
		}
		data, err := os.ReadFile(ftpUsers)
		fresh := os.IsNotExist(err)
		if fresh {
			if op != "ftp-create" && op != "ftp-repair" {
				return denied
			}
			if _, err = os.Lstat(ftpConfig); !os.IsNotExist(err) {
				return denied
			}
		} else if err != nil || !matchesConfig(ftpConfig, ftpInclude, false) {
			return denied
		}
		suffix := fmt.Sprintf(":%d:%d:%s:%s:/usr/sbin/nologin", s.UID, s.GID, s.name(), f.directory())
		var updated strings.Builder
		found := false
		for _, line := range strings.Split(string(data), "\n") {
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, f.User+":") {
				if found || !strings.HasSuffix(line, suffix) {
					return denied
				}
				found = true
			} else {
				updated.WriteString(line + "\n")
			}
		}
		if op == "ftp-repair" {
			if found {
				return nil
			}
		} else if found == (op == "ftp-create") {
			return denied
		}
		if op != "ftp-delete" {
			cmd := command(ctx, "/usr/bin/openssl", "passwd", "-6", "-stdin")
			cmd.Stdin = strings.NewReader(f.Password + "\n")
			hash, e := cmd.Output()
			if e != nil || !strings.HasPrefix(string(hash), "$6$") {
				return denied
			}
			updated.WriteString(f.User + ":" + strings.TrimSpace(string(hash)) + suffix + "\n")
		}
		if !fresh {
			return replaceFile(ftpUsers, updated.String(), 0600)
		}
		if publish(ftpUsers, updated.String(), 0600, 0) != nil {
			return denied
		}
		if publish(ftpConfig, ftpInclude, 0644, 0) != nil {
			_ = os.Remove(ftpUsers)
			return denied
		}
		if command(ctx, "/usr/sbin/proftpd", "-t").Run() != nil || system(ctx, "reload", "proftpd") != nil {
			_ = os.Remove(ftpConfig)
			_ = os.Remove(ftpUsers)
			rollback(func(c context.Context) { _ = system(c, "reload", "proftpd") })
			return denied
		}
		return nil
	})
	return response{Failed: err != nil}
}
