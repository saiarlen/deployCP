package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"

	"deploycp/internal/config"
	"deploycp/internal/feedback"
	"deploycp/internal/middleware"
	"deploycp/internal/models"
	"deploycp/internal/repositories"
	"deploycp/internal/services"
	"deploycp/internal/utils"
	"deploycp/internal/validators"
)

type AppHandler struct {
	base            *BaseHandler
	service         *services.AppService
	websiteService  *services.WebsiteService
	settings        *services.SettingsService
	siteUserService *services.SiteUserService
	siteUsers       *repositories.SiteUserRepository
	databaseService *services.DatabaseService
	sslService      *services.SSLService
	databases       *repositories.DatabaseConnectionRepository
	ftpUsers        *repositories.FTPUserRepository
	ftpService      *services.FTPService
	ops             *services.PlatformOpsService
}

func NewAppHandler(
	cfg *config.Config,
	sessions *middleware.SessionManager,
	service *services.AppService,
	websiteService *services.WebsiteService,
	settings *services.SettingsService,
	siteUserService *services.SiteUserService,
	siteUsers *repositories.SiteUserRepository,
	databaseService *services.DatabaseService,
	sslService *services.SSLService,
	databases *repositories.DatabaseConnectionRepository,
	ftpUsers *repositories.FTPUserRepository,
	ftpService *services.FTPService,
	ops *services.PlatformOpsService,
) *AppHandler {
	return &AppHandler{
		base:            &BaseHandler{Config: cfg, Sessions: sessions},
		service:         service,
		websiteService:  websiteService,
		settings:        settings,
		siteUserService: siteUserService,
		siteUsers:       siteUsers,
		databaseService: databaseService,
		sslService:      sslService,
		databases:       databases,
		ftpUsers:        ftpUsers,
		ftpService:      ftpService,
		ops:             ops,
	}
}

func (h *AppHandler) DockerWorkspace(c *fiber.Ctx) error {
	ids, err := platformScope(c)
	if err != nil {
		return err
	}
	c.Set("Cache-Control", "private, no-store")
	rows, err := h.ops.DockerApps(ids)
	if err != nil {
		return fiber.ErrServiceUnavailable
	}
	if c.Query("view") == "apps" {
		return c.JSON(rows)
	}
	data, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	return h.base.Render(c, "docker_index", fiber.Map{
		"Title": "Docker", "Items": rows, "DockerJSON": string(data), "Managed": h.base.Config.App.Separated,
	})
}

func (h *AppHandler) SitesApps(c *fiber.Ctx) error {
	ids, err := platformScope(c)
	if err != nil {
		return err
	}
	rows, err := h.ops.PlatformIndex(ids)
	if err != nil {
		return fiber.ErrServiceUnavailable
	}
	data, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	c.Set("Cache-Control", "private, no-store")
	return h.base.Render(c, "platforms_index", fiber.Map{"Title": "Platforms", "Items": rows, "PlatformJSON": string(data), "CanCreate": authUserRole(c) != "user"})
}

func (h *AppHandler) Directory(c *fiber.Ctx) error {
	ids, err := platformScope(c)
	if err != nil {
		return err
	}
	rows, err := h.ops.Directory(ids)
	if err != nil {
		return fiber.ErrServiceUnavailable
	}
	items := make([]fiber.Map, 0, len(rows))
	for _, r := range rows {
		items = append(items, fiber.Map{"id": r.ID, "name": r.Name, "kind": r.Kind, "enabled": r.Enabled, "link": r.Link, "domains": r.Domains})
	}
	c.Set("Cache-Control", "private, no-store")
	return c.JSON(items)
}

func (h *AppHandler) SitesAppsNew(c *fiber.Ctx) error {
	if c.Query("busy") == "1" {
		h.base.Sessions.SetFlash(c, "Another operation is running. Wait for it to finish, then deploy again.")
	}
	type runtimeChoice struct {
		Kind, Label string
		Versions    []string
	}
	choices := []runtimeChoice{
		{"static", "Static", nil},
		{"php", "PHP", h.settings.PHPFPMVersionChoices()},
		{"go", "Go", h.runtimeVersions("go")},
		{"python", "Python", h.runtimeVersions("python")},
		{"node", "Node.js", h.runtimeVersions("node")},
		{"binary", "Binary", nil},
	}
	docker := h.base.Config.App.Separated && authUserRole(c) == "admin"
	if docker {
		choices = append(choices, runtimeChoice{"docker", "Docker", nil})
	}
	return h.base.Render(c, "platforms_new", fiber.Map{
		"Title":           "Create platform",
		"DefaultSiteRoot": strings.TrimSuffix(h.base.Config.Paths.DefaultSiteRoot, "/"),
		"ManagedRoot":     h.base.Config.App.Separated,
		"IsDryRun":        h.base.Config.Features.PlatformMode == "dryrun",
		"DockerAvailable": docker,
		"Runtimes":        choices,
	})
}

