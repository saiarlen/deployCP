package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"deploycp/internal/hostops"
	"deploycp/internal/repositories"
	"deploycp/internal/utils"
	"gorm.io/gorm"
)

// Build the complete plan as the controller. SQLite supplies references and
// settings only. Every resource still needs its own validated host operation.
func RepairInstalled(ctx context.Context, repos *repositories.Repositories, secret string, out io.Writer) error {
	plan, err := installedRepairs(repos, secret)
	if err != nil {
		return err
	}
	for i, job := range plan {
		if _, err = hostops.Call(ctx, job.request, nil); err != nil {
			return fmt.Errorf("repair stopped at %s after %d successful checks or repairs: %w", job.label, i, err)
		}
		fmt.Fprintln(out, "Checked or repaired", job.label)
	}
	fmt.Fprintf(out, "Finished %d managed operations\n", len(plan))
	return nil
}

type installedRepair struct {
	label   string
	request hostops.Request
}

func installedRepairs(repos *repositories.Repositories, secret string) ([]installedRepair, error) {
	var plan []installedRepair
	sites, err := repos.Websites.List()
	if err != nil {
		return nil, err
	}
	refs := map[uint]hostops.SiteRef{}
	for i := range sites {
		site := &sites[i]
		ref, err := managedRef(site)
		if err != nil {
			return nil, fmt.Errorf("platform %d: %w", site.ID, err)
		}
		refs[site.ID] = ref
		plan = append(plan, installedRepair{fmt.Sprintf("platform %d", site.ID), hostops.Request{Operation: "site-repair", Repair: &ref}})
		jobs, err := repos.CronJobs.ListByWebsite(site.ID)
		if err != nil {
			return nil, err
		}
		for _, job := range jobs {
			spec := hostops.CronJob{Site: site.ID, ID: job.ID, User: site.SiteUser.Username, Home: ref.Home(), Schedule: strings.TrimSpace(job.Schedule), Command: strings.TrimSpace(job.Command)}
			plan = append(plan, installedRepair{fmt.Sprintf("cron job %d", job.ID), hostops.Request{Operation: "cron-repair", Cron: &spec}})
		}
		v, err := repos.Varnish.FindByWebsite(site.ID)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		if v != nil {
			if v.Server != "127.0.0.1:6081" {
				return nil, fmt.Errorf("platform %d has an unmanaged cache", site.ID)
			}
			plan = append(plan, installedRepair{fmt.Sprintf("platform %d cache", site.ID), hostops.Request{Operation: "site-cache", Cache: managedCacheChange(ref, v)}})
		}
	}
	accounts, err := repos.FTPUsers.List()
	if err != nil {
		return nil, err
	}
	for _, item := range accounts {
		if !item.IsActive {
			continue
		}
		ref, ok := refs[item.WebsiteID]
		pass, err := utils.DecryptString(secret, item.PasswordEnc)
		if !ok || item.HomeDir != ref.Home()+"/htdocs" || err != nil || pass == "" {
			return nil, fmt.Errorf("invalid virtual FTP account %d", item.ID)
		}
		login := hostops.FTP{SiteRef: ref, User: item.Username, Password: pass}
		plan = append(plan, installedRepair{fmt.Sprintf("virtual FTP account %d", item.ID), hostops.Request{Operation: "ftp-repair", FTP: &login}})
	}
	caches, err := repos.Redis.List()
	if err != nil {
		return nil, err
	}
	for _, item := range caches {
		if !isManagedLocalHost(item.Host) {
			continue
		}
		pass, err := utils.DecryptString(secret, item.PasswordEnc)
		if err != nil || pass == "" || item.Port < 6380 {
			return nil, fmt.Errorf("invalid managed Redis account %d", item.ID)
		}
		instance := hostops.Redis{ID: item.ID, Port: item.Port, DB: item.DB, Password: pass}
		plan = append(plan, installedRepair{fmt.Sprintf("Redis instance %d", item.ID), hostops.Request{Operation: "redis-repair", Redis: &instance}})
	}
	rules, err := repos.Firewalls.List()
	if err != nil {
		return nil, err
	}
	for _, item := range rules {
		if !item.Enabled {
			continue
		}
		rule := hostops.FirewallRule{Action: item.Action, Protocol: item.Protocol, Port: item.Port, Source: item.Source}
		plan = append(plan, installedRepair{fmt.Sprintf("firewall rule %d", item.ID), hostops.Request{Operation: "ufw-repair", Firewall: &rule}})
	}
	for _, job := range plan {
		if err := job.request.Check(); err != nil {
			return nil, fmt.Errorf("invalid repair request for %s: %w", job.label, err)
		}
	}
	return plan, nil
}
