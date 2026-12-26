package hostops

import (
	"context"
	"os"
	"os/user"
	"strconv"
	"strings"
	"syscall"

	rc "deploycp/internal/releasechannel"
)

const (
	UpdateState = "/var/lib/deploycp/updater"
	releaseKey  = "/etc/deploycp/release-public.pem"
	releaseCore = "/opt/deploycp"
)

type Release struct {
	Version string
	Channel []byte `json:",omitempty"`
}

func (r Release) validate(op string) error {
	if op == "panel-channel" && r.Version == "" && len(r.Channel) > 0 && len(r.Channel) <= rc.MaxSize {
		return nil
	}
	if op != "panel-update" || r.Channel != nil || !rc.Stable(r.Version) {
		return denied
	}
	return nil
}

func (r Release) newerThan(current string) bool { return rc.Newer(r.Version, current) }

func trustedReleaseFile(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0022 == 0 && st.Sys().(*syscall.Stat_t).Uid == 0 && trustedParent(path) == nil
}

// Only root can select the installed scripts, signing key and trusted version.
// The transient job survives the controller restart and shares no request FDs.
func (r Release) apply(ctx context.Context) response {
	if len(r.Channel) > 0 {
		return response{Failed: rc.Activate(r.Channel, false) != nil}
	}
	err := withRegistry(func() error {
		const script = releaseCore + "/scripts/linux/self-update.sh"
		const env = "/etc/deploycp/config.env"
		const unit = "deploycp-self-update"
		for _, file := range []string{script, releaseCore + "/scripts/linux/install-remote.sh", releaseCore + "/.deploycp-v2", env, releaseKey} {
			if !trustedReleaseFile(file) {
				return denied
			}
		}
		data, err := os.ReadFile(env)
		if err != nil {
			return err
		}
		current := ""
		for _, line := range strings.Split(string(data), "\n") {
			if v, ok := strings.CutPrefix(line, "APP_VERSION="); ok {
				if current != "" || !r.newerThan(v) {
					return denied
				}
				current = v
			}
		}
		policy, err := rc.Target(current, r.Version)
		if err != nil || prepareUpdateState() != nil {
			return denied
		}
		// Match the CLI installer so the panel can traverse the published templates.
		// Update logs are pre-created privately in prepareUpdateState.
		return command(ctx, "/usr/bin/systemd-run", "--quiet", "--collect", "--unit="+unit, "--property=PrivateTmp=yes", "--property=UMask=0022", "--setenv=PATH=/usr/sbin:/usr/bin:/sbin:/bin", "--setenv=DEPLOYCP_RELEASE_PUBLIC_KEY="+releaseKey,
			"/bin/bash", script, UpdateState+"/self-update.status", UpdateState+"/self-update.log", current, r.Version, policy.Repository, releaseCore, unit).Run()
	})
	return response{Failed: err != nil}
}

func prepareUpdateState() error {
	group, err := user.LookupGroup(Controller)
	if err != nil || trustedParent(UpdateState) != nil {
		return denied
	}
	gid, err := strconv.Atoi(group.Gid)
	if err != nil || gid <= 0 {
		return denied
	}
	if err = os.Mkdir(UpdateState, 0750); err == nil {
		if os.Chown(UpdateState, 0, gid) != nil || os.Chmod(UpdateState, 0750) != nil {
			return denied
		}
	} else if !os.IsExist(err) {
		return err
	}
	st, err := os.Lstat(UpdateState)
	if err != nil || rootDir(UpdateState) != nil || st.Mode().Perm() != 0750 || int(st.Sys().(*syscall.Stat_t).Gid) != gid {
		return denied
	}
	for _, name := range []string{"self-update.status", "self-update.log"} {
		path := UpdateState + "/" + name
		st, err = os.Lstat(path)
		if os.IsNotExist(err) {
			if name == "self-update.log" {
				return publish(path, "", 0640, gid)
			}
			continue
		}
		if err != nil || !trustedReleaseFile(path) || st.Sys().(*syscall.Stat_t).Nlink != 1 {
			return denied
		}
	}
	return nil
}

// ExchangeRelease is only a local updater command. Both trees must be
// complete, trusted and on the same filesystem. Never fall back to copying
// over a live tree when the filesystem does not support RENAME_EXCHANGE.
func ExchangeRelease() error {
	const stage = "/opt/.deploycp-update/release"
	if os.Geteuid() != 0 || !trustedReleaseFile("/opt/.deploycp-update/previous") {
		return denied
	}
	for _, tree := range []string{releaseCore, stage} {
		for _, file := range []string{"/.deploycp-v2", "/bin/deploycp", "/bin/deploycp-ingress", "/scripts/linux/update.sh"} {
			if !trustedReleaseFile(tree + file) {
				return denied
			}
		}
	}
	return exchangeDirs(releaseCore, stage)
}
