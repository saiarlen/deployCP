package services

import (
	"context"
	"fmt"
	"strings"

	"deploycp/internal/config"
	"deploycp/internal/hostops"
	"deploycp/internal/models"
	"deploycp/internal/platform"
	"deploycp/internal/repositories"
	"deploycp/internal/system"
)

type HostLifecycleResult struct {
	Steps []string
}

type HostLifecycleService struct {
	repairGroups bool
	cfg          *config.Config
	repos        *repositories.Repositories
	platform     platform.Adapter
	websites     *WebsiteService
	apps         *AppService
	siteUsers    *SiteUserService
	database     *DatabaseService
	firewall     *FirewallService
	ftp          *FTPService
	ssl          *SSLService
}

// NewHostTools prepares the SSH bridge and the fresh host defaults without
// providing the privileged process any access to application repositories.
func NewHostTools(cfg *config.Config, adapter platform.Adapter, runner *system.Runner, fresh bool) *HostLifecycleService {
	s := &HostLifecycleService{
		cfg: cfg, platform: adapter, repairGroups: !fresh,
		websites: &WebsiteService{cfg: cfg, adapter: adapter},
	}
	if fresh {
		s.ftp = &FTPService{cfg: cfg, runner: runner}
	}
	return s
}

func NewHostLifecycleService(
	cfg *config.Config,
	repos *repositories.Repositories,
	platform platform.Adapter,
	websites *WebsiteService,
	apps *AppService,
	siteUsers *SiteUserService,
	database *DatabaseService,
	firewall *FirewallService,
	ftp *FTPService,
	ssl *SSLService,
) *HostLifecycleService {
	return &HostLifecycleService{
		cfg:       cfg,
		repos:     repos,
		platform:  platform,
		websites:  websites,
		apps:      apps,
		siteUsers: siteUsers,
		database:  database,
		firewall:  firewall,
		ftp:       ftp,
		ssl:       ssl,
	}
}

func (s *HostLifecycleService) Bootstrap(ctx context.Context, actor *uint, ip string) (*HostLifecycleResult, error) {
	result := &HostLifecycleResult{}
	add := func(msg string) { result.Steps = append(result.Steps, msg) }

	if s.repos != nil {
		add("database migrations and bootstrap admin were applied during startup")
	}
	if s.platform != nil && strings.TrimSpace(s.cfg.Paths.RestrictedShellPath) != "" {
		if err := s.platform.Users().EnsureRestrictedShell(ctx, s.cfg.Paths.RestrictedShellPath); err != nil {
			return result, err
		}
		add("restricted shell prepared")
	}
	if s.repairGroups {
		if err := hostops.RepairTransferGroups(ctx); err != nil {
			return result, err
		}
		add("registered SSH transfer groups checked")
	}
	if s.siteUsers != nil {
		if err := s.siteUsers.ReconcileSystemAccess(ctx); err != nil {
			return result, err
		}
		add("site SSH users reconciled")
	}
	if s.ftp != nil {
		if err := s.ftp.ReconcileConfig(ctx, actor, ip); err != nil {
			return result, err
		}
		add("ftp server config reconciled")
	}
	if s.websites != nil && s.platform != nil && s.cfg.Features.EnableNginxManage {
		if err := s.websites.EnsureNginxUnknownHostReject(ctx); err != nil {
			return result, err
		}
		add("nginx default site disabled and unknown hosts set to reject")
	}
	return result, nil
}

// PrepareUpdate runs before the updated controller starts, with rollback available.
func (s *HostLifecycleService) PrepareUpdate(ctx context.Context) (*HostLifecycleResult, error) {
	result := &HostLifecycleResult{}
	if s.platform != nil && strings.TrimSpace(s.cfg.Paths.RestrictedShellPath) != "" {
		if err := s.platform.Users().EnsureRestrictedShell(ctx, s.cfg.Paths.RestrictedShellPath); err != nil {
			return result, err
		}
		result.Steps = append(result.Steps, "restricted SSH bridge refreshed")
	}
	if s.cfg.App.Separated {
		steps, err := hostops.UpgradeStatusPages(ctx)
		if err != nil {
			return result, fmt.Errorf("upgrade managed site configuration: %w", err)
		}
		result.Steps = append(result.Steps, steps...)
	}
	return result, nil
}

