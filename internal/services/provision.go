package services

import (
	"context"
	"deploycp/internal/feedback"
	"deploycp/internal/jobs"
	"deploycp/internal/webpolicy"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"deploycp/internal/hostops"
	"deploycp/internal/models"
	"deploycp/internal/utils"
)

func (s *WebsiteService) Provision(ctx context.Context, in WebsiteInput, username, password string, actor *uint, ip string) (*models.Website, string, error) {
	var site *models.Website
	var secret string
	err := jobs.Run(ctx, "site.provision", func(ctx context.Context) error {
		var e error
		site, secret, e = s.runProvision(ctx, in, username, password, actor, ip)
		return e
	})
	return site, secret, err
}

func (s *WebsiteService) runProvision(ctx context.Context, in WebsiteInput, username, password string, actor *uint, ip string) (*models.Website, string, error) {
	if !s.cfg.App.Separated || len(in.Domains) != 1 || in.SiteUserID != nil || in.CustomDirectives != "" || in.ProxyTarget != "" || !in.Enabled {
		return nil, "", fmt.Errorf("unsupported site configuration")
	}
	if err := s.validate(in); err != nil {
		return nil, "", err
	}
	if err := s.ensureDomainsAvailable(in.Domains, 0); err != nil {
		if strings.HasSuffix(err.Error(), " is already used by another platform") {
			return nil, "", feedback.Field("application_domain", "This domain is already assigned to another platform.")
		}
		return nil, "", err
	}
	ref := hostops.SiteRef{Domain: in.Domains[0]}
	if in.RootPath != ref.Home()+"/htdocs" {
		return nil, "", feedback.Field("root_path", "use the default platform root")
	}
	kind := in.Type
	if in.ShellRuntime != "" {
		kind = in.ShellRuntime
		if kind != "binary" && !isValidRuntimeVersion(kind, in.ShellRuntimeVersion) {
			return nil, "", fmt.Errorf("invalid runtime version")
		}
		if err := s.ensureShellRuntimeVersion(kind, in.ShellRuntimeVersion); err != nil {
			return nil, "", err
		}
	}
	site := &models.Website{WordPress: in.WordPress, Name: in.Name, RootPath: in.RootPath, Type: in.Type, ShellRuntime: in.ShellRuntime, ShellRuntimeVersion: in.ShellRuntimeVersion, PHPVersion: in.PHPVersion, Enabled: true, ClientMaxBodySize: DefaultClientMaxBodySize}
	if err := setManagedMaintenance(site, in); err != nil {
		return nil, "", err
	}
	generated := ""
	owner := &models.SiteUser{Username: username, HomeDirectory: ref.Home(), AllowedRoot: ref.Home(), Shell: "/usr/sbin/nologin", IsActive: true, RestrictedPolicy: "nologin"}
	if username != "" {
		owner.Shell = "/usr/local/bin/deploycp-rshell"
		owner.RestrictedPolicy = "restricted-shell"
		owner.SSHEnabled = true
		if password == "" {
			generated = utils.GeneratePassword()
			password = generated
		}
	} else {
		password = ""
	}
	err := s.repo.Provision(site, ref.Domain, owner, func() error {
		ref.ID = site.ID
		op := &hostops.Provision{
			WordPress: in.WordPress, SiteRef: ref, Version: in.ShellRuntimeVersion,
			User: owner.Username, Kind: kind, PHP: in.PHPVersion, Password: password,
			MaintenanceIPs: site.MaintenanceBypassIPs, MaintenanceMessage: site.MaintenanceMessage,
		}
		out, err := hostops.Call(ctx, hostops.Request{Operation: "site-create", Site: op}, nil)
		if err != nil {
			return feedback.Failure("PROVISION_FAILED", "The platform could not be created.", "Check the domain, site account, password requirements and installed runtime before retrying.")
		}
		var ids struct{ UID, GID int }
		if err = json.Unmarshal([]byte(out), &ids); err != nil {
			return err
		}
		owner.UID = &ids.UID
		owner.GID = &ids.GID
		return nil
	})
	if err != nil {
		switch err.Error() {
		case "UNIQUE constraint failed: site_users.username":
			return nil, "", feedback.Field("site_username", "This site username already exists. Choose another username.")
		case "UNIQUE constraint failed: website_domains.domain":
			return nil, "", feedback.Field("application_domain", "This domain is already assigned to another platform.")
		}
		return nil, "", err
	}
	s.audit.Record(actor, "website.create", "website", fmt.Sprint(site.ID), ip, ref)
	return site, generated, nil
}

func (s *AppService) attach(ctx context.Context, app *models.GoApp, env map[string]string, portEnv *string, actor *uint, ip string) (*models.GoApp, error) {
	return jobs.Value(ctx, "app.attach", func(ctx context.Context) (*models.GoApp, error) {
		return s.runAttach(ctx, app, env, portEnv, actor, ip)
	})
}