func (h *AppHandler) SitesAppsCreate(c *fiber.Ctx) error {
	inline := c.Get("X-DeployCP-Async") == "platform"
	fail := func(err error) error {
		n := feedback.Public(err)
		if n.Code == "CHECK_INPUT" || n.Code == "ALREADY_EXISTS" || n.Code == "RESOURCE_IN_USE" {
			var field string
			switch title := strings.ToLower(n.Title); {
			case strings.Contains(title, "username"):
				field = "site_username"
			case strings.Contains(title, "password"):
				field = "site_password"
			case strings.Contains(title, "domain"):
				field = "application_domain"
			case strings.Contains(title, "root path"):
				field = "root_path"
			}
			if field != "" && len(n.Fields) == 0 {
				n.Fields = map[string]string{field: n.Title}
			}
		}
		err = n
		if inline {
			return c.Status(fiber.StatusBadRequest).JSON(publicError(c, err))
		}
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/platforms/new")
	}
	if h.platformPlan(c).Kind == "docker" && (!h.base.Config.App.Separated || authUserRole(c) != "admin") {
		return fiber.ErrForbidden
	}
	if h.base.Config.App.Separated && prefersJob(c) {
		return h.provisionJob(c)
	}
	in, err := h.platformInput(h.platformPlan(c))
	if err != nil {
		return fail(err)
	}
	username, password := strings.TrimSpace(c.FormValue("site_username")), c.FormValue("site_password")
	actor, ip := currentUserID(c), c.IP()
	var site *models.Website
	var generated string
	if h.base.Config.App.Separated {
		site, generated, err = h.websiteService.Provision(c.Context(), in, username, password, actor, ip)
	} else {
		if username != "" {
			home := platformHomeFromRoot(in.RootPath)
			user, secret, e := h.siteUserService.Create(c.Context(), services.SiteUserInput{
				Username: username, HomeDirectory: home, AllowedRoot: home, Password: password, SSHEnabled: true,
			}, actor, ip)
			if e != nil {
				return fail(e)
			}
			in.SiteUserID = &user.ID
			if strings.TrimSpace(password) == "" {
				generated = secret
			}
		}
		site, err = h.websiteService.Create(c.Context(), in, actor, ip)
		if err != nil && in.SiteUserID != nil {
			if cleanup := h.siteUserService.Delete(c.Context(), *in.SiteUserID, actor, ip); cleanup != nil {
				return fail(accountCleanupFailure())
			}
		}
	}
	if err != nil {
		return fail(err)
	}
	next := "Upload your site in File Manager."
	switch {
	case in.Type == "docker":
		next = "Open Docker to deploy your code or image."
	case in.ShellRuntime != "":
		next = "Upload your app, then open Runtime to configure the service."
	case in.WordPress:
		next = "Upload WordPress in File Manager. Permalinks are enabled."
	}
	h.base.Sessions.Credential(c, "Platform created. "+next, generated)
	if inline {
		return c.JSON(fiber.Map{"redirect": platformURL("website", site.ID)})
	}
	return c.Redirect(platformURL("website", site.ID))
}

func (h *AppHandler) Create(c *fiber.Ctx) error {
	payload, err := h.payload(c)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/platforms/new")
	}
	item, err := h.service.Create(c.Context(), payload, currentUserID(c), c.IP())
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect("/platforms/new")
	}
	h.base.Sessions.Success(c, "Platform created")
	if err := h.createDatabaseFromScopedForm(c, item.Name, item.ID); err != nil {
		h.base.Sessions.Warning(c, "Platform created, but database setup failed. Open Databases to check the connection before retrying.")
	}
	return c.Redirect(platformURL("app", item.ID))
}

func (h *AppHandler) Show(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	return h.ShowByID(c, id)
}

func (h *AppHandler) ShowByID(c *fiber.Ctx, id uint) error {
	status, err := h.service.Status(c.Context(), id)
	if err != nil {
		return fiber.NewError(404, "application not found")
	}
	if status.App != nil && status.App.WebsiteID != nil {
		if _, err := h.websiteService.Find(*status.App.WebsiteID); err == nil {
			return c.Redirect(platformURL("website", *status.App.WebsiteID))
		}
	}
	dbItems, dbErr := h.databases.List()
	sslItems, sslErr := h.sslService.List()
	scopedDB := appDBItems(status.App.ID, status.App.Name, dbItems)
	redisItems, redisErr := h.databaseService.ListRedis()
	scopedRedis := appRedisItems(status.App.ID, status.App.Name, redisItems)

	var accountsErr error
	var ftpUsers []models.FTPUser
	var sshUsers []models.SiteUser
	primarySSHUserID := uint(0)
	defaultHomeDir := ""
	var aliases []models.WebsiteDomain
	primaryDomain := ""
	domainScheme := "http"
	if status.App.WebsiteID != nil {
		ws, loadErr := h.websiteService.Find(*status.App.WebsiteID)
		accountsErr = loadErr
		if ws != nil {
			ftpUsers, accountsErr = h.ftpUsers.ListByWebsite(ws.ID)
			defaultHomeDir = ws.RootPath
			aliases = ws.Domains
			primaryDomain = primaryWebsiteDomain(ws.Domains)
			domainScheme = domainSchemeFor(primaryDomain, sslItems)
			if ws.SiteUser != nil {
				sshUsers = append(sshUsers, *ws.SiteUser)
				primarySSHUserID = ws.SiteUser.ID
			}
			additionalSSH, sshErr := h.siteUsers.ListByWebsite(ws.ID)
			if sshErr != nil {
				accountsErr = sshErr
			}
			for _, u := range additionalSSH {
				if u.ID != primarySSHUserID {
					sshUsers = append(sshUsers, u)
				}
			}
		}
	}
	if defaultHomeDir == "" && status.App.WorkingDirectory != "" {
		defaultHomeDir = platformHomeFromRoot(status.App.WorkingDirectory)
	}
	serverAddress := displayServerAddress(h.base.Config, c.Hostname())
	opsView := services.PlatformOpsView{}
	if h.ops != nil {
		opsView = h.ops.View(c.Context(), id)
	}

	return h.base.Render(c, "platforms_show", fiber.Map{
		"Title":        status.App.Name,
		"PlatformKind": "app",
		"Unavailable":  map[string]bool{"databases": dbErr != nil || redisErr != nil, "ssl": sslErr != nil, "ssh": accountsErr != nil, "runtime": false, "operations": opsView.Unavailable}, "LoadReference": middleware.Reference(c),
		"Status":           status,
		"AppWorkingDir":    platformHomeFromRoot(status.App.WorkingDirectory),
		"RuntimeHealth":    h.service.RuntimeInspection(status.App),
		"RuntimeVersion":   envVarValue(status.App.EnvVars, "RUNTIME_VERSION"),
		"GoVersions":       h.runtimeVersions("go"),
		"NodeVersions":     h.runtimeVersions("node"),
		"PythonVersions":   h.runtimeVersions("python"),
		"PHPVersions":      h.runtimeVersions("php"),
		"PrimaryDomain":    primaryDomain,
		"DomainScheme":     domainScheme,
		"ServerAddress":    serverAddress,
		"MariaDBItems":     filterAppDBByEngine(scopedDB, "mariadb"),
		"PostgresItems":    filterAppDBByEngine(scopedDB, "postgres"),
		"RedisItems":       scopedRedis,
		"localDatabase":    services.LocalDatabaseHost,
		"DBTools":          databaseToolVisibility(c, h.settings),
		"AdminerURL":       h.databaseService.AdminerURL(),
		"SSHUsers":         sshUsers,
		"SSHCommands":      accountSSHCommands(c.Context(), h.base.Config.App.Separated, serverAddress, sshUsers),
		"PrimarySSHUserID": primarySSHUserID,
		"FTPUsers":         ftpUsers,
		"DefaultHomeDir":   defaultHomeDir,
		"Ops":              opsView,
		"AliasDomains":     aliases, "AliasBase": fmt.Sprintf("/apps/%d/manage/domain", id),
		"RuntimeStopped": h.base.Config.App.Separated && !status.Service.Active,
		"ManagedRestore": h.base.Config.App.Separated,
		"OpsActionBase":  platformURL("app", id) + "/manage/ops",
		"IsAdmin":        authUserRole(c) == "admin",
	})
}

