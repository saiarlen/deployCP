// Package panelidentity shares service names without importing the host worker.
package panelidentity

import (
	"errors"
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
