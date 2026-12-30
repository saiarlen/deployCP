package services

import (
	"context"
	"deploycp/internal/webpolicy"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"deploycp/internal/hostops"
	"deploycp/internal/models"
)

func managedRef(site *models.Website) (hostops.SiteRef, error) {
	if site == nil || site.ManagedDomain() == "" || site.SiteUser == nil || !site.SiteUser.IsActive || site.SiteUser.UID == nil || site.SiteUser.GID == nil {
		return hostops.SiteRef{}, fmt.Errorf("a managed site with a verified owner is required")
	}
	ref := hostops.SiteRef{ID: site.ID, Domain: site.ManagedDomain()}
	if site.RootPath != ref.Home()+"/htdocs" || site.SiteUser.HomeDirectory != ref.Home() {
		return ref, fmt.Errorf("platform root does not match the site account")
	}
	return ref, nil
}
func (s *WebsiteService) editManaged(ctx context.Context, site *models.Website, op string, edit hostops.SiteEdit, actor *uint, ip string) error {
	ref, err := managedRef(site)
	if err != nil {
		return err
	}
	edit.SiteRef = ref
	if actor != nil && (op == "site-limit" || op == "site-vhost") {
		edit.Actor = *actor
	}
	err = s.repo.EditManaged(site, func() error {
		result, e := hostops.Call(ctx, hostops.Request{Operation: op, Edit: &edit}, nil)
		if e != nil && result == "invalid" {
			return fmt.Errorf("rules conflict with the saved advanced configuration. Review both in Advanced")
		}
		return e
	})
	if err != nil {
		return err
	}
	s.audit.Record(actor, op, "website", fmt.Sprint(site.ID), ip, ref)
	return nil
}
func (s *WebsiteService) updateManaged(ctx context.Context, id uint, in WebsiteInput, actor *uint, ip string) error {
	site, err := s.repo.Find(id)
	if err != nil {
		return err
	}
	_, err = managedRef(site)
	if err != nil {
		return err
	}
	if in.RootPath != site.RootPath || in.Type != site.Type || !slices.Equal(in.Domains, domainsFromModel(site.Domains)) || (in.CustomDirectives != "" && in.CustomDirectives != site.CustomDirectives) || in.ProxyTarget != site.ProxyTarget || in.SiteUserID != nil && *in.SiteUserID != site.SiteUser.ID {
		return fmt.Errorf("keep the existing root, owner, domain and platform type. Raw directives and proxy overrides are unavailable")
	}
	if err = s.validate(in); err != nil {
		return err
	}
	if in.PublicSubpath != nil {
		if !webpolicy.ValidPublicSubpath(*in.PublicSubpath) {
			return fmt.Errorf("use a folder relative to htdocs, such as public or build/dist")
		}
		if *in.PublicSubpath != "" && (site.UsesRuntimeProxy() || site.Type != "static" && site.Type != "php") {
			return fmt.Errorf("only static and PHP sites serve a subfolder")
		}
		site.PublicSubpath = *in.PublicSubpath
	}
	if err := setManagedMaintenance(site, in); err != nil {
		return err
	}
	site.Name = in.Name
	site.Enabled = in.Enabled
	site.PHPVersion = in.PHPVersion
	return s.editManaged(ctx, site, "site-edit", hostops.SiteEdit{MaintenanceIPs: site.MaintenanceBypassIPs, MaintenanceMessage: site.MaintenanceMessage, Enabled: in.Enabled, PHP: in.PHPVersion, PublicSubpath: site.PublicSubpath}, actor, ip)
}

func setManagedMaintenance(site *models.Website, in WebsiteInput) error {
	bypass, err := normalizeMaintenanceBypassIPs(in.MaintenanceBypassIPs)
	if err != nil || strings.Count(bypass, "\n") >= 64 {
		return fmt.Errorf("enter up to 64 valid maintenance addresses or networks")
	}
	site.MaintenanceBypassIPs = bypass
	site.MaintenanceMessage = in.MaintenanceMessage
	return nil
}

