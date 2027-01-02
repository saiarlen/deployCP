# Docker hosting in DeployCP v1.4.4

Docker is optional on new and upgraded managed Linux installations. It is intended for a single server running applications you trust. All managed projects share one rootless Docker engine and its build cache. Use separate hosts for mutually untrusted workloads. Treat a Dockerfile, Compose commands, base images and build dependencies as code.

## Ship a change

1. Save the files in File Manager, upload them over SSH, or finish syncing your Git checkout. **Deploy latest changes** reads the selected folder on the server. It does not fetch a remote branch.
2. Open the application’s **Docker** tab and click **Deploy latest changes**. The current release continues serving traffic during review.
3. Check the folder, HTTP target, services, variable names and file changes. The review compares the captured project with the active release, including additions, deletions and changes to file content or permissions. It lists up to 20 paths. A file can be in the project but excluded from the image by the build context, Dockerfile or `.dockerignore`.
4. Click **Confirm deployment**. Watch the build and health checks, then verify the active release. A build that fails before activation leaves the prior containers in place. If activation fails, check the recovery result before retrying. Rollback does not undo writes to a database or named volume.

The file date hint is advisory. Uploads can preserve old timestamps. Use **Review files again** after any further edits. A new review replaces the previous pending version. A changed live release requires a fresh review. For projects that use only registry images, update the image reference instead of editing local application files.

## Enable hosting

Back up the server first. Allow disk space for packages, images, build contexts and backups. Hosting requires systemd, cgroup v2, user namespaces and subordinate UID/GID ranges.

| Installation | How to enable Docker |
| --- | --- |
| Fresh Full | Setup runs automatically. Check the Docker row in the installation summary. |
| Fresh Custom | Select Docker in the terminal checklist or include `docker` in `DEPLOYCP_COMPONENTS`. |
| Minimal, Standard or existing panel | Open **Settings → Services → Docker hosting** as an administrator. Choose **Check installation** if needed, then **Install Docker**. |
| New Docker platform | Select Docker and choose **Install Docker** if prompted. Creating a platform alone does not install packages. |

For a panel installation, type `INSTALL` to confirm and wait for the job. A ready host displays Engine, Compose and Buildx versions. Upgrading DeployCP or expanding the native services profile leaves Docker unchanged.

DeployCP uses the host's APT sources on Ubuntu and Debian or DNF on RHEL, CentOS Stream and Fedora. Rocky Linux and AlmaLinux use Docker’s CentOS packages where compatible. A new engine needs network access to the distribution repositories and `download.docker.com`. DeployCP checks the Docker signing key fingerprint, adds the signed stable package source, installs Docker CE and rootless dependencies, and masks the system Docker service and socket. The private engine runs under `deploycp-docker` with user lingering and delegated cgroups. Keep its socket private.

On SELinux hosts the Docker installer loads the `deploycp_route` module, labels the gateway socket and managed log directories, and starts the gateway in its own domain. It needs the distribution's container policy and policy management tools. Keep SELinux enforcing. If Nginx returns 502, check `systemctl status deploycp-container@ID.socket`, the corresponding service journal, and the host audit log. Replace ID with the numeric platform ID. A clean install should report no denials for Nginx or the gateway.

A compatible installation supplies Engine 28 or newer, rootless extras, Compose and Buildx. DeployCP uses those binaries for a separate rootless engine. It leaves existing containers and the system daemon alone. If conflicting packages, repositories or units are present, review them before retrying. Do not remove a working engine to force installation.

If the panel installer itself was interrupted, use its normal `--resume` procedure. A Docker setup failure alone allows the panel to finish with a warning. Correct any package manager errors and retry **Install Docker**. An interrupted Docker package transaction keeps a private checkpoint in `/etc/deploycp/docker-install.pending`. Leave it and the managed system service masks in place during recovery. Check user namespace restrictions, AppArmor or SELinux logs and the systemd user manager if the engine fails to start. Preserve host enforcement policies.

## Deploy a project

