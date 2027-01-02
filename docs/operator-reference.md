# DeployCP operator reference

See the [installation guide](https://saiarlen.github.io/deployCP/install.html) for a new server and the [upgrade runbook](upgrade-recovery.md) for an existing one.

## Resource Usage

In the [earlier Debian ARM64 lab](v1.2-validation.md#resource-measurements), Full averaged 39.85 MB of resident panel memory at idle. The controller and ingress peaked at 58.83 MB during a 15-minute test with 25,200 requests. These panel measurements exclude hosted services, app processes and installation workers. The whole Full guest averaged 588.16 MiB at idle.

Host resource planning depends on the workloads you enable:

- nginx static/proxy hosting is usually low overhead
- Go/binary apps depend mostly on the app itself
- Node, Python, PHP-FPM, pm2, gunicorn, uwsgi, Redis, MariaDB, PostgreSQL, and Varnish add their own memory and CPU requirements
- SQLite metadata storage is small for normal panel use, but activity/log retention and backups need disk planning

Suggested minimums:

| Use case | Suggested server |
|---|---|
| Panel plus light static or small Go apps | 1 vCPU, 1 GB RAM |
| Multiple dynamic apps or small databases | 1-2 vCPU, 2 GB RAM |
| Several production apps with DB/Redis/Varnish | 2+ vCPU, 4+ GB RAM |

These are practical starting points, not hard limits. Size the server for the hosted applications first, then add a small margin for DeployCP and host services.

## Supported Platforms

Release binaries are built for:

| Architecture | Target |
|---|---|
| `linux/amd64` | Standard x86_64 servers and VMs |
| `linux/arm64` | ARM64 servers (AWS Graviton, Oracle Ampere, etc.) |
| `linux/arm/v7` | 32-bit ARM (Raspberry Pi, etc.) |

The v1.2 systemd lab used Debian 12 ARM64. Building a binary for another target does not establish distribution or service compatibility. The installer auto-detects the package manager (`apt`, `dnf`, `yum`, `zypper`, `pacman`).

## Install Layout

```
/opt/deploycp/               release binary, scripts, assets, frontend and docs
/etc/deploycp/config.env     root-only settings and secrets
/var/lib/deploycp/           database, registry, runtimes, backups and generated files
/var/log/deploycp/           controller, system and web server logs
/run/deploycp/               controller, ingress and privileged helper sockets
/home/deploycp-sites/        tenant homes
```

Per-site layout:

```text
/home/deploycp-sites/<domain>/
├── .deploycp/                    # runtime tools and site metadata
│   └── managers/                 # manager tools and Python environments
├── htdocs/                       # nginx web root
└── logs/                         # optional application logs
```

Important:

- SSH user home points to `/home/deploycp-sites/<domain>`
- file manager root points to `/home/deploycp-sites/<domain>`
- nginx serves `/home/deploycp-sites/<domain>/htdocs`
- runtime-backed linked app services run with `htdocs` as their working directory
- the primary platform domain is treated as fixed after creation
- platform settings only allow editing the subpath inside `htdocs`, not the full absolute root path

Runtime-backed platform workflow:

1. Create the platform and choose its runtime type/version.
2. Upload or create the app files in `htdocs`.
3. Use Runtime Setup to choose the process manager, entry point/binary, and local bind port.
4. DeployCP writes the nginx proxy vhost and creates a named systemd service such as `deploycp-app-example-com.service`.
5. The worker checks that the site account owns the listener before switching the proxy.
6. Use the panel controls to manage the service. Runtime changes can briefly interrupt requests.

**Managed status pages**

Nginx serves three built-in pages without writing to the document root or depending on the panel, a running app or external assets.

| What visitors see | When | HTTP status |
| --- | --- | --- |
| Awaiting deployment | A Go, Node.js or Python site has no attached application service | 503 |
| Application unavailable | Nginx cannot connect to the configured app or PHP-FPM, or the upstream times out | 502 or 504 |
| Scheduled maintenance | Maintenance is enabled and the visitor has no IP exemption | 503 |

Once a service responds, the next request reaches it automatically. The app keeps its own error responses. Existing site access rules still apply. In **Security → Maintenance Access**, save an optional public message of up to 200 characters. Leave it blank for the standard text. The maintenance switch controls when the message is shown.

The [upgrade procedure](upgrade-recovery.md#managed-status-pages-in-v128) covers existing managed sites and manually edited Nginx files.

Operations workflow:

1. Open a platform's Operations tab.
2. Run a health check to record service, HTTP, SSL, and disk status.
3. Configure Git deploy with the repository URL, branch and optional SSH key. The first checkout needs an empty document root. Later syncs require a clean working tree and fast-forward history. For trusted Node.js or Go repositories, optionally select a [build preset and subfolder](separated-panel.md#managed-website-settings-in-v128). Existing sites keep the default of no build.
4. Trigger deploy from the panel, or from GitHub Actions using `deploycp deploy --platform <id-or-domain>`.
5. Restart the runtime from the panel, or from automation using `deploycp runtime restart --platform <id-or-domain>`.
6. Create and restore per-platform backups from the Operations tab. Choose files only or include attached MariaDB, PostgreSQL and Redis data. Restore files takes a safety backup, then replaces the document root. Use [Restore data](upgrade-recovery.md#platform-data-recovery) for eligible managed connections.
7. Repair Platform can recreate missing managed Nginx and systemd files. Review manually edited files separately.

For Python Flask/uWSGI, a minimal `htdocs` layout is:

```text
htdocs/
├── app.py
└── requirements.txt
```

with `requirements.txt` containing at least:

```text
flask
```

Then choose `uwsgi`, entry point `app:app`, and the app's local port in Runtime Setup.

## Architecture

Fresh Linux installations divide HTTP access, application state and host changes across separate service accounts and a socket-activated helper.

```text
Client → deploycp-ingress → deploycp controller → SQLite
                                  ↓
                         validated Unix socket request
                                  ↓
                         single-operation host helper
                                  ↓
                         site worker for tenant code
```

The controller authenticates requests, enforces role and platform access, and records operations. The helper verifies the peer, operation, target and ownership before making a host change. See [process boundaries](separated-panel.md) for the operation catalog and recovery limits.

### Key Source Locations

| File | Purpose |
|---|---|
| `main.go` | Entrypoint and CLI commands |
| `cmd/ingress/` | Unprivileged HTTP listener |
| `internal/hostops/` | Host request validation, service management and site workers |
| `internal/jobs/` | Persistent operation journal and locking |
| `internal/bootstrap/app.go` | Dependency wiring, routes |
| `internal/config/config.go` | Configuration and env loading |
| `internal/models/models.go` | Database schema (GORM models) |
| `internal/platform/linux/manager.go` | Linux adapter (systemd, useradd, nginx) |
| `internal/platform/dryrun/manager.go` | Dry-run adapter for local development |
| `internal/system/command_runner.go` | Safe command execution abstraction |
| `internal/system/nginx/generator.go` | Nginx config generation |
| `internal/services/platform_ops_service.go` | Per-platform health, deploy, alerts and repair |
| `internal/services/platform_backup.go` and `platform_archive.go` | Platform backup orchestration and archive processing |
| `internal/services/port_info_service.go` | Admin-only Settings Port Info data: managed runtime ports, port availability, and service usage |
| `internal/services/` | All business logic and provisioning |
| `frontend/templates/` | Jet HTML templates |

## CLI Commands

The installed CLI runs platform restart, Git sync, health checks and single-platform repair in a restricted process under the controller account. It passes the target and branch over standard input. These commands need administrator access to switch identities and a running host socket. Inventory and preview open SQLite read-only under the controller identity when launched with sudo. Full repair sends each validated request to the host worker separately.

```bash
# Start the controller and ingress
sudo systemctl start deploycp-host.socket deploycp deploycp-ingress

# Repair host defaults manually when needed. The installer handles first startup.
sudo deploycp bootstrap-host

# Read-only inventory and scope preview. No startup or migrations.
sudo deploycp inventory
sudo deploycp reconcile-managed --preview
sudo deploycp reconcile-managed --preview --platform 42

# Apply repair to a single platform, including its linked runtime
sudo deploycp reconcile-managed --platform 42

# Apply all managed repairs after reviewing the preview
sudo deploycp reconcile-managed

# Check host readiness (binaries, dirs, services, config)
sudo deploycp verify-host

# Restart one platform runtime without raw systemctl
sudo deploycp runtime restart --platform example.com

# Sync the configured Git repository and apply its restart policy
sudo deploycp deploy --platform example.com

# Override branch for one deploy
sudo deploycp deploy --platform example.com --branch main

# Run and persist a per-platform health check
sudo deploycp health-check --platform example.com
```

For CI/CD on the target host, `--platform` can be omitted when the working directory is inside a managed platform root, or supplied through `DEPLOYCP_PLATFORM`. `DEPLOYCP_BRANCH` can supply a branch override for `deploycp deploy`.

The Linux installer creates `/usr/local/bin/deploycp` as a managed wrapper around `/opt/deploycp/bin/deploycp`.

## Verification and Recovery

Start with the service state and the recent journal.

```bash
sudo systemctl status deploycp deploycp-ingress deploycp-host.socket --no-pager
sudo journalctl -u deploycp -u deploycp-ingress -n 100 --no-pager
sudo deploycp verify-host
sudo deploycp reconcile-managed --preview
```

- For platform drift, review the preview and operator edits. Repair a single platform first, then check its health. Bulk repair can leave earlier changes in place if a later step fails.
- For an interrupted update, retain the recovery journal. Follow the [recovery runbook](upgrade-recovery.md#updating) using `sudo bash scripts/linux/update.sh --recover-only` from the same verified replacement release outside the installed tree.
- For manual host defaults and transfer group repair, review changes before running `sudo deploycp bootstrap-host`. Locked accounts stay locked.
- To remove panel services and scheduled panel backups, run `sudo /opt/deploycp/scripts/linux/uninstall.sh`. Tenant accounts, sites, application services, databases, configuration, release files and logs remain. Arrange other backups first. Read [Retiring managed resources](upgrade-recovery.md#retiring-managed-resources) before permanent removal.

## Host Hardening

The fresh Linux installer configures the following host safeguards. From v1.2.2, updates also check the managed ProFTPD policy and sync the stock Fail2ban SSH jail to the detected SSH ports. After changing SSH ports yourself, use **Settings → Firewall → Sync SSH ports**. See [SSH protection](panel-security.md#ssh-protection).

- `fail2ban` is installed and enabled for `sshd`
- `logrotate` keeps DeployCP and platform logs from growing unbounded
- a daily backup job is written to `/etc/cron.d/deploycp-backup`
- backup archives are stored in `/var/lib/deploycp/backups`
- the stock nginx default site is disabled when it is the standard `/var/www/html` fallback
- DeployCP writes a managed nginx catch-all vhost that rejects unknown/deleted domains instead of serving the host default page

Backup behavior is controlled from `/etc/deploycp/config.env`:

```env
BACKUP_TARGET_DIR=/var/lib/deploycp/backups
BACKUP_RETENTION_DAYS=14
BACKUP_INCLUDE_DATABASES=true
BACKUP_RESTIC_ONLY=false
BACKUP_RESTIC_ENABLED=false
BACKUP_INCLUDE_SITE_CONTENT=true
BACKUP_INCLUDE_PLATFORM_LOGS=false
BACKUP_PRE_HOOK=
BACKUP_POST_HOOK=
```

See the [backup runbook](upgrade-recovery.md#scheduled-backups) for default local exports, encrypted-only retention and offline archive checks. Keep the restic password separate from the backup.

Manual backup:

```bash
sudo /opt/deploycp/scripts/linux/backup.sh
```

Per-platform archives live under `/var/lib/deploycp/panel-backups`. Scheduled host backups use `BACKUP_TARGET_DIR`.

A platform archive includes the site home, attached SQL dumps and Redis data. It omits private deploy keys, generated process manager tools and the npm cache. Host Nginx logs are outside the site home. Set `BACKUP_INCLUDE_PLATFORM_LOGS=true` on the scheduled host backup to include the host log directory.

**Restore files** makes a safety backup, validates the archive identity and replaces only the document root. Select **Restore** and choose **Data only** or **Files and data** to recover supported local databases and dedicated Redis instances. Pause writes first. Keep a protected host backup for the panel database, registry and host configuration. See [recovery procedures](upgrade-recovery.md).

Optional alert webhook:

```env
ALERT_WEBHOOK_URL=https://alerts.example.com/deploycp
```

DeployCP sends JSON only when a new alert opens. Existing alert records remain visible in the platform Operations tab even without a webhook.

## Platform Update Rules

DeployCP intentionally does not treat a saved platform edit as a full domain rename/migration workflow.

- the primary domain is locked after platform creation
- adding or managing extra domains is separate from changing the platform identity
- the platform settings screen only lets you change the path inside `htdocs`
- SSH/file manager root remains the platform root
- nginx web root remains under `htdocs`

This avoids unsafe partial renames where DB rows and nginx move but filesystem paths, users, SSL assets, or cache identity do not.

If the main domain was created incorrectly, the recommended operational flow is:

1. create a new platform with the correct domain
2. move the site content/data
3. verify DNS, SSL, runtime, and users
4. delete the old platform

## Varnish Behavior

The controller manages a shared policy include at `/etc/varnish/deploycp.d/deploycp.vcl`. The helper generates the include from the site registry, validates the resulting configuration and reloads Varnish. Purge one exact path and its query variants or clear the site and its aliases. Check traffic routing separately. A running Varnish service and enabled policy alone do not establish that traffic passes through the cache. A stopped or failed Varnish service allows policy removal after configuration validation. Enabling or purging requires the service to be active. Disable the policy before changing aliases, access rules, maintenance status or retiring the site.

## Database tools

Open Adminer through the authenticated panel for MariaDB or PostgreSQL. DeployCP starts the bundled PHP helper on demand on loopback. Keep that listener private. In **Settings → Security → Database tools**, choose access per engine, automatic credential use and optional 10-minute identity confirmation. Fresh installations require administrator access and manual database sign-in.