func (s *AppService) runAttach(ctx context.Context, app *models.GoApp, env map[string]string, portEnv *string, actor *uint, ip string) (*models.GoApp, error) {
	if app.WebsiteID == nil || app.Host != "127.0.0.1" || !app.Enabled {
		return nil, fmt.Errorf("use a linked systemd runtime on loopback")
	}
	site, err := s.websites.Find(*app.WebsiteID)
	if err != nil {
		return nil, err
	}
	ref := hostops.SiteRef{ID: site.ID, Domain: app.Name}
	suffix, err := runtimeSubdir(site.RootPath, app.WorkingDirectory)
	if err != nil {
		return nil, err
	}
	if site.RootPath != ref.Home()+"/htdocs" || site.ShellRuntime != app.Runtime || site.ManagedDomain() == "" || site.ManagedDomain() != app.Name {
		return nil, fmt.Errorf("use the site’s original runtime and managed root")
	}
	entry := app.EntryPoint
	if app.Runtime == "go" || app.Runtime == "binary" {
		entry = app.BinaryPath
	}
	entry = strings.TrimPrefix(entry, app.WorkingDirectory+"/")
	op := &hostops.Runtime{PortEnv: portEnv, WorkDir: suffix, SiteRef: ref, Kind: app.Runtime, Version: site.ShellRuntimeVersion, Entry: entry, Args: app.StartArgs, Port: app.Port, CPU: app.CPUQuota, Memory: app.MaxMemory, Restart: app.RestartPolicy, Vars: runtimeVariables(env)}
	if err = prepareManagedRuntime(ctx, app, op); err != nil {
		return nil, err
	}
	app.StdoutLogPath = ""
	app.StderrLogPath = ""
	if env == nil {
		env = make(map[string]string)
	}
	env["RUNTIME_VERSION"] = site.ShellRuntimeVersion
	env["HOST"], env["PORT"] = app.Host, fmt.Sprint(app.Port)
	err = s.repo.AttachAt(site, app, env, func() error {
		return applyManagedRuntime(ctx, "site-runtime", op)
	})
	if err != nil {
		return nil, err
	}
	s.audit.Record(actor, "app.create", "app", fmt.Sprint(app.ID), ip, ref)
	return app, nil
}

func runtimeSubdir(root, work string) (string, error) {
	if root == work {
		return "", nil
	}
	rel, e := filepath.Rel(root, work)
	if e != nil || !webpolicy.ValidPublicSubpath(rel) || filepath.Join(root, rel) != work {
		return "", fmt.Errorf("choose a directory under htdocs")
	}
	return rel, nil
}

func applyManagedRuntime(ctx context.Context, operation string, op *hostops.Runtime) error {
	message, err := hostops.Call(ctx, hostops.Request{Operation: operation, Runtime: op}, nil)
	if err != nil && message != "" {
		n := feedback.Public(fmt.Errorf("%s", message))
		if n.Code == "CHECK_INPUT" {
			n.Code = "RUNTIME_CONFIG"
		}
		return n
	}
	return err
}

func validRuntimePort(port int) bool { return port >= 1024 && port <= 65535 }

// Both create and edit derive the command from the registry's interpreter and
// the selected manager. Never forward environment secrets to package installers.
func prepareManagedRuntime(ctx context.Context, app *models.GoApp, op *hostops.Runtime) error {
	if !op.ValidEnvironment() {
		return fmt.Errorf("Check runtime variables. The optional port variable must be a unique environment name such as APP_PORT.")
	}
	if !validRuntimePort(op.Port) {
		return fmt.Errorf("use a runtime port from 1024 to 65535")
	}
	switch op.Restart {
	case "", "no", "on-failure", "always":
	default:
		return fmt.Errorf("choose no, on-failure or always for restart policy")
	}
	if app.Workers < 0 || app.Workers > 256 || app.Timeout < 0 || app.Timeout > 86400 {
		return fmt.Errorf("use 0–256 workers and a timeout of 0–86400 seconds")
	}
	manager := normalizeProcessManager(app.ProcessManager)
	switch manager {
	case "systemd":
		if app.Runtime != "python" && app.Runtime != "node" {
			return nil
		}
		manager = ""
	case "gunicorn", "uwsgi":
		if app.Runtime != "python" {
			return fmt.Errorf("Python is required for %s", manager)
		}
		op.Entry = normalizePythonProcessManagerEntryPoint(app.Runtime, manager, op.Entry)
		app.EntryPoint = op.Entry
		op.Timeout = app.Timeout
		if manager == "gunicorn" {
			op.WorkerClass = app.WorkerClass
		}
	case "pm2":
		if app.Runtime != "node" {
			return fmt.Errorf("PM2 requires Node.js")
		}
		op.ExecMode = app.ExecMode
		switch op.ExecMode {
		case "fork":
			app.Workers = 0
		case "", "cluster":
		default:
			return fmt.Errorf("choose fork or cluster for PM2")
		}
	default:
		return fmt.Errorf("unsupported process manager")
	}
	op.Manager = manager
	if manager != "" {
		op.Workers = app.Workers
	}
	setup := *op
	setup.Vars = nil
	jobs.Stage(ctx, "preparing runtime dependencies")
	digest, err := hostops.Call(ctx, hostops.Request{Operation: "runtime-prepare", Runtime: &setup}, nil)
	if err != nil {
		if manager == "" {
			manager = app.Runtime
		}
		return feedback.Failure("RUNTIME_PREPARE", fmt.Sprintf("Could not prepare %s.", manager), "Check the entry point, manager settings and availability of Python venv or npm.").WithAction("runtime-logs")
	}
	op.Requirements = digest
	if manager != "" {
		app.BinaryPath = manager
	}
	return nil
}
