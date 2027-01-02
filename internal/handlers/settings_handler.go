package handlers

import (
	"context"
	"deploycp/internal/hostops"
	"deploycp/internal/jobs"

	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"deploycp/internal/config"
	"deploycp/internal/feedback"
	"deploycp/internal/middleware"
	"deploycp/internal/models"
	"deploycp/internal/repositories"
	"deploycp/internal/services"
	"deploycp/internal/utils"
)

type settingsEventView struct {
	Stamp    int64
	Time     string
	Username string
	Event    string
	Details  string
}

type settingsUserView struct {
	ID          uint
	Username    string
	Email       string
	Name        string
	Role        string
	IsActive    bool
	IsProtected bool
	FilterActor bool
	PlatformIDs []uint
	PlatformCSV string
}

type settingsPlatformOption struct {
	ID      uint
	Name    string
	Domain  string
	Runtime string
	Kind    string
	Label   string
}

type panelLogView struct {
	Name  string
	Label string
	Path  string
}

type SettingsHandler struct {
	base               *BaseHandler
	service            *services.SettingsService
	svcService         *services.ServiceService
	userService        *services.PanelUserService
	auditRepo          *repositories.AuditLogRepository
	firewalls          *repositories.PanelFirewallRuleRepository
	userPlatformAccess *repositories.UserPlatformAccessRepository
	websiteService     *services.WebsiteService
	appService         *services.AppService
	audit              *services.AuditService
	firewallService    *services.FirewallService
	runtimeService     *services.RuntimeService
	ftpService         *services.FTPService
	updateService      *services.UpdateService
	panelDomainService *services.PanelDomainService
	portInfoService    *services.PortInfoService
}

type runtimeCard struct {
	Kind, Name     string
	Default        services.RuntimeDefaultStatus
	Catalog        services.RuntimeCatalog
	Assigned       map[string]int
	DefaultChoices []string
	Ready          int
	Older          map[string]bool
	CanRestore     bool
	Current        string
}

func NewSettingsHandler(
	cfg *config.Config,
	sessions *middleware.SessionManager,
	service *services.SettingsService,
	svcService *services.ServiceService,
	userService *services.PanelUserService,
	auditRepo *repositories.AuditLogRepository,
	firewalls *repositories.PanelFirewallRuleRepository,
	userPlatformAccess *repositories.UserPlatformAccessRepository,
	websiteService *services.WebsiteService,
	appService *services.AppService,
	audit *services.AuditService,
	firewallService *services.FirewallService,
	runtimeService *services.RuntimeService,
	ftpService *services.FTPService,
	updateService *services.UpdateService,
	panelDomainService *services.PanelDomainService,
	portInfoService *services.PortInfoService,
) *SettingsHandler {
	return &SettingsHandler{
		base:               &BaseHandler{Config: cfg, Sessions: sessions},
		service:            service,
		svcService:         svcService,
		userService:        userService,
		auditRepo:          auditRepo,
		firewalls:          firewalls,
		userPlatformAccess: userPlatformAccess,
		websiteService:     websiteService,
		appService:         appService,
		audit:              audit,
		firewallService:    firewallService,
		runtimeService:     runtimeService,
		ftpService:         ftpService,
		updateService:      updateService,
		panelDomainService: panelDomainService,
		portInfoService:    portInfoService,
	}
}

