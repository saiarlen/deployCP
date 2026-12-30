package utils

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Accept IANA names only. "Local" is process dependent and must not be
// persisted or passed to privileged programs, SQL or pool configuration.
var zoneName = regexp.MustCompile(`^(UTC|[A-Za-z_]+(/[A-Za-z0-9_+-]+)+)$`)

func ValidZone(name string) bool {
	if len(name) > 100 || !zoneName.MatchString(name) || strings.HasPrefix(name, "posix/") || strings.HasPrefix(name, "right/") {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}

// Read the current link, independent of TZ and Go's cached time.Local.
func HostZone() string {
	return hostZone("/etc/localtime", "/etc/timezone", "/usr/share/zoneinfo")
}

func hostZone(local, hint, root string) string {
	if target, err := os.Readlink(local); err == nil {
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(local), target)
		}
		name, ok := strings.CutPrefix(filepath.Clean(target), root+"/")
		if ok && ValidZone(name) {
			if st, err := os.Stat(target); err == nil && st.Mode().IsRegular() {
				return name
			}
		}
		return ""
	}
	// A legacy /etc/timezone may be stale. Only use it when it agrees
	// with the active copied zone file. Never guess a region by offset.
	info, err := os.Lstat(local)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return ""
	}
	data, err := os.ReadFile(local)
	if err != nil || !bytes.HasPrefix(data, []byte("TZif")) {
		return ""
	}
	b, _ := os.ReadFile(hint)
	for _, name := range []string{strings.TrimSpace(string(b)), "UTC"} {
		if ValidZone(name) {
			source, err := os.ReadFile(filepath.Join(root, name))
			if err == nil && bytes.Equal(source, data) {
				return name
			}
		}
	}
	return ""
}