Choose **Docker → New Docker app** or **Platforms → New platform → Docker**. Create a domain and site account. Upload source to `htdocs` through File Manager or Git, or use a public image. Source uploads do not activate a release. Configure DNS and certificates using the existing domain and SSL controls.

Open **Docker → Deployment → Source and configuration**. Use **Project directory** to choose the folder containing the configuration file. Existing deployments keep their saved directory. Projects from earlier versions use `htdocs/`. A new site selects a single detected folder automatically. When several folders match, choose one explicitly, even if one is `htdocs/`. Use **Rescan folders** after uploading files.

For example, if you uploaded `htdocs/apps/shop/compose.yaml`, select **htdocs/apps/shop** and leave **Source** on **Auto-detect**. A build path of `./api` then uses `htdocs/apps/shop/api/Dockerfile`. Only the selected folder is included in the Docker snapshot. Keep build contexts inside it. Rebuild and recovery use the saved snapshot.

* Auto-detect prefers one Compose file over a Dockerfile in the same directory. If multiple Compose files exist, select one explicitly. Review the resolved file and HTTP target before deploying.
* The scan looks up to 12 folders deep and skips hidden directories, `node_modules` and `vendor`. If needed, choose **Enter a path…** and enter a relative folder such as `apps/shop`. Use non-hidden names with letters, numbers, spaces, dots, underscores or hyphens. Paths are limited to 255 bytes. Symbolic links are rejected.
* Switching folders keeps the same Docker project and named volumes. The form resets inherited service, port, health path, job, optional service, storage path and automatic recovery settings. Values you edited stay in the form. Review them and replace or clear saved panel variables. The same rule applies when switching between project files and a registry image or changing the image repository. Changing a tag or digest within a repository retains saved variables. Create a separate site for an independent application.

Choose one input.

| Source | What to specify |
| --- | --- |
| Dockerfile | A Dockerfile in the selected directory and one HTTP port. A single literal EXPOSE can supply the port. |
| Compose | `compose.yaml`, `compose.yml`, `docker-compose.yaml` or `docker-compose.yml`. Choose the file explicitly if multiple Compose files exist. Select the HTTP service if the target is ambiguous. |
| Registry image | A public image reference and its HTTP port. Prefer an immutable digest. |

The app must listen on its container network interface. For a single image or Dockerfile, use the persistent directory field to attach one named volume. For Compose, declare every persistent path, including image-defined volumes. For example, set the HTTP service to `web`, the container port to `80` and the health path to `/` for this example.

```yaml
services:
  web:
    image: nginx:alpine
    expose: ["80"]
  cache:
    image: redis:7-alpine
    volumes: ["cachedb:/data"]
volumes:
  cachedb: {}
```

Compose support is intentionally restricted. Use local build directories containing a Dockerfile, literal values, simple commands, health checks, dependency conditions and short named-volume syntax. Host binds, privileged options, devices, extra published services, external volumes, custom networks, includes, aliases, substitutions outside service environment values and arbitrary host options are rejected. Use internal service names between containers. DeployCP assigns the public-facing service a loopback port and routes Nginx through a per-project systemd socket. It does not open a firewall port for the application. For WebSockets, save `websocket on;` in the site's Vhost directives and test an upgrade through Nginx.

Remove a top-level `name:` field from your Compose file before validating. DeployCP assigns the Compose project name.

Use up to 24 services and 32 volumes. Source snapshots support up to 1 GiB and fewer than 50,000 entries. Remove symlinks, hard links and special files. The snapshot excludes Git metadata, .env files, .ssh directories and common private key files. Check the source yourself for credentials in other files. Do not put secrets in build arguments, command strings or application logs.

Set CPU, RAM and process limits per service. These limits do not cap the builder, disk consumption or the aggregate for the entire project. Configure optional services and one-time jobs by name. Provide a local HTTP path returning a 2xx response without redirects. If left blank, the panel sends a HEAD request to the application root and accepts 2xx through 4xx as evidence of HTTP reachability. Use a dedicated readiness path to verify application health. Select **Review deployment**, inspect the service list and HTTP target, then **Confirm deployment**. For multi-service projects DeployCP proposes a target only when it recognizes one unambiguous HTTP candidate. If several match, enter the service explicitly. Revalidate after changing files or settings. Keep traffic in maintenance during data migrations.