func (h *SettingsHandler) Index(c *fiber.Ctx) error {
	if c.Query("tab") == "events" && c.Query("download") == "1" {
		return h.downloadActivity(c)
	}
	items, err := h.service.Combined()
	if err != nil {
		h.base.Sessions.Failure(c, err)
	}
	activeTab := strings.TrimSpace(strings.ToLower(c.Query("tab")))
	switch activeTab {
	case "general", "security", "users", "events", "services", "ports", "firewall":
	default:
		activeTab = "general"
	}

	// Navigating to Services loads a fresh page. Avoid systemd and dependency
	// queries on the other tabs, especially on hosts with many Redis instances.
	var svcItems []services.ServiceEntry
	if activeTab == "services" {
		var svcErr error
		svcItems, svcErr = h.svcService.ListSystem(c.Context())
		if svcErr != nil {
			h.base.Sessions.Failure(c, svcErr)
		}
	}
	total := len(svcItems)
	running := 0
	enabled := 0
	for _, item := range svcItems {
		if item.Status.Active {
			running++
		}
		if item.Installed {
			if item.Status.Enabled {
				enabled++
			}
		} else if item.Record.Enabled {
			enabled++
		}
	}

	users, userErr := h.userService.List()
	if userErr != nil {
		h.base.Sessions.Failure(c, userErr)
		users = []models.User{}
	}
	userAccess := h.userPlatformAccessMap(users)
	userRows := make([]settingsUserView, 0, len(users))
	for _, u := range users {
		role := strings.ToLower(strings.TrimSpace(u.Role))
		switch role {
		case "admin", "site_manager", "user":
		default:
			if u.IsAdmin {
				role = "admin"
			} else {
				role = "user"
			}
		}
		ids := userAccess[u.ID]
		if role != "user" {
			ids = nil
		}
		csvParts := make([]string, 0, len(ids))
		for _, id := range ids {
			csvParts = append(csvParts, strconv.FormatUint(uint64(id), 10))
		}
		userRows = append(userRows, settingsUserView{
			ID:          u.ID,
			Username:    u.Username,
			Email:       u.Email,
			Name:        u.Name,
			Role:        role,
			IsActive:    u.IsActive,
			IsProtected: h.isProtectedUsername(u.Username),
			FilterActor: c.Query("actor") == strconv.FormatUint(uint64(u.ID), 10),
			PlatformIDs: ids,
			PlatformCSV: strings.Join(csvParts, ","),
		})
	}

	filter := repositories.AuditFilter{Event: strings.TrimSpace(c.Query("event")), Actor: c.Query("actor")}
	params := url.Values{}
	if filter.Event != "" {
		params.Set("event", filter.Event)
	}
	if filter.Actor != "" {
		params.Set("actor", filter.Actor)
	}
	if start, end, err := logPeriod(time.Now(), "custom", c.Query("date"), c.Query("date")); err == nil {
		filter.Start = time.Unix(start, 0)
		filter.End = time.Unix(end, 0)
		params.Set("date", c.Query("date"))
	}
	suffix := ""
	if len(params) > 0 {
		suffix = "&" + params.Encode()
	}

	eventsPage := parsePositiveInt(c.Query("events_page"), 1)
	const eventsPerPage = 25
	var events []settingsEventView
	var eventsTotal int64
	var eventsErr error
	if activeTab == "events" {
		events, eventsTotal, eventsErr = h.eventsForView(users, eventsPage, eventsPerPage, filter)
	}
	eventsPages := 0
	if eventsTotal > 0 {
		eventsPages = int((eventsTotal + int64(eventsPerPage) - 1) / int64(eventsPerPage))
	}
	if eventsPages == 0 {
		eventsPages = 1
	}
	if activeTab == "events" && eventsPage > eventsPages {
		eventsPage = eventsPages
		events, eventsTotal, eventsErr = h.eventsForView(users, eventsPage, eventsPerPage, filter)
	}
	eventsStart := 0
	eventsEnd := 0
	if eventsTotal > 0 && len(events) > 0 {
		eventsStart = (eventsPage-1)*eventsPerPage + 1
		eventsEnd = eventsStart + len(events) - 1
	}
	firewallBackend := ""
	firewallHostActive := false
	firewallUnavailable := false
	if activeTab == "firewall" && h.firewallService != nil && !h.base.Config.App.Separated {
		backend, active, rules, err := h.firewallService.HostStatus(c.Context())
		if err != nil {
			// A background status lookup must not replace the preceding action's result.
			firewallUnavailable = true
		} else {
			firewallBackend = backend
			firewallHostActive = active
			if active {
				if err := h.syncHostFirewallRules(rules); err != nil {
					h.base.Sessions.Failure(c, err)
				}
			}
		}
	}
	firewallRules, fwErr := h.firewalls.List()
	if fwErr != nil {
		h.base.Sessions.Failure(c, fwErr)
		firewallRules = []models.PanelFirewallRule{}
	}

	var firewallStatus hostops.FirewallStatus
	relayPorts := map[string]bool{}
	var relayRules []fiber.Map
	var relayRulesUnavailable bool
	if activeTab == "firewall" && h.base.Config.App.Separated {
		rows, err := services.DockerRelays(c.Context(), nil)
		relayRulesUnavailable = err != nil
		if err == nil {
			for _, r := range rows {
				if r.Local {
					continue
				}
				relayPorts[strconv.Itoa(r.Port)] = true
				relayRules = append(relayRules, fiber.Map{"Port": r.Port, "URL": utils.PlatformShowURLWithAnchor("website", r.ID, "docker"), "Name": r.Domain, "Target": fmt.Sprintf("%s:%d", r.Service, r.Target), "Status": r.Status, "Sources": strings.Join(r.Sources, ", ")})
			}
		}
	}
	lockedRules := map[uint]bool{}
	if h.base.Config.App.Separated {
		firewallRules = slices.DeleteFunc(firewallRules, services.ImportedFirewallRule)
		firewallBackend = "UFW"
		if activeTab == "firewall" {
			firewallStatus, lockedRules, fwErr = h.firewallService.ReadOnlyRules(c.Context(), firewallRules)
			firewallUnavailable = fwErr != nil
			firewallHostActive = strings.HasPrefix(firewallStatus.Report, "Status: active")
			firewallStatus.Entries = slices.DeleteFunc(firewallStatus.Entries, func(e hostops.FirewallEntry) bool { return e.Relay && relayPorts[e.Port] })
		} else {
			for _, r := range firewallRules {
				lockedRules[r.ID] = true
			}
		}
	}

	// Combined already contains the stored values overlaid on defaults.
	values := make(map[string]string, len(items))
	for _, item := range items {
		values[item.Key] = item.Value
	}
	customDomain := values["panel_custom_domain"]
	proftpdMasqueradeAddress := values["proftpd_masquerade_address"]
	panelTimezone := values["panel_timezone"]
	if panelTimezone == "" {
		panelTimezone = "UTC"
	}
	basicAuthEnabled := settingBool(values["panel_basic_auth_enabled"])
	basicAuthUsername := values["panel_basic_auth_username"]
	panelRobotsBlocked := settingBool(values["panel_robots_block_enabled"])
	panelIPAllowlist := values["panel_ip_allowlist"]
	panelIPDenylist := values["panel_ip_denylist"]
	panelUserAgentDenylist := values["panel_user_agent_denylist"]
	panelRateLimitEnabled := settingBool(values["panel_rate_limit_enabled"])
	panelRateLimitPerMinute := settingInt(values["panel_rate_limit_per_min"], 300)

	updateView := services.UpdateView{}
	if h.updateService != nil {
		updateView = h.updateService.FooterView()
	}
	// Package metadata and interpreter probes are only needed on Services.
	// Do not write a catalog snapshot from a GET racing a background install.
	var runtimeCards []runtimeCard
	if activeTab == "services" {
		runtimeCards = h.runtimeCards()
	}
	platformOptions, optionsErr := h.platformOptions(runtimeCards)
	if optionsErr != nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "Cannot load platform assignments. Refresh settings and try again.")
	}
	portInfo := services.PortInfoView{}
	if activeTab == "ports" && h.portInfoService != nil {
		portInfo = h.portInfoService.View(c.Context(), c.Query("port"))
	}

	activeUsers := 0
	for _, user := range users {
		if user.IsActive {
			activeUsers++
		}
	}
	coverage := "Unavailable"
	if n, err := h.userService.ActiveFactorCount(); err == nil && userErr == nil {
		coverage = fmt.Sprintf("%d of %d active accounts", n, activeUsers)
	}
	factorPolicy, _ := h.service.FactorPolicy()
	databaseAccess, accessErr := h.service.DatabaseAccess()
	var panelAccess panelIPView
	if h.base.Config.App.Separated {
		panelAccess = panelIPSettings(c, &portInfo)
	}
	return h.base.Render(c, "settings_index", fiber.Map{
		"PanelAccess":              panelAccess,
		"FactorCoverage":           coverage,
		"HTTPSRequired":            h.base.Config.Security.RequireHTTPS,
		"ProxyValidation":          h.base.Config.Security.CheckProxy,
		"BackupResult":             backupResult(h.base.Config.Paths.LogRoot),
		"Install":                  h.service.ProfileView(c.Query("profile")),
		"FactorPolicy":             factorPolicy,
		"DBAccess":                 databaseAccess,
		"DBAccessUnavailable":      accessErr != nil,
		"Title":                    "Settings",
		"Items":                    items,
		"SvcItems":                 svcItems,
		"Types":                    h.svcService.Types(),
		"PlatformName":             h.svcService.PlatformName(),
		"TotalCount":               total,
		"RunningCount":             running,
		"StoppedCount":             total - running,
		"EnabledCount":             enabled,
		"DisabledCount":            total - enabled,
		"Users":                    userRows,
		"PlatformOptions":          platformOptions,
		"Events":                   events,
		"EventsUnavailable":        eventsErr != nil,
		"EventFilter":              filter,
		"EventDate":                params.Get("date"),
		"EventSuffix":              suffix,
		"EventsPage":               eventsPage,
		"EventsPages":              eventsPages,
		"EventsTotal":              eventsTotal,
		"EventsStart":              eventsStart,
		"EventsEnd":                eventsEnd,
		"PanelLogs":                h.panelLogsForView(),
		"SSHProtectionAvailable":   h.base.Config.App.Separated,
		"FirewallRules":            firewallRules,
		"FirewallReport":           firewallStatus.Report,
		"HostRules":                firewallStatus.Entries,
		"FirewallSSHPorts":         strings.Join(firewallStatus.SSHPorts, ", "),
		"RelayRules":               relayRules,
		"RelayRulesUnavailable":    relayRulesUnavailable,
		"LockedRules":              lockedRules,
		"FirewallBackend":          firewallBackend,
		"FirewallHostActive":       firewallHostActive,
		"FirewallUnavailable":      firewallUnavailable,
		"CustomDomain":             customDomain,
		"ProftpdMasqueradeAddress": proftpdMasqueradeAddress,
		"PanelTimezone":            panelTimezone,
		"ZoneWarning":              h.service.ZoneWarning(),
		"SupportedTimezones":       h.service.SupportedTimezones(),
		"PanelBasicEnabled":        basicAuthEnabled,
		"PanelBasicUser":           basicAuthUsername,
		"PanelRobotsBlocked":       panelRobotsBlocked,
		"PanelIPAllowlist":         panelIPAllowlist,
		"PanelIPDenylist":          panelIPDenylist,
		"PanelUserAgentDenylist":   panelUserAgentDenylist,
		"PanelRateLimitEnabled":    panelRateLimitEnabled,
		"PanelRateLimitPerMinute":  panelRateLimitPerMinute,
		"RuntimeCards":             runtimeCards,
		"ServiceActions":           h.base.Config.Features.EnableServiceManage,
		"GoVersions":               h.service.SiteRuntimeVersions("go"),
		"NodeVersions":             h.service.SiteRuntimeVersions("node"),
		"PythonVersions":           h.service.SiteRuntimeVersions("python"),
		"PHPVersions":              h.service.PHPFPMVersionChoices(),
		"PortInfo":                 portInfo,
		"ActiveTab":                activeTab,
		"UpdateView":               updateView,
	})
}