func submittedField(c *fiber.Ctx, key string) bool {
	if c.Request().PostArgs().Has(key) {
		return true
	}
	if form, e := c.MultipartForm(); e == nil {
		_, ok := form.Value[key]
		return ok
	}
	return false
}

func (h *AppHandler) Update(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if h.base.Config.App.Separated && c.FormValue("launch_edit") == "1" {
		err = h.service.UpdateLaunch(c.Context(), id, strings.TrimSpace(c.FormValue("work_subdir")), strings.TrimSpace(c.FormValue("entry")), strings.TrimSpace(c.FormValue("start_args")), c.FormValue("set_vars"), c.FormValue("remove_vars"), currentUserID(c), c.IP())
		msg := "Startup settings updated"
		if err != nil {
			h.base.Sessions.Failure(c, err)
		} else {
			h.base.Sessions.Success(c, msg)
		}
		return c.Redirect(platformURLWithTab("website", id, "runtime"))
	}
	payload, err := h.payload(c)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURL("app", id))
	}
	if h.base.Config.App.Separated {
		// Partial form posts must not clear saved settings. An explicitly
		// empty field still permits an intentional reset.
		payload.KeepStartArgs = !submittedField(c, "start_args")
		payload.KeepHealthPath = !submittedField(c, "health_path")
		if !submittedField(c, "env_vars") {
			payload.Env = nil
		}
	}
	if err := h.service.Update(c.Context(), id, payload, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURL("app", id))
	}
	h.base.Sessions.Success(c, "Platform updated")
	return c.Redirect(platformURL("app", id))
}

func (h *AppHandler) Delete(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	app, findErr := h.service.Find(id)
	if h.base.Config.App.Separated {
		if findErr != nil || app == nil || app.WebsiteID == nil || *app.WebsiteID != id {
			return fiber.NewError(404, "linked application not found")
		}
		return h.base.deleteManaged(c, id, h.websiteService, h.ops)
	}
	if findErr == nil && app != nil && app.WebsiteID != nil {
		if err := h.websiteService.Delete(c.Context(), *app.WebsiteID, currentUserID(c), c.IP()); err != nil {
			if fallbackErr := h.service.Delete(c.Context(), id, currentUserID(c), c.IP()); fallbackErr != nil {
				h.base.Sessions.Failure(c, err)
			}
		}
		return c.Redirect("/platforms")
	}
	if err := h.service.Delete(c.Context(), id, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	}
	return c.Redirect("/platforms")
}

func (h *AppHandler) Action(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	action := c.Params("action")
	if err := h.service.Action(c.Context(), id, action, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	}
	if kind, refID, ok := platformRefFromReferer(c.Get("Referer")); ok && kind == utils.PlatformKindWebsite && refID == id {
		return c.Redirect(platformURLWithTab(kind, id, "runtime"))
	}
	return c.Redirect(platformURLWithTab("app", id, "runtime"))
}

func (h *AppHandler) ManageCreateDatabase(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	app, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "application not found")
	}
	host, port, err := managedDatabaseTarget(strings.TrimSpace(c.FormValue("engine")))
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("app", id, "databases"))
	}
	in := services.DBConnectionInput{
		Label:       strings.TrimSpace(c.FormValue("label")),
		Engine:      strings.TrimSpace(c.FormValue("engine")),
		Host:        host,
		Port:        port,
		Database:    strings.TrimSpace(c.FormValue("database")),
		Username:    strings.TrimSpace(c.FormValue("username")),
		Password:    c.FormValue("password"),
		Environment: strings.TrimSpace(c.FormValue("environment")),
		GoAppID:     &id,
	}
	if in.Label == "" {
		in.Label = app.Name + "-db"
	}
	if in.Environment == "" {
		in.Environment = "production"
	}
	if err := h.databaseService.CreateDatabase(in, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, "Database connection saved")
	}
	return c.Redirect(platformURLWithTab("app", id, "databases"))
}

func (h *AppHandler) ManageDeleteDatabase(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	dbid, err := repositories.ParseID(c.Params("dbid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	app, item, err := h.appDatabaseItem(id, dbid)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("app", id, "databases"))
	}
	confirmation := string(c.Request().PostArgs().Peek("confirm_database"))
	if err := h.databaseService.DeleteDatabase(item.ID, confirmation, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("app", app.ID, "databases"))
	}
	if services.LocalDatabaseHost(item.Host) {
		h.base.Sessions.Success(c, "Database and database user deleted")
	} else {
		h.base.Sessions.Success(c, "Saved database connection removed")
	}
	return c.Redirect(platformURLWithTab("app", app.ID, "databases"))
}

