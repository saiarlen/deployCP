package services

import (
	"context"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"deploycp/internal/containers"
	"deploycp/internal/models"
	"deploycp/internal/repositories"
	"deploycp/internal/utils"
	"deploycp/internal/validators"
)

type PlatformDomain struct {
	Name    string `json:"name"`
	URL     string `json:"url,omitempty"`
	Primary bool   `json:"primary"`
}

type DashboardPlatform struct {
	Domains          []PlatformDomain     `json:"domains,omitempty"`
	Proxy            bool                 `json:"proxy,omitempty"`
	RuntimeSetup     bool                 `json:"runtime_setup,omitempty"`
	Created          int64                `json:"created,omitempty"`
	ExpiryDays       int                  `json:"expiry_days,omitempty"`
	ID               uint                 `json:"id"`
	Name             string               `json:"name"`
	Link             string               `json:"link"`
	Kind             string               `json:"kind"`
	Version          string               `json:"version,omitempty"`
	Enabled          bool                 `json:"enabled"`
	Health           string               `json:"health"`
	Checked          int64                `json:"checked,omitempty"`
	SSL              string               `json:"ssl"`
	Docker           *models.DockerMetric `json:"docker,omitempty"`
	DockerHistorical bool                 `json:"docker_historical,omitempty"`
}

// Reuse recorded checks. A dashboard read must never initiate probes of
// customer sites. Missing or stale samples are not evidence of availability.
func (s *DashboardService) Platforms(ids []uint, showDocker bool) ([]DashboardPlatform, error) {
	return platformRows(s.repos, ids, showDocker, false)
}

// DockerApps uses the same scoped snapshots as the dashboard. No engine calls on page load.
func (s *PlatformOpsService) DockerApps(ids []uint) ([]DashboardPlatform, error) {
	rows, err := platformRows(s.repos, ids, true, true)
	if err != nil {
		return nil, err
	}
	apps := make([]DashboardPlatform, 0)
	for _, row := range rows {
		if row.Kind == "docker" {
			apps = append(apps, row)
		}
	}
	return apps, nil
}

func (s *PlatformOpsService) PlatformIndex(ids []uint) ([]DashboardPlatform, error) {
	return platformRows(s.repos, ids, false, true)
}

// Search and recent jobs share the same scoped platform identities.
func (s *PlatformOpsService) Directory(ids []uint) ([]DashboardPlatform, error) {
	sites, err := s.repos.Websites.DashboardSites(ids)
	if err != nil {
		return nil, err
	}
	rows := make([]DashboardPlatform, 0, len(sites))
	for _, site := range sites {
		rows = append(rows, platformIdentity(site))
	}
	return rows, nil
}

func platformIdentity(site models.Website) DashboardPlatform {
	row := DashboardPlatform{ID: site.ID, Name: site.Name, Link: utils.PlatformShowURL("website", site.ID), Kind: site.Type, Enabled: site.Enabled}
	for _, d := range site.Domains {
		name := strings.TrimSpace(d.Domain)
		if validators.ValidateDomains([]string{name}) == nil {
			row.Domains = append(row.Domains, PlatformDomain{Name: name, Primary: d.Primary})
		}
	}
	sort.SliceStable(row.Domains, func(i, j int) bool { return row.Domains[i].Primary && !row.Domains[j].Primary })
	if site.AppRuntime != "" {
		row.Kind = site.AppRuntime
	} else if site.Type == "static" && site.UsesRuntimeProxy() {
		// Provisioning reserves the selected runtime before attaching a service.
		row.Kind = site.ShellRuntime
	}
	return row
}