func (h *SettingsHandler) runtimeCards() []runtimeCard {
	kinds := []string{"go", "node", "python", "php"}
	if h.runtimeService != nil && !h.base.Config.App.Separated {
		for _, kind := range kinds {
			if kind == "php" && len(h.service.RuntimeVersions(kind)) > 0 {
				continue
			}
			_, _ = h.runtimeService.ImportSystemDefaultRuntime(kind)
		}
		_ = h.service.SyncInstalledRuntimeCatalogs()
	}
	catalogs := h.service.RuntimeCatalogs(kinds...)
	cards := make([]runtimeCard, 0, len(kinds))
	for _, kind := range kinds {
		cards = append(cards, h.runtimeCard(kind, catalogs[kind]))
	}
	return cards
}

// A distribution PHP binary reports a patch (8.5.4), but its registered
// CLI/FPM slot uses a series (8.5). Never synthesize an actionable slot.
func currentRuntime(kind, version string, def services.RuntimeDefaultStatus) bool {
	if version == "" {
		return false
	}
	if def.Managed {
		return version == def.Version
	}
	// A matching system Node or Go release is independent of our copy.
	return kind == "php" && (version == def.Version || strings.HasPrefix(def.Version, version+"."))

}

func (h *SettingsHandler) runtimeCard(kind string, c services.RuntimeCatalog) runtimeCard {
	def := h.runtimeDefaultStatus(kind)
	card := runtimeCard{Kind: kind, Name: map[string]string{"go": "Go", "node": "Node.js", "python": "Python", "php": "PHP"}[kind], Default: def, Catalog: c}
	// Older options are still subject to the worker's verified catalog.
	// Group native and portable builds in the same language series.
	card.Older = map[string]bool{}
	series := map[string]bool{}
	for _, v := range c.Choices {
		parts := strings.Split(v, ".")
		key := parts[0]
		if kind != "node" && len(parts) > 1 {
			key += "." + parts[1]
		}
		if _, seen := series[key]; !seen {
			series[key] = len(series) > 0
		}
		if series[key] {
			card.Older[v] = true
		}
	}
	card.CanRestore = h.base.Config.App.Separated && def.Managed && def.Binary == "/usr/local/bin/"+kind
	for _, v := range c.Entries {
		if v.Verified {
			card.Ready++
		}
		if currentRuntime(kind, v.Version, def) {
			card.Current = v.Version
		} else if kind != "python" && v.Verified && v.Manageable {
			card.DefaultChoices = append(card.DefaultChoices, v.Version)
		}
	}
	return card
}

func (h *SettingsHandler) Update(c *fiber.Ctx) error {
	key := strings.TrimSpace(c.FormValue("key"))
	value := c.FormValue("value")
	if key == "" {
		h.base.Sessions.SetFlash(c, "key is required")
		return c.Redirect("/settings?tab=general")
	}
	if err := h.service.Update(key, value, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/settings?tab=general")
	}
	h.base.Sessions.Success(c, "setting updated")
	return c.Redirect("/settings?tab=general")
}

func (h *SettingsHandler) UpdateGeneral(c *fiber.Ctx) error {
	if submittedField(c, "panel_ip_action") {
		if !h.base.Config.App.Separated {
			return fiber.ErrForbidden
		}
		return h.updatePanelIP(c)
	}
	customDomain := services.NormalizePanelDomain(c.FormValue("panel_custom_domain"))
	proftpdMasqueradeAddress := strings.TrimSpace(c.FormValue("proftpd_masquerade_address"))
	panelTimezone := strings.TrimSpace(c.FormValue("panel_timezone"))
	actor := currentUserID(c)
	ip := c.IP()

	if h.base.Config.App.Separated {
		var domain, address, tz *string
		if submittedField(c, "proftpd_masquerade_address") {
			address = &proftpdMasqueradeAddress
		}
		if submittedField(c, "panel_timezone") {
			tz = &panelTimezone
		}
		if submittedField(c, "panel_custom_domain") {
			if customDomain == "" && strings.TrimSpace(c.FormValue("panel_custom_domain")) != "" {
				h.base.Sessions.SetFlash(c, "invalid hostname")
				return c.Redirect("/settings?tab=general")
			}
			domain = &customDomain
		}
		msg := "general settings updated"
		if tz != nil {
			msg = "Timezone saved. Check the next run of scheduled jobs."
		}
		if err := h.service.ManagedGeneral(c.Context(), domain, address, tz, actor, ip); err != nil {
			h.base.Sessions.Failure(c, err)
		} else if tz != nil && h.service.ZoneWarning() != "" {
			h.base.Sessions.Warning(c, h.service.ZoneWarning())
		} else {
			h.base.Sessions.Success(c, msg)
		}
		return c.Redirect("/settings?tab=general")
	}
	existingCustomDomain, _ := h.service.Get("panel_custom_domain")
	if h.panelDomainService != nil && (customDomain != "" || strings.TrimSpace(existingCustomDomain) != "") {
		if err := h.panelDomainService.Configure(c.Context(), customDomain, actor, ip); err != nil {
			if customDomain == "" {
				h.base.Sessions.Failure(c, err)
			} else {
				h.base.Sessions.SetFlash(c, friendlySSLIssueMessage(customDomain, err))
			}
			return c.Redirect("/settings?tab=general")
		}
	}
	if err := h.service.Update("panel_custom_domain", customDomain, actor, ip); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/settings?tab=general")
	}
	if err := h.service.Update("proftpd_masquerade_address", proftpdMasqueradeAddress, actor, ip); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/settings?tab=general")
	}
	if h.ftpService != nil {
		if err := h.ftpService.ReconcileConfig(c.Context(), actor, ip); err != nil {
			h.base.Sessions.Failure(c, err)
			return c.Redirect("/settings?tab=general")
		}
	}
	if panelTimezone != "" {
		normalizedTZ, err := h.service.NormalizeTimezone(panelTimezone)
		if err != nil {
			h.base.Sessions.Failure(c, err)
			return c.Redirect("/settings?tab=general")
		}
		panelTimezone = normalizedTZ
	}
	if panelTimezone == "" {
		panelTimezone = "UTC"
	}
	if err := h.service.Update("panel_timezone", panelTimezone, actor, ip); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/settings?tab=general")
	}

	h.base.Sessions.Success(c, "general settings updated")
	return c.Redirect("/settings?tab=general")
}

func (h *SettingsHandler) PanelLog(c *fiber.Ctx) error {
	name := strings.TrimSpace(c.Params("name"))
	label, path, ok := h.panelLogTarget(name)
	if !ok {
		return fiber.NewError(404, "panel log not found")
	}
	lines, _ := strconv.Atoi(c.Query("lines", "300"))
	if lines <= 0 || lines > 5000 {
		lines = 300
	}
	if c.Query("download") == "1" {
		return panelLogDownload(c, name, path)
	}
	content, err := tailPanelLog(path, lines)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/settings?tab=events")
	}
	return h.base.Render(c, "services_logs", fiber.Map{
		"Title":      fmt.Sprintf("Panel Log: %s", label),
		"Name":       label,
		"Logs":       strings.TrimSpace(content),
		"Lines":      lines,
		"BackURL":    "/settings?tab=events",
		"EmptyTitle": "No log entries yet",
		"EmptyCopy":  "This file is created automatically after matching panel traffic or errors occur.",
	})
}