func (h *AppHandler) ManageUpdateDatabasePassword(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	dbid, err := repositories.ParseID(c.Params("dbid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	app, connection, err := h.appDatabaseItem(id, dbid)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("app", id, "databases"))
	}
	password := c.FormValue("password")
	if err := h.databaseService.UpdateDatabasePassword(dbid, password, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		message := "Database password updated"
		if !services.LocalDatabaseHost(connection.Host) {
			message = "Saved connection password updated. The external database is unchanged."
		}
		h.base.Sessions.Success(c, message)
	}
	return c.Redirect(platformURLWithTab("app", app.ID, "databases"))
}

func (h *AppHandler) ManageAdminerDB(c *fiber.Ctx) error {
	if strings.TrimSpace(c.Params("*")) == "" && !strings.HasSuffix(c.Path(), "/") {
		raw := c.OriginalURL()
		if idx := strings.Index(raw, "?"); idx >= 0 {
			raw = raw[:idx] + "/" + raw[idx:]
		} else {
			raw += "/"
		}
		return c.Redirect(raw, fiber.StatusTemporaryRedirect)
	}
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	dbid, err := repositories.ParseID(c.Params("dbid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	_, item, err := h.appDatabaseItem(id, dbid)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("app", id, "databases"))
	}
	if !strings.EqualFold(strings.TrimSpace(item.Engine), "mariadb") {
		return fiber.ErrNotFound
	}
	defer trackDatabaseProxy(c, h.databaseService)()
	if err := h.databaseService.EnsureAdminerReady(); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("app", id, "databases"))
	}
	if c.Locals("database_auto_login") == true && shouldInjectAdminerLogin(c) {
		query, token, err := h.databaseService.AdminerProxyLogin(dbid)
		if err != nil {
			h.base.Sessions.Failure(c, err)
			return c.Redirect(platformURLWithTab("app", id, "databases"))
		}
		return proxyToolRequestWithHeaders(c, h.databaseService.AdminerURL(), query, http.Header{"X-Deploycp-Adminer-Token": {token}})
	}
	return proxyToolRequest(c, h.databaseService.AdminerURL(), nil)
}

func (h *AppHandler) LogFiles(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return c.Status(400).JSON(publicError(c, feedback.Failure("CHECK_INPUT", "invalid id", "")))
	}
	files, err := h.service.ListLogFiles(id)
	if err != nil {
		return c.Status(500).JSON(publicError(c, err))
	}
	return c.JSON(fiber.Map{"files": files})
}

func (h *AppHandler) LogContent(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return c.Status(400).JSON(publicError(c, feedback.Failure("CHECK_INPUT", "invalid id", "")))
	}
	filename := c.Query("file")
	if filename == "" {
		return c.Status(400).JSON(publicError(c, feedback.Failure("CHECK_INPUT", "file parameter required", "")))
	}
	if c.Query("download") == "1" {
		return platformLogDownload(c, h.service, id, filename)
	}
	lines, _ := strconv.Atoi(c.Query("lines", "100"))
	if lines <= 0 || lines > 5000 {
		lines = 100
	}
	content, err := h.service.ReadLogFile(id, filename, lines)
	if err != nil {
		return c.Status(500).JSON(publicError(c, err))
	}
	return c.JSON(fiber.Map{"content": content, "file": filename, "lines": lines})
}

func (h *AppHandler) ManageOpenPostgresGUI(c *fiber.Ctx) error {
	if strings.TrimSpace(c.Params("*")) == "" && !strings.HasSuffix(c.Path(), "/") {
		raw := c.OriginalURL()
		if idx := strings.Index(raw, "?"); idx >= 0 {
			raw = raw[:idx] + "/" + raw[idx:]
		} else {
			raw += "/"
		}
		return c.Redirect(raw, fiber.StatusTemporaryRedirect)
	}
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	dbid, err := repositories.ParseID(c.Params("dbid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	_, item, err := h.appDatabaseItem(id, dbid)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("app", id, "databases"))
	}
	if !strings.EqualFold(strings.TrimSpace(item.Engine), "postgres") {
		return fiber.ErrNotFound
	}
	defer trackDatabaseProxy(c, h.databaseService)()
	if err := h.databaseService.EnsureAdminerReady(); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("app", id, "databases"))
	}
	if c.Locals("database_auto_login") == true && shouldInjectAdminerLogin(c) {
		query, token, err := h.databaseService.PostgresAdminerProxyLogin(item.ID)
		if err != nil {
			h.base.Sessions.Failure(c, err)
			return c.Redirect(platformURLWithTab("app", id, "databases"))
		}
		return proxyToolRequestWithHeaders(c, h.databaseService.AdminerURL(), query, http.Header{"X-Deploycp-Adminer-Token": {token}})
	}
	return proxyToolRequest(c, h.databaseService.AdminerURL(), nil)
}

func (h *AppHandler) runtimeVersions(runtime string) []string {
	return h.settings.SiteRuntimeVersions(runtime)
}

func (h *AppHandler) createDatabaseFromScopedForm(c *fiber.Ctx, fallbackLabel string, appID uint) error {
	database := strings.TrimSpace(c.FormValue("db_database"))
	if database == "" {
		return nil
	}
	gid := appID
	host, port, err := managedDatabaseTarget(strings.TrimSpace(c.FormValue("db_engine")))
	if err != nil {
		return err
	}
	in := services.DBConnectionInput{
		Label:       strings.TrimSpace(c.FormValue("db_label")),
		Engine:      strings.TrimSpace(c.FormValue("db_engine")),
		Host:        host,
		Port:        port,
		Database:    database,
		Username:    strings.TrimSpace(c.FormValue("db_username")),
		Password:    c.FormValue("db_password"),
		Environment: strings.TrimSpace(c.FormValue("db_environment")),
		GoAppID:     &gid,
	}
	if in.Label == "" {
		in.Label = fallbackLabel + "-db"
	}
	if in.Engine == "" {
		in.Engine = "mariadb"
	}
	if in.Environment == "" {
		in.Environment = "production"
	}
	if strings.TrimSpace(in.Username) == "" || strings.TrimSpace(in.Password) == "" {
		return fmt.Errorf("db username and password are required when database name is set")
	}
	return h.databaseService.CreateDatabase(in, currentUserID(c), c.IP())
}