func platformRows(repos *repositories.Repositories, ids []uint, showDocker, details bool) ([]DashboardPlatform, error) {
	sites, err := repos.Websites.DashboardSites(ids)
	if err != nil {
		return nil, err
	}
	rows := make([]DashboardPlatform, 0, len(sites))
	if len(sites) == 0 {
		return rows, nil
	}
	now := time.Now()
	checks, checkErr := repos.HealthChecks.RecentChecks(ids, now.Add(-15*time.Minute), now)
	bySite := map[uint]models.PlatformHealthCheck{}
	if checkErr == nil {
		for _, c := range checks {
			bySite[c.WebsiteID] = c
		}
	}
	freshSince := now.Add(-3 * time.Minute)
	since := freshSince
	if showDocker {
		since = now.Add(-24 * time.Hour)
	}
	containersBySite := map[uint]models.DockerMetric{}
	for _, site := range sites {
		if site.Type != "docker" {
			continue
		}
		if docker, err := repos.Websites.LatestDocker(ids, since, now); err == nil {
			for _, m := range docker {
				containersBySite[m.WebsiteID] = m
			}
		}
		break
	}
	certs, certErr := repos.SSL.PlatformCertificates(ids)
	// Index once rather than scanning every certificate for every platform.
	certsByDomain := map[string][]models.SSLCertificate{}
	for _, cert := range certs {
		domain := strings.ToLower(strings.TrimSpace(cert.Domain))
		certsByDomain[domain] = append(certsByDomain[domain], cert)
	}
	for _, site := range sites {
		row := platformIdentity(site)
		row.Health = "unverified"
		if row.Kind == "php" {
			row.Version = site.PHPVersion
		} else if row.Kind == site.ShellRuntime {
			row.Version = strings.TrimPrefix(site.ShellRuntimeVersion, site.ShellRuntime)
		}
		var matches []models.SSLCertificate
		for _, d := range site.Domains {
			matches = append(matches, certsByDomain[strings.ToLower(strings.TrimSpace(d.Domain))]...)
		}
		active := activeWebsiteCertificates(&site, matches)
		row.SSL, _ = certificateHealth(active, certErr, now)
		for _, cert := range active {
			if cert.NotBefore != nil && cert.NotBefore.After(now) && row.SSL != "expired" {
				row.SSL = "not_yet_valid"
			}
		}
		if row.SSL == "valid" && len(active) < len(site.Domains) {
			row.SSL = "partial"
		}
		if details {
			row.Created = site.CreatedAt.UnixMilli()
			row.Proxy = site.Type == "proxy" || site.AppRuntime != ""
			row.RuntimeSetup = site.UsesRuntimeProxy()
			for i, d := range row.Domains {
				name := d.Name
				scheme := "http"
				if cert := active[strings.ToLower(name)]; cert != nil {
					scheme = "https"
					if row.SSL == "expiring" && cert.NotAfter != nil {
						days := int(math.Ceil(cert.NotAfter.Sub(now).Hours() / 24))
						if row.ExpiryDays == 0 || days < row.ExpiryDays {
							row.ExpiryDays = days
						}
					}
				}
				// A lookup failure is not evidence that plain HTTP is appropriate.
				if certErr == nil {
					row.Domains[i].URL = scheme + "://" + name + "/"
				}
			}
		}
		var checked time.Time
		if site.Type == "static" && site.UsesRuntimeProxy() && site.AppRuntime == "" {
			// A successful HTTP response may be the default setup page.
			row.Health = "setup"
		} else if c, ok := bySite[site.ID]; ok && !c.CheckedAt.Before(site.UpdatedAt) {
			checked = c.CheckedAt
			row.Checked = c.CheckedAt.Unix()
			switch {
			case c.ServiceStatus == "stopped":
				row.Health = "stopped"
			case c.Status == "critical":
				row.Health = "critical"
			case c.Status == "warning":
				row.Health = "degraded"
			case c.Status == "ok" && c.HTTPStatusCode >= 200 && c.HTTPStatusCode < 300:
				row.Health = "healthy"
			case c.ServiceStatus == "running":
				row.Health = "running"
			}
		}
		if site.Type == "docker" {
			m, ok := containersBySite[site.ID]
			if !ok || m.At.Before(site.UpdatedAt) || m.At.After(now) {
				m = models.DockerMetric{}
			}
			if showDocker {
				row.Docker = &m
				row.DockerHistorical = !m.At.IsZero() && m.At.Before(freshSince)
			}
			// A running container does not prove that its website responds.
			// Keep recent site failures visible until a new site check clears them.
			// The Docker workspace shows site and engine observations separately.
			if !(showDocker && details) && !m.At.Before(freshSince) && !m.At.Before(checked) && row.Health != "critical" {
				status := strings.ToLower(m.Status)
				switch status {
				case "running", "healthy":
					if row.Health == "unverified" {
						row.Health, row.Checked = "running", m.At.Unix()
					}
				case "stopped", "unhealthy", "degraded", "starting", "interrupted":
					row.Health, row.Checked = status, m.At.Unix()
				default:
					if row.Health == "running" || row.Health == "healthy" {
						row.Health, row.Checked = "unverified", m.At.Unix()
					}
				}
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

type DashboardUnit struct {
	Name  string `json:"name"`
	State string `json:"state"`
}
type DashboardHealth struct {
	InventoryCount *int            `json:"inventory_count,omitempty"`
	Checked        int64           `json:"checked"`
	Services       []DashboardUnit `json:"services"`
	Firewall       string          `json:"firewall"`
	Docker         string          `json:"docker,omitempty"`
	Backup         string          `json:"backup"`
	BackupSite     uint            `json:"backup_site,omitempty"`
	BackupAt       int64           `json:"backup_at,omitempty"`
}

// Health runs outside the page render and sample stream. Multiple admin
// tabs share a bounded check. No host command output is sent to browsers.
func (s *DashboardService) Health(ctx context.Context) DashboardHealth {
	s.healthMu.Lock()
	defer s.healthMu.Unlock()
	if time.Since(time.Unix(s.health.Checked, 0)) < time.Minute {
		return s.health
	}
	h := DashboardHealth{Firewall: "unknown", Backup: "unknown"}
	if b, err := s.repos.Backups.LatestStatus(); err == nil {
		h.Backup = "none"
		if b.WebsiteID != 0 {
			h.Backup = b.Status
			h.BackupSite = b.WebsiteID
			h.BackupAt = b.CreatedAt.Unix()
		}
	}
	if s.services.cfg.Features.PlatformMode != "dryrun" {
		ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		if entries, err := s.services.systemInventory(ctx, true, false); err == nil {
			count := len(entries)
			h.InventoryCount = &count
			h.Services = []DashboardUnit{}
			for _, e := range entries {
				if !e.Installed && e.Problem == "" {
					continue
				}
				state := "unknown"
				if e.Problem == "" {
					switch {
					case e.Status.Active:
						state = "running"
					case e.Status.ActiveState == "failed":
						state = "failed"
					case e.Status.ActiveState == "inactive" || e.State == "stopped" || e.State == "dead":
						state = "stopped"
					}
				}
				h.Services = append(h.Services, DashboardUnit{e.Record.Name, state})
			}
			sort.SliceStable(h.Services, func(i, j int) bool {
				a, b := h.Services[i], h.Services[j]
				if (a.State == "running") != (b.State == "running") {
					return b.State == "running"
				}
				return a.Name < b.Name
			})
		}
		if backend, on, _, err := s.Firewall.HostStatus(ctx); err == nil && backend != "" {
			h.Firewall = "disabled"
			if on {
				h.Firewall = "enabled"
			}
		}
		if s.services.cfg.App.Separated && s.WebsiteService != nil && dockerEngineInstalled() {
			h.Docker = "unknown"
			if result, err := s.WebsiteService.Docker(ctx, nil, containers.Request{Action: "engine"}, nil, ""); err == nil && result.Status == "Ready" {
				h.Docker = "ready"
			}
		}
	}
	h.Checked = time.Now().Unix()
	s.health = h
	return h
}

func dockerEngineInstalled() bool {
	_, err := os.Stat("/etc/systemd/system/deploycp-container@.socket")
	return err == nil
}