func (h *SettingsHandler) UpdateSecurity(c *fiber.Ctx) error {
	basicEnabled := boolFromForm(c, "panel_basic_auth_enabled")
	robotsBlocked := boolFromForm(c, "panel_robots_block_enabled")
	rateLimitEnabled := boolFromForm(c, "panel_rate_limit_enabled")
	username := strings.TrimSpace(c.FormValue("panel_basic_auth_username"))
	password := c.FormValue("panel_basic_auth_password")
	ipAllowlist := strings.TrimSpace(c.FormValue("panel_ip_allowlist"))
	ipDenylist := strings.TrimSpace(c.FormValue("panel_ip_denylist"))
	userAgentDenylist := normalizePanelList(c.FormValue("panel_user_agent_denylist"))
	rateLimitPerMinute := strings.TrimSpace(c.FormValue("panel_rate_limit_per_min"))
	actor := currentUserID(c)
	ip := c.IP()

	if username == "" {
		existing, _ := h.service.Get("panel_basic_auth_username")
		username = strings.TrimSpace(existing)
	}
	if username == "" {
		username = "admin"
	}
	if strings.ContainsAny(username, ":\r\n\x00") {
		h.base.Sessions.SetFlash(c, "Basic Auth usernames cannot contain a colon or line break.")
		return c.Redirect("/settings?tab=security")
	}
	normalizedAllowlist, err := normalizePanelIPList(ipAllowlist)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/settings?tab=security")
	}
	normalizedDenylist, err := normalizePanelIPList(ipDenylist)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/settings?tab=security")
	}
	if normalizedAllowlist != "" && !panelIPMatchesList(ip, normalizedAllowlist) {
		h.base.Sessions.SetFlash(c, "your current IP must be included in the panel allowlist")
		return c.Redirect("/settings?tab=security")
	}
	if normalizedDenylist != "" && panelIPMatchesList(ip, normalizedDenylist) {
		h.base.Sessions.SetFlash(c, "your current IP cannot be included in the panel denylist")
		return c.Redirect("/settings?tab=security")
	}
	if userAgentDenylist != "" && panelUserAgentMatchesList(c.Get("User-Agent"), userAgentDenylist) {
		h.base.Sessions.SetFlash(c, "your current browser user agent cannot be included in the denylist")
		return c.Redirect("/settings?tab=security")
	}
	rateLimit, err := strconv.Atoi(rateLimitPerMinute)
	if err != nil || rateLimit < 1 || rateLimit > 10000 {
		h.base.Sessions.SetFlash(c, "panel rate limit must be between 1 and 10000 requests per minute")
		return c.Redirect("/settings?tab=security")
	}

	values := map[string]string{
		"panel_basic_auth_username":  username,
		"panel_basic_auth_enabled":   boolSetting(basicEnabled),
		"panel_robots_block_enabled": boolSetting(robotsBlocked),
		"panel_ip_allowlist":         normalizedAllowlist,
		"panel_ip_denylist":          normalizedDenylist,
		"panel_user_agent_denylist":  userAgentDenylist,
		"panel_rate_limit_enabled":   boolSetting(rateLimitEnabled),
		"panel_rate_limit_per_min":   strconv.Itoa(rateLimit),
	}
	if password != "" {
		if strings.TrimSpace(password) == "" || strings.ContainsAny(password, "\r\n\x00") {
			h.base.Sessions.SetFlash(c, "Use a Basic Auth password with visible characters and no line breaks.")
			return c.Redirect("/settings?tab=security")
		}
		hash, err := utils.HashPassword(password)
		if err != nil {
			h.base.Sessions.SetFlash(c, "Could not save the Basic Auth password. Use at most 72 bytes.")
			return c.Redirect("/settings?tab=security")
		}
		values["panel_basic_auth_password_hash"] = hash
	}
	if err := h.service.SavePanelPolicy(values, actor, ip); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/settings?tab=security")
	}
	h.base.Sessions.Success(c, "security settings updated")
	return c.Redirect("/settings?tab=security")
}

func (h *SettingsHandler) UsersCreate(c *fiber.Ctx) error {
	_, err := h.userService.Create(services.PanelUserInput{
		Username:    strings.TrimSpace(c.FormValue("username")),
		Email:       strings.TrimSpace(c.FormValue("email")),
		Name:        strings.TrimSpace(c.FormValue("name")),
		Password:    c.FormValue("password"),
		Status:      strings.TrimSpace(c.FormValue("status")),
		Role:        strings.TrimSpace(c.FormValue("role")),
		PlatformIDs: parseUintMultiFormValues(c, "platform_ids"),
	}, currentUserID(c), c.IP())
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/settings?tab=users")
	}
	h.base.Sessions.Success(c, "user created")
	return c.Redirect("/settings?tab=users")
}

func (h *SettingsHandler) UsersUpdate(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		h.base.Sessions.SetFlash(c, "invalid user id")
		return c.Redirect("/settings?tab=users")
	}
	if uid := currentUserID(c); uid != nil && *uid == id {
		role := strings.ToLower(strings.TrimSpace(c.FormValue("role")))
		status := strings.ToLower(strings.TrimSpace(c.FormValue("status")))
		if role != "admin" {
			h.base.Sessions.SetFlash(c, "you cannot remove your own admin role")
			return c.Redirect("/settings?tab=users")
		}
		if status != "active" {
			h.base.Sessions.SetFlash(c, "you cannot deactivate your own account")
			return c.Redirect("/settings?tab=users")
		}
	}
	err = h.userService.Update(id, services.PanelUserInput{
		Username:    strings.TrimSpace(c.FormValue("username")),
		Email:       strings.TrimSpace(c.FormValue("email")),
		Name:        strings.TrimSpace(c.FormValue("name")),
		Password:    c.FormValue("password"),
		Status:      strings.TrimSpace(c.FormValue("status")),
		Role:        strings.TrimSpace(c.FormValue("role")),
		PlatformIDs: parseUintMultiFormValues(c, "platform_ids"),
	}, currentUserID(c), c.IP())
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/settings?tab=users")
	}
	h.base.Sessions.Success(c, "user updated")
	return c.Redirect("/settings?tab=users")
}

func (h *SettingsHandler) UsersDelete(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		h.base.Sessions.SetFlash(c, "invalid user id")
		return c.Redirect("/settings?tab=users")
	}
	if uid := currentUserID(c); uid != nil && *uid == id {
		h.base.Sessions.SetFlash(c, "you cannot delete your own account")
		return c.Redirect("/settings?tab=users")
	}
	target, findErr := h.userService.Find(id)
	if findErr != nil {
		h.base.Sessions.SetFlash(c, "user not found")
		return c.Redirect("/settings?tab=users")
	}
	if h.isProtectedUsername(target.Username) {
		h.base.Sessions.SetFlash(c, "cannot delete the default bootstrap admin user")
		return c.Redirect("/settings?tab=users")
	}
	if err := h.userService.Delete(id, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/settings?tab=users")
	}
	h.base.Sessions.Success(c, "user deleted")
	return c.Redirect("/settings?tab=users")
}

func (h *SettingsHandler) RuntimeVersionAdd(c *fiber.Ctx) error {
	runtime := strings.ToLower(strings.TrimSpace(c.Params("runtime")))
	version := strings.TrimSpace(c.FormValue("version"))

	lock, _ := c.Locals("operation_lock").(*os.File)
	actor := currentUserID(c)
	if prefersJob(c) {
		if actor == nil || len(runtime) > 16 || len(version) > 64 || version == "" {
			return fiber.ErrBadRequest
		}
		kind, ver := strings.Clone(runtime), strings.Clone(version)
		return submitJob(c, "runtime.install", func(ctx context.Context, t backgroundTask) error {
			_, e := h.installVersion(ctx, kind, ver, t.actor, t.ip, t.lock)
			return e
		})
	}
	result, err := jobs.Value(c.Context(), "runtime.install", func(ctx context.Context) (services.RuntimeActionResult, error) {
		return h.installVersion(ctx, runtime, version, actor, c.IP(), lock)
	})
	if err != nil {
		return h.runtimeActionError(c, err, result)
	}
	return h.runtimeActionSuccess(c, fmt.Sprintf("%s %s installed", runtime, version), result)
}

