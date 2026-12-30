package hostops

import (
	"context"
	"strings"

	"deploycp/internal/utils"
)

func validTimezone(zone string) bool { return utils.ValidZone(zone) }
func hostTimezone() string           { return utils.HostZone() }

// Keep a durable retry flag across the localtime change and cron restart.
// Cron reads the host timezone independently of the controller process.
func syncTimezone(ctx context.Context, zone string) response {
	if !validTimezone(zone) {
		return response{Failed: true}
	}
	var warnings []string
	err := withRegistry(func() error {
		const pending = recordsDir + "/timezone-cron-pending"
		previous := hostTimezone()
		retry := !missing(pending)
		if previous != zone {
			if replaceFile(pending, zone, 0600) != nil {
				return denied
			}
			// Verify the effective result even if the command timed out after applying it.
			_ = command(ctx, "/usr/bin/timedatectl", "set-timezone", zone).Run()
			if current := hostTimezone(); current != zone {
				if current == previous && !retry {
					_ = removeKnown(pending)
				}
				return denied
			}
			retry = true
		}
		unit := "cron.service"
		if rpmHost() {
			unit = "crond.service"
		}
		// An unchanged timezone does not imply a working scheduler.
		if (retry && system(ctx, "restart", unit) != nil) || system(ctx, "is-active", "--quiet", unit) != nil || (retry && removeKnown(pending) != nil) {
			warnings = append(warnings, "cron")
		}
		if !syncPHPZone(ctx, zone) {
			warnings = append(warnings, "PHP-FPM")
		}
		if !syncMySQLZone(ctx, zone) {
			warnings = append(warnings, "MariaDB/MySQL")
		}
		if !syncPostgresZone(ctx, zone) {
			warnings = append(warnings, "PostgreSQL")
		}
		return nil
	})
	return response{Failed: err != nil, Output: strings.Join(warnings, ", ")}
}

// Only touch verified managed pools. Preserve explicit PHP directives and
// reload each affected FPM version once. Keep the old pool on a failed reload.
func syncPHPZone(ctx context.Context, zone string) bool {
	groups := map[string][]siteRecord{}
	ok := true
	if !recordsAllow(func(s siteRecord) bool {
		if s.Kind != "php" || s.PHPOverrides.Timezone != "" || s.DefaultTimezone == zone {
			return true
		}
		current, e := s.SiteRef.ownedRecord()
		if e != nil || current.encode() != s.encode() || !s.ownsPool() {
			ok = false
			return true
		}
		groups[s.poolService()] = append(groups[s.poolService()], s)
		return true
	}) {
		return false
	}
	for _, sites := range groups {
		changed := 0
		for _, s := range sites {
			next := s
			next.DefaultTimezone = zone
			if replaceFile(s.poolFile(), next.poolText(), 0644) != nil {
				break
			}
			changed++
			if replaceFile(s.record(), next.encode(), 0600) != nil {
				changed--
				_ = replaceFile(s.poolFile(), s.poolText(), 0644)
				break
			}
		}
		if changed == len(sites) && sites[0].reloadPool(ctx) == nil {
			continue
		}
		ok = false
		for _, s := range sites[:changed] {
			_ = replaceFile(s.poolFile(), s.poolText(), 0644)
			_ = replaceFile(s.record(), s.encode(), 0600)
		}
		if changed > 0 {
			rollback(func(c context.Context) { _ = sites[0].reloadPool(c) })
		}
	}
	return ok
}
