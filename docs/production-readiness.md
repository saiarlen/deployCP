# DeployCP local changes and rollout checklist

See the [v1.2 systemd and recovery report](v1.2-systemd-readiness.md) for the fresh systemd installation. Earlier phases and measurements below are historical v1 results.

## v1.4.0 local systemd checks

The lab booted ARM64 distribution kernels with systemd as PID 1 in Apple Virtualization. It used local builds of v1.3.2 (`8dbce3e`) and the v1.4.0 working tree. The guests had offline package mirrors and disposable identities. A separate network namespace supplied a second client inside each guest.

| Guest | Installation profile | Fresh | From v1.3.2 | Reboot |
| --- | --- | --- | --- | --- |
| Ubuntu 26.04.1, kernel 7.0.0-56-generic, systemd 259 | Custom with PHP 8.5, MariaDB, PostgreSQL, Redis, FTPS and Varnish | Pass | Pass | Both disks passed |
| AlmaLinux 9.9, kernel 5.14.0-741.38.1.el9_9, systemd 252 | Standard with PHP 8.0 and MariaDB | Pass | Pass | Both disks passed |

- The upgrade preserved the active panel session, existing website, contents, IP block and firewall rules. The guests accepted new SSH logins while existing connections on TCP 7722 remained usable. Tests checked the effective Fail2ban port, repaired a stale jail, exercised protected ports and checked UFW rule changes on Ubuntu and firewalld state on AlmaLinux.
- A restricted site user reached MariaDB through an approved SSH destination. An unrelated destination remained unavailable. Revocation and database deletion blocked subsequent connections. The lab verified server backup archives and restored changed site files while preserving the allowlist.
- Separate runtime fixtures on both distributions ran Go, Node.js, Python and binary HTTP apps bound to `0.0.0.0`. Before and after reboot, Nginx served all four while the isolated client could not connect directly over IPv4 or IPv6. Reachable control listeners verified both routes. The fixtures exercised a custom port variable, port edits, rollback on a mismatched port and rejection of a listener owned by a different systemd unit. These tests used preloaded executables and did not download runtimes from the guest.
- Ubuntu's Full profile recovered from an interrupted installation and a forced AppArmor certificate denial with the same certificate, private key, configuration and setup token. The reboot check exercised FTPS, plaintext rejection, mandatory authenticator enrollment, recovery codes and the dashboard through a locally trusted HTTPS proxy. A separate Full upgrade from v1.3.2 also preserved the FTPS keys, session and firewall.
- Each extended run checked SQLite integrity, systemd service failures, a 256-request site burst and relay socket retention after worker failure. The relay test used a test worker. It did not deploy a Docker stack.
- The first live dashboard test exposed an access logger that buffered the entire event stream. The logger now uses the reported length for streams. A separate disconnect regression caught the ingress waiting for the next event after a browser closed. The proxy now closes that controller connection on cancellation.
- An Ubuntu guest accepted eight concurrent dashboard streams, returned HTTP 503 for a ninth and continued serving Settings and fallback metrics. All seven disconnected clients could be replaced before the first stream expired. That stream delivered 12 samples and a renewal event.
- The [guest UI test](../tests/vm/panel-ui.sh) checks authenticated routes, packaged assets, appearance preferences, CSRF rejection and incremental events. Separate offline Chrome tests covered 66 mobile and desktop cases. A fixture comparison with v1.3.2 matched 474 forms and 1,930 controls across 22 pages. This comparison checks the submitted form structure. It cannot establish every validation outcome.

The Go race suite, release preflight, Vue type check and separate Debian container suite passed. The container suite used a simulated service manager. It covered all four install profiles, interrupted updates and rollback, signing and recovery-key rotation with fixtures, scheduled SQL backups into independent databases, and restore checks for PostgreSQL, MariaDB and Redis.

The first AlmaLinux boot panicked before systemd because the temporary initramfs used an unsupported `switch_root` option and PID 1 exited. A separate lab run started host-key generation concurrently with the distro service. Removing the unsupported argument and letting systemd generate the keys resolved these harness failures.