## Connect a Python app to a private database

Save the file as `compose.yaml` alongside the Dockerfile. Select `compose.yaml` explicitly as the source, then choose `web` as the HTTP service and `8000` as the port. The Dockerfile in this example starts an app listening on `0.0.0.0:8000`. The app reads the five `DB_` variables and retries until PostgreSQL accepts connections. Adapt the variable names to the framework. This example creates a new project database in its own volume, independent of the server's managed databases.

```yaml
services:
  web:
    build: .
    environment:
      DB_HOST: db
      DB_PORT: "5432"
      DB_NAME: shop
      DB_USER: shop
      DB_PASSWORD: "${DB_PASSWORD}"
  db:
    image: postgres:17
    environment:
      POSTGRES_DB: shop
      POSTGRES_USER: shop
      POSTGRES_PASSWORD: "${DB_PASSWORD}"
    volumes: ["shopdata:/var/lib/postgresql/data"]
volumes:
  shopdata: {}
```

Before validation, open **Source and configuration → Environment and storage**.

* Enter `DB_PASSWORD=` followed by a unique generated password in **Shared Compose variables**. DeployCP replaces `${NAME}` only in Compose environment values. A service receives only values it references. Names are case sensitive. Defaults, nested expressions and reading the host environment are unsupported.
* In **Service overrides**, enter one literal value per line. For example, `web.LOG_LEVEL=info` affects only the web service. A bare `LOG_LEVEL=info` applies to the primary HTTP service. Overrides take precedence after substitution. Both fields together allow 16 KiB.
* The editor updates individual variables. Use **Add variable** or bulk edit with one assignment per line. Leave a saved field blank to keep it, use **Remove** to delete it or enter an explicit empty assignment in bulk edit. **Replace both lists** discards omitted names. A new directory requires replacement or explicit clearing when the old project had saved variables. **Clear all saved panel variables** removes them from the next snapshot. Remove any required references first. The release stores values encrypted. The panel displays saved names only. The snapshot review lists the proposed names separately from the active configuration. Review all services and references before deploying a new snapshot with saved secrets.
* The database image initializes a new volume on first start. Updating panel variables alone does not rotate a password on an existing volume. Coordinate credential changes in the database and application. For production, provision a separate least-privilege application login instead of sharing the initialization account used in this example.

## Manage a container database

Open the platform's **Docker → Containers** list. For running services using the official `postgres`, `mysql` and `mariadb` images, select **Manage database**. For `redis`, select **Redis diagnostics** to run `INFO`. Custom images, builds and one-time jobs are excluded. Validate and deploy a new snapshot if the existing release predates service detection. Keep database ports unpublished.

Access requires website permission and the corresponding database tool policy in **Settings → Security**. MySQL follows the MariaDB setting. Identity reconfirmation also applies. Use the database's own credentials over the HTTPS panel. Automatic login is unavailable for container databases. PostgreSQL requires the configured `POSTGRES_USER` (default `postgres`) and `POSTGRES_PASSWORD`. Leave Redis credentials blank only if authentication is disabled. Use **Clear session** after use.

* List tables, preview up to 100 rows, or run SQL with the submitted login's privileges. PostgreSQL lists tables in `public`. Results stop at 32 KiB. Use the editor for other schemas and complex identifiers.
* Export SQL up to 256 MiB. Import trusted plain SQL files up to 3 MiB. Larger exports require a separate restore procedure. Back up first. Imports and queries can change data, and failure or timeout may leave partial changes. Verify the database before retrying.
* Each operation checks the active release and runs the image's own client inside the verified service on its default loopback port. Use maintained images with a shell, the standard service account, and matching client and dump tools. PostgreSQL needs `psql` with `\restrict` support. Operations have a 90-second worker timeout. Reopen the tool after changing deployments.
* Keep deployment backups in addition to logical exports. Protect downloaded SQL as sensitive data. Panel audit events record the operation, target and outcome. Database servers can have their own statement logs.