func managedPHPOverrides(raw string) (hostops.PHPOverrides, error) {
	var options hostops.PHPOverrides
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, _ := strings.Cut(line, "=")
		value = strings.TrimSpace(value)
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "display_errors":
			if options.HideErrors || !strings.EqualFold(value, "off") && value != "0" {
				return options, fmt.Errorf("set display_errors once and use Off")
			}
			options.HideErrors = true
		case "log_errors", "expose_php", "session.cookie_httponly", "session.cookie_secure":
			flags := map[string]*bool{"log_errors": &options.LogErrors, "expose_php": &options.HideVersion, "session.cookie_httponly": &options.CookieHTTPOnly, "session.cookie_secure": &options.CookieSecure}
			key = strings.ToLower(strings.TrimSpace(key))
			want := "On"
			if key == "expose_php" {
				want = "Off"
			}
			if *flags[key] || !strings.EqualFold(value, want) {
				return options, fmt.Errorf("set %s once and use %s", key, want)
			}
			*flags[key] = true
		case "date.timezone":
			if options.Timezone != "" || value == "" {
				return options, fmt.Errorf("set date.timezone once and provide a timezone")
			}
			options.Timezone = value
		default:
			return options, fmt.Errorf("unsupported PHP option. Use the listed PHP directives")
		}
	}
	if !options.Valid() {
		return options, fmt.Errorf("use a valid PHP timezone such as UTC or Asia/Kolkata")
	}
	return options, nil
}

func (s *WebsiteService) phpManaged(ctx context.Context, site *models.Website, version string, data PhpSettingsData, actor *uint, ip string) error {
	if site.Type != "php" {
		return fmt.Errorf("only structured PHP pool settings are supported")
	}
	overrides, err := managedPHPOverrides(data.AdditionalDirectives)
	if err != nil {
		return err
	}
	if version != "" {
		site.PHPVersion = version
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return err
	}
	site.PhpSettings = string(encoded)
	opts := &hostops.PHPOptions{Memory: data.MemoryLimit, Execution: data.MaxExecutionTime, Input: data.MaxInputTime, Variables: data.MaxInputVars, Post: data.PostMaxSize, Upload: data.UploadMaxFilesize}
	return s.editManaged(ctx, site, "site-php", hostops.SiteEdit{PHP: site.PHPVersion, Settings: opts, PHPOverrides: overrides}, actor, ip)
}

func (s *AppService) updateManaged(ctx context.Context, id uint, in AppInput, actor *uint, ip string) error {
	app, err := s.repo.Find(id)
	if err != nil {
		return err
	}
	if in.WebsiteID != nil && *in.WebsiteID != id || in.Host != "" && in.Host != "127.0.0.1" || in.WorkingDirectory != "" && in.WorkingDirectory != app.WorkingDirectory || in.Runtime != "" && in.Runtime != app.Runtime || in.ExecutionMode != "" && in.ExecutionMode != app.ExecutionMode {
		return fmt.Errorf("keep the existing linked platform, runtime and working directory")
	}
	if in.ProcessManager != "" {
		app.ProcessManager = normalizeProcessManager(in.ProcessManager)
	}
	if in.Name != "" {
		app.Name = in.Name
	}
	if in.BinaryPath != "" {
		app.BinaryPath = in.BinaryPath
	}
	if in.EntryPoint != "" {
		app.EntryPoint = in.EntryPoint
	}
	if !in.KeepStartArgs {
		app.StartArgs = in.StartArgs
	}
	if err = s.ensurePortAvailable(app.Host, in.Port, id, in.Port == app.Port); err != nil {
		return err
	}
	app.Port = in.Port
	if in.CPUQuota != nil {
		app.CPUQuota = *in.CPUQuota
	}
	if in.RestartPolicy != "" {
		app.RestartPolicy = in.RestartPolicy
	}
	if !in.KeepHealthPath {
		app.HealthPath = normalizeOptionalHealthPath(in.HealthPath)
	}
	env := in.Env
	if env == nil {
		env = map[string]string{}
		for _, ev := range app.EnvVars {
			env[ev.Key] = ev.Value
		}
	}
	return s.saveManaged(ctx, app, env, nil, actor, ip, false)
}