**The [earlier release hold](#v130-docker-hosting-checks) remains open.** No kernel faults were detected in the eight completed installation, upgrade and reboot runs. These guests used the same virtualization platform, and AlmaLinux lacked an enforcing SELinux policy. The lab did not exercise a live Docker engine inside these guests, bare-metal disaster recovery, multi-hour traffic, public ACME or the signed production distribution channel. No production server or customer SSH configuration was changed.

## v1.3.2 local systemd checks

Isolated ARM64 guests booted distribution kernels under Apple Virtualization. Each guest used local source builds, including v1.3.1 at `314734b` for the upgrade baseline. The checks covered fresh installation, an in-place upgrade with an existing site and a second boot of both installed disks.

| Guest | Installed components | Fresh | Upgrade | Second boot |
| --- | --- | --- | --- | --- |
| Ubuntu 26.04.1, kernel 7.0.0-56-generic, systemd 259 | Custom with PHP 8.5, MariaDB, PostgreSQL, Redis, FTP and Varnish | Pass | Pass | Both passed |
| AlmaLinux 9.9, kernel 5.14.0-741.38.1.el9_9, systemd 252 | Standard with PHP 8.0 and MariaDB | Pass | Pass | Both passed |

- Existing admin SSH sessions and new logins on port 7722 worked during installation and upgrade. A separate client on a private network repeated these checks through the firewall during each extended upgrade run. Both guests accepted new logins after reboot.
- Ubuntu exercised UFW rule creation, editing, disabling, enabling, removal and protected ports. AlmaLinux retained its firewalld SSH opening. The panel's rule editor requires UFW. Repairing a deliberately stale Fail2ban SSH jail restored the effective port to 7722 on both guests.
- The upgrade retained the panel session, site files, firewall configuration and existing IP block. Both guests switched the site to allowlist mode. Migration 9 adds the previously missing column on v1.3.1 databases.
- A restricted site user could query MariaDB through an explicitly allowed SSH tunnel. Unlisted destinations stayed blocked. Revoking the grant or deleting the database prevented new connections. Database administration used the local MariaDB socket on each distribution.
- Both extended upgrades created and verified server backup archives. File restoration preserved the site access policy. Each guest served a 256-request HTTP burst and retained a relay listener across a worker failure under systemd.

A subsequent runtime check used the Linux controller and host helpers in separate Ubuntu 26.04 and AlmaLinux 9.9 guests with real systemd and Nginx. Go, Node.js, Python and Binary / Other responded through Nginx with direct access blocked from an isolated IPv4 and IPv6 client before and after reboot. A separate listener confirmed both client routes worked. The tests covered a custom port variable, port edits, rollback on mismatch, rejection of a different service under the same UID, outbound HTTP and refusal to start when the guard targeted the wrong cgroup. The first AlmaLinux test initramfs omitted coreutils and failed before systemd started. Rebuilding the test initramfs resolved that boot error.

A restart regression test on Ubuntu reproduced an app being reported as active on port 4545 when the assigned port was 3009. With the startup check in place, both distributions rejected the mismatch and recovered on the correct port. Each passed 40 guarded Python restarts with the failure counter reset between iterations, automatic recovery after a simulated crash and protection of port 7722 before the pending SSH change took effect. On the subsequent boot, an established SSH connection on port 7722 stayed usable through the induced app failures, and a new login worked afterward. The Go suite included a loopback HTTP redirect test.

The separate offline Debian container suite passed all four installation profiles, Nginx IP policy and rollback checks, interrupted updates, signature and key rotation tests, encrypted recovery, scheduled SQL backup and restore into independent databases, and Redis recovery. The source release checks also passed.

These checks did not reproduce the earlier kernel faults. The hold below remains open. The guests used direct kernel boot, AlmaLinux lacked enforcing SELinux, and the VM runs did not exercise a live Docker engine, full server restoration, public ACME or sustained load. Repeat the affected workloads on representative hosts before clearing the hold.

## v1.3.0 Docker hosting checks

**Release hold.** ARM64 Linux guests on Apple Virtualization experienced kernel faults during server backup and reboot checks. Ubuntu 26.04 (7.0.0-56-generic) reported a paging fault during a backup and a separate panic involving systemd during a post-boot setup retry. AlmaLinux 9.9 (5.14.0-741.38.1.el9_9) panicked in the SELinux kernel code during Docker startup. The affected AlmaLinux disk subsequently reported ext4 inode checksum errors and was retired. These observations do not establish a cause. A successful retry is insufficient to clear this risk.

The [operator guide](docker-hosting.md) describes the supported Compose subset, controls and recovery procedure. Local tests used real systemd, cgroup v2, Nginx and rootless Docker CE 29.10.2 in private ARM64 VMs. The tests drove the installed panel through authenticated HTTP requests. Browser coverage used fixtures.

| Area | Observed result across the local trials |
| --- | --- |
| Installation | Ubuntu Full and AlmaLinux Custom installed Docker automatically. The panel setup job enabled Docker on existing installations. Interrupted panel installs resumed. The isolated Linux suite upgraded a local v1.2.8 build and verified rollback. |
| Routing | Verified Nginx, self-signed HTTPS, WebSocket upgrade and a text frame, maintenance and return to service. The Mac reached HTTP on both guests while the selected loopback app ports and port 5432 were inaccessible. Each platform completed a 3,000-request HTTP burst without a failed response after the gateway fixes. |
| Operation | Ran an image, a standalone Dockerfile, a Python project and multi-service Compose builds. Checked cgroup limits, live stats, history, service logs, dependency protection, individual and bulk actions, rebuild, redeploy, rollback, removal and purge. |
| Data | Exercised PostgreSQL, MySQL and MariaDB queries, export and reimport, wrong password handling, Redis diagnostics, separate PostgreSQL projects, environment overrides and stale release rejection. |
| Recovery | Verified both server archives and restored a modified PostgreSQL volume on both distributions. Recovered the Ubuntu panel database, site identity, content, Nginx, certificate and Docker project on a fresh installation. Restored the five-service project from the AlmaLinux archive onto an empty engine with SELinux enforcing. Verified all three SQL markers, Redis and HTTPS again after reboot with no failed systemd units. A modified manual backup was refused before replacing live data. |

The Ubuntu fault left a newly issued test certificate on disk without its corresponding panel record. SQLite now uses FULL synchronization on every connection. The pooled connection test checks this setting. Host crash durability still needs a separate rehearsal. Preserve system logs and offline copies of backups before attempting any recovery on a damaged server.

### Open release checks

- [ ] Reproduce or rule out the guest faults on independent hosts, including the intended production architecture. Compare clean OS, Docker-only and DeployCP runs with the same kernel. Check the filesystem offline after an unclean shutdown.
- [ ] Repeat cold boots, multi-hour traffic, active database writes, interrupted recovery and low-disk backup behavior. Test alert cooldown, recovery notifications and actual log rollover under sustained load.
- [ ] Rehearse the signed production package upgrade on populated Ubuntu and RHEL-family hosts. Verify existing native sites and unrelated Docker workloads, host policy, SSH continuity and firewall rules before cutover.

## Installation profiles

| Profile | Requested components on a fresh host |
| --- | --- |
| Minimal | Panel, SQLite, Nginx, TLS tools and base host safeguards including cron, firewall tools, fail2ban and logrotate |
| Standard | Minimal plus PHP-FPM, PHP database tools and MariaDB. Default for new installs |
| Full | Standard plus PostgreSQL, Redis, ProFTPD with required TLS, Varnish and rootless Docker |
| Custom | Minimal plus selected components from `php,mariadb,postgres,redis,ftp,varnish,docker` |

### v1.2.4 release checks

The release workflow runs three package builders, source checks and an advisory scan in parallel. A manual branch run produces three unsigned artifacts. A tag also starts the isolated publishing job after all five checks succeed. The publisher expects one archive and one checksum per target and matching installers and channel files across targets. Keep the production signing key out of local rehearsals.

To exercise the previous controller during the Docker upgrade and rollback tests, start with a trusted local v1.2.3 tag and a populated Go module cache.

```bash
prior=$(mktemp -d)
git archive v1.2.3 | tar -x -C "$prior"
DEPLOYCP_PRIOR_SOURCE="$prior" bash tests/isolated-linux.sh
```

The suite checks interrupted upgrades and login after recovery. The encrypted backup test compares the recovered private PHP pool, installation marker, systemd unit and daily catalog schedule with the originals. These file checks complement the database restore tests. Confirm that the destination has the required PHP libraries before starting recovered services.

The local v1.2.4 rehearsal passed all three Linux package self-tests, with ARM64 running natively and AMD64 and ARMv7 under QEMU. The signing rehearsal used disposable keys and verified 12 assets, including four signatures. It rejected incomplete, changed and inconsistent artifact sets. Real GitHub Actions scheduling, production signing and public certificate issuance were outside this rehearsal.

An offline Ubuntu 26.04 ARM64 VM with systemd 259 completed a Full installation and reboot. The tests verified SSH continuity and Fail2ban on TCP 7722, FTPS with AppArmor enforcing, and authenticator enrollment and recovery codes through a local HTTPS proxy. A separate VM reproduced an AppArmor denial and resumed the installation with the original keys, settings and setup token. See the [Ubuntu VM instructions](../tests/vm/README.md#ubuntu-2604-ssh-protection-ftps-and-interrupted-installation).

### v1.2.8 platform checks

The Ubuntu 26.04 and AlmaLinux 9 ARM64 Docker labs use the installed panel to create platforms, check the SSH command on port 7722, test a busy operation lock, verify named runtime dependencies and retire test sites. The labs verify the pending deployment page and save, render and clear a maintenance message on each application platform. They use real packages and a simulated service manager.

On a disposable Docker host that permits nested user namespaces, set `DEPLOYCP_TEST_NAMESPACES=1` for the PHP Docker scripts below. The extended checks open loopback SSH and SFTP sessions for PHP, Go, Node.js and Python accounts and restore modified files through the panel before attaching a service. The SSH tests check command paths, PHP CLI extensions, Go compilation, bundled npm and Python virtual environment creation. They switch Python to 3.13.18 and back, opening a new login after each change. The Go test also checks a second SSH login, refusal of password changes while locked, exclusion of private shell state and shared writes after a restore. Standard Docker runs use the isolated restore worker and skip login tests. The extended checks fail if the container cannot start the sandbox. Do not loosen host security settings on production servers to run these tests.

After an upgrade, run `sudo deploycp verify-host` with an active SSH-enabled site and verify a login under the server's actual AppArmor or SELinux policy. The Docker lab cannot establish that a production kernel permits the same namespace operations.

### v1.2.4 runtime checks

Run `bash tests/runtime-catalog-docker.sh` on ARM64 or x86-64 with Docker, Go modules and Internet access. The lab uses updated Ubuntu 26.04 and AlmaLinux 9 containers. It exercises live upstream metadata, side-by-side PHP compilation, Python virtual environments, CLI default protection, removal and Nginx requests during version switches. Only the disposable containers receive OS updates. The installer refuses dependency plans requiring replacement of host packages.

The local ARM64 labs served HTTP 200 on Ubuntu with PHP 8.5 → 8.4 → 8.5 and on AlmaLinux 9.9 with PHP 8.0 → 8.4 → 8.0. The native CLI checksums remained unchanged after removal. The labs used a systemctl shim. Before rollout, confirm service persistence after reboot, the scheduled refresh, SELinux or AppArmor behavior and site-specific extensions on a representative VM.

### PHP on Debian and Ubuntu

Starting with v1.2.1, Standard, Full and custom profiles that include PHP request the distribution's `php-fpm` and `php-cli` packages. The installer reads the installed `php-fpm` dependency and starts the corresponding service. Before registering the runtime, it checks that the service is active and that both CLI and FPM have the expected PHP version and required database and WordPress extensions.

Adding PHP to a Minimal installation through **Settings → Services** uses the same checks. A conflicting runtime at the same version stops registration and is left intact for review. A normal panel update leaves installed PHP packages and site selections alone. **Create Platform** lists installed PHP-FPM versions, so adding a CLI binary alone will not make a version available for websites.

On Ubuntu 26.04, verify that `php8.5-fpm` and `mariadb-server` have APT candidates. The PHP packages require the Ubuntu Universe repository. Check a fresh Standard install with `sudo systemctl is-active php8.5-fpm mariadb nginx deploycp deploycp-ingress` and `sudo deploycp verify-host`. In **Create Platform**, confirm PHP 8.5 is selectable. A PHP or WordPress platform still needs its own site content and database setup.

To repeat the Ubuntu Docker check, build a trusted v1.4.0 archive for the Docker host architecture. For ARM64, run the following from the source root.

```bash
VERSION=v1.4.0 DEPLOYCP_TEST_RELEASE=1 bash scripts/linux/build-release.sh arm64
bash tests/ubuntu-php-docker.sh dist/deploycp-v1.4.0-linux-arm64.tar.gz
```

The image preparation downloads Ubuntu packages and WordPress. The fresh container has no network or host mounts and starts without PHP or MariaDB. APT uses the cached Ubuntu indexes and archives, so offline index refresh warnings are expected. Service management, socket activation and firewall commands are simulated. Nginx, PHP-FPM, MariaDB, WordPress and both panel processes run as real processes. This check does not validate boot under systemd or public HTTPS.

The v1.2.4 trial checks PHP dropdown recovery, automatic library installation, background Go installation, managed Python, default switching, active default protection and removal. It also checks damaged archives, missing bundled npm, recovery of a broken default link and preservation of an independent system command with the same version. Ubuntu 26.04 ARM64 exercised PHP 8.5.4, Go 1.26.12 and 1.27.5, Python 3.14.4 and Node.js 22.24.0, 24.24.0 and 26.15.1 with bundled npm.

Run `go mod download` then `bash tests/runtime-rpm-docker.sh` for the AlmaLinux 9 runtime catalog, signed DNF transactions, parallel Python and FPM socket checks. To also run the fresh custom PHP installation and exercise runtime management via the authenticated panel, run `bash tests/alma-php-docker.sh dist/deploycp-v1.4.0-linux-arm64.tar.gz` with the native architecture archive. This lab enables EPEL for Certbot and Fail2ban in its image. It verifies a new PHP site over HTTP through Nginx. The runtime Docker tests download pinned Node.js and Go archives and, for the extended SSH checks, the Python 3.13.18 archive during preparation unless `DEPLOYCP_RUNTIME_ARCHIVES` points to a directory containing the verified files. The simulations use real runtimes and a service manager stub. Verify systemd and enforcement policies separately on target VMs.

The v1.2.1 and v1.2.2 ARM64 Docker runs on Ubuntu 26.04 selected PHP 8.5.4 and MariaDB 11.8.6. The panel provisioned a WordPress platform, and the test loaded Ubuntu's WordPress package into its document root. Nginx and the per-site FPM pool handled installation and a second request. Both requests returned the value stored in MariaDB, and a request for `wp-config.php` returned 403. A separate Minimal install added PHP 8.5 through the dashboard.

### v1.2.2 installation and FTPS recovery

The local ARM64 package passed a fresh Full installation on an updated Ubuntu 26.04 guest with systemd 259 and the distribution ProFTPD AppArmor profile enforcing. The guest accepted an explicit FTPS connection, rejected plaintext authentication and served the panel setup page. These checks passed again after reboot.

The offline Docker suite interrupted service setup and killed the installer before the first controller start. It checked that the installer refused a changed ingress binary, a duplicate configuration key, an unsafe FTPS key, a missing setup token and an inactive selected service. Recovery retained the original database, setup token and FTPS credentials.

An earlier guest hit a systemd connection error during a libc update while APT was configuring services. After reboot, `--resume` completed package installation. The test then forced a policy reload failure and reproduced the kernel denial for `server.crt`. A second resume preserved the environment file, setup token, certificate and private key. The upgrade test used local builds of v1.2.1 and v1.2.2 and retained the manual certificate rules and authenticated session. See the [Ubuntu VM tests](../tests/vm/README.md#ubuntu-2604-ssh-protection-ftps-and-interrupted-installation) and [recovery procedure](upgrade-recovery.md#resume-an-interrupted-installation).

### v1.2.2 SSH and sign-in checks

The Ubuntu 26.04 ARM64 lab used an active systemd SSH socket on TCP 7722 with the OpenSSH configuration left at its default. The Full installation and the upgrade from v1.2.1 retained a connected SSH client, accepted a second login and reported 7722 through both the running Fail2ban action and `sudo deploycp verify-host`. The upgrade preserved the existing UFW rules. Settings → Firewall → Sync SSH ports repaired a stale managed jail using the listener on the guest.

After rebooting separate copies of the new and upgraded guests, the lab required authenticator enrollment for the administrator. Nginx served the panel over HTTPS using a temporary local certificate. Enrollment returned recovery codes and restored access to Settings and Platforms. This check does not exercise a public certificate authority.

The isolated Docker suite covered all four profiles, update rollback, signing and recovery with disposable keys, encrypted backup recovery and SQL restoration. The offline browser checks covered seven panel views at 390 and 1280 pixels. Linux package smoke tests ran natively on ARM64 and under emulation on AMD64 and ARMv7. Production signing, public distribution and a native AMD64 server upgrade are separate checks.

### Profile selection

System packages may bring additional dependencies, including database clients. Minimal can use an upstream service or serve static content. The optional managed SQL browser needs PHP CLI and its drivers. Site runtimes must be installed before selection. On a fresh host, choose **one** of these examples from a verified extracted release that includes profile support.

```bash
sudo DEPLOYCP_PROFILE=minimal bash scripts/linux/install.sh
sudo DEPLOYCP_PROFILE=standard bash scripts/linux/install.sh
sudo DEPLOYCP_PROFILE=full bash scripts/linux/install.sh
sudo DEPLOYCP_PROFILE=custom DEPLOYCP_COMPONENTS=php,postgres,docker bash scripts/linux/install.sh
```

The matching remote bootstrap also accepts `--profile minimal`. The fresh installer refuses an existing environment file. On installed servers use the panel updater for release changes. Servers without a recorded profile appear as Custom.

Interactive Custom installations offer a checklist when `DEPLOYCP_COMPONENTS` is unset. Docker setup requires access to signed packages. If it fails, the panel finishes installation and shows a warning. Retry from Settings → Services. On existing installations, expanding to Full covers native components only. Docker always requires separate confirmation.

### Expanding after months of use

1. On a managed Linux server, sign in as a panel administrator. Open Settings → Services. Pick Standard, Full or a single optional component and choose **Preview additions**. You can go directly from Minimal to Full. The operation requires systemd, root execution and service management enabled.
2. Review the missing services, package repositories, available memory, disk, ports, existing data directories and listening interfaces. Back up first and choose a maintenance window. Full adds FTP and caching services that may need network restrictions. No user or site data conversion is required.
3. Choose **Install missing services** and confirm. The panel rechecks inventory and runs a locked background job. It skips existing units, including inactive or disabled ones. No downgrade, removal or automatic reconfiguration of existing projects is requested. Distribution dependencies and maintainer scripts can restart or modify services.
4. Refresh for the result. Verify service health, PHP extensions, database clients, the FTP configuration and Varnish integration as applicable. Confirm existing sites still work. The last successful target is recorded in SQLite. The environment retains the original install profile.
5. On failure read `/var/log/deploycp/controller/profile-install.log` before retrying. Package changes can be partial and are outside panel rollback. Check disabled or partially installed units manually. A new preview detects unit presence, which alone does not establish service health.

### Runtime controls

Use the linked runtime settings for a systemd application. The CPU limit is a whole percentage, with 100 equivalent to one core and 150 to one and a half. Zero leaves the unit without a DeployCP CPU quota. The old memory controls still use MemoryMax or the PM2 memory restart threshold. Saving runtime changes can restart an enabled service. Quotas cover processes in the managed service cgroup. There is no new limit on shared PHP pools, external daemons or existing apps by default.

## Changes and evidence by phase

| Phase | Existing behavior and local changes | Verification and outstanding checks |
| --- | --- | --- |
| 1. Upgrade safety | Replaced repeated startup conversion with ordered transactional migrations. Added operation locks, read-only inventory, repair preview and a persistent rollback journal. | Tested v1.1.10 data, disabled runtime and port, credentials, manual Nginx edits, failed restart, interruption, damaged backup rejection, WAL and lock conflicts. Repeated upgrade and failed restart with real Debian systemd. Rehearse on copies of other installed releases. |
| 2. Access | Extended panel authentication, captcha and CSRF with optional TOTP, recovery codes, session revocation, setup token, login limits, proxy controls and per-tool permissions. | Route tests cover fresh and existing defaults, factor replay, revocation and denied database requests. A v1.1.10 session survived a real restart. Test each proxy chain and other supported releases. |
| 3. Process and file security | Kept existing site users and restricted transfers. Added dedicated helper identity on fresh Linux installs, scoped helper proofs, command redaction and bounded archive extraction. | Real MariaDB and PostgreSQL helper tests checked UID and groups. New default installs protect root-run files and secrets through an update. Fresh root-managed Linux installs separate the public listener and run app setup and Git as the site owner. The default supervisor still runs privileged handlers. The [separated controller](separated-panel.md) supports a limited set of host actions in isolated tests. Full host operation coverage, key rotation, comprehensive tenant isolation and an independent security review remain open. |
| 4. Service selection | Added optional profiles and dashboard expansion to existing runtime and service management. | All four installer paths and expansion, failure and retry passed in offline Debian fixtures with simulated package and service managers. Debian 12 ARM64 also passed real Minimal, Standard and Full installation and expansion checks. Other distributions still need testing. |
| 5. Resource use | Reused idle sampling and runtime memory controls. Added shared live metrics, pause on hidden pages, a 2 MiB log read bound, CPU quotas and race-safe panel time conversion. | Unit and browser checks passed. A test unit exposed the expected cgroup limits. The [isolated load rehearsal](systemd-lab.md#phase-18--sustained-load) covers a five-minute web workload. Longer soaks and write-heavy workloads remain open. The [separated Full panel idle test](systemd-lab.md#phase-15--full-panel-idle-memory) peaked at 54.12 MB RSS after both SQL tools were used and their PHP helper went idle. The whole guest used 617.3 MiB on average. Database and web server settings were preserved. |
| 6. Recovery | Kept per-platform file, SQL and Redis backup flows. Added checked SQLite snapshots, optional scheduled local SQL dumps, safer archive handling and an optional encrypted restic copy. | Restored known rows into separate MariaDB and PostgreSQL databases. Tested local restic data verification, exact archive recovery, failed credentials and overwrite refusal. Also tested loopback SFTP, a local S3 emulator and a second guest. Real providers, immutable storage and a full host rebuild still require rehearsal. |
| 7. Operator interface | Added security and backup status, sessions, factor enrollment, database policy, profile additions and app CPU limits to existing screens. | Inspected test-rendered pages at 390 and 1240 pixels in Chrome. Existing platform health and alert features remain. Host archive recovery uses the command line. |
| 8. Release quality | Added release checks, dependency patches, benchmarks, a scoped CycloneDX inventory and optional signed checksums. | Tested signature acceptance and tamper rejection with a temporary key. Hosted CI, production keys, ARMv7 and native AMD64 and Graviton hardware still need validation. |

## Measurements

An isolated Linux ARM64 container ran the panel in dry-run mode with a populated SQLite fixture, a five-second warm-up and 13 samples over 65 seconds. The baseline v1.1.10 process used 33,872–34,364 KiB RSS and 25 CPU ticks. The final local build used 27,236–28,040 KiB RSS and 15 ticks. At 100 ticks per second that is roughly 0.38% and 0.23% of one core. These short single runs exclude hosted traffic, databases, PHP workers and other host services.

Sample Linux ARM64 microbenchmarks measured 25–37 µs to check a current schema, 7–11 µs and about 20 KB allocated for a log tail, and 66–72 ns for a cached live sample. The cache benchmark excludes HTTP, rendering and fresh metric collection. See [full guest measurements](systemd-lab.md#resource-measurements) for separate idle server results. The offline workload is limited to fixture traffic. Comparisons with other panels remain open.

## Reproducing the checks

Use Go with CGO and a C compiler. The macOS run used Go 1.26.12. Offline Linux containers used Go 1.25.14. The Go advisory scan on macOS reported 46 reachable findings before dependency and toolchain updates and zero afterwards, with five package and three module findings outside detected call paths. Repeat on the intended release toolchain and architecture. This scan does not evaluate PHP, browser libraries or OS packages.

```bash
go mod verify
go test -race -count=1 ./...
go vet ./...
go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
go test ./internal/bootstrap ./internal/utils ./internal/services -run '^$' -bench 'Benchmark(SchemaCurrent|TailLargeLog|DashboardCachedLive)' -benchmem -benchtime=500ms
for file in scripts/linux/*.sh tests/*.sh; do bash -n "$file" || exit 1; done
bash tests/profiles.sh
```

To run the Linux Docker integration suite locally, install Node.js 22 with npm, populate the Go module cache with `go mod download` and run `bash tests/isolated-linux.sh` from the checkout. The harness builds the browser assets from the lockfile, creates a temporary source copy and vendors Go modules offline. Frontend and Debian image preparation can download packages. Test containers use no network or host mounts. Use a local Docker engine on ARM64 or AMD64. The [systemd VM](systemd-lab.md) remains a separate check for real service activation and combined file and data restore.

The following container fixtures write system paths, start processes and create users or databases. The separate [systemd VM fixture](systemd-lab.md) requires disposable full guests. Use a separate disposable Debian container for each with no host mounts, no production credentials and no external network. Preinstall dependencies and vendor Go modules before isolation. The Linux ARM64 suite ran natively in Docker. Linux AMD64 used a CGO cross-build and QEMU user emulation for the initial self-test and Go tests. Both Linux architectures passed again in Go 1.26.12 containers, with AMD64 emulated.

| Fixture | Extra setup in the disposable container |
| --- | --- |
| `tests/upgrade-linux.sh` | See the [upgrade runbook](upgrade-recovery.md). Use both v1.2 binaries. |
| `tests/install-linux.sh minimal` | Build `./deploycp`, include frontend, scripts and bundled Adminer. Repeat in a clean container for each profile. Use the same base tools as the upgrade test. |
| `tests/site-process-linux.sh` | Set `DEPLOYCP_DISPOSABLE_OWNER_TEST=1` in a networkless Go build container with git, passwd and util-linux. |
| `tests/profile-dashboard-linux.sh` | Use `DEPLOYCP_DISPOSABLE_TEST=1`. The script writes temporary package and systemctl shims. |
| `tests/snapshot-linux.sh` | Same setup as the upgrade test. Exercises SQLite credentials, lock ownership and failure handling. |
| `tests/adminer-linux.sh` | Use `DEPLOYCP_DISPOSABLE_DB_TEST=1`, a clean Go build environment, the installer dependencies, PHP CLI with both drivers and MariaDB and PostgreSQL servers and clients. The installer creates the database UI account. |
| `tests/restore-lab.sh` | Use `DEPLOYCP_RESTORE_LAB=1` in a clean Go container with database servers, clients and Redis. See the [VM instructions](v1.2-validation.md#phase-57-recovery-tests) for combined recovery. |
| `tests/recovery-linux.sh` | Install restic, SQLite, OpenSSL, tar and util-linux. |
| `tests/signatures-linux.sh` | Provide OpenSSL and tar. Downloads use local fixture files. |

For installation, profile expansion, snapshot, update, recovery and signature checks set `DEPLOYCP_DISPOSABLE_TEST=1` inside the container and invoke each with Bash. Keep the [panel security guide](panel-security.md) and [recovery runbook](upgrade-recovery.md) with the release.

## Before any client rollout

1. On disposable full-system machines, test clean installations, upgrades, interruption and recovery with the intended OS, real package manager and systemd. Compare accounts, login, custom configuration, SSL, cron, SSH/SFTP/FTP, disabled services, app ports, service identities and site responses before and after.
2. Restore a complete independent backup on a fresh host and test both architecture directions. Rebuild platform binaries and test real PHP, WordPress, Go, Python, Node.js and static sites, including database writes.
3. Validate the release toolchain and signed artifact through the release process. Test trusted-key distribution and rollback before offering dashboard updates. Obtain explicit approval before any push, release or deployment.