## Docker TCP relays

An administrator can open **Docker → Networking → TCP relays** on a managed Linux host. The service table lists TCP ports from the active Compose release and the container image. Services stay private until an administrator enables a relay. Keep secondary host port mappings out of Compose.

### Localhost only with SSH

1. Choose **Add relay** for a running service. For MySQL, choose `db`, use container port `3306` and set **Server port** to an unused port such as `13306`.
2. Keep **Access → Localhost only** and select **Enable relay**. Check **Settings → Port Info** for `127.0.0.1:13306`. This mode creates no firewall rule. Keep the port closed on the provider firewall.
3. Go to the same platform’s **SSH & FTP → SSH users**. Expand **TCP forwarding** for the intended user, check **Allow local TCP forwarding**, select the Docker destination and save. Reconnect using a new SSH session.
4. Expand **TCP forwarding** again and select **Copy tunnel**. Run the command on the client machine. The example below uses SSH port `7722` and a different client port `13307` in case `13306` is busy there. Replace the username, server and SSH port with your own values.

```sh
ssh -p 7722 -NT -o ExitOnForwardFailure=yes -L 127.0.0.1:13307:127.0.0.1:13306 siteuser@server.example
```

Keep SSH running. In another terminal on that client, test an actual database login.

```sh
mysql --protocol=TCP -h 127.0.0.1 -P 13307 -u appuser -p
```

The first port belongs to the client. The second port is the relay on the DeployCP host. Use the exact IPv4 address `127.0.0.1` as the destination. OpenSSH checks the literal address. A listening client socket alone does not verify permission or database connectivity.

