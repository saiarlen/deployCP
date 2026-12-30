package hostops

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

type Redis struct {
	ID       uint
	Port, DB int
	Password string
}

func (r Redis) validate(op string) error {
	if r.ID == 0 || r.Port < 6380 || r.Port > 65535 || r.DB < 0 || r.DB > 255 {
		return denied
	}
	if op == "redis-delete" && r.Password == "" {
		return nil
	}
	if (op != "redis-create" && op != "redis-password" && op != "redis-repair") || len(r.Password) > 256 || strings.TrimSpace(r.Password) == "" || strings.ContainsAny(r.Password, "\x00\r\n") {
		return denied
	}
	return nil
}

func (r Redis) unit() string {
	name := fmt.Sprintf("deploycp-redis-%d", r.ID)
	return fmt.Sprintf(`[Unit]
Description=DeployCP isolated Redis %d
After=network.target
[Service]
Type=notify
DynamicUser=yes
StateDirectory=%s
StateDirectoryMode=0700
WorkingDirectory=/var/lib/%s
LoadCredential=redis.conf:%s/%s.conf
ExecStart=/usr/bin/redis-server %%d/redis.conf --supervised systemd --daemonize no
TimeoutStartSec=12
Restart=on-failure
PrivateTmp=yes
PrivateDevices=yes
ProtectSystem=strict
ProtectHome=yes
NoNewPrivileges=yes
CapabilityBoundingSet=
RestrictAddressFamilies=AF_INET AF_UNIX
[Install]
WantedBy=multi-user.target
`, r.ID, name, name, recordsDir, name)
}

func (r Redis) config() string {
	pass := strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(r.Password)
	return fmt.Sprintf("bind 127.0.0.1\nprotected-mode yes\nport %d\ndatabases %d\nrequirepass \"%s\"\n", r.Port, max(16, r.DB+1), pass)
}

func (r Redis) apply(ctx context.Context, op string) error {
	if r.validate(op) != nil {
		return denied
	}
	return withRegistry(func() error {
		if op != "redis-delete" && (panelIPReserved(r.Port) || relayReserved(r.Port)) {
			return denied
		}
		name := fmt.Sprintf("deploycp-redis-%d", r.ID)
		file := recordsDir + "/" + name + ".conf"
		unit := name + ".service"
		path := "/etc/systemd/system/" + unit
		ctl := func(args ...string) error {
			cmd := exec.CommandContext(ctx, "/usr/bin/systemctl", args...)
			cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
			return cmd.Run()
		}
		old, err := os.ReadFile(file)
		if op == "redis-repair" {
			// A surviving registration is required to recover a missing unit.
			// Never rotate credentials or restart an active cache during repair.
			if !matchesConfig(file, r.config(), false) || !matchesConfig(path, r.unit(), true) || trustedParent(path) != nil {
				return denied
			}
			_, statErr := os.Lstat(path)
			missing := os.IsNotExist(statErr)
			if missing {
				if ctl("daemon-reload") != nil || ctl("cat", unit) == nil || publish(path, r.unit(), 0644, 0) != nil {
					return denied
				}
				if ctl("daemon-reload") != nil {
					return denied
				}
			}
			info, err := command(ctx, "/usr/bin/systemctl", "show", "--property=FragmentPath,DropInPaths,NeedDaemonReload", "--", unit).Output()
			props := "\n" + string(info)
			if err != nil || !strings.Contains(props, "\nFragmentPath="+path+"\n") || !strings.Contains(props, "\nDropInPaths=\n") || !strings.Contains(props, "\nNeedDaemonReload=no\n") {
				return denied
			}
			if missing {
				return ctl("enable", "--now", unit)
			}
			return ctl("start", unit)
		}
		if op == "redis-create" {
			if !os.IsNotExist(err) || forwardPortReserved(r.Port) || otherServiceOwnsPort(r.Port, SiteRef{}, 0) || ctl("cat", unit) == nil {
				return denied
			}
			for _, p := range []string{"/var/lib/" + name, "/var/lib/private/" + name, path, path + ".d"} {
				if _, err = os.Lstat(p); !os.IsNotExist(err) {
					return denied
				}
			}
			if err = publish(file, r.config(), 0600, 0); err != nil {
				return err
			}
			if err = publish(path, r.unit(), 0644, 0); err != nil {
				_ = removeKnown(file)
				return err
			}
			if err = ctl("daemon-reload"); err == nil {
				err = ctl("enable", "--now", unit)
			}
			if err != nil {
				_ = ctl("disable", "--now", unit)
				_ = removeKnown(path)
				_ = removeKnown(file)
				_ = ctl("daemon-reload")
			}
			return err
		}
		if err != nil || !strings.HasPrefix(string(old), strings.Split(r.config(), "requirepass")[0]) {
			return denied
		}
		contents, err := os.ReadFile(path)
		if err != nil || string(contents) != r.unit() {
			return denied
		}
		if op == "redis-delete" {
			if err := revokeForwards(ctx, func(g ForwardRequest, t ForwardTarget) bool { return t.Kind == "redis" && t.Resource == r.ID }); err != nil {
				return err
			}
			if err = ctl("disable", "--now", unit); err != nil {
				return err
			}
			if err = os.Remove(path); err != nil {
				return err
			}
			if err = ctl("daemon-reload"); err != nil {
				return err
			}
			// Keep the stopped instance's private data available for recovery.
			return os.Remove(file)
		}
		next := file + ".new"
		if err = publish(next, r.config(), 0600, 0); err != nil {
			return err
		}
		defer os.Remove(next)
		if err = os.Rename(next, file); err != nil {
			return err
		}
		if err = ctl("restart", unit); err != nil {
			if publish(next, string(old), 0600, 0) == nil && os.Rename(next, file) == nil {
				_ = ctl("restart", unit)
			}
		}
		return err
	})
}
