package hostops

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

const ServiceAllowFile = "/etc/deploycp/services.allow"

var customName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_:@.-]{0,170}$")

func customServiceName(unit string) bool {
	name := strings.ToLower(unit)
	return customName.MatchString(unit) && !strings.HasSuffix(name, ".service") &&
		!strings.HasPrefix(name, "deploycp") && !strings.HasPrefix(name, "systemd") &&
		!strings.HasPrefix(name, "ssh") && !strings.HasSuffix(name, "@") && !strings.Contains(name, "..")
}

// An existing database row or user-submitted unit path never authorizes a
// custom service. Both the controller and root worker check the operator list.
func ApprovedService(unit string) bool {
	if service.MatchString(unit) {
		return true
	}
	if !customServiceName(unit) || !trustedReleaseFile(ServiceAllowFile) {
		return false
	}
	st, err := os.Stat(ServiceAllowFile)
	if err != nil || st.Size() > 16384 {
		return false
	}
	data, err := os.ReadFile(ServiceAllowFile)
	if err != nil {
		return false
	}
	return listedService(string(data), unit)
}

func listedService(data, unit string) bool {
	if !customServiceName(unit) {
		return false
	}
	for line := range strings.Lines(data) {
		if strings.TrimSpace(line) == unit {
			return true
		}
	}
	return false
}

func RedisUnitID(unit string) uint {
	raw, ok := strings.CutPrefix(unit, "deploycp-redis-")
	if !ok {
		return 0
	}
	id, err := strconv.ParseUint(raw, 10, strconv.IntSize)
	if err != nil || strconv.FormatUint(id, 10) != raw {
		return 0
	}
	return uint(id)
}

// Refuse aliases, pending edits, drop-ins and units outside trusted system
// directories. A Redis unit must match the generated definition and registry.
func verifiedUnit(ctx context.Context, name string, redisID uint) bool {
	data, err := command(ctx, "/usr/bin/systemctl", "show", "--property=Id,LoadState,FragmentPath,DropInPaths,NeedDaemonReload", "--", name+".service").Output()
	if err != nil {
		return false
	}
	path := verifiedFragment(name, string(data))
	if path == "" {
		return false
	}
	if redisID != 0 {
		r := Redis{ID: redisID}
		return path == "/etc/systemd/system/"+name+".service" && trustedParent(path) == nil && matchesConfig(path, r.unit(), false) && trustedReleaseFile(fmt.Sprintf("%s/%s.conf", recordsDir, name))
	}
	return trustedReleaseFile(path)
}

func verifiedFragment(name, data string) string {
	props := map[string]string{}
	for line := range strings.Lines(string(data)) {
		key, value, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "=")
		props[key] = value
	}
	path := props["FragmentPath"]
	if props["Id"] != name+".service" || props["LoadState"] != "loaded" || props["NeedDaemonReload"] != "no" || props["DropInPaths"] != "" {
		return ""
	}
	if path == "/etc/systemd/system/"+name+".service" || path == "/usr/lib/systemd/system/"+name+".service" {
		return path
	}
	return ""
}
