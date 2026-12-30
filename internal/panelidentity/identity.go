// Package panelidentity shares service names without importing the host worker.
package panelidentity

import (
	"errors"
	"os"
	"os/user"
	"strconv"
)

const Controller = "deploycp-panel"
const ProxySocket = "/run/deploycp/ingress/nginx.sock"

func UID() (uint32, error) {
	u, err := user.Lookup(Controller)
	if err != nil {
		return 0, err
	}
	g, err := user.LookupGroup(Controller)
	if err != nil {
		return 0, err
	}
	uid, err := strconv.ParseUint(u.Uid, 10, 32)
	if err != nil || uid == 0 || u.Gid == "0" || u.Gid != g.Gid || u.HomeDir != "/nonexistent" {
		return 0, errors.New("invalid controller account")
	}
	return uint32(uid), nil
}

// NginxAccount is the distribution worker identity, used both for file
// ownership and for authenticating the peer on the ingress socket.
func NginxAccount() string {
	if _, err := os.Stat("/etc/redhat-release"); err == nil {
		return "nginx"
	}
	return "www-data"
}
