package main

import (
	"context"
	"deploycp/internal/containers"
	"deploycp/internal/jobs"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"deploycp/internal/bootstrap"
	"deploycp/internal/config"
	"deploycp/internal/handlers"
	"deploycp/internal/hostops"
	"deploycp/internal/panelcli"
	"deploycp/internal/panellistener"
	"deploycp/internal/releasechannel"
	"deploycp/internal/restrictedtransfer"
	"deploycp/internal/services"
	"deploycp/internal/system"
	"deploycp/internal/version"
	"deploycp/internal/views"
)

func main() {
	if len(os.Args) == 4 && os.Args[1] == "panel-ip-init" && panelcli.Installed() {
		if e := hostops.EnableInitialPanelIP(hostops.PanelAccess{IP: os.Args[2], Port: hostops.DefaultPanelPort, Sources: strings.Split(os.Args[3], ",")}); e != nil {
			log.Fatal(e)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "purge-retired" {
		if len(os.Args) != 5 || os.Args[4] != "--confirm" {
			log.Fatal("usage: deploycp purge-retired SITE_ID PRIMARY_DOMAIN --confirm")
		}
		id, e := strconv.ParseUint(os.Args[2], 10, 32)
		if e != nil || id == 0 {
			log.Fatal("invalid site ID")
		}
		if e = hostops.PurgeRetired(context.Background(), uint(id), os.Args[3]); e != nil {
			log.Fatalf("retired site purge refused or incomplete: %v", e)
		}
		log.Printf("Purged retired platform %d", id)
		return
	}
	if len(os.Args) == 4 && os.Args[1] == "runtime-ready" {
		if err := hostops.RuntimeReady(os.Args[2], os.Args[3]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 4 && os.Args[1] == "runtime-guard" {
		if err := hostops.GuardRuntime(os.Args[2], os.Args[3]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) >= 3 && os.Args[1] == "runtime-exec" {
		log.Fatal(hostops.ExecRuntime(os.Args[2:]))
	}
	if len(os.Args) == 3 && os.Args[1] == "docker-relay-verify" {
		if err := hostops.VerifyRelay(os.Args[2]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "docker-route" {
		if e := containers.Gateway(os.Args[2]); e != nil {
			log.Fatal(e)
		}
		return
	}

	if len(os.Args) > 1 && os.Args[1] == "release-channel" {
		if err := releasechannel.Command(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "panel-ip-disable":
			if e := hostops.DisablePanelIP(); e != nil {
				log.Fatal(e)
			}
			return
		case "refresh-runtime-catalogs":
			if err := hostops.RefreshCatalogs(context.Background()); err != nil {
				log.Fatal(err)
			}
			return
		case "--version":
			fmt.Println(version.Release)
			return
		case "site-git", "site-git-publish", "site-git-revert", "site-git-clean":
			if err := hostops.GitWorker(os.Args[1]); err != nil {
				log.Fatal(err)
			}
			return
		case "site-prepare-manager":
			if err := hostops.ManagerWorker(); err != nil {
				log.Fatal(err)
			}
			return
		case "site-restore":
			if err := hostops.RestoreWorker(); err != nil {
				log.Fatal(err)
			}
			return
		case "site-files":
			if err := handlers.ServeSiteFiles(); err != nil {
				log.Fatal(err)
			}
			return
		case "prepare-adminer-files":
			cfg, err := config.Read()
			if err != nil {
				log.Fatal(err)
			}
			if err := services.PrepareAdminerFiles(cfg); err != nil {
				log.Fatal(err)
			}
			return
		case "exchange-release":
			if err := hostops.ExchangeRelease(); err != nil {
				log.Fatal(err)
			}
			return
		case panelcli.ExportWorker:
			if err := panelcli.ReceiveExport(bootstrap.DumpSnapshot); err != nil {
				log.Fatal(err)
			}
			return
		case "docker-relay":
			if err := containers.StartRelay(); err != nil {
				log.Fatal(err)
			}
			return
		case "docker-relay-connect":
			if err := containers.RelayConnector(); err != nil {
				log.Fatal(err)
			}
			return
		case "docker-worker":
			if e := containers.Worker(); e != nil {
				log.Fatal(e)
			}
			return
		case "docker-export":
			if e := containers.ExportAll(); e != nil {
				log.Fatal(e)
			}
			return
		case "host-action":
			if err := hostops.Serve(); err != nil {
				log.Fatal(err)
			}
			return
		}
	}
	if len(os.Args) == 2 && os.Args[1] == "--self-test" {
		if err := runSelfTest(); err != nil {
			fmt.Fprintln(os.Stderr, "deploycp self-test failed:", err)
			os.Exit(1)
		}
		fmt.Println("deploycp self-test ok")
		return
	}
	if handled, err := restrictedtransfer.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = strings.ToLower(strings.TrimSpace(os.Args[1]))
	}
	platformCLI := cmd == panelcli.Worker
	platformDefault, branchDefault, origin := os.Getenv("DEPLOYCP_PLATFORM"), os.Getenv("DEPLOYCP_BRANCH"), ""
	if platformCLI {
		req, err := panelcli.Read()
		if err != nil {
			log.Fatal(err)
		}
		cmd = req.Args[0]
		os.Args = append([]string{os.Args[0]}, req.Args...)
		platformDefault, branchDefault, origin = req.Platform, req.Branch, req.Directory
	}
	if cmd == panelcli.RetireWorker && len(os.Args) != 2 {
		log.Fatal("invalid retirement request")
	}
	if cmd == "teardown-managed" {
		if len(os.Args) != 3 || (os.Args[2] != "--preview" && os.Args[2] != "--confirm") {
			log.Fatal("usage: deploycp teardown-managed --preview | --confirm")
		}
		if os.Args[2] == "--preview" {
			fmt.Println("Inventory only. Confirmation permanently removes eligible managed resources. Linked resources may block retirement.")
			cmd = "inventory"
			os.Args = []string{os.Args[0], cmd}
		}
	}
	if cmd == "teardown-managed" && panelcli.Installed() {
		if err := panelcli.RunRetirement(); err != nil {
			log.Fatal(err)
		}
		return
	}
	var selected uint
	preview := false
	if cmd == "reconcile-managed" {
		fs := flag.NewFlagSet(cmd, flag.ExitOnError)
		fs.BoolVar(&preview, "preview", false, "show scope without applying changes")
		id := fs.String("platform", "", "restrict repair to one numeric platform ID")
		_ = fs.Parse(os.Args[2:])
		if fs.NArg() != 0 {
			log.Fatal("unexpected arguments to reconcile-managed")
		}

		fs.Visit(func(f *flag.Flag) {
			if f.Name == "platform" {
				n, e := strconv.ParseUint(*id, 10, strconv.IntSize)
				if e != nil || n == 0 {
					log.Fatal("--platform requires a positive platform ID")
				}
				selected = uint(n)
			}
		})
	}
	if cmd == panelcli.RepairDefaults && !platformCLI {
		log.Fatal("internal bootstrap operation requires the controller")
	}
	inspect := cmd == panelcli.SetupToken || cmd == "inventory" || preview || cmd == panelcli.VerifyState || cmd == panelcli.RepairDefaults
	batch := cmd == "reconcile-managed" && !preview && selected == 0
	if platformCLI && !inspect && !batch && !panelcli.Supported(cmd, selected) {
		log.Fatal("a single platform is required")
	}
	// Read-only callers without root privileges retain their existing access.
	// An installed root invocation must drop privileges before opening SQLite.
	handoff := batch || panelcli.Supported(cmd, selected)
	if inspect {
		handoff = os.Geteuid() == 0
	}
	if !platformCLI && handoff && panelcli.Installed() {
		if err := panelcli.Run(os.Args[1:], inspect); err != nil {
			log.Fatal(err)
		}
		return
	}
	if cmd == panelcli.RetireWorker {
		if err := panelcli.ReadRetirement(); err != nil {
			log.Fatal(err)
		}
		platformCLI = true
		cmd = "teardown-managed"
	}
	if cmd == "backup-databases" {
		if len(os.Args) != 5 {
			log.Fatal("usage: deploycp backup-databases ENV_FILE SQLITE_SNAPSHOT NEW_DIRECTORY")
		}
		if err := bootstrap.DumpLocalDatabases(context.Background(), os.Args[2], os.Args[3], os.Args[4]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if inspect {
		cfg, err := config.Read()
		if err != nil {
			log.Fatal(err)
		}
		cfg.App.Separated = platformCLI
		if cmd == panelcli.SetupToken {
			if len(os.Args) != 2 || !platformCLI {
				log.Fatal("usage: sudo deploycp setup-token")
			}
			if e := bootstrap.RotateSetupToken(cfg, os.Stdout); e != nil {
				log.Fatal(e)
			}
			return
		}
		if cmd == panelcli.VerifyState || cmd == panelcli.RepairDefaults {
			if !platformCLI {
				log.Fatal("panel state verification requires the controller")
			}
			if err := bootstrap.VerifyPanelState(cfg, os.Stdout); err != nil {
				log.Fatal(err)
			}
			if cmd == panelcli.RepairDefaults {
				if err := bootstrap.RepairFTPDefaults(cfg); err != nil {
					log.Fatal(err)
				}
			}
			return
		}
		if err := bootstrap.Inspect(cfg, os.Stdout, preview, selected); err != nil {
			log.Fatal(err)
		}
		return
	}
	switch cmd {
	case "", "serve", "server", "panel-controller", "bootstrap-host", "prepare-update", "teardown-managed", "verify-host", "reconcile-managed", "runtime", "deploy", "health-check":
	default:
		log.Fatalf("unknown command %q", cmd)
	}
	separated := cmd == "panel-controller"
	if separated {
		if err := panellistener.CheckController(); err != nil {
			log.Fatal(err)
		}
		cmd = "serve"
	}
	serve := cmd == "serve" || cmd == "server" || cmd == ""
	if serve && os.Geteuid() == 0 {
		log.Fatal("refusing to start HTTP as root, use the deploycp systemd service")
	}
	fresh := cmd == "bootstrap-host" && len(os.Args) == 3 && os.Args[2] == "--fresh"
	if cmd == "bootstrap-host" && len(os.Args) != 2 && (!fresh || !panelcli.Installed()) {
		log.Fatal("usage: deploycp bootstrap-host [--fresh] (fresh installations only)")
	}
	maintenance := cmd == "bootstrap-host" || cmd == "prepare-update" || cmd == "verify-host"
	hostOnly := maintenance && panelcli.Installed()
	if maintenance && !hostOnly {
		// An unpacked CLI uses the development layout. It must never replace
		// a managed SSH bridge or verify a different set of accounts.
		if _, err := os.Lstat("/opt/deploycp/.deploycp-v2"); !os.IsNotExist(err) {
			log.Fatalf("use the installed /opt/deploycp/bin/deploycp for %s", cmd)
		}
	}
	load := config.Load
	if separated || platformCLI || hostOnly {
		load = config.Read
	}
	cfg, err := load()
	if err != nil {
		log.Fatal(err)
	}
	cfg.App.Separated = separated || platformCLI || hostOnly
	if separated {
		cfg.App.Env = "production"
		if err := cfg.Validate(); err != nil {
			log.Fatal(err)
		}
	}
	if hostOnly && os.Geteuid() != 0 {
		log.Fatal("installed host maintenance requires root")
	}
	if !serve && cmd != "verify-host" && cmd != "prepare-update" {
		acquire := system.LockOperations
		if hostOnly && !fresh || platformCLI && cmd == "teardown-managed" {
			acquire = system.LockExistingOperations
		}
		lock, err := acquire(cfg.Database.SQLitePath)
		if err != nil {
			log.Fatal(err)
		}
		defer lock.Close()
	}
	if cmd == "teardown-managed" && platformCLI {
		if cfg.Features.PlatformMode == "dryrun" {
			log.Fatal("cannot retire an installed system in dry-run mode")
		}
		if err := bootstrap.VerifyPanelState(cfg, io.Discard); err != nil {
			log.Fatal(err)
		}
	}
	if cmd == "reconcile-managed" {
		if err := bootstrap.Inspect(cfg, io.Discard, true, selected); err != nil {
			log.Fatal(err)
		}
		if batch && platformCLI {
			if err := bootstrap.RepairInstalled(cfg, os.Stdout); err != nil {
				log.Fatal(err)
			}
			return
		}
	}
	var app *bootstrap.Application
	if hostOnly {
		if fresh {
			if _, err := os.Lstat(cfg.Database.SQLitePath); !os.IsNotExist(err) {
				log.Fatal("fresh bootstrap requires an absent database")
			}
		}
		if cmd == "verify-host" {
			if err := panelcli.Run([]string{panelcli.VerifyState}, true); err != nil {
				log.Fatalf("panel database verification failed: %v", err)
			}
		}
		if cmd == "bootstrap-host" && !fresh {
			if err := panelcli.Run([]string{panelcli.RepairDefaults}, true); err != nil {
				log.Fatalf("host bootstrap checks failed: %v", err)
			}
		}
		app = bootstrap.HostTools(cfg, fresh)
	} else if serve {
		app, err = bootstrap.BuildConfigured(cfg, true)
	} else {
		app, err = bootstrap.BuildMaintenance(cfg)
	}
	if err != nil {
		log.Fatalf("failed to initialize app: %v", err)
	}
	if app.DB != nil {
		if pool, e := app.DB.DB(); e == nil {
			defer pool.Close()
		}
	}
	switch cmd {
	case "", "serve", "server":
	case "runtime":
		if app.PlatformOps == nil {
			log.Fatalf("platform operations service unavailable")
		}
		if len(os.Args) < 3 {
			log.Fatalf("usage: deploycp runtime restart [--platform <id|domain>]")
		}
		subcmd := strings.ToLower(strings.TrimSpace(os.Args[2]))
		switch subcmd {
		case "restart":
			fs := flag.NewFlagSet("runtime restart", flag.ExitOnError)
			platformRef := fs.String("platform", platformDefault, "platform id, name, or domain")
			_ = fs.Parse(os.Args[3:])
			id, err := app.PlatformOps.ResolvePlatformID(*platformRef, origin)
			if err != nil {
				log.Fatalf("resolve platform failed: %v", err)
			}
			if err := app.PlatformOps.RestartRuntime(context.Background(), id, nil, "cli"); err != nil {
				log.Fatalf("runtime restart failed: %v", err)
			}
			fmt.Printf("runtime restarted for platform %d\n", id)
			return
		default:
			log.Fatalf("unknown runtime command %q (supported: restart)", subcmd)
		}
	case "deploy":
		if app.PlatformOps == nil {
			log.Fatalf("platform operations service unavailable")
		}
		fs := flag.NewFlagSet("deploy", flag.ExitOnError)
		platformRef := fs.String("platform", platformDefault, "platform id, name, or domain")
		branch := fs.String("branch", branchDefault, "branch override")
		_ = fs.Parse(os.Args[2:])
		id, err := app.PlatformOps.ResolvePlatformID(*platformRef, origin)
		if err != nil {
			log.Fatalf("resolve platform failed: %v", err)
		}
		result, err := app.PlatformOps.Deploy(context.Background(), id, *branch, nil, "cli")
		if result != nil && strings.TrimSpace(result.Output) != "" {
			fmt.Println(result.Output)
		}
		if err != nil {
			log.Fatalf("deploy failed: %v", err)
		}
		fmt.Printf("deploy completed for platform %d\n", id)
		return
	case "health-check":
		if app.PlatformOps == nil {
			log.Fatalf("platform operations service unavailable")
		}
		fs := flag.NewFlagSet("health-check", flag.ExitOnError)
		platformRef := fs.String("platform", platformDefault, "platform id, name, or domain")
		_ = fs.Parse(os.Args[2:])
		id, err := app.PlatformOps.ResolvePlatformID(*platformRef, origin)
		if err != nil {
			log.Fatalf("resolve platform failed: %v", err)
		}
		check, err := app.PlatformOps.CheckHealth(context.Background(), id, nil, "cli")
		if err != nil {
			log.Fatalf("health check failed: %v", err)
		}
		fmt.Printf("[%s] platform %d: %s\n", strings.ToUpper(check.Status), id, check.Message)
		if check.Status == "critical" {
			os.Exit(1)
		}
		return
	case "bootstrap-host":
		if app.HostLifecycle == nil {
			log.Fatalf("host lifecycle service unavailable")
		}
		result, err := app.HostLifecycle.Bootstrap(context.Background(), nil, "")
		if err != nil {
			log.Fatalf("bootstrap-host failed: %v", err)
		}
		for _, step := range result.Steps {
			fmt.Println(step)
		}
		return
	case "prepare-update":
		if app.HostLifecycle == nil {
			log.Fatalf("host lifecycle service unavailable")
		}
		result, err := app.HostLifecycle.PrepareUpdate(context.Background())
		if err != nil {
			log.Fatalf("prepare-update failed: %v", err)
		}
		for _, step := range result.Steps {
			fmt.Println(step)
		}
		return
	case "teardown-managed":
		if app.HostLifecycle == nil {
			log.Fatalf("host lifecycle service unavailable")
		}
		result, err := app.HostLifecycle.TeardownManaged(context.Background(), nil, "")
		if err != nil {
			log.Fatalf("teardown-managed failed: %v", err)
		}
		for _, step := range result.Steps {
			fmt.Println(step)
		}
		return
	case "verify-host":
		if app.PreflightService == nil {
			log.Fatalf("preflight service unavailable")
		}
		report := app.PreflightService.Run(nil)
		hasFailures := false
		for _, item := range report.Checks {
			fmt.Printf("[%s] %s: %s\n", strings.ToUpper(item.Status), item.Name, item.Detail)
			if item.Status == "fail" {
				hasFailures = true
			}
		}
		if hasFailures {
			os.Exit(1)
		}
		return
	case "reconcile-managed":
		if app.ReconcileService == nil {
			log.Fatalf("reconcile service unavailable")
		}
		if selected != 0 {
			if err := app.PlatformOps.RepairPlatform(context.Background(), selected, nil, "cli"); err != nil {
				log.Fatal(err)
			}
			fmt.Printf("repaired platform %d\n", selected)
			return
		}
		result, err := app.ReconcileService.Run(context.Background(), nil, "")
		if err != nil {
			log.Fatalf("reconcile failed: %v", err)
		}
		for _, step := range result.Steps {
			fmt.Println(step)
		}
		return
	default:
		log.Fatalf("unknown command %q (supported: serve, inventory, backup-databases, bootstrap-host, prepare-update, teardown-managed, verify-host, reconcile-managed, runtime restart, deploy, health-check)", cmd)
	}
	addr := fmt.Sprintf("%s:%d", app.Config.App.Host, app.Config.App.Port)
	log.Printf("%s running on %s", app.Config.App.Name, addr)
	if separated {
		ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
		defer cancel()
		renewed := make(chan struct{})
		go func() { defer close(renewed); app.RenewCertificates(ctx) }()
		err = panellistener.Control(ctx, addr, cfg.App.PanelRunAs, app.Fiber.Handler())
		cancel()
		<-renewed
		app.Dashboard.StopCollector()
		drain, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		if e := jobs.Drain(drain); e != nil {
			log.Print("Job drain timed out. Verify interrupted operations on restart.")
		} else if pool, e := app.DB.DB(); e == nil {
			pool.Close()
		}
	} else {
		err = app.Fiber.Listen(addr)
	}
	if err != nil {
		log.Fatalf("server stopped: %v", err)
	}
}

func runSelfTest() error {
	engine := views.NewEngine(&config.Config{})
	if err := engine.Load(); err != nil {
		return fmt.Errorf("load release templates: %w", err)
	}
	tmpDir, err := os.MkdirTemp("", "deploycp-self-test-")
	if err != nil {
		return fmt.Errorf("create temporary database directory: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	cfg := &config.Config{Database: config.DatabaseConfig{SQLitePath: tmpDir + "/deploycp.sqlite"}}
	db, err := bootstrap.NewDB(cfg)
	if err != nil {
		return fmt.Errorf("initialize temporary database: %w", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return fmt.Errorf("open temporary database handle: %w", err)
	}
	if err := sqlDB.Close(); err != nil {
		return fmt.Errorf("close temporary database: %w", err)
	}
	return nil
}