func (s *HostLifecycleService) TeardownManaged(ctx context.Context, actor *uint, ip string) (*HostLifecycleResult, error) {
	result := &HostLifecycleResult{}
	add := func(msg string) { result.Steps = append(result.Steps, msg) }

	if s.cfg.App.Separated {
		if s.repos == nil {
			return result, fmt.Errorf("controller repositories required for teardown")
		}
		if err := s.checkRetirement(ctx); err != nil {
			return result, err
		}
	}
	if s.repos != nil && s.firewall != nil {
		rules, err := s.repos.Firewalls.List()
		if err != nil {
			return result, err
		}
		for i := range rules {
			if rules[i].Enabled && !ImportedFirewallRule(rules[i]) {
				if err := s.firewall.DeleteRule(ctx, &rules[i], actor, ip); err != nil {
					return result, err
				}
			}
			if err := s.repos.Firewalls.Delete(rules[i].ID); err != nil {
				return result, err
			}
		}
		add(fmt.Sprintf("removed %d firewall records", len(rules)))
	}

	if s.websites != nil {
		items, err := s.websites.List()
		if err != nil {
			return result, err
		}
		for i := range items {
			if err := s.websites.Delete(ctx, items[i].ID, actor, ip); err != nil {
				return result, err
			}
		}
		add(fmt.Sprintf("deleted %d managed websites/platforms", len(items)))
	}

	if !s.cfg.App.Separated && s.apps != nil {
		items, err := s.apps.List()
		if err != nil {
			return result, err
		}
		for i := range items {
			if err := s.apps.Delete(ctx, items[i].ID, actor, ip); err != nil {
				return result, err
			}
		}
		add(fmt.Sprintf("deleted %d remaining applications", len(items)))
	}

	if !s.cfg.App.Separated && s.siteUsers != nil {
		items, err := s.siteUsers.List()
		if err != nil {
			return result, err
		}
		for i := range items {
			if err := s.siteUsers.Delete(ctx, items[i].ID, actor, ip); err != nil {
				return result, err
			}
		}
		add(fmt.Sprintf("deleted %d remaining site users", len(items)))
	}

	if s.database != nil && s.repos != nil {
		dbItems, err := s.repos.Databases.List()
		if err != nil {
			return result, err
		}
		for i := range dbItems {
			if err := s.database.DeleteDatabaseRecord(&dbItems[i], actor, ip); err != nil {
				return result, err
			}
		}
		add(fmt.Sprintf("deleted %d remaining managed database connections", len(dbItems)))

		redisItems, err := s.repos.Redis.List()
		if err != nil {
			return result, err
		}
		for i := range redisItems {
			if err := s.database.DeleteRedisRecord(&redisItems[i], actor, ip); err != nil {
				return result, err
			}
		}
		add(fmt.Sprintf("deleted %d remaining managed redis connections", len(redisItems)))
	}

	if s.cfg.App.Separated {
		// Site retirement already handled the linked runtime and managed
		// certificate records. Never pass leftover paths to legacy cleanup.
		return result, nil
	}
	if s.ssl != nil {
		items, err := s.ssl.List()
		if err != nil {
			return result, err
		}
		for i := range items {
			if err := s.ssl.Delete(items[i].ID, actor, ip); err != nil {
				return result, err
			}
		}
		add(fmt.Sprintf("deleted %d remaining ssl certificates", len(items)))
	}

	if s.repos != nil && s.platform != nil {
		services, err := s.repos.Services.List()
		if err != nil {
			return result, err
		}
		removed := 0
		for i := range services {
			if !isDeployCPManagedService(services[i]) {
				continue
			}
			_ = s.platform.Services().Stop(ctx, services[i].Name)
			_ = s.platform.Services().Disable(ctx, services[i].Name)
			if err := removeServiceUnitFile(s.cfg, s.platform.Name(), services[i].Name, services[i].UnitPath); err != nil {
				return result, err
			}
			if err := s.repos.Services.Delete(services[i].ID); err != nil {
				return result, err
			}
			removed++
		}
		add(fmt.Sprintf("removed %d managed service unit records", removed))
	}

	return result, nil
}

func isDeployCPManagedService(item models.ManagedService) bool {
	name := strings.ToLower(strings.TrimSpace(item.Name))
	return strings.HasPrefix(name, "deploycp-app-") || strings.HasPrefix(name, "deploycp-redis-")
}

// Check all sites before the first removal. Each deletion repeats its own
// checks under the registry lock. This is not a cross-resource transaction.
func (s *HostLifecycleService) checkRetirement(ctx context.Context) error {
	sites, err := s.repos.Websites.List()
	if err != nil {
		return err
	}
	for i := range sites {
		site := &sites[i]
		ref, err := managedRef(site)
		if err != nil {
			return err
		}
		if err = s.repos.Websites.CheckRetirement(site); err != nil {
			return err
		}
		owner := site.SiteUser
		req := hostops.Request{Operation: "site-delete-check", Retire: &hostops.Retire{SiteRef: ref, User: owner.Username, UID: *owner.UID, GID: *owner.GID}}
		if _, err = hostops.Call(ctx, req, nil); err != nil {
			return fmt.Errorf("platform %d cannot be retired, check ownership, configuration and linked resources: %w", site.ID, err)
		}
	}
	users, err := s.repos.SiteUsers.List()
	if err != nil {
		return err
	}
	if len(users) != len(sites) {
		return fmt.Errorf("review unattached site accounts before teardown")
	}
	return nil
}