func (h *SettingsHandler) installVersion(ctx context.Context, runtime, version string, actor *uint, ip string, lock *os.File) (services.RuntimeActionResult, error) {
	var result services.RuntimeActionResult
	if h.base.Config.App.Separated && runtime == "php" && !slices.Contains(h.service.AvailableRuntimeVersions(runtime), version) {
		return result, feedback.Field("version", "version is unavailable or already installed. Refresh the repository and select an available version")
	}
	if h.runtimeService != nil {
		jobs.Stage(ctx, "install")
		var err error
		result, err = h.runtimeService.InstallVersion(ctx, runtime, version, actor, ip, lock)
		if err != nil {
			return result, err
		}
	}
	jobs.Stage(ctx, "catalog")
	if err := h.service.AddRuntimeVersion(runtime, version, actor, ip); err != nil {
		if h.runtimeService != nil && h.base.Config.App.Separated {
			if _, ok := feedback.Known(err); !ok {
				return result, feedback.Failure("RUNTIME_CATALOG", "The installer finished but the catalog update failed.", "Check installed versions before retrying.")
			}
		}
		return result, err
	}
	if err := h.service.SyncInstalledRuntimeCatalogs(); err != nil {
		return result, feedback.Failure("RUNTIME_CATALOG", "Installation finished but the catalog could not refresh.", "Check installed versions before retrying.")
	}
	return result, nil
}

func (h *SettingsHandler) RuntimeVersionRemove(c *fiber.Ctx) error {
	runtime := strings.ToLower(strings.TrimSpace(c.Params("runtime")))
	version := strings.TrimSpace(c.FormValue("version"))
	if currentRuntime(runtime, version, h.runtimeDefaultStatus(runtime)) {
		return h.runtimeActionError(c, fmt.Errorf("cannot remove %s while it is the current system default for %s", version, runtime), services.RuntimeActionResult{})
	}
	if h.service.ProtectedRuntimeVersion(runtime, version) && h.service.VerifyInstalledRuntimeVersion(runtime, version) {
		return h.runtimeActionError(c, services.ErrProtectedRuntime, services.RuntimeActionResult{})
	}
	usageCount, usageNames, usageErr := h.runtimeVersionUsage(runtime, version)
	if usageErr != nil {
		return h.runtimeActionError(c, usageErr, services.RuntimeActionResult{})
	}
	if usageCount > 0 {
		msg := fmt.Sprintf("cannot remove %s: in use by %d platform(s)", version, usageCount)
		if len(usageNames) > 0 {
			show := usageNames
			if len(show) > 3 {
				show = show[:3]
			}
			msg = msg + " (" + strings.Join(show, ", ")
			if len(usageNames) > len(show) {
				msg += ", ...)"
			} else {
				msg += ")"
			}
		}
		return h.runtimeActionError(c, feedback.Failure("RESOURCE_IN_USE", msg, "Switch the listed platforms to another version first."), services.RuntimeActionResult{})
	}
	var runtimeResult services.RuntimeActionResult
	if h.runtimeService != nil {
		lock, _ := c.Locals("operation_lock").(*os.File)
		result, err := h.runtimeService.RemoveVersion(c.Context(), runtime, version, currentUserID(c), c.IP(), lock)
		runtimeResult = result
		if err != nil {
			return h.runtimeActionError(c, err, runtimeResult)
		}
	}
	if err := h.service.RemoveRuntimeVersion(runtime, version, currentUserID(c), c.IP()); err != nil {
		if h.runtimeService != nil && h.base.Config.App.Separated {
			if _, ok := feedback.Known(err); !ok {
				err = feedback.Failure("RUNTIME_CATALOG", "The removal command finished but the catalog update failed.", "Check installed versions before retrying.")
			}
		}
		return h.runtimeActionError(c, err, runtimeResult)
	}
	message := fmt.Sprintf("%s %s removed", runtime, version)
	if err := h.service.SyncInstalledRuntimeCatalogs(); err != nil {
		return h.catalogWarning(c, message, runtimeResult)
	}
	return h.runtimeActionSuccess(c, message, runtimeResult)
}

func (h *SettingsHandler) RuntimeVersionDefault(c *fiber.Ctx) error {
	runtime := strings.ToLower(strings.TrimSpace(c.Params("runtime")))
	version := strings.TrimSpace(c.FormValue("version"))
	if runtime == "python" {
		return h.runtimeActionError(c, feedback.Failure("PYTHON_DEFAULT", "Changing the system-wide Python default is disabled.", "Linux services may depend on it. Choose the version on the platform instead."), services.RuntimeActionResult{})
	}
	if version == "" {
		return h.runtimeActionError(c, fmt.Errorf("version is required"), services.RuntimeActionResult{})
	}
	card := h.runtimeCard(runtime, services.RuntimeCatalog{Entries: h.service.RuntimeVersionStates(runtime)})
	ready := (version == "system" && card.CanRestore) || slices.Contains(card.DefaultChoices, version)
	if !ready {
		return h.runtimeActionError(c, feedback.Field("version", "The selected runtime is not ready. Repair or reinstall it first."), services.RuntimeActionResult{})
	}
	if h.runtimeService == nil {
		return h.runtimeActionError(c, fmt.Errorf("runtime service not available"), services.RuntimeActionResult{})
	}
	lock, _ := c.Locals("operation_lock").(*os.File)
	result, err := h.runtimeService.SetSystemDefaultVersion(c.Context(), runtime, version, currentUserID(c), c.IP(), lock)
	if err != nil {
		return h.runtimeActionError(c, err, result)
	}
	return h.runtimeActionSuccess(c, fmt.Sprintf("%s default set to %s", strings.ToUpper(runtime), version), result)
}

func (h *SettingsHandler) RuntimePHPRepositoryRefresh(c *fiber.Ctx) error {
	if h.runtimeService == nil {
		return h.runtimeActionError(c, fmt.Errorf("runtime service not available"), services.RuntimeActionResult{})
	}
	lock, _ := c.Locals("operation_lock").(*os.File)
	result, err := h.runtimeService.RefreshPHPPackageRepository(c.Context(), currentUserID(c), c.IP(), lock)
	if err != nil {
		return h.runtimeActionError(c, err, result)
	}
	if err := h.service.SyncInstalledRuntimeCatalogs(); err != nil {
		return h.catalogWarning(c, "PHP repository refreshed", result)
	}
	return h.runtimeActionSuccess(c, "Runtime catalogs refreshed", result)
}

func (h *SettingsHandler) catalogWarning(c *fiber.Ctx, message string, result services.RuntimeActionResult) error {
	message += ". The installed version list could not refresh. Check Services before retrying."
	h.base.Sessions.Warning(c, message)
	if h.runtimeAsync(c) {
		return c.JSON(fiber.Map{"ok": true, "warning": true, "message": message, "stdout": result.Stdout, "stderr": result.Stderr, "redirect": "/settings?tab=services"})
	}
	return c.Redirect("/settings?tab=services")
}

func (h *SettingsHandler) runtimeActionError(c *fiber.Ctx, err error, result services.RuntimeActionResult) error {
	if h.runtimeAsync(c) {
		response := publicError(c, err)
		response["ok"] = false
		response["redirect"] = "/settings?tab=services"
		// Keep diagnostics in the admin-only details view, separate from the notice.
		response["stdout"], response["stderr"] = result.Stdout, result.Stderr
		return c.Status(400).JSON(response)
	}
	h.base.Sessions.Failure(c, err)
	return c.Redirect("/settings?tab=services")
}

func (h *SettingsHandler) runtimeActionSuccess(c *fiber.Ctx, message string, result services.RuntimeActionResult) error {
	if h.runtimeAsync(c) {
		return c.JSON(fiber.Map{
			"ok":       true,
			"message":  message,
			"stdout":   result.Stdout,
			"stderr":   result.Stderr,
			"redirect": "/settings?tab=services",
		})
	}
	h.base.Sessions.Success(c, message)
	return c.Redirect("/settings?tab=services")
}

func (h *SettingsHandler) runtimeAsync(c *fiber.Ctx) bool {
	return strings.EqualFold(strings.TrimSpace(c.Get("X-DeployCP-Async")), "runtime")
}

func (h *SettingsHandler) runtimeDefaultStatus(runtime string) services.RuntimeDefaultStatus {
	if h.runtimeService == nil {
		return services.RuntimeDefaultStatus{Runtime: runtime}
	}
	return h.runtimeService.SystemDefaultVersion(runtime)
}

