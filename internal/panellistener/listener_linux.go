//go:build linux

// Package panellistener separates public HTTP handling from the panel's
// controller. The worker never loads the panel environment.
package panellistener

import (
	"errors"
	"os/user"
	"regexp"
	"strconv"
	"syscall"
)

func credentials(name string) (*syscall.Credential, error) {
	if !regexp.MustCompile("^deploycp-web(-[a-f0-9]{8})?$").MatchString(name) {
		return nil, errors.New("expected a dedicated deploycp-web account")
	}
	u, err := user.Lookup(name)
	if err != nil {
		return nil, err
	}
	g, err := user.LookupGroup(name)
	if err != nil {
		return nil, err
	}
	uid, e1 := strconv.ParseUint(u.Uid, 10, 32)
	gid, e2 := strconv.ParseUint(u.Gid, 10, 32)
	if e1 != nil || e2 != nil || uid == 0 || gid == 0 || u.Gid != g.Gid || u.HomeDir != "/nonexistent" {
		return nil, errors.New("invalid panel listener identity")
	}
	return &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}, nil
}