func (h *AppHandler) ManageCreateSiteUser(c *fiber.Ctx) error {
	if h.base.Config.App.Separated {
		return h.base.manageSSH(c, h.websiteService, h.siteUserService, h.service, "app", "ssh-create")
	}
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	app, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "application not found")
	}
	workdir := strings.TrimSpace(app.WorkingDirectory)
	if workdir == "" {
		workdir = strings.TrimSuffix(h.base.Config.Paths.DefaultSiteRoot, "/") + "/" + app.Name
	}
	userHome := workdir
	if app.WebsiteID != nil {
		userHome = platformHomeFromRoot(workdir)
	}
	var websiteID *uint
	if app.WebsiteID != nil {
		websiteID = app.WebsiteID
	}
	_, generatedPassword, err := h.siteUserService.Create(c.Context(), services.SiteUserInput{
		Username:      strings.TrimSpace(c.FormValue("username")),
		HomeDirectory: userHome,
		AllowedRoot:   userHome,
		Password:      c.FormValue("password"),
		SSHEnabled:    true,
		WebsiteID:     websiteID,
	}, currentUserID(c), c.IP())
	if err != nil {
		h.base.Sessions.Failure(c, err)
	} else if strings.TrimSpace(c.FormValue("password")) == "" {
		h.base.Sessions.Credential(c, "SSH user created", generatedPassword)
	} else {
		h.base.Sessions.Success(c, "SSH user created")
	}
	if app.WebsiteID != nil && h.websiteService != nil {
		h.checkSiteRefresh(c, *app.WebsiteID)
	}
	return c.Redirect(platformURLWithTab("app", id, "ssh"))
}

func (h *AppHandler) ManageResetSiteUserPassword(c *fiber.Ctx) error {
	if h.base.Config.App.Separated {
		return h.base.manageSSH(c, h.websiteService, h.siteUserService, h.service, "app", "ssh-password")
	}
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	app, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "application not found")
	}
	if app.WebsiteID == nil {
		h.base.Sessions.SetFlash(c, "platform has no linked SSH user")
		return c.Redirect(platformURLWithTab("app", id, "ssh"))
	}
	site, err := h.websiteService.Find(*app.WebsiteID)
	if err != nil {
		return fiber.NewError(404, "linked website not found")
	}
	targetID := uint(0)
	if uidRaw := strings.TrimSpace(c.Params("uid")); uidRaw != "" {
		uid, parseErr := repositories.ParseID(uidRaw)
		if parseErr != nil {
			return fiber.NewError(400, "Invalid account selection")
		}
		targetID = uid
	}
	if targetID == 0 && site.SiteUserID != nil {
		targetID = *site.SiteUserID
	}
	if targetID == 0 {
		h.base.Sessions.SetFlash(c, "No site user to update")
		return c.Redirect(platformURLWithTab("app", id, "ssh"))
	}
	isAllowed := site.SiteUserID != nil && *site.SiteUserID == targetID
	if !isAllowed {
		user, findErr := h.siteUsers.Find(targetID)
		if findErr != nil {
			return fiber.NewError(404, "site user not found")
		}
		isAllowed = user.WebsiteID != nil && *user.WebsiteID == *app.WebsiteID
	}
	if !isAllowed {
		return fiber.NewError(403, "site user does not belong to this platform")
	}
	password := c.FormValue("password")
	generated, err := h.siteUserService.ResetPassword(c.Context(), targetID, password, currentUserID(c), c.IP())
	if err != nil {
		h.base.Sessions.Failure(c, err)
	} else if strings.TrimSpace(password) == "" {
		h.base.Sessions.Credential(c, "Password reset", generated)
	} else {
		h.base.Sessions.Success(c, "Password updated")
	}
	return c.Redirect(platformURLWithTab("app", id, "ssh"))
}

func (h *AppHandler) ManageDeleteSiteUser(c *fiber.Ctx) error {
	if h.base.Config.App.Separated {
		return h.base.manageSSH(c, h.websiteService, h.siteUserService, h.service, "app", "ssh-delete")
	}
	id, _ := repositories.ParseID(c.Params("id"))
	uid, err := repositories.ParseID(c.Params("uid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	app, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "application not found")
	}
	if app.WebsiteID != nil {
		ws, lookupErr := h.websiteService.Find(*app.WebsiteID)
		if lookupErr != nil || ws == nil {
			return fiber.NewError(409, "Cannot verify the site owner. Refresh and try again.")
		}
		if ws != nil && ws.SiteUserID != nil && *ws.SiteUserID == uid {
			h.base.Sessions.SetFlash(c, "Cannot delete the primary SSH user")
			return c.Redirect(platformURLWithTab("app", id, "ssh"))
		}
	}
	if err := h.siteUserService.Delete(c.Context(), uid, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("app", id, "ssh"))
	} else {
		h.base.Sessions.Success(c, "SSH user deleted")
	}
	if app.WebsiteID != nil && h.websiteService != nil {
		h.checkSiteRefresh(c, *app.WebsiteID)
	}
	return c.Redirect(platformURLWithTab("app", id, "ssh"))
}

func (h *AppHandler) ManageCreateFTPUser(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	app, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "application not found")
	}
	if app.WebsiteID == nil {
		h.base.Sessions.SetFlash(c, "platform has no linked web runtime")
		return c.Redirect(platformURLWithTab("app", id, "ftp"))
	}
	username := strings.TrimSpace(c.FormValue("username"))
	if username == "" {
		h.base.Sessions.SetFlash(c, "username is required")
		return c.Redirect(platformURLWithTab("app", id, "ftp"))
	}
	password := strings.TrimSpace(c.FormValue("password"))
	generated := password == ""
	if password == "" {
		password = utils.GeneratePassword()
	}
	homeDir := strings.TrimSpace(c.FormValue("home_dir"))
	if homeDir == "" {
		homeDir = app.WorkingDirectory
		if homeDir == "" {
			homeDir = strings.TrimSuffix(h.base.Config.Paths.DefaultSiteRoot, "/") + "/" + app.Name
		}
		if app.WebsiteID != nil {
			homeDir = platformHomeFromRoot(homeDir)
		}
	}
	if h.base.Config.App.Separated {
		site, findErr := h.websiteService.Find(*app.WebsiteID)
		if findErr != nil {
			return fiber.NewError(404, "website not found")
		}
		homeDir = platformHomeFromRoot(site.RootPath) + "/htdocs"
		if subdir := strings.TrimSpace(c.FormValue("ftp_subdir")); subdir != "" {
			homeDir += "/" + subdir
		}
	}
	item := &models.FTPUser{WebsiteID: *app.WebsiteID, Username: username, Password: password, HomeDir: homeDir}
	if h.ftpService != nil {
		if err := h.ftpService.Create(c.Context(), item, currentUserID(c), c.IP()); err != nil {
			h.base.Sessions.Failure(c, err)
			return c.Redirect(platformURLWithTab("app", id, "ftp"))
		}
	} else if err := h.ftpUsers.Create(item); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("app", id, "ftp"))
	}
	if generated {
		h.base.Sessions.Credential(c, "FTP user created", password)
	} else {
		h.base.Sessions.Success(c, "FTP user created")
	}
	if app.WebsiteID != nil && h.websiteService != nil {
		if !h.base.Config.App.Separated {
			h.checkSiteRefresh(c, *app.WebsiteID)
		}
	}
	return c.Redirect(platformURLWithTab("app", id, "ftp"))
}