func (h *SettingsHandler) SyncSSHProtection(c *fiber.Ctx) error {
	ports, err := h.firewallService.SyncSSHProtection(c.Context(), currentUserID(c), c.IP())
	message := "Fail2ban protects SSH on TCP " + ports
	if err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, message)
	}
	return c.Redirect("/settings?tab=firewall")
}

func (h *SettingsHandler) FirewallCreate(c *fiber.Ctx) error {
	rule, err := h.firewallInputFromForm(c, 0)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/settings?tab=firewall")
	}
	if c.FormValue("adopt") == "yes" {
		if !h.base.Config.App.Separated || h.firewallService == nil || !rule.Enabled || services.ImportedFirewallRule(*rule) {
			err = fmt.Errorf("This rule cannot be adopted")
		} else if err = h.checkFirewallDuplicate(rule); err == nil {
			// Never delete a host rule to roll back a failed import.
			if err = h.firewalls.Create(rule); err == nil {
				if err = h.firewallService.AdoptRule(c.Context(), rule); err != nil {
					if h.firewalls.Delete(rule.ID) != nil {
						err = fmt.Errorf("Adoption failed. Check the unverified saved rule and UFW")
					}
				}
			}
		}
		if err != nil {
			h.base.Sessions.Failure(c, err)
		} else {
			h.audit.Record(currentUserID(c), "firewall_rule.adopt", "firewall_rule", fmt.Sprint(rule.ID), c.IP(), rule)
			h.base.Sessions.Success(c, fmt.Sprintf("Firewall rule adopted for %v/%s", rule.Port, rule.Protocol))
		}
		return c.Redirect("/settings?tab=firewall")
	}
	if err := h.saveFirewallRule(c, nil, rule); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/settings?tab=firewall")
	}
	h.audit.Record(currentUserID(c), "firewall_rule.create", "firewall_rule", fmt.Sprintf("%d", rule.ID), c.IP(), rule)
	h.base.Sessions.Success(c, fmt.Sprintf("Firewall rule added for %v/%s", rule.Port, rule.Protocol))
	return c.Redirect("/settings?tab=firewall")
}

func (h *SettingsHandler) FirewallUpdate(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		h.base.Sessions.SetFlash(c, "invalid firewall rule id")
		return c.Redirect("/settings?tab=firewall")
	}
	existing, err := h.firewalls.Find(id)
	if err != nil {
		h.base.Sessions.SetFlash(c, "firewall rule not found")
		return c.Redirect("/settings?tab=firewall")
	}
	var rule *models.PanelFirewallRule
	if toggle := c.FormValue("toggle"); toggle != "" {
		if toggle != "enable" && toggle != "disable" || (toggle == "enable") == existing.Enabled {
			h.base.Sessions.SetFlash(c, "This rule has changed. Refresh and try again")
			return c.Redirect("/settings?tab=firewall")
		}
		next := *existing
		next.Enabled = toggle == "enable"
		rule = &next
	} else {
		rule, err = h.firewallInputFromForm(c, id)
	}
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/settings?tab=firewall")
	}
	if err := h.saveFirewallRule(c, existing, rule); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/settings?tab=firewall")
	}
	h.audit.Record(currentUserID(c), "firewall_rule.update", "firewall_rule", fmt.Sprintf("%d", rule.ID), c.IP(), rule)
	h.base.Sessions.Success(c, fmt.Sprintf("Firewall rule updated for %v/%s", rule.Port, rule.Protocol))
	return c.Redirect("/settings?tab=firewall")
}

func (h *SettingsHandler) FirewallDelete(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		h.base.Sessions.SetFlash(c, "invalid firewall rule id")
		return c.Redirect("/settings?tab=firewall")
	}
	existing, err := h.firewalls.Find(id)
	if err != nil {
		h.base.Sessions.SetFlash(c, "firewall rule not found")
		return c.Redirect("/settings?tab=firewall")
	}
	if err := h.saveFirewallRule(c, existing, nil); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/settings?tab=firewall")
	}
	h.audit.Record(currentUserID(c), "firewall_rule.delete", "firewall_rule", fmt.Sprintf("%d", id), c.IP(), nil)
	h.base.Sessions.Success(c, fmt.Sprintf("Firewall rule deleted for %v/%s", existing.Port, existing.Protocol))
	return c.Redirect("/settings?tab=firewall")
}

func (h *SettingsHandler) checkFirewallDuplicate(rule *models.PanelFirewallRule) error {
	rules, err := h.firewalls.List()
	if err != nil {
		return fmt.Errorf("Could not check existing firewall rules")
	}
	for _, r := range rules {
		if r.ID != rule.ID && !services.ImportedFirewallRule(r) && r.Port == rule.Port && r.Protocol == rule.Protocol && services.FirewallSource(r.Source) == rule.Source && (r.Action == rule.Action || r.Enabled && rule.Enabled) {
			return fmt.Errorf("A rule already exists for this source, protocol and port. Edit the existing rule")
		}
	}
	return nil
}

// The host operation lock serializes these changes. Keep SQLite writes short
// and reverse a managed host change if saving the matching row fails.
func (h *SettingsHandler) saveFirewallRule(c *fiber.Ctx, before, after *models.PanelFirewallRule) error {
	managed := h.base.Config.App.Separated
	if rev := c.FormValue("revision"); before != nil && rev != "" && rev != strconv.FormatInt(before.UpdatedAt.UnixNano(), 10) {
		return fmt.Errorf("This rule changed. Review the current rule and try again")
	}
	if managed && after != nil {
		if err := h.checkFirewallDuplicate(after); err != nil {
			return err
		}
	}
	if managed && ((before != nil && services.ImportedFirewallRule(*before)) || (after != nil && services.ImportedFirewallRule(*after))) {
		return feedback.Failure("FIREWALL_READ_ONLY", "Imported firewall rules are read-only.", "Review the rule in Firewall before adopting it.")
	}
	actor, ip := currentUserID(c), c.IP()
	apply := func(ctx context.Context, from, to *models.PanelFirewallRule) error {
		if h.firewallService == nil {
			return fmt.Errorf("firewall service unavailable")
		}
		if to == nil {
			return h.firewallService.DeleteRule(ctx, from, actor, ip)
		}
		return h.firewallService.ReplaceRule(ctx, from, to, actor, ip)
	}
	if err := apply(c.Context(), before, after); err != nil {
		return err
	}
	var err error
	switch {
	case before == nil:
		err = h.firewalls.Create(after)
	case after == nil:
		err = h.firewalls.Delete(before.ID)
	default:
		err = h.firewalls.Update(after)
	}
	if err != nil && managed {
		if undo := apply(context.Background(), after, before); undo != nil {
			return feedback.Failure("FIREWALL_RECOVERY", "Could not save or restore the firewall rule.", "Check the active UFW rules and SSH access before retrying.")
		}
	}
	return err
}

func (h *SettingsHandler) firewallInputFromForm(c *fiber.Ctx, id uint) (*models.PanelFirewallRule, error) {
	name := strings.TrimSpace(c.FormValue("name"))
	protocol := strings.ToLower(strings.TrimSpace(c.FormValue("protocol")))
	port := strings.TrimSpace(c.FormValue("port"))
	source := strings.TrimSpace(c.FormValue("source"))
	if h.base.Config.App.Separated {
		source = services.FirewallSource(source)
	}
	action := strings.ToLower(strings.TrimSpace(c.FormValue("action")))
	status := strings.ToLower(strings.TrimSpace(c.FormValue("status")))
	description := strings.TrimSpace(c.FormValue("description"))

	if name == "" {
		return nil, fmt.Errorf("rule name is required")
	}
	if source == "" {
		source = "0.0.0.0/0"
	}
	if port == "" {
		return nil, fmt.Errorf("port is required")
	}
	switch protocol {
	case "tcp", "udp", "icmp", "any":
	default:
		return nil, fmt.Errorf("protocol must be tcp, udp, icmp, or any")
	}
	switch action {
	case "allow", "deny":
	default:
		return nil, fmt.Errorf("action must be allow or deny")
	}
	enabled := true
	switch status {
	case "", "active":
		enabled = true
	case "notactive", "inactive":
		enabled = false
	default:
		return nil, fmt.Errorf("status must be active or notactive")
	}

	return &models.PanelFirewallRule{
		ID:          id,
		Name:        name,
		Protocol:    protocol,
		Port:        port,
		Source:      source,
		Action:      action,
		Description: description,
		Enabled:     enabled,
	}, nil
}