func (s *AppService) saveManaged(ctx context.Context, app *models.GoApp, env map[string]string, portEnv *string, actor *uint, ip string, reset bool) error {
	site, err := s.websites.Find(app.ID)
	if err != nil {
		return err
	}
	ref, err := managedRef(site)
	if err != nil {
		return err
	}
	if site.Type != "proxy" || app.Runtime != site.ShellRuntime || app.Host != "127.0.0.1" || app.ServiceName != appSystemdServiceName(ref.Domain) {
		return fmt.Errorf("use the linked systemd service and original website root")
	}
	status, statusErr := s.adapter.Services().Status(ctx, app.ServiceName)
	if statusErr != nil {
		return fmt.Errorf("cannot verify the runtime service: %w", statusErr)
	}
	if !status.Active {
		return fmt.Errorf("start the runtime service before changing its settings")
	}
	operation := "runtime-edit"
	if reset {
		operation = "runtime-reset"
	}
	version := env["RUNTIME_VERSION"]
	if version == "" {
		version = site.ShellRuntimeVersion
	}
	if app.Runtime != "binary" && (!isValidRuntimeVersion(app.Runtime, version) || s.runtime == nil || !s.runtime.VerifyInstalledVersion(app.Runtime, version)) {
		return fmt.Errorf("runtime version is not installed")
	}
	entry := app.EntryPoint
	switch app.Runtime {
	case "go", "binary":
		entry = app.BinaryPath
	case "node", "python":
		expected := defaultRuntimeCommand(app.Runtime)
		if app.ProcessManager == "systemd" && (app.BinaryPath == "pm2" || app.BinaryPath == "gunicorn" || app.BinaryPath == "uwsgi") {
			app.BinaryPath = expected
			if app.Runtime == "python" {
				if mod, _, ok := strings.Cut(entry, ":"); ok {
					entry = strings.ReplaceAll(mod, ".", "/") + ".py"
					app.EntryPoint = entry
				}
			}
		}
		if app.ProcessManager == "systemd" && app.BinaryPath != expected && app.BinaryPath != "/usr/bin/"+expected {
			return fmt.Errorf("use the managed interpreter")
		}
	}
	env["RUNTIME_VERSION"] = version
	env["HOST"] = app.Host
	env["PORT"] = strconv.Itoa(app.Port)
	suffix, e := runtimeSubdir(site.RootPath, app.WorkingDirectory)
	if e != nil {
		return e
	}
	op := &hostops.Runtime{PortEnv: portEnv, WorkDir: suffix, SiteRef: ref, Kind: app.Runtime, Version: version, Entry: strings.TrimPrefix(entry, app.WorkingDirectory+"/"), Port: app.Port, CPU: app.CPUQuota, Memory: app.MaxMemory, Args: app.StartArgs, Restart: app.RestartPolicy, Vars: runtimeVariables(env)}
	if err = prepareManagedRuntime(ctx, app, op); err != nil {
		return err
	}
	app.ProxyTarget = "http://127.0.0.1:" + env["PORT"]
	app.AppWorkingDirectory = app.WorkingDirectory
	err = s.repo.EditManaged(app, env, func() error {
		return applyManagedRuntime(ctx, operation, op)
	})
	if err != nil {
		return err
	}
	s.audit.Record(actor, operation, "app", fmt.Sprint(app.ID), ip, ref)
	return nil
}