func (h *AppHandler) ManageResetFTPPassword(c *fiber.Ctx) error {
	id, _ := repositories.ParseID(c.Params("id"))
	fid, err := repositories.ParseID(c.Params("fid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if h.base.Config.App.Separated {
		item, err := h.ftpUsers.Find(fid)
		if err != nil || item.WebsiteID != id {
			return fiber.NewError(404, "FTP user not found")
		}
	}

	password := c.FormValue("password")
	if h.ftpService != nil {
		generated, resetErr := h.ftpService.ResetPassword(c.Context(), fid, password, currentUserID(c), c.IP())
		if resetErr != nil {
			h.base.Sessions.Failure(c, resetErr)
		} else if strings.TrimSpace(password) == "" {
			h.base.Sessions.Credential(c, "FTP password reset", generated)
		} else {
			h.base.Sessions.Success(c, "FTP password updated")
		}
	} else {
		h.base.Sessions.SetFlash(c, "FTP service not available")
	}
	return c.Redirect(platformURLWithTab("app", id, "ftp"))
}

func (h *AppHandler) ManageDeleteFTPUser(c *fiber.Ctx) error {
	id, _ := repositories.ParseID(c.Params("id"))
	fid, err := repositories.ParseID(c.Params("fid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if h.base.Config.App.Separated {
		item, err := h.ftpUsers.Find(fid)
		if err != nil || item.WebsiteID != id {
			return fiber.NewError(404, "FTP user not found")
		}
	}

	if h.ftpService != nil {
		err = h.ftpService.DeleteByID(c.Context(), fid, currentUserID(c), c.IP())
	} else {
		err = h.ftpUsers.Delete(fid)
	}
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("app", id, "ftp"))
	}
	h.base.Sessions.Success(c, "FTP user deleted")
	if app, findErr := h.service.Find(id); findErr == nil && app.WebsiteID != nil && h.websiteService != nil {
		if !h.base.Config.App.Separated {
			h.checkSiteRefresh(c, *app.WebsiteID)
		}
	}
	return c.Redirect(platformURLWithTab("app", id, "ftp"))
}

// Older forms and version-only changes omit the field. An explicit zero removes a limit.
func cpuQuotaFromForm(c *fiber.Ctx) (*int, error) {
	raw := strings.TrimSpace(c.FormValue("cpu_quota"))
	if raw == "" {
		return nil, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return nil, fmt.Errorf("CPU limit must be a whole percentage")
	}
	return &n, nil
}

func runtimePortVariable(c *fiber.Ctx) *string {
	if !submittedField(c, "port_env") {
		return nil
	}
	name := strings.TrimSpace(c.FormValue("port_env"))
	return &name
}

func (h *AppHandler) ManageUpdateRuntime(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	target := platformURLWithTab("app", id, "runtime")
	if kind, refID, ok := platformRefFromReferer(c.Get("Referer")); ok && kind == utils.PlatformKindWebsite && refID == id {
		target = platformURLWithTab(kind, id, "runtime")
	}
	workers, timeout, err := runtimeNumbers(c)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(target)
	}
	processManager := strings.TrimSpace(c.FormValue("process_manager"))
	workerClass := strings.TrimSpace(c.FormValue("worker_class"))
	maxMemory := strings.TrimSpace(c.FormValue("max_memory"))
	execMode := strings.TrimSpace(c.FormValue("exec_mode"))
	restartPolicy := strings.TrimSpace(c.FormValue("restart_policy"))
	healthPath := strings.TrimSpace(c.FormValue("health_path"))
	runtimeVersion := strings.TrimSpace(c.FormValue("runtime_version"))
	runtimeApply := strings.TrimSpace(c.FormValue("runtime_apply"))
	if runtimeApply == "" {
		runtimeApply = "reconfigure"
	}
	port := 0
	if p := strings.TrimSpace(c.FormValue("port")); p != "" {
		parsedPort, portErr := validators.ValidatePort(p)
		if portErr != nil {
			h.base.Sessions.Failure(c, portErr)

			return c.Redirect(target)
		}
		port = parsedPort
	}
	quota, err := cpuQuotaFromForm(c)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(target)
	}
	if h.base.Config.App.Separated {
		app, err := h.service.Find(id)
		if err != nil {
			return fiber.NewError(404, "linked application not found")
		}
		if !submittedField(c, "max_memory") {
			maxMemory = app.MaxMemory
		}
		if !submittedField(c, "health_path") {
			healthPath = app.HealthPath
		}
		if !submittedField(c, "process_manager") {
			processManager = app.ProcessManager
		}
		if !submittedField(c, "workers") {
			workers = app.Workers
		}
		if !submittedField(c, "worker_class") {
			workerClass = app.WorkerClass
		}
		if !submittedField(c, "timeout") {
			timeout = app.Timeout
		}
		if !submittedField(c, "exec_mode") {
			execMode = app.ExecMode
		}
	}
	if err := h.service.UpdateRuntimeSettings(c.Context(), id, processManager, workers, workerClass, maxMemory, quota, timeout, execMode, restartPolicy, healthPath, port, runtimeVersion, runtimeApply, runtimePortVariable(c), currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else if runtimeApply == "reset" {
		h.base.Sessions.Success(c, "Runtime reset with latest settings")
	} else {
		h.base.Sessions.Success(c, "Runtime reconfigured with latest settings")
	}

	return c.Redirect(target)
}

