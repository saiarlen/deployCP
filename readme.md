<p align="center">
  <strong>DeployCP</strong><br>
  Self-hosted Linux hosting and cloud management panel
</p>

<p align="center">
  <a href="https://github.com/saiarlen/deployCP/releases/latest"><img src="https://img.shields.io/github/v/release/saiarlen/deployCP?style=flat-square" alt="Latest Release"></a>
  <a href="https://github.com/saiarlen/deployCP/actions/workflows/release.yml"><img src="https://img.shields.io/github/actions/workflow/status/saiarlen/deployCP/release.yml?style=flat-square&label=build" alt="Build Status"></a>
  <img src="https://img.shields.io/badge/platform-linux-blue?style=flat-square" alt="Platform">
  <img src="https://img.shields.io/badge/go-1.26+-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go Version">
</p>

---

DeployCP v1.4 manages Linux sites, applications and services through a non-root web controller, a separate ingress executable and a socket-activated host worker. Each site has its own operating system account. Removing a platform retires its home directory for recovery.

The [v1.4 panel guide](docs/panel-ui.md) covers search, appearance, operation feedback and upgrade checks.

## Quick Start

New installations require a fresh Linux server with systemd. Managed v1.2 installations can upgrade through the signed release channel. For development builds use a disposable guest.

