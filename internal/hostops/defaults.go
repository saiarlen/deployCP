package hostops

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

func (p Package) marker() string {
	if _, official := p.official(); (official && p.Kind != "php") || rpmHost() {
		return p.v2Marker()
	}
	return p.legacyMarker()
}

func (p Package) v2Marker() string { return "deploycp-managed-v2 " + p.Kind + " " + p.Version + "\n" }

func (p Package) ownsSlot(dir string) bool {
	file := dir + "/.deploycp-origin"
	return matchesConfig(file, p.legacyMarker(), false) || matchesConfig(file, p.v2Marker(), false)
}

func (p Package) legacyMarker() string {
	return "deploycp-managed-debian-v1 " + p.Kind + " " + p.Version + "\n"
}

func (p Package) selectDefault(ctx context.Context) error {
	return withRegistry(func() error {
		name := p.Kind
		if name != "node" && name != "go" && name != "php" {
			return denied
		}
		link := "/usr/local/bin/" + name
		record := recordsDir + "/default-" + name
		if trustedParent(link) != nil {
			return denied
		}
		previous, err := os.Readlink(link)
		if os.IsNotExist(err) {
			if _, err = os.Lstat(record); !os.IsNotExist(err) || p.Version == "" {
				return denied
			}
		} else if err != nil || !matchesConfig(record, previous+"\n", false) {
			return denied
		}
		// Only remove a link previously published by this worker. Never replace a
		// distribution command, alternatives configuration or operator-owned link.
		if p.Version == "" {
			if err = os.Remove(link); err != nil {
				return err
			}
			if err = os.Remove(record); err != nil {
				_ = os.Symlink(previous, link)
			}
			return err
		}
		plan, err := p.plan()
		if err != nil {
			return err
		}
		slot := runtimeRoot + "/" + name + "/" + p.Version
		entry := slot + "/bin/" + name
		if trustedParent(entry) != nil || !p.ownsSlot(slot) {
			return denied
		}
		actual, err := filepath.EvalSymlinks(entry)
		if err != nil || !trustedReleaseFile(actual) {
			return denied
		}
		if name == "php" {
			if PrivatePHP(p.Version) {
				plan.binary = slot + "/bin/php"
			} else if rpmHost() {
				plan.binary = "/usr/bin/php"
			}
			if actual != plan.binary {
				return denied
			}
		} else if !strings.HasPrefix(actual, slot+"/") {
			return denied
		}
		if p.verifyAsNobody(ctx, entry, plan.check) != nil {
			return denied
		}
		if previous == entry {
			return nil
		}
		if previous == "" {
			if err = publish(record, entry+"\n", 0600, 0); err != nil {
				return err
			}
			if err = os.Symlink(entry, link); err != nil {
				_ = os.Remove(record)
			}
			return err
		}
		stage, err := os.MkdirTemp(filepath.Dir(link), ".deploycp-default-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(stage)
		if err = os.Symlink(entry, stage+"/next"); err != nil {
			return err
		}
		if err = replaceFile(record, entry+"\n", 0600); err != nil {
			return err
		}
		if err = os.Rename(stage+"/next", link); err != nil {
			_ = replaceFile(record, previous+"\n", 0600)
		}
		return err
	})
}