func (s *WebsiteService) retireManaged(ctx context.Context, site *models.Website, whole bool, actor *uint, ip string) error {
	ref, err := managedRef(site)
	if err != nil {
		return err
	}
	op := "runtime-detach"
	if whole {
		op = "site-delete"
	}
	owner := site.SiteUser
	req := hostops.Request{Operation: op, Retire: &hostops.Retire{SiteRef: ref, User: owner.Username, UID: *owner.UID, GID: *owner.GID}}
	err = s.repo.RetireManaged(site, whole, func() error {
		_, err := hostops.Call(ctx, req, nil)
		if err != nil {
			return fmt.Errorf("could not remove the managed platform. Check the original owner, unit, pool and web configuration: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.audit.Record(actor, op, "website", fmt.Sprint(site.ID), ip, ref)
	return nil
}

func runtimeVariables(env map[string]string) map[string]string {
	vars := map[string]string{}
	for k, v := range env {
		if k != "RUNTIME_VERSION" && k != "PORT" && k != "HOST" {
			vars[k] = v
		}
	}
	return vars
}

func (s *WebsiteService) UpdateVhost(ctx context.Context, id uint, input, revision string, actor *uint, ip string) error {
	if !s.cfg.App.Separated {
		return fmt.Errorf("managed site required")
	}
	value, err := webpolicy.Directives(input)
	if err != nil {
		return err
	}
	site, err := s.repo.Find(id)
	if err != nil {
		return err
	}
	if revision != strconv.FormatInt(site.UpdatedAt.UnixNano(), 10) {
		return fmt.Errorf("platform changed. Refresh the Nginx tab before saving")
	}
	kind := site.Type
	if site.UsesRuntimeProxy() {
		kind = "proxy"
	}
	if _, err = webpolicy.Compile(value, kind); err != nil {
		return err
	}
	site.CustomDirectives = value
	return s.editManaged(ctx, site, "site-vhost", hostops.SiteEdit{Directives: value}, actor, ip)
}

// Apply a patch to the saved environment. Never send values back to the form.
func patchEnvironment(vars []models.AppEnvVar, set, remove string) (map[string]string, error) {
	env := map[string]string{}
	for _, v := range vars {
		env[v.Key] = v.Value
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.ReplaceAll(set, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || seen[key] || key == "HOST" || key == "PORT" || key == "RUNTIME_VERSION" || key == "PATH" {
			return nil, fmt.Errorf("use one unique NAME=value per line. HOST, PORT, PATH and RUNTIME_VERSION are managed")
		}
		seen[key] = true
		env[key] = value
	}
	for _, key := range strings.Fields(strings.ReplaceAll(remove, ",", " ")) {
		if seen[key] || key == "HOST" || key == "PORT" || key == "RUNTIME_VERSION" || key == "PATH" {
			return nil, fmt.Errorf("cannot remove a managed or updated variable")
		}
		if _, ok := env[key]; !ok {
			return nil, fmt.Errorf("check the names of variables to remove")
		}
		delete(env, key)
	}
	if !(hostops.Runtime{Vars: runtimeVariables(env)}).ValidEnvironment() {
		return nil, fmt.Errorf("check variable names and values. Use single-line values without single quotes and at most 4 KiB in total")
	}
	return env, nil
}

func (s *AppService) UpdateLaunch(ctx context.Context, id uint, work, entry, args, set, remove string, actor *uint, ip string) error {
	app, err := s.repo.Find(id)
	if err != nil {
		return err
	}
	site, err := s.websites.Find(id)
	if err != nil {
		return err
	}
	if !s.cfg.App.Separated || !webpolicy.ValidPublicSubpath(work) || entry == "" || len(args) > 512 {
		return fmt.Errorf("check the entry point, arguments and folder relative to htdocs")
	}
	env, err := patchEnvironment(app.EnvVars, set, remove)
	if err != nil {
		return err
	}
	app.WorkingDirectory = filepath.Join(site.RootPath, work)
	app.StartArgs = args
	if app.Runtime == "go" || app.Runtime == "binary" {
		app.BinaryPath = entry
	} else {
		app.EntryPoint = entry
	}
	return s.saveManaged(ctx, app, env, nil, actor, ip, false)
}