func (h *AppHandler) ManageSSLLetsEncrypt(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if h.base.Config.App.Separated {
		return h.base.siteCertificate(c, h.websiteService, h.sslService, "app", "tls-issue", id, 0)
	}
	app, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "application not found")
	}
	domain := strings.TrimSpace(c.FormValue("domain"))
	if domain == "" {
		h.base.Sessions.SetFlash(c, "domain is required")
		return c.Redirect(platformURLWithTab("app", id, "ssl"))
	}
	websiteID := id
	if app.WebsiteID != nil && *app.WebsiteID > 0 {
		websiteID = *app.WebsiteID
	}
	site, _ := h.websiteService.Find(websiteID)
	if site == nil {
		h.base.Sessions.SetFlash(c, "linked website not found")
		return c.Redirect(platformURLWithTab("app", id, "ssl"))
	}
	if err := h.sslService.CreateForWebsite(c.Context(), site, domain, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.SetFlash(c, friendlySSLIssueMessage(domain, err))
	} else {
		h.base.Sessions.Success(c, "Let's Encrypt certificate requested for "+domain)
		h.checkSiteRefresh(c, websiteID)
	}
	return c.Redirect(platformURLWithTab("app", id, "ssl"))
}

func (h *AppHandler) ManageSSLImport(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if h.base.Config.App.Separated {
		return h.base.siteCertificate(c, h.websiteService, h.sslService, "app", "tls-import", id, 0)
	}
	app, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "application not found")
	}
	domain := strings.TrimSpace(c.FormValue("domain"))
	if domain == "" {
		h.base.Sessions.SetFlash(c, "domain is required")
		return c.Redirect(platformURLWithTab("app", id, "ssl"))
	}
	if err := h.sslService.CreateImport(domain, c.FormValue("private_key"), c.FormValue("certificate"), c.FormValue("certificate_chain"), currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		websiteID := id
		if app.WebsiteID != nil && *app.WebsiteID > 0 {
			websiteID = *app.WebsiteID
		}
		h.base.Sessions.Success(c, "Certificate imported for "+domain)
		h.checkSiteRefresh(c, websiteID)
	}
	return c.Redirect(platformURLWithTab("app", id, "ssl"))
}

func (h *AppHandler) ManageSSLSelfSigned(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	if h.base.Config.App.Separated {
		return h.base.siteCertificate(c, h.websiteService, h.sslService, "app", "tls-self", id, 0)
	}
	app, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "application not found")
	}
	domain := strings.TrimSpace(c.FormValue("domain"))
	if domain == "" {
		h.base.Sessions.SetFlash(c, "domain is required")
		return c.Redirect(platformURLWithTab("app", id, "ssl"))
	}
	if err := h.sslService.CreateSelfSigned(domain, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		websiteID := id
		if app.WebsiteID != nil && *app.WebsiteID > 0 {
			websiteID = *app.WebsiteID
		}
		h.base.Sessions.Success(c, "Self-signed certificate created for "+domain)
		h.checkSiteRefresh(c, websiteID)
	}
	return c.Redirect(platformURLWithTab("app", id, "ssl"))
}

func (h *AppHandler) ManageCreateRedis(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	app, err := h.service.Find(id)
	if err != nil {
		return fiber.NewError(404, "application not found")
	}
	port, db, err := redisNumbers(c)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("app", id, "databases"))
	}
	in := services.RedisInput{
		Label:       strings.TrimSpace(c.FormValue("label")),
		Host:        strings.TrimSpace(c.FormValue("host")),
		Port:        port,
		Password:    c.FormValue("password"),
		DB:          db,
		Environment: strings.TrimSpace(c.FormValue("environment")),
		GoAppID:     &id,
	}
	if in.Label == "" {
		in.Label = app.Name + "-redis"
	}
	if in.Host == "" {
		in.Host = "127.0.0.1"
	}
	if in.Environment == "" {
		in.Environment = "production"
	}
	if err := h.databaseService.CreateRedis(in, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		h.base.Sessions.Success(c, "Redis connection saved")
	}
	return c.Redirect(platformURLWithTab("app", id, "databases"))
}

func (h *AppHandler) ManageRedisInfo(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	rid, err := repositories.ParseID(c.Params("rid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	_, item, err := h.appRedisItem(id, rid)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("app", id, "databases"))
	}
	info, err := h.databaseService.RedisInfo(item.ID)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("app", id, "databases"))
	}
	return h.base.Render(c, "redis_info", fiber.Map{
		"Title":   "Redis Diagnostics",
		"Info":    info,
		"BackURL": platformURLWithTab("app", id, "databases"),
	})
}

func (h *AppHandler) ManageDeleteRedis(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	rid, err := repositories.ParseID(c.Params("rid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	app, item, err := h.appRedisItem(id, rid)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("app", id, "databases"))
	}
	if err := h.databaseService.DeleteRedis(item.ID, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("app", app.ID, "databases"))
	}
	if services.LocalDatabaseHost(item.Host) {
		h.base.Sessions.Success(c, "Redis instance removed")
	} else {
		h.base.Sessions.Success(c, "Saved Redis connection removed")
	}
	return c.Redirect(platformURLWithTab("app", app.ID, "databases"))
}