func (h *SettingsHandler) syncHostFirewallRules(hostRules []models.PanelFirewallRule) error {
	if h.firewalls == nil || len(hostRules) == 0 {
		return nil
	}
	existing, err := h.firewalls.List()
	if err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(existing))
	for _, item := range existing {
		seen[firewallRuleSignature(item)] = struct{}{}
	}
	for _, rule := range hostRules {
		sig := firewallRuleSignature(rule)
		if sig == "" {
			continue
		}
		if _, ok := seen[sig]; ok {
			continue
		}
		copy := rule
		copy.Name = normalizedImportedFirewallName(rule)
		if strings.TrimSpace(copy.Description) == "" {
			copy.Description = "Imported from active host firewall state"
		}
		copy.Enabled = true
		if err := h.firewalls.Create(&copy); err != nil {
			return err
		}
		seen[sig] = struct{}{}
	}
	return nil
}

func firewallRuleSignature(rule models.PanelFirewallRule) string {
	return strings.ToLower(strings.Join([]string{
		strings.TrimSpace(rule.Protocol),
		strings.TrimSpace(rule.Port),
		strings.TrimSpace(rule.Source),
		strings.TrimSpace(rule.Action),
	}, "|"))
}

func normalizedImportedFirewallName(rule models.PanelFirewallRule) string {
	name := strings.TrimSpace(rule.Name)
	if name != "" {
		return name
	}
	port := strings.TrimSpace(rule.Port)
	if port == "" {
		port = "any"
	}
	protocol := strings.TrimSpace(rule.Protocol)
	if protocol == "" {
		protocol = "tcp"
	}
	source := strings.TrimSpace(rule.Source)
	if source == "" {
		source = "any"
	}
	return fmt.Sprintf("%s-%s-%s", port, protocol, source)
}

func (h *SettingsHandler) eventsForView(users []models.User, page, perPage int, filter repositories.AuditFilter) ([]settingsEventView, int64, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 25
	}
	items, total, err := h.auditRepo.FilterPage(filter, perPage, (page-1)*perPage)
	if err != nil {
		return nil, total, err
	}
	usernameByID := make(map[uint]string, len(users))
	for _, u := range users {
		label := strings.TrimSpace(u.Username)
		if strings.TrimSpace(u.Name) != "" {
			label = strings.TrimSpace(u.Name) + " (" + label + ")"
		}
		usernameByID[u.ID] = label
	}
	out := make([]settingsEventView, 0, len(items))
	for _, item := range items {
		username := "system"
		if item.ActorUserID != nil {
			if label, ok := usernameByID[*item.ActorUserID]; ok {
				username = label
			} else {
				username = "user#" + strconv.Itoa(int(*item.ActorUserID))
			}
		}
		eventText := strings.TrimSpace(item.Action)
		if eventText == "" {
			eventText = strings.TrimSpace(item.Resource + " " + item.ResourceID)
		}
		out = append(out, settingsEventView{
			Stamp:    item.CreatedAt.Unix(),
			Time:     item.CreatedAt.In(utils.PanelLocation()).Format("2006-01-02 15:04:05"),
			Username: username,
			Event:    eventText,
			Details:  prettyEventDetails(item),
		})
	}
	return out, total, nil
}

func (h *SettingsHandler) userPlatformAccessMap(users []models.User) map[uint][]uint {
	out := make(map[uint][]uint, len(users))
	if h.userPlatformAccess == nil || len(users) == 0 {
		return out
	}
	rows, err := h.userPlatformAccess.List()
	if err != nil {
		return out
	}
	allowedUsers := make(map[uint]struct{}, len(users))
	for _, u := range users {
		allowedUsers[u.ID] = struct{}{}
	}
	for _, row := range rows {
		if _, ok := allowedUsers[row.UserID]; !ok {
			continue
		}
		if row.PlatformID == 0 {
			continue
		}
		out[row.UserID] = append(out[row.UserID], row.PlatformID)
	}
	for uid, ids := range out {
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		out[uid] = ids
	}
	return out
}

func (h *SettingsHandler) platformOptions(cards []runtimeCard) ([]settingsPlatformOption, error) {
	if h.appService == nil {
		return []settingsPlatformOption{}, nil
	}
	sites, err := h.appService.SettingsPlatforms(len(cards) > 0)
	if err != nil {
		return nil, err
	}
	// Count a platform once even if both the SSH shell and runtime use the same
	// version. Runtime removal still performs its own authoritative checks.
	for i, card := range cards {
		counts := make(map[string]int)
		for _, entry := range card.Catalog.Entries {
			counts[entry.Version] = 0
			for _, site := range sites {
				attached := strings.EqualFold(site.AppRuntime, card.Kind) && strings.EqualFold(envVarValue(site.EnvVars, "RUNTIME_VERSION"), entry.Version)
				if attached || siteUsesVersion(site, card.Kind, entry.Version) {
					counts[entry.Version]++
				}
			}
		}
		cards[i].Assigned = counts
	}
	options := make([]settingsPlatformOption, 0, len(sites))
	for _, site := range sites {
		domain := primaryWebsiteDomain(site.Domains)
		kind, runtime := "website", strings.TrimSpace(site.Type)
		if site.AppRuntime != "" {
			kind, runtime = "app", strings.ToLower(strings.TrimSpace(site.AppRuntime))
		}
		if runtime == "" {
			runtime = kind
		}
		label := strings.TrimSpace(site.Name)
		switch {
		case kind == "app" && domain != "":
			label = fmt.Sprintf("%s (%s · %s)", label, domain, runtime)
		case kind == "app":
			label = fmt.Sprintf("%s (%s)", label, runtime)
		case domain != "":
			label = fmt.Sprintf("%s (%s)", label, domain)
		}
		options = append(options, settingsPlatformOption{ID: site.ID, Name: site.Name, Domain: domain, Runtime: runtime, Kind: kind, Label: label})
	}
	sort.Slice(options, func(i, j int) bool { return strings.ToLower(options[i].Label) < strings.ToLower(options[j].Label) })
	return options, nil
}

func (h *SettingsHandler) isProtectedUsername(username string) bool {
	return strings.EqualFold(strings.TrimSpace(username), strings.TrimSpace(h.base.Config.Security.BootstrapAdminUser))
}

func prettyEventDetails(item models.AuditLog) string {
	base := map[string]any{
		"id":          item.ID,
		"action":      item.Action,
		"resource":    item.Resource,
		"resource_id": item.ResourceID,
		"ip":          item.IP,
		"time":        item.CreatedAt.In(utils.PanelLocation()).Format("2006-01-02T15:04:05Z07:00"),
	}
	if item.ActorUserID != nil {
		base["actor_user_id"] = *item.ActorUserID
	}
	payloadRaw := strings.TrimSpace(item.Payload)
	if payloadRaw != "" {
		var payload any
		if err := json.Unmarshal([]byte(payloadRaw), &payload); err == nil {
			base["payload"] = payload
		} else {
			base["payload"] = payloadRaw
		}
	}
	b, err := json.MarshalIndent(base, "", "  ")
	if err != nil {
		return item.Payload
	}
	return string(b)
}