1. Choose a published v1.4 tag that includes `deploycp-install.sh`. Use a new private directory and the trusted official release source. The installer includes the public key and verifies the archive before extraction. See the [installation guide](docs/install.html) and [trust and recovery instructions](docs/upgrade-recovery.md#release-verification).
2. Replace the example tag below with the intended release. Omit `--profile minimal` for Standard, which adds PHP and MariaDB. [Full and Custom](docs/production-readiness.md#installation-profiles) are also available.

   ```bash
   tag=v1.4.3
   curl -fsSL --proto '=https' --proto-redir '=https' "https://github.com/saiarlen/deployCP/releases/download/$tag/deploycp-install.sh" -o deploycp-install.sh &&
   sudo DEPLOYCP_VERSION="$tag" bash deploycp-install.sh --profile minimal
   sudo deploycp verify-host
   ```

   For WordPress, select `--profile standard`. Starting with v1.2.1, fresh Debian and Ubuntu installs use the distribution's default PHP packages, including PHP-FPM and the matching CLI. On Ubuntu 26.04 this selects PHP 8.5. No separate PHP installation is needed. The installer checks the service and required extensions and registers the version in DeployCP. If the checks fail, resolve the reported package or service issue before continuing.

   From v1.2.2, if the installer reports a paused installation, fix the reported error and run `sudo bash deploycp-install.sh --resume` from the same private directory. It uses the original release and profile. See [interrupted installation recovery](docs/upgrade-recovery.md#resume-an-interrupted-installation) for offline recovery and AppArmor checks.

3. Open the installer's **HTTPS setup link** at `https://SERVER_IP:8103/setup` from the allowed IPv4 address. Enter the separate one-time token shown in the terminal. It expires after 60 minutes. If it expired or output was redirected, run `sudo deploycp setup-token` on the server to replace it. Never bypass a certificate warning.

   If direct HTTPS is unavailable, leave this tunnel open on your workstation and visit `http://127.0.0.1:2024/setup`. Use the SSH port shown in the installer output.

   ```bash
   ssh -N -L 2024:127.0.0.1:2024 user@your-server
   ```

4. Create the administrator and sign in. Keep the IP link or add a domain in **Settings → General**. Upgrades leave IP access off until you [enable it](docs/panel-security.md#panel-access-by-ip). Review [panel security](docs/panel-security.md) and configure a tested independent backup before hosting data. Preview service additions in **Settings → Services**.

The [Debian 12 ARM64 lab report](docs/v1.2-systemd-readiness.md) covers fresh installation, recovery, load and certificate renewal on specific local builds. The earlier kernel panic did not recur and its cause remains unknown. The ACME tests used an isolated CA. Public issuance and renewal remain unverified.

## What It Does

| Area | What DeployCP manages |
|---|---|
| **Platforms** | Create, update, delete websites and apps from a unified UI |
| **Site Users** | Real Linux users with restricted shells and scoped SSH access |
| **Runtimes** | Side-by-side Node, PHP, Python, Go versions with per-platform defaults |
| **Nginx** | Config generation, validation, reload, SSL termination, [site IP access](docs/panel-security.md#site-ip-access), cleanup |
| **SSL** | Let's Encrypt via Certbot, imported certificates, self-signed certs |
| **Processes** | Site-owned systemd services for linked application runtimes |
| **Cron** | Jobs run as the site owner through `/etc/cron.d` with generated wrappers that follow runtime changes |
| **Firewall** | Inspect UFW rules, adopt eligible external entries and manage per-source TCP or UDP access with SSH protection |
| **Databases** | MariaDB and PostgreSQL provisioning (create DB, user, grants, drop) |
| **FTP** | Virtual ProFTPD users with required TLS on new installations, scoped to htdocs or an existing subfolder |
| **Redis** | Dedicated managed instances with per-platform config |
| **Varnish** | Shared policy include, validation, reload and purges scoped to a website or path |
| **Logs** | Per-site Nginx access and error logs, runtime journal and service details |
| **Operations** | Per-platform health history, Git sync, deploy keys, backups, file recovery, alerts and repair |
| **Port Info** | Admin-only managed runtime port availability plus per-service CPU, RAM, and disk visibility |
| **Host Hardening** | Automatic firewall bootstrap, fail2ban, logrotate, backup cron, SSH-safe install flow |

### Docker hosting in v1.4.0

Fresh Full installations set up rootless Docker automatically. Select `docker` in Custom or use **Install Docker** in Settings → Services or the Docker creation form. Minimal, Standard and panel upgrades leave Docker unchanged. Create a Docker platform, upload a Compose project or Dockerfile, or select a public image. Under **Docker → Source and configuration**, select the project directory inside `htdocs`. DeployCP detects Compose files and Dockerfiles in subfolders. Review the validated snapshot before deployment. Configure per-service overrides and shared Compose variables under **Environment and storage**. The **Containers** list provides private PostgreSQL, MySQL and MariaDB tools and Redis diagnostics for supported images. The [Docker hosting guide](docs/docker-hosting.md) covers limits, health, project actions, backups and disaster recovery. Run trusted applications only.

### SSH tunnels in v1.4.0

Administrators can enable [TCP forwarding for a single site login](docs/separated-panel.md#ssh-forwarding-permissions) in **SSH/FTP**. Forwarding is off by default. For private Docker access, choose [Localhost only](docs/docker-hosting.md#localhost-only-with-ssh) when adding a relay, then allow that destination for the site user. Existing public relays keep their access rules.

### Managing services

Open **Settings → Services** to view installed units, check recent logs and change autostart. Starting or stopping a service affects it immediately. Autostart controls what happens on the next boot. The panel explains when a dependency prevents stopping a service or disabling autostart.

Existing and new dedicated local Redis connections appear automatically. Remove an instance through its connection settings. **Untrack** only removes a manually added entry and leaves the service installed. See [approving a custom service](docs/separated-panel.md#approving-a-custom-service) for host administrator setup.

Runtime cards show installed, ready and available versions. Clear **Show older maintained versions** to narrow each install menu to its first available series. This filter leaves installed versions, defaults and existing site selections unchanged. It only uses releases already offered by the catalog.

### Runtime Setup

Create the platform, upload the application to `htdocs`, then choose the entry point, version and a free loopback port. The service runs as the primary site account. A detached app keeps its files. Nginx responds with 503 until a working runtime is attached.

- **Python** runs a script directly or serves a WSGI callable through Gunicorn or uWSGI. A manager or a top-level `requirements.txt` triggers an isolated virtual environment. For a Flask app in `app.py` use `app:app`.
- **Node.js** runs a script directly or under PM2. Initial dependency setup uses npm with lifecycle scripts disabled. Existing modules are preserved.
- **Go and other binaries** require a ready-to-run executable for the server architecture.
- **PHP** uses an installed PHP-FPM version and a site-specific pool. Removing a managed runtime entry leaves system packages installed.

In **Settings → Services → Runtime Version Management**, choose **Add Version** to install a runtime. Node.js includes npm. DeployCP checks for missing runtime libraries and installs them automatically when the package manager can do so safely. Node.js and Go versions can run side by side. Changing a command default leaves each site on its selected version. Reconnect over SSH after an upgrade or version change to load the site’s selected CLI. See [platform access and recovery](docs/separated-panel.md#platform-access-and-recovery-in-v127).

DeployCP checks upstream catalogs daily. **Refresh catalogs** also updates APT or DNF metadata. Sites keep their existing versions until you switch them. Linux retains its system Python. Select a distribution interpreter or a standalone Python build for each site. For PHP, choose a CLI and FPM pair. Additional series marked **Build** compile in the background and run their own FPM service. Allow several minutes and keep the host up to date. See [runtime setup and offline installation](docs/separated-panel.md#runtime-setup).

## Production Readiness and Security

DeployCP is designed for real Linux servers and controlled multi-app hosting, but it should be operated with the same care as any root-level hosting control panel.

Production-oriented safeguards include:

- per-platform Linux users with restricted shells and scoped SSH access
- root-owned runtime environment files in `/var/lib/deploycp/registry`
- systemd-managed application services with bounded start/stop/restart controls
- runtime restart and deploy hooks exposed through `deploycp runtime restart` and `deploycp deploy`, so automation does not need raw `systemctl`
- one-click install/update writes a managed `/usr/local/bin/deploycp` wrapper that runs the installed release binary
- nginx config generation with validation before reload
- stale same-domain nginx config cleanup before writing a current vhost
- a managed nginx catch-all that rejects unknown/deleted domains instead of serving the host default page
- domain ownership checks before platform/domain creation
- CSRF protection, authenticated panel routes, session handling, and login rate limiting
- host hardening scripts for firewall, fail2ban, logrotate, and backups
- admin-only per-platform repair, backup/restore, deploy config, deploy execution, and runtime restart actions
- per-platform alert records for service down, SSL expiry/expiration, and high disk usage, with optional JSON webhook delivery

Security notes:

- DeployCP performs privileged host operations and should be installed only on servers you control.
- Use strong admin credentials and keep the panel behind trusted network access when possible.
- Treat private deploy keys as production secrets. Rotate them from the Operations tab when repository access changes.
- `ALERT_WEBHOOK_URL`, when configured, receives alert JSON for new alert events; secure that endpoint the same way you secure other operational webhooks.
- Public multi-tenant hosting with untrusted users should be treated as higher risk until the deployment has been independently audited.
- Review any manually edited Nginx, runtime or service files before assuming managed cleanup can repair them automatically.

## Resource Usage

In the [earlier Debian ARM64 lab](docs/v1.2-validation.md#resource-measurements), Full averaged 39.85 MB of resident panel memory at idle. The controller and ingress peaked at 58.83 MB during a 15-minute test with 25,200 requests. These panel measurements exclude hosted services, app processes and installation workers. The whole Full guest averaged 588.16 MiB at idle.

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

**Managed status pages in v1.2.8**

Nginx serves three built-in pages without writing to the document root or depending on the panel, a running app or external assets.

| What visitors see | When | HTTP status |
| --- | --- | --- |
| Awaiting deployment | A Go, Node.js or Python site has no attached application service | 503 |
| Application unavailable | Nginx cannot connect to the configured app or PHP-FPM, or the upstream times out | 502 or 504 |
| Scheduled maintenance | Maintenance is enabled and the visitor has no IP exemption | 503 |

Once a service responds, the next request reaches it automatically. The app keeps its own error responses. Existing site access rules still apply. In **Security → Maintenance Access**, save an optional public message of up to 200 characters. Leave it blank for the standard text. The maintenance switch controls when the message is shown.

The [upgrade procedure](docs/upgrade-recovery.md#managed-status-pages-in-v128) covers existing managed sites and manually edited Nginx files.

Operations workflow:

1. Open a platform's Operations tab.
2. Run a health check to record service, HTTP, SSL, and disk status.
3. Configure Git deploy with the repository URL, branch and optional SSH key. The first checkout needs an empty document root. Later syncs require a clean working tree and fast-forward history. For trusted Node.js or Go repositories, optionally select a [build preset and subfolder](docs/separated-panel.md#managed-website-settings-in-v128). Existing sites keep the default of no build.
4. Trigger deploy from the panel, or from GitHub Actions using `deploycp deploy --platform <id-or-domain>`.
5. Restart the runtime from the panel, or from automation using `deploycp runtime restart --platform <id-or-domain>`.
6. Create and restore per-platform backups from the Operations tab. Choose files only or include attached MariaDB, PostgreSQL and Redis data. Restore files takes a safety backup, then replaces the document root. Use [Restore data](docs/upgrade-recovery.md#platform-data-recovery) for eligible managed connections.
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

## Documentation

| Document | Description |
|---|---|
| [Installation Guide](docs/install.html) | Step-by-step install, prerequisites, post-install checklist |
| [Operations Guide](docs/operations.html) | Platform lifecycle, runtime management, service control |
| [Troubleshooting](docs/troubleshooting.html) | Common issues, recovery procedures, log locations |
| [Guide overview](docs/index.html) | Installation and server layout |
| [Recovery runbook](docs/upgrade-recovery.md) | Backup scope, restore, updates and rollback |
| [Service boundaries](docs/separated-panel.md) | Supported operations and restrictions |
| [Stabilization report](docs/stabilization.md) | Earlier validation and changes |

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

The controller authenticates requests, enforces role and platform access, and records operations. The helper verifies the peer, operation, target and ownership before making a host change. See [process boundaries](docs/separated-panel.md) for the operation catalog and recovery limits.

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
- For an interrupted update, retain the recovery journal. Follow the [recovery runbook](docs/upgrade-recovery.md#updating) using `sudo bash scripts/linux/update.sh --recover-only` from the same verified replacement release outside the installed tree.
- For manual host defaults and transfer group repair, review changes before running `sudo deploycp bootstrap-host`. Locked accounts stay locked.
- To remove panel services and scheduled panel backups, run `sudo /opt/deploycp/scripts/linux/uninstall.sh`. Tenant accounts, sites, application services, databases, configuration, release files and logs remain. Arrange other backups first. Read [Retiring managed resources](docs/upgrade-recovery.md#retiring-managed-resources) before permanent removal.

## Host Hardening

The fresh Linux installer configures the following host safeguards. From v1.2.2, updates also check the managed ProFTPD policy and sync the stock Fail2ban SSH jail to the detected SSH ports. After changing SSH ports yourself, use **Settings → Firewall → Sync SSH ports**. See [SSH protection](docs/panel-security.md#ssh-protection).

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

See the [backup runbook](docs/upgrade-recovery.md#scheduled-backups) for default local exports, encrypted-only retention and offline archive checks. Keep the restic password separate from the backup.

Manual backup:

```bash
sudo /opt/deploycp/scripts/linux/backup.sh
```

Per-platform archives live under `/var/lib/deploycp/panel-backups`. Scheduled host backups use `BACKUP_TARGET_DIR`.

A platform archive includes the site home, attached SQL dumps and Redis data. It omits private deploy keys, generated process manager tools and the npm cache. Host Nginx logs are outside the site home. Set `BACKUP_INCLUDE_PLATFORM_LOGS=true` on the scheduled host backup to include the host log directory.

**Restore files** makes a safety backup, validates the archive identity and replaces only the document root. Select **Restore** and choose **Data only** or **Files and data** to recover supported local databases and dedicated Redis instances. Pause writes first. Keep a protected host backup for the panel database, registry and host configuration. See [recovery procedures](docs/upgrade-recovery.md).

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

## Local Development

Use Go 1.26.12 and Node.js 22 with npm on the development machine. Run setup as a regular user. It downloads Go modules, builds the browser assets and preserves any existing `.env`. Review its paths before starting.

```bash
bash scripts/setup.sh
PLATFORM_MODE=dryrun go run .
```

The example configuration binds to loopback on port 2024. Dry-run mode simulates host operations. The application still writes local SQLite, generated files and logs. Use disposable data and keep secrets out of source control.

```bash
go test ./...
go vet ./...
bash tests/profiles.sh
```

Run `bash tests/isolated-linux.sh` from the checkout with a local Docker engine and populated Go module cache. Package preparation requires network access on a cold build. For real systemd, backup recovery, traffic and isolated ACME checks, follow the [disposable VM guide](tests/vm/README.md). Never run the guest scripts directly on a live server.

## Technology Stack

| Component | Technology |
|---|---|
| Language | Go 1.26+ |
| Web Framework | [Fiber](https://gofiber.io) |
| ORM | [GORM](https://gorm.io) |
| Database | SQLite |
| Templates | [Jet](https://github.com/CloudyKit/jet) |
| Frontend | Go/Jet forms, Vue 3, TypeScript, Vite, Tailwind CSS, Lucide, ECharts and Monaco, all served locally |

Run `bash tools/frontend/build.sh` after template or dependency changes. It installs the versions pinned in `tools/frontend/package-lock.json` and regenerates `frontend/assets/vendor/`. Commit the manifests, build script and source files. Git ignores the generated directory.

Release archives include the browser libraries, styles, Monaco editor, workers and licenses. The installed panel can serve them without Node.js, npm or a CDN. Initial package installation, online updates, public certificate issuance and remote Git repositories still need access to their respective services.

## Release Process

The [release workflow](.github/workflows/release.yml) has two stages.

1. Five read-only jobs run in parallel. One checks the signed release channel, Go tests, vet, shell syntax and profiles. Another verifies Go modules and scans advisories. Three isolated builders each generate the pinned frontend, build one Linux package (AMD64, ARM64 or ARMv7) and test both packaged executables, using QEMU for cross-built binaries.
2. After all five jobs pass on a tag, a fresh runner checks the three archives, checksums and matching installers and channel files. Only the signing step receives the release key. The runner publishes the signed assets without executing the packages. Manual branch runs stop after the first stage and leave one test artifact per target.

Run race tests, benchmarks and Docker integration checks locally using the [verification guide](docs/stabilization.md#how-to-repeat-the-checks). These checks are outside the release workflow.

Local builds require Go, Node.js with npm, Python 3 and the target C compiler. Use `DEPLOYCP_TEST_RELEASE=1` on Linux with QEMU user-mode emulation and the matching target libraries for cross-architecture checks.

```bash
# Build only Linux ARM64
VERSION=v1.4.3 DEPLOYCP_TEST_RELEASE=1 bash scripts/linux/build-release.sh arm64

# Build all three targets
bash scripts/linux/build-release.sh
```

For signing key replacement, repository moves and policy renewal, follow the [recovery runbook](docs/upgrade-recovery.md#key-rotation-and-repository-migration). Only the regular release key belongs in GitHub Actions. Keep the recovery private key offline.

Archives and checksums go into `dist/`. Local signing is optional. See [signature verification and key setup](docs/upgrade-recovery.md#release-verification) before using any package.

## Contributing

1. Fork the repository
2. Create a feature branch: `git checkout -b feature/my-change`
3. Run in dry-run mode to test: `PLATFORM_MODE=dryrun go run .`
4. Run `go test ./...` and `go vet ./...`
5. Submit a pull request