Local processes on the DeployCP host can reach the listener. Keep database authentication and service permissions in place. See [SSH forwarding permissions](separated-panel.md#ssh-forwarding-permissions) for other services and limits.

### Allowed IPv4 clients

1. Choose **Add relay** on a running service. For MySQL, select `db` and enter container port `3306`. An undeclared port must also accept a live connection from the container network.
2. Choose a free external port such as `13306`. The dashboard checks runtime assignments, existing reservations, SSH, UFW and a host IPv4 bind. Use a port from 1024 through 65535 excluding the panel ports.
3. Choose **Access → Allowed IPv4 clients** and enter one to sixteen IPv4 addresses or networks as seen by the server. Separate them with commas or new lines. For example, `192.168.1.1/24` covers the whole `192.168.1.0/24` network. Private addresses require a routed private connection. The relay rejects an empty list and `/0`.
4. Select **Enable relay**. Check **Settings → Port Info** and **Settings → Firewall**. If the server has a provider firewall, allow only the same sources there on TCP `13306`. Leave host port `3306` closed.
5. Connect to the server's direct IP or DNS name on port `13306`. Use a dedicated database account and configure verified TLS on the database and client. The relay forwards TCP bytes and supplies no authentication or encryption. The service sees the relay as its peer.

Direct IPv4 access requires active UFW with a default incoming policy of deny or reject, systemd credentials, util-linux `nsenter` and the managed rootless engine. DeployCP refuses conflicting port rules. It writes one marked UFW rule per source and verifies the group before starting the listener. The listener independently filters original client IPs. A connector in the rootless engine network namespace verifies the active project and running container before sending data. Docker's normal HTTP gateway remains separate.

### Changes and recovery

Existing direct relays keep their access mode after an upgrade. To change modes, create and test a new relay on a different port, then remove the old one. Changing the destination or disabling a localhost relay revokes its SSH grants. Saving an unchanged destination keeps existing tunnels open. Review them again after enabling it.

Relays follow service restarts and redeployments within the same project directory. Switching to another folder or between a folder and a registry image disables the previous relays and removes their managed rules. The external ports stay reserved. Check the new service, target port and allowed clients before enabling a relay again. Validation checks TCP connectivity only. Use a database client to verify authentication and TLS.

**Edit** changes the target port or source list and interrupts existing connections. If another administrator changes the relay, refresh and review the latest settings. If an active edit fails during setup, check its status and sources before enabling it again. To change the external port or service, create a new relay and remove the old one. **Disable** closes connections, withdraws managed rules and keeps the port reserved. **Remove** releases it. Disabling the platform disables its relays. Removing the deployment or purging the project removes them. Relay settings belong to the host and do not travel in project snapshots. Review them separately after a server restore.

A suspended relay retries after a service restart or recreation. During automatic restarts, systemd retains the listening socket. A TCP handshake alone does not confirm that the database is ready. Test with a database client from an allowed address. Check the service, its TCP listener and the journal for `deploycp-relay-13306.service` if it stays suspended. If the dashboard reports a firewall mismatch or pending cleanup, review UFW first. DeployCP refuses to remove a changed or ambiguous marked rule. Retry removal from the owning application after resolving the conflict.

Before production rollout, test an allowed client with a real query such as `SELECT 1` and check that an unlisted client cannot connect. Repeat after recreating the service and after a host reboot. Confirm that disabling closes a live session, that a stopped runtime still blocks its assigned port, and that unrelated firewall rules remain unchanged.

## Docker workspace

Open **Docker** in the sidebar. **Applications** lists the projects your account can access. The site check, TLS certificate and Docker status are separate. Totals exclude samples older than three minutes. Missing CPU or memory measurements display a dash. Use **Refresh Docker** to check the latest recorded samples.

**Containers** loads live service information for up to eight projects per page. Expand a service for uptime, I/O and process details. Open its action menu to view its logs or manage its state. Use **Resources** to choose an application and view its last hour, six hours or day of CPU and memory samples.

Select an application to manage it. The **Deployment**, **Networking** and **Recovery** tabs are available to administrators. **Logs** separates deployment output from individual services and **All services**. Choose **Live** to refresh while visible. Scroll up to pause automatic scrolling. Turn Live off to stop refreshes. **Website logs** covers the host web server.

The preview merges container timestamps and shows the latest 100, 500 or 1,000 lines, up to 32 KiB. Level and text filters, **Copy** and **Save filtered view** apply to this preview. **Download range** exports retained logs for the selected container or all current services grouped by service. This gzip download ignores preview filters and is limited to 256 MiB before compression. Use shorter dates for larger exports. Calendar days follow the panel timezone. Docker timestamps are UTC.

For a full day of Nginx traffic, select **nginx** in **Logs**, choose **Today** or set both **Custom dates** fields to the day you want, then choose **Download range**. **All retained** includes everything still available for the selected container. If a large preview times out, **Download range** can still run with a longer timeout. Recreating a container can discard its earlier logs. **Deployment** supports the same periods for its latest 32 KiB of saved build and deployment output. New deployment lines are dated when Compose output is recorded. Select **All retained** for older undated output.

### Read-only SSH commands

Reconnect with a restricted site SSH account after updating. In an interactive session on an active Docker site, run

```sh
deploycp status
deploycp logs
deploycp logs --service app --follow
deploycp logs --service nginx --since 24h --tail 500
```

These commands use the login's site identity and return bounded tails. Follow polls every three seconds and can skip lines during bursts. Stop it with Ctrl+C. The shell cannot choose another project or use this channel to control the engine. Only give site SSH accounts to people trusted with the site's application logs.

When a restore is interrupted, **Recovery** shows the eligible backups. After a routing or firewall cleanup failure, use **Repair routing** only after correcting the cause. Reapplying the saved state can restart services.

## Operate and monitor

* Administrators manage deployment, recovery, logs and removal. Site managers can view logs and start, stop or restart services. Assigned users can view scoped status and history.
* **Start all**, **Stop all** and **Restart all** apply to the current project. Restart skips intentionally stopped services and completed jobs. Stopping a dependency warns about active dependents and requires a separate admin override. In **Docker → Applications** or **Settings → Services**, administrators can select up to 50 managed projects for a bulk action. Unregistered workloads stay outside these actions.
* **Pull images** refreshes the cache. **Rebuild current release** uses the active release’s saved files and current cached images. **Redeploy current release** reuses the pinned release. Both are under **Advanced release actions**. Use a new snapshot for changed source. Rollback selects a previous pinned deployment and keeps existing volume data. Retention covers the three most recent deployments. Schema changes need their own recovery plan.
* **Running** indicates incomplete health coverage. **Healthy** requires configured checks for the required services. A missing or unhealthy required service blocks routing. A failed optional service degrades the project. Completed jobs must exit successfully. Intentional stops suppress primary-service recovery. Maintenance controls public traffic separately.
* The controller checks projects on a 15-second scheduler with the configured minimum interval. The startup grace and consecutive failure and success counts govern alerts. Optional recovery restarts only a running stateless HTTP service, at most once per 15 minutes, with the required dependencies available. Keep it off for stateful applications.
* The active panel refreshes every 15 seconds. CPU and RAM history covers 24 hours. Per-service counters include network and block I/O, processes, restarts and exit information. **Measure disk** shows the writable container layer only. Check volume, image and build cache space separately.
* Docker rotates logs at 10 MiB per file and three files per container by default. Under **Limits, dependencies and recovery**, choose 1–50 MiB and 1–10 files per container for the next deployment. Only logs still retained by Docker for current containers are available. DeployCP masks query strings, PAN patterns and known variables in its own views and exports. Raw Docker logs remain unchanged. Keep personal data and credentials out of application logs.

## Back up and recover

**Docker → Recovery → Backups and recovery** saves the approved source, release configuration, pinned images and named volumes. Named-volume copies require the BusyBox 1.37.0 helper image and stop writers for a cold backup. Schedule downtime and pause external writes. Writable container layers and external databases are excluded. For important databases also keep tested application-native dumps. Website file backups cover the editable source tree separately.

Restore verifies the backup and stages a clean source copy before stopping the application. It preserves the service stops recorded at backup time. Restoring or reactivating a committed release skips one-time migration jobs. It takes a safety copy for an active release and replaces the selected volume data. If restore is interrupted, retry the original backup or its safety copy. Only those recovery choices are available until the restore completes. **Resume** is for interrupted deployments and routing repairs. If containers were removed while volumes remain, roll back to a retained release before restoring so a safety copy is possible. Delete older backups deliberately when reaching the manual backup limit.

Server backups with `BACKUP_INCLUDE_SITE_CONTENT=true` run the configured pre-backup hook before any snapshots and produce a cold export for each active project. A missing export for an active registered Docker proxy prevents the server archive from being published. Use the offline archive checker to verify the volume inventory before recovery. Restore checks the complete project manifest before replacing data. Only the latest automatic export is retained locally. Protect the entire server archive with encryption and restrict access. Project keys, source, image layers and data are sensitive.

For recovery on a fresh replacement server, keep external traffic paused. Restore the matching DeployCP database, verified site identities, site registry and vhost files using the [recovery runbook](upgrade-recovery.md). Enable the dedicated engine. For each previously active project, stage the matching `/var/lib/deploycp-docker/projects/dcp-ID` privately. In an empty project directory restore its `key`, its exported `backups/ID` directory identified by `Exported` in `recovery.json`, and a copy of `recovery.json` named `state.json`. Preserve the numeric platform ID. Set ownership to the dedicated engine account and restrict access to that account. Leave live routing and lock files behind. Select that export in **Docker → Recovery → Backups and recovery → Restore**. Verify data, health, Nginx, certificates and restart behavior before cutover.

To retire a project, take an independent backup, remove the containers, then explicitly purge project data. Purge deletes named volumes, local backups and deployment files. Administrators can also remove the entire platform under **General → Delete platform**. Confirm Docker data removal and type the primary domain. This runs removal and purge before releasing the site login. The final platform file backup covers source files only. Shared images and build cache are never globally pruned.

## Verification boundary

See the [v1.3.0 lab results and open checks](production-readiness.md#v130-docker-hosting-checks). The ARM64 VM trials exposed kernel faults during a backup and reboots. Repeat cold recovery, restart and sustained load tests on the intended host before production rollout.