func (h *AppHandler) ManageUpdateRedisPassword(c *fiber.Ctx) error {
	id, err := repositories.ParseID(c.Params("id"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	rid, err := repositories.ParseID(c.Params("rid"))
	if err != nil {
		return fiber.NewError(400, "Invalid resource ID. Refresh the platform list and select the resource again.")
	}
	app, redis, err := h.appRedisItem(id, rid)
	if err != nil {
		h.base.Sessions.Failure(c, err)
		return c.Redirect(platformURLWithTab("app", id, "databases"))
	}
	password := c.FormValue("password")
	if err := h.databaseService.UpdateRedisPassword(rid, password, currentUserID(c), c.IP()); err != nil {
		h.base.Sessions.Failure(c, err)
	} else {
		message := "Redis password updated"
		if !services.LocalDatabaseHost(redis.Host) {
			message = "Saved connection password updated. The external Redis server is unchanged."
		}
		h.base.Sessions.Success(c, message)
	}
	return c.Redirect(platformURLWithTab("app", app.ID, "databases"))
}

func appDBItems(appID uint, appName string, all []models.DatabaseConnection) []models.DatabaseConnection {
	out := make([]models.DatabaseConnection, 0, len(all))
	prefix := strings.ToLower(strings.TrimSpace(appName))
	for _, db := range all {
		if db.GoAppID != nil {
			if *db.GoAppID == appID {
				out = append(out, db)
			}
			continue
		}
		if db.WebsiteID != nil {
			continue
		}
		if prefix != "" && strings.Contains(strings.ToLower(db.Label), prefix) {
			out = append(out, db)
		}
	}
	return out
}

func (h *AppHandler) appDatabaseItem(appID, dbID uint) (*models.GoApp, *models.DatabaseConnection, error) {
	app, err := h.service.Find(appID)
	if err != nil {
		return nil, nil, fmt.Errorf("application not found")
	}
	items, err := h.databases.List()
	if err != nil {
		return app, nil, err
	}
	for _, item := range appDBItems(app.ID, app.Name, items) {
		if item.ID == dbID {
			db := item
			return app, &db, nil
		}
	}
	return app, nil, fmt.Errorf("database connection not found for this platform")
}

func filterAppDBByEngine(items []models.DatabaseConnection, engine string) []models.DatabaseConnection {
	out := make([]models.DatabaseConnection, 0, len(items))
	for _, db := range items {
		if db.Engine == engine {
			out = append(out, db)
		}
	}
	return out
}

func appRedisItems(appID uint, appName string, all []models.RedisConnection) []models.RedisConnection {
	out := make([]models.RedisConnection, 0, len(all))
	prefix := strings.ToLower(strings.TrimSpace(appName))
	for _, r := range all {
		if r.GoAppID != nil {
			if *r.GoAppID == appID {
				out = append(out, r)
			}
			continue
		}
		if r.WebsiteID != nil {
			continue
		}
		if prefix != "" && strings.Contains(strings.ToLower(r.Label), prefix) {
			out = append(out, r)
		}
	}
	return out
}

func (h *AppHandler) appRedisItem(appID, redisID uint) (*models.GoApp, *models.RedisConnection, error) {
	app, err := h.service.Find(appID)
	if err != nil {
		return nil, nil, fmt.Errorf("application not found")
	}
	items, err := h.databaseService.ListRedis()
	if err != nil {
		return app, nil, err
	}
	for _, item := range appRedisItems(app.ID, app.Name, items) {
		if item.ID == redisID {
			redis := item
			return app, &redis, nil
		}
	}
	return app, nil, fmt.Errorf("redis connection not found for this platform")
}

func (h *AppHandler) payload(c *fiber.Ctx) (services.AppInput, error) {
	port, err := validators.ValidatePort(c.FormValue("port"))
	if err != nil {
		return services.AppInput{}, err
	}
	envMap := map[string]string{}
	for _, row := range strings.Split(c.FormValue("env_vars"), "\n") {
		trim := strings.TrimSpace(row)
		if trim == "" {
			continue
		}
		parts := strings.SplitN(trim, "=", 2)
		if h.base.Config.App.Separated && (len(parts) != 2 || strings.TrimSpace(parts[0]) == "") {
			return services.AppInput{}, fmt.Errorf("expected one KEY=value per line")
		}
		if len(parts) != 2 {
			continue
		}
		envMap[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
	}
	var websiteID *uint
	if v := c.FormValue("website_id"); v != "" {
		if id, err := repositories.ParseID(v); err == nil {
			websiteID = &id
		}
	}
	quota, err := cpuQuotaFromForm(c)
	if err != nil {
		return services.AppInput{}, err
	}
	return services.AppInput{
		CPUQuota:         quota,
		Name:             strings.TrimSpace(c.FormValue("name")),
		Runtime:          strings.TrimSpace(c.FormValue("runtime")),
		ExecutionMode:    strings.TrimSpace(c.FormValue("execution_mode")),
		ProcessManager:   strings.TrimSpace(c.FormValue("process_manager")),
		BinaryPath:       strings.TrimSpace(c.FormValue("binary_path")),
		EntryPoint:       strings.TrimSpace(c.FormValue("entry_point")),
		WorkingDirectory: strings.TrimSpace(c.FormValue("working_directory")),
		Host:             strings.TrimSpace(c.FormValue("host")),
		Port:             port,
		StartArgs:        strings.TrimSpace(c.FormValue("start_args")),
		HealthPath:       strings.TrimSpace(c.FormValue("health_path")),
		RestartPolicy:    strings.TrimSpace(c.FormValue("restart_policy")),
		WebsiteID:        websiteID,
		Enabled:          boolFromForm(c, "enabled"),
		Env:              envMap,
	}, nil
}

func (h *AppHandler) platformPlan(c *fiber.Ctx) services.PlatformPlan {
	field := func(name string) string { return strings.Clone(c.FormValue(name)) }
	plan := services.PlatformPlan{
		Kind:     strings.TrimSpace(field("create_kind")),
		Category: field("platform_category"), Domain: field("application_domain"),
		Name: field("name"), Root: field("root_path"),
		PHP: field("php_version"), Version: field("runtime_version"),
	}

	if plan.Kind == "php" && field("wordpress") == "on" {
		plan.Kind = "wordpress"
	}
	return plan
}

func (h *AppHandler) platformInput(plan services.PlatformPlan) (services.WebsiteInput, error) {
	var versions []string
	if plan.Kind == "php" || plan.Kind == "wordpress" {
		versions = h.settings.PHPFPMVersionChoices()
	}
	return plan.Input(h.base.Config.Paths.DefaultSiteRoot, versions)
}

// A successful account or certificate change can still require a host refresh.
// Warning replaces the success flash while preserving any issued credential.
func (h *AppHandler) checkSiteRefresh(c *fiber.Ctx, id uint) {
	if err := h.websiteService.RefreshConfig(c.Context(), id); err != nil {
		h.base.Sessions.Warning(c, "Change saved. Check the active site configuration because refresh failed.")
	}
}