func parsePositiveInt(raw string, fallback int) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func (h *SettingsHandler) panelLogsForView() []panelLogView {
	out := make([]panelLogView, 0, 4)
	for _, item := range []struct {
		name  string
		label string
	}{
		{"app-access", "App Access"},
		{"app-error", "App Errors"},
		{"nginx-access", "Nginx Access"},
		{"nginx-error", "Nginx Errors"},
	} {
		_, path, ok := h.panelLogTarget(item.name)
		if !ok {
			continue
		}
		out = append(out, panelLogView{Name: item.name, Label: item.label, Path: path})
	}
	return out
}

func (h *SettingsHandler) panelLogTarget(name string) (string, string, bool) {
	root := strings.TrimSpace(h.base.Config.Paths.LogRoot)
	if h.base.Config.App.Separated && strings.HasPrefix(name, "app-") {
		root = filepath.Join(h.base.Config.Paths.LogRoot, "controller")
	}
	if root == "" {
		root = filepath.Join(h.base.Config.Paths.StorageRoot, "logs")
	}
	logDir := filepath.Join(root, "panel")
	switch strings.TrimSpace(strings.ToLower(name)) {
	case "app-access":
		return "App Access", filepath.Join(logDir, "app-access.log"), true
	case "app-error":
		return "App Errors", filepath.Join(logDir, "app-error.log"), true
	case "nginx-access", "nginx-error":
		if h.base.Config.App.Separated {
			return "", "", false
		}
		if name == "nginx-error" {
			return "Nginx Errors", filepath.Join(logDir, "nginx-error.log"), true
		}
		return "Nginx Access", filepath.Join(logDir, "nginx-access.log"), true
	default:
		return "", "", false
	}
}

func tailPanelLog(path string, lines int) (string, error) {
	return utils.TailLog(path, lines)
}

func settingBool(value string) bool {
	value = strings.TrimSpace(value)
	return strings.EqualFold(value, "true") || value == "1" || strings.EqualFold(value, "on")
}

func settingInt(value string, fallback int) int {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return fallback
	}
	return n
}

func boolSetting(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

func normalizePanelList(value string) string {
	parts := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r' || r == '\t'
	})
	out := make([]string, 0, len(parts))
	seen := map[string]struct{}{}
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key := strings.ToLower(part)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, part)
	}
	return strings.Join(out, "\n")
}

func normalizePanelIPList(value string) (string, error) {
	normalized := normalizePanelList(value)
	if normalized == "" {
		return "", nil
	}
	for _, item := range strings.Split(normalized, "\n") {
		if net.ParseIP(item) != nil {
			continue
		}
		if _, _, err := net.ParseCIDR(item); err == nil {
			continue
		}
		return "", fmt.Errorf("invalid panel IP or CIDR: %s", item)
	}
	return normalized, nil
}

func panelIPMatchesList(ip, list string) bool {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil {
		return false
	}
	for _, item := range strings.Split(list, "\n") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if candidate := net.ParseIP(item); candidate != nil {
			if candidate.Equal(parsed) {
				return true
			}
			continue
		}
		_, network, err := net.ParseCIDR(item)
		if err == nil && network.Contains(parsed) {
			return true
		}
	}
	return false
}

func panelUserAgentMatchesList(userAgent, list string) bool {
	userAgent = strings.ToLower(strings.TrimSpace(userAgent))
	if userAgent == "" {
		return false
	}
	for _, item := range strings.Split(list, "\n") {
		item = strings.ToLower(strings.TrimSpace(item))
		if item != "" && strings.Contains(userAgent, item) {
			return true
		}
	}
	return false
}

func parseUintMultiFormValues(c *fiber.Ctx, key string) []uint {
	values := c.Request().PostArgs().PeekMulti(key)
	out := make([]uint, 0, len(values))
	seen := make(map[uint]struct{}, len(values))
	for _, raw := range values {
		n, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
		if err != nil || n == 0 {
			continue
		}
		id := uint(n)
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func (h *SettingsHandler) runtimeVersionUsage(runtime, version string) (int, []string, error) {
	rt := strings.ToLower(strings.TrimSpace(runtime))
	ver := strings.TrimSpace(version)
	if rt == "" || ver == "" {
		return 0, nil, nil
	}

	usage := make(map[string]struct{})

	if h.runtimeService != nil {
		current := h.runtimeDefaultStatus(rt)
		if currentRuntime(rt, ver, current) {
			usage["system default"] = struct{}{}
		}
	}

	if h.appService != nil {
		apps, err := h.appService.List()
		if err != nil {
			return 0, nil, err
		}
		for _, app := range apps {
			if !strings.EqualFold(strings.TrimSpace(app.Runtime), rt) {
				continue
			}
			rv := strings.TrimSpace(envVarValue(app.EnvVars, "RUNTIME_VERSION"))
			if !strings.EqualFold(rv, ver) {
				continue
			}
			name := strings.TrimSpace(app.Name)
			if name == "" {
				name = fmt.Sprintf("platform#%d", app.ID)
			}
			usage[name] = struct{}{}
		}
	}

	if h.websiteService != nil {
		websites, err := h.websiteService.List()
		if err != nil {
			return 0, nil, err
		}
		for _, site := range websites {
			if !siteUsesVersion(site, rt, ver) {
				continue
			}
			name := strings.TrimSpace(site.Name)
			if name == "" {
				name = fmt.Sprintf("platform#%d", site.ID)
			}
			usage[name] = struct{}{}
		}
	}
	if rt == "php" && h.websiteService != nil {
		items, err := h.websiteService.ManagedPHPShellFallbackUsage(ver)
		if err != nil {
			return 0, nil, err
		}
		for _, name := range items {
			usage[name] = struct{}{}
		}
	}

	names := make([]string, 0, len(usage))
	for name := range usage {
		names = append(names, name)
	}
	sort.Strings(names)
	return len(names), names, nil
}

// A site keeps its shell selection before attaching a service and after
// detachment. The root worker still checks the registry independently.
func siteUsesVersion(site models.Website, runtime, version string) bool {
	if runtime == "php" && strings.EqualFold(strings.TrimSpace(site.Type), "php") &&
		phpFPMUsageVersion(site.PHPVersion) == phpFPMUsageVersion(version) {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(site.ShellRuntime), runtime) &&
		strings.EqualFold(strings.TrimSpace(site.ShellRuntimeVersion), version)
}

func phpFPMUsageVersion(version string) string {
	parts := strings.Split(strings.TrimSpace(version), ".")
	if len(parts) >= 2 {
		return parts[0] + "." + parts[1]
	}
	return strings.TrimSpace(version)
}

func (h *SettingsHandler) ExpandProfile(c *fiber.Ctx) error {
	lock, _ := c.Locals("operation_lock").(*os.File)
	err := h.service.ExpandProfile(c.Context(), c.FormValue("profile"), c.FormValue("components"), currentUserID(c), c.IP(), lock)
	msg := "Adding services. Refresh to check progress."
	if err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, msg)
	}
	return c.Redirect("/settings?tab=services#installation")
}

func backupResult(logRoot string) string {
	path := filepath.Join(logRoot, "system", "backup.status")
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "No run recorded"
	}
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > 100 {
		return "Status unavailable"
	}
	data, err := os.ReadFile(path)
	parts := strings.Fields(string(data))
	if err != nil || len(parts) != 3 {
		return "Status unavailable"
	}
	unix, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return "Status unavailable"
	}
	timestamp := time.Unix(unix, 0).UTC()
	age := time.Since(timestamp)
	label := map[string]string{"failed": "Failed", "running": "Started", "complete": "Local copy saved"}[parts[0]]
	if label == "" {
		return "Status unavailable"
	}
	if parts[0] == "complete" && parts[2] == "true" {
		label = "Local and encrypted copies saved"
	}
	if age > 36*time.Hour {
		label += " (over 36 hours ago)"
	}
	return label + " · " + timestamp.In(utils.PanelLocation()).Format("02 Jan 15:04 MST")
}
