package hostops

import (
	"context"
	"net/netip"
	"os"
)

type FTPMasquerade struct{ Previous, Address string }

const ftpSettings = "/etc/proftpd/conf.d/deploycp.conf"

func validMasquerade(address string) bool {
	if address == "" {
		return true
	}
	ip, err := netip.ParseAddr(address)
	return err == nil && ip.Is4() && ip.IsGlobalUnicast() && ip.String() == address
}

func (f FTPMasquerade) validate(op string) error {
	if op == "ftp-config-repair" && f.Previous == "" && validMasquerade(f.Address) {
		return nil
	}
	if op != "ftp-masquerade" || f.Previous == f.Address || !validMasquerade(f.Previous) || !validMasquerade(f.Address) {
		return denied
	}
	return nil
}

// Only rewrite the installer's complete, unchanged default include.
func ftpServerConfig(address string) string {
	text := "# DeployCP managed ProFTPD settings\nRequireValidShell off\nDefaultRoot ~\nUmask 002 002\n"
	if address != "" {
		text += "MasqueradeAddress " + address + "\n"
	}
	return text
}

func (f FTPMasquerade) apply(ctx context.Context) error {
	return withRegistry(func() error {
		old := ftpServerConfig(f.Previous)
		if trustedParent(ftpSettings) != nil || !matchesConfig(ftpSettings, old, false) || system(ctx, "is-active", "--quiet", "proftpd") != nil {
			return denied
		}
		if err := replaceFile(ftpSettings, ftpServerConfig(f.Address), 0644); err != nil {
			return err
		}
		if command(ctx, "/usr/sbin/proftpd", "-t").Run() != nil || system(ctx, "reload", "proftpd") != nil {
			if replaceFile(ftpSettings, old, 0644) == nil {
				rollback(func(c context.Context) { _ = system(c, "reload", "proftpd") })
			}
			return denied
		}
		return nil
	})
}

func (f FTPMasquerade) repair(ctx context.Context) error {
	return withRegistry(func() error {
		expected := ftpServerConfig(f.Address)
		if trustedParent(ftpSettings) != nil || !matchesConfig(ftpSettings, expected, true) {
			return denied
		}
		if _, err := os.Lstat(ftpSettings); !os.IsNotExist(err) {
			return err
		}
		if err := publish(ftpSettings, expected, 0644, 0); err != nil {
			return err
		}
		// Minimal installations may have no ProFTPD service yet.
		if system(ctx, "is-active", "--quiet", "proftpd") == nil {
			if command(ctx, "/usr/sbin/proftpd", "-t").Run() != nil || system(ctx, "reload", "proftpd") != nil {
				_ = os.Remove(ftpSettings)
				return denied
			}
		}
		return nil
	})
}
