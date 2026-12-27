package hostops

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// UpgradeStatusPages updates managed vhosts, cron wrappers and PHP pools under
// the operations lock. Only replace verified, byte-identical legacy files.
func UpgradeStatusPages(ctx context.Context) (steps []string, err error) {
	if _, err := os.Lstat(recordsDir); os.IsNotExist(err) {
		return nil, nil
	}
	err = withRegistry(func() (err error) {
		records, err := filepath.Glob(recordsDir + "/dcp-*.json")
		if err != nil {
			return err
		}
		var changed, pools []siteRecord
		units := make(map[string]siteRecord)
		defer func() {
			if err == nil || len(pools) == 0 {
				return
			}
			for _, s := range pools {
				_ = replaceFile(s.poolFile(), s.poolConfig(false), 0644)
			}
			rollback(func(c context.Context) {
				for _, s := range units {
					_ = s.applyPoolDefaults(c)
				}
			})
		}()
		var undoCron []func()
		defer func() {
			if err != nil {
				for _, undo := range undoCron {
					undo()
				}
			}
		}()
		defer func() {
			if len(changed) == 0 || err == nil {
				return
			}
			for _, s := range changed {
				_ = replaceFile(s.config(), s.nginxConfig(false), 0644)
			}
			rollback(func(c context.Context) { _ = reloadWeb(c) })
		}()
		for _, path := range records {
			if !trustedReleaseFile(path) {
				return denied
			}
			var ref SiteRef
			data, readErr := os.ReadFile(path)
			if readErr != nil || json.Unmarshal(data, &ref) != nil || !ref.valid() || ref.record() != path {
				return denied
			}
			s, checkErr := ref.ownedRecord()
			if checkErr != nil {
				steps = append(steps, fmt.Sprintf("WARNING: %s unchanged, check managed site ownership", ref.name()))
				continue
			}
			current := s.nginx()
			upToDate := matchesConfig(ref.config(), current, false)
			if !upToDate && !matchesConfig(ref.config(), s.nginxConfig(false), false) {
				steps = append(steps, fmt.Sprintf("WARNING: %s unchanged, check managed Nginx configuration", ref.name()))
				continue
			}
			// Only a byte-identical, previously untuned pool is eligible.
			if s.Kind == "php" && s.Settings == nil && s.PHPOverrides == (PHPOverrides{}) && !s.ownsPool() {
				if !phpVersion.MatchString(s.PHP) || !siteUserName.MatchString(s.User) || trustedParent(s.poolFile()) != nil || !matchesConfig(s.poolFile(), s.poolConfig(false), false) {
					steps = append(steps, fmt.Sprintf("WARNING: %s unchanged, check PHP-FPM pool", ref.name()))
				} else {
					if err = replaceFile(s.poolFile(), s.poolText(), 0644); err != nil {
						return err
					}
					pools = append(pools, s)
					units[s.poolService()] = s
				}
			}
			undo, e := s.syncCron(s, true)
			if e != nil {
				steps = append(steps, fmt.Sprintf("WARNING: %s unchanged cron scripts, check managed runtime and permissions", ref.name()))
			} else {
				undoCron = append(undoCron, undo)
			}
			if upToDate {
				continue
			}
			if err = replaceFile(ref.config(), current, 0644); err != nil {
				return err
			}
			changed = append(changed, s)
		}
		for unit, s := range units {
			if err = s.applyPoolDefaults(ctx); err != nil {
				return fmt.Errorf("update %s pool defaults: %w", unit, err)
			}
		}
		if len(pools) > 0 {
			steps = append(steps, fmt.Sprintf("updated defaults for %d managed PHP pools", len(pools)))
		}
		if len(changed) > 0 {
			err = reloadWeb(ctx)
			if err == nil {
				steps = append(steps, fmt.Sprintf("updated status pages for %d managed sites", len(changed)))
			}
		}
		return err
	})
	return steps, err
}

// Validate once per PHP service. A stopped service reads the new pool on start.
func (s siteRecord) applyPoolDefaults(ctx context.Context) error {
	if err := s.checkPool(ctx); err != nil {
		return err
	}
	state, err := command(ctx, "/usr/bin/systemctl", "show", "--property=ActiveState", "--value", s.poolService()+".service").Output()
	if err != nil {
		return err
	}
	switch strings.TrimSpace(string(state)) {
	case "active":
		return system(ctx, "reload", s.poolService())
	case "inactive", "failed":
		return nil
	default:
		return denied
	}
}
