# Isolated Debian system tests

For the current candidate see [Debian 12 systemd qualification](v1.2-systemd-readiness.md) and the [reproducible lab](../tests/vm/README.md).

See the [v1.2 validation report](v1.2-validation.md) for fresh installation results. Phases 9–40 below record historical v1 results. v1.2 uses the fresh installer and has no v1 conversion mode.

These are local lab results for the working tree based on v1.1.10 (5355c02). The test machines contained synthetic data. No customer servers, production signing keys, cloud accounts or published assets were involved. The results support further testing on representative host copies. They do not guarantee uptime or grant approval to deploy.

## Phase 9 — Compatibility

| Check | Observed result |
| --- | --- |
| Fresh installs | Minimal on 1 GiB, Standard on 2 GiB and Full on 4 GiB booted on Debian 12 ARM64 with real APT, systemd and loopback-only networking. Each completed first-admin setup and login. |
| Dashboard | Posted the real CSRF-protected preview and expansion forms, first from Minimal to Standard and then to Full on a 1 GiB VM. An existing MariaDB row remained readable. Checked the service units and Varnish include. Elapsed customer usage of months was not simulated. |
| Earlier release | Installed the v1.1.10 binary and frontend. Preserved its authenticated cookie, account hash, session key, disabled platform, port, environment value and binary ownership through the update and rollback cases. |
| Applications | Queried static content, PHP-FPM, WordPress core reading a stored option, Node.js, Python and Go through Nginx with a locally trusted TLS certificate. Compared site files, custom Nginx configuration, certificate, SSH authorized keys and cron file. Verified MariaDB, PostgreSQL, Redis, SSH, SFTP and FTP before and after. |
| Runtime limits | Verified a test service's cgroup files for 50% CPU and 64 MiB memory. Panel form persistence and generated unit contents have separate Go tests. |
| Restart failure | A temporary systemd condition rejected only the replacement executable. The updater restored the old executable and SQLite schema, restarted the previous panel and preserved login and the checks above. The cron job executed. Hard-kill journal recovery remains a separate simulated-controller test. |

These test applications ran as independent Linux services with fixture configuration. This exercises the updater's promise to leave unrelated hosted applications alone. It does not cover every panel provisioning route, every customer override, renewal from a public certificate authority, or remote SSH access through a firewall. The WordPress fixture exercised the database and application bootstrap without third-party themes or plugins.

The historical installer reached a running service and then reported an unset `APP_PORT` during its readiness check. The old install was cloned from that running installation after orderly shutdown. The fixture supplies `APP_PORT=2024` explicitly when repeating a clean old install. The working-tree installer reads its configured port.

Real testing found two problems with the proposed changes. The self-test could resolve templates against the caller's working directory. Both installer scripts now run that check from the candidate release directory. Also, pre-creating optional Varnish paths with a restrictive umask could keep the daemon from reading its configuration. Minimal leaves the Varnish directory to the package manager. Expansion now integrates the newly installed configuration, validates it, checks for an existing configuration before installation and rechecks new services after startup. Existing inactive units remain untouched.

## Phase 10 — Privilege boundaries

For each fresh default profile, tested that neither the panel account nor the PHP helper account could write the root-managed release and configuration paths. The database helper could not read SQLite. The checks passed again after updating the same installation. Validated the logrotate configuration in debug mode. See [panel security](panel-security.md) for scope.

### Follow-up — listener and site identities

The next working build added a non-login HTTP listener on fresh root-managed installations. Minimal, Standard and Full each passed setup, login and live checks of the worker UID, group list, capabilities, no-new-privileges status, TCP socket, environment and denied access to SQLite and the environment file. A separate Minimal guest served a byte-identical static asset, redirected unauthenticated access, rejected an invalid CSRF token and refused to start with a root listener. Restoring the original account restored access with the same authenticated session. Dashboard expansion preserved login and a MariaDB record through Minimal → Standard → Full.

Repeated the signed upgrade and forced rollback on independent v1.1.10 clones. All 40 HTTPS requests succeeded in the first signed update and another 31 succeeded during the final repeat after preserving IPv4-only binding. Both runs passed the application, database, cron, transfer, session, credential and unit checks. Neither upgrade provisioned a new listener identity on the legacy installation.

Network-disabled Linux containers on ARM64 and emulated AMD64 ran real local Git clones and fetches, Bash hooks and setup commands as the site's user. The tests also created a site OS account, refused to reuse it, and checked file ownership, removal of unrelated group membership, no new privileges, absence of inherited panel secrets, transient key removal and rejection of mismatched UIDs. This fixture uses a local file repository. It does not exercise a private Git server, third-party package registries or every runtime configuration.

Existing hosts retain their prior account policy. See [panel security](panel-security.md) for the two independent settings and conversion checks. The root supervisor still executes panel handlers. A narrower interface for individual privileged actions and tests of customized permission layouts remain open.

## Resource measurements

### Phase 11 — Idle guests

The repeat test booted one Linux VM at a time with the other test builds finished. Each guest had three virtual CPUs and no public traffic. After the panel login and a five-second warmup, the test recorded 13 samples at five-second intervals. The table reports mean guest usage from `MemTotal - MemAvailable`, mean process RSS, and panel CPU time over the nominal 65-second window. The process clock had 100 ticks per second. CPU figures are percentages of one core.

| Profile | Guest RAM | Guest used | Panel RSS | Panel CPU | Earlier concurrent CPU |
| --- | ---: | ---: | ---: | ---: | ---: |
| Minimal | 1 GiB | 169.1 MiB | 30.1 MiB | 0.25% | 1.02% |
| Standard | 2 GiB | 294.5 MiB | 27.6 MiB | 0.28% | 1.45% |
| Full | 4 GiB | 552.4 MiB | 30.3 MiB | 1.11% | 0.86% |

Full missed the 1% CPU target on the individual repeat. In a longer test starting after a reboot, 36 samples over 181 seconds averaged 546.6 MiB guest usage and 29.5 MiB panel RSS. The panel used 319 ticks, or 1.76% of a core. Of those, 226 ticks occurred in the first four five-second intervals. The remaining 161 seconds used roughly 0.58% of a core. A separate temporary profiling build ran after a service restart without a test login. It sampled only 50 ms of CPU in 65 seconds and did not reproduce the burst. That profile cannot explain the earlier readings. This variability warrants profiling on the target hardware. No automatic service or database retuning was applied.

The earlier measurements ran after package work while other guest or compilation jobs overlapped. They used 171.6, 301.9 and 575.1 MiB of guest memory respectively. The difference between these short runs cannot be attributed to any single factor. The service sets were active at both checks. These figures are not limits or benchmarks of application capacity. Database buffers, workers, cache, active websites and TLS load can all raise usage. Existing customer database settings and service resource limits were left alone.

### Follow-up — Full service CPU

After splitting the listener, the fixture counts **all processes** in deploycp.service using cgroup v2 CPU usage. It sums RSS and proportional set size (PSS) from smaps_rollup. RSS counts shared pages in each process. PSS apportions them. The first three runs included the listener and preceded the separate site-command changes.

| Full guest | Time | CPU time | One core | Mean summed RSS | Mean summed PSS | Mean guest used |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Split listener, original session pool | 65 s | 104,541 µs | 0.16% | 53.5 MiB | 39.1 MiB | 551.4 MiB |
| Updated session pool, after panel update | 65 s | 45,817 µs | 0.07% | 50.6 MiB | 35.9 MiB | 553.5 MiB |
| Updated session pool, after reboot and login | 180 s | 370,099 µs | 0.21% | 53.2 MiB | 38.9 MiB | 557.7 MiB |
| Site-owner build, full cleanup cycle | 332 s | 627,307 µs | 0.19% | 53.2 MiB | 38.7 MiB | 559.1 MiB |

Session cleanup now runs every five minutes instead of every ten seconds. Two idle SQLite connections can be retained for up to 15 minutes. Expired rows still fail on lookup. The split service exceeded 50 MiB by summed RSS. All four runs met the CPU target. The last run used a build with site-owner execution before the final IPv4 binding and account-collision changes. Other guests and builds overlapped it. The expired fixture row disappeared while the authenticated session kept working. The earlier spike did not recur consistently even before the changes. The pre-split repeat used 10 ticks in 65 seconds. These short, different startup conditions cannot establish a causal CPU improvement or a production ceiling. No change to customer database buffers, application quotas or the dashboard sampling interval was needed.

## Phase 12 — Recovery

A Debian Full guest created a server backup with local logical database dumps enabled. The backup job wrote an encrypted restic snapshot through SFTP over loopback using a separate account and pinned SSH host key. A full data check passed. The source guest shut down and a freshly provisioned Full guest opened the repository on a separate test disk. It compared the archive digest, restored the panel environment and SQLite file, loaded both SQL dumps, restored sample site content and an Nginx configuration, and checked the login, source-only setting, HTTP response and specific rows on both engines.

A follow-up restore reserved both normal service names on the destination before installation. Its installer chose new accounts. The first attempt could not read the repository because the loopback SFTP account had a different numeric UID on the replacement guest. The repeat remapped only the test disk's SFTP repository to the correct local account, preserved the destination listener and helper names while restoring the source secrets and passed the checks above. This workaround is specific to moving the test SFTP endpoint. A separate external repository retains its own identity configuration.

Separately tested the repository helper with an isolated Moto S3-compatible endpoint and synthetic credentials. Save, full read verification and recovery produced a byte-identical test archive. This did not exercise AWS IAM, WAN failures, a real external SFTP server, Object Lock or retention expiry.

A separate panel database test copied a stopped panel's SQLite file from Linux ARM64 to emulated Linux AMD64 and back. Both builds served the login form. SQLite integrity, schema version, an existing admin password hash, a disabled runtime, its port and its CPU quota were checked on the round trip. This tests panel data portability only. No architecture-specific runtime binary was reused.

The recovery fixture explicitly restores selected data into empty services. It is not an automated whole-server rebuild. Database accounts, privileges, remote databases, Redis, private keys, DNS, system packages and native app binaries need their own recovery plans. Follow the [recovery runbook](upgrade-recovery.md) and verify actual applications in staging.

## Phase 13 — Local release rehearsal

The Linux ARM64 and emulated AMD64 builds used Go 1.26.12 with CGO. The Go suites passed on both, with race detection and vet also run on native ARM64 and macOS. The signed-update test built a local Linux archive including a 48-component CycloneDX inventory. It pinned a temporary public key and substituted local files for release downloads. A missing signature stopped the install before replacement. The signed archive then upgraded a running v1.1.10 installation. All 31 sequential requests to the HTTPS Go endpoint succeeded during the rehearsal. Each other endpoint was probed before and after. The panel itself restarts.

The release workflow was not triggered. Before approval, test native AMD64 and Graviton, other supported distributions, ARMv7, sustained traffic, real external backups and full restore on independent infrastructure. Check the intended signing identity and release assets through the authorized process. A customer pilot, publication or push requires separate approval.

## Phase 14 — Separate non-root controller and restricted host actions

The [separated panel](separated-panel.md) was tested on new default layouts in offline Debian 12 ARM64 VMs. This mode is opt-in. Legacy hosts retain their previous startup path. The controller and ingress ran under distinct non-root accounts with zero effective capabilities and no new privileges. The ingress could not read the database or access the host socket. The controller could not modify the root-managed executable, scripts or environment.

Setup, login, profile expansion and session continuity passed. The first expansion preview failed on the minimal image because an unprivileged systemctl could not reach a system bus. The helper now performs the fixed inventory query. The repeat passed Minimal → Standard → Full and retained the test MariaDB value. A second fresh Full guest passed an offline panel update with the same session. The backup contained the controller, listener, host socket, host service template and database helper units. Its SQLite snapshot passed quick_check.

The functional test restarted Redis through an authenticated panel form, read its journal, and rejected an unsupported site write before the platform count changed. The controller-account fixture exercised the host socket directly. It rejected an unknown unit, expansion without an operation lock and a root runtime. It started a checked site-user unit and the loopback PHP helper. The intentionally invalid unit request produced a rejected systemd instance. A separate Full guest with encrypted fixture credentials opened the MariaDB and PostgreSQL tools through the authenticated panel proxy. Both displayed the fixture table. After an administrator disabled the tools in settings, the same browser session received HTTP 403 from both routes. The managed PHP process stopped after 30 seconds of inactivity. Re-enabling access and reopening MariaDB started a new helper PID, listed the table and retained the panel session.

Another Full guest forced the controller restart to fail for the test version. The updater restored the previous configuration byte for byte. SQLite passed quick_check, all Full services started, both non-root process identities remained intact, and the existing login still worked.

Two independent v1.1.10 signed-upgrade runs passed 42 and 23 HTTPS probes respectively during the update. The second run included the idle PHP shutdown change. The forced failure rolled back on another disk. Both passed the app, data, transfer, login and cron checks. This tests legacy compatibility, not an in-place conversion to the separated layout. The Go suite passed on macOS ARM64, Linux ARM64 and emulated Linux AMD64. Race and vet ran on both native ARM64 environments. The Linux-specific malformed-frame tests also passed on Linux ARM64.

## Phase 15 — Full panel idle memory

The separated workers release transient buffers after five seconds without active requests, at most once every five minutes per process. No hosted app, database, PHP pool or cache limit was changed. Each row uses 13 samples spaced five seconds apart. RSS and PSS are decimal MB for the 80 MB target. Guest memory uses MiB. The measurements include the listener and controller, plus the dedicated PHP helper when active. The on-demand systemd helper had exited before the idle window. Job peaks are outside this measurement.

| Full guest | Mean RSS | Highest sampled RSS | Mean PSS | CPU, one core | Guest used |
| --- | ---: | ---: | ---: | ---: | ---: |
| Earlier run with PHP helper | 79.57 MB | 79.64 MB | 54.55 MB | 0.09% | 575.0 MiB |
| After quiet-period cleanup, PHP helper running | 75.39 MB | 75.46 MB | 50.06 MB | 0.57% | 611.2 MiB |
| After opening both database tools, before idle shutdown was implemented | 87.33 MB | 89.21 MB | 61.56 MB | 0.13% | 588.6 MiB |
| Both database tools opened, helper stopped, MariaDB reopened and helper stopped again | 54.05 MB | 54.12 MB | 38.22 MB | 0.13% | 617.3 MiB |
| After update and backup, PHP helper inactive | 50.23 MB | 50.35 MB | 34.72 MB | 0.22% | 557.0 MiB |

The PHP-helper run included a service restart, a journal read, an app-unit check and a helper startup before sampling. The initial helper-start test did not load the table listings. Opening both tools exposed a higher footprint. The controller now stops the helper after the last request has been idle for 30 seconds. Active use and the grace period can exceed 80 MB. The highest observation is not a hard memory limit. The builds, guest activity and concurrent workloads differed across runs. In the functional guest, MariaDB alone accounted for 132,705 KiB PSS. An 80 MB target for the entire Full server was not met.

## Phase 16 — Scoped host operations

Fresh, disposable Debian 12 ARM64 guests ran three virtual CPUs, 4 GiB RAM, a 5 GiB ext4 volume, no NIC, and no shared directories. The Full dependencies were staged before boot. Only loopback traffic was available. The signed archive used a disposable test key. All accounts, secrets, service data and web content were synthetic.

- The site fixture created a job, rejected a deletion under a different website ID, observed its actual non-root execution and removed it. The password test changed the managed account password, locked the account and verified a second change left the hash and lock untouched.
- The file worker opened a site directory and created, wrote and read a site-owned file. A link to the system password file was rejected. A separate archive worker included private site content that the controller could not read directly, included the manifest and excluded the deployment key. Upload, large file transfer, browser interaction and restoration still need coverage.
- MariaDB and PostgreSQL both accepted the newly created users after rotation and allowed a write to the assigned database. Removal succeeded. A collision with an existing MariaDB database preserved its row and unwound the new credentials. A collision with an existing localhost account preserved its password and removed only the newly created account.
- A Redis fixture ran with zero effective capabilities and a non-root UID. The test wrote a key, changed its password, verified the key and removed the instance without stopping the host Redis daemon. The scheduled archive contained its systemd definition and private configuration along with the site cron entry and script.
- UFW accepted a rule for one test IPv4 source. The attempt to move it to port 22 left the original port in place. A subsequent replacement and removal passed. These were UFW configuration tests in a guest without external network access.

One database proxy check returned HTTP 502 during a fresh connection. The controller now briefly retries the same connected socket's ownership lookup, with no transfer of credentials until verification succeeds. The journal also recorded read-only errors for PHP’s shared session path. The managed service now uses a separate mode-0700 systemd state directory. Two fresh guests passed both login paths, denial after a settings change, idle stop, restart and 24 further authenticated table listings per guest. Both verified nonempty helper-owned session storage and no PHP session warnings. After the helper stopped again, the combined controller and listener RSS peaked at 56.83 MB and 59.08 MB across 13 five-second samples per guest.

## Phase 17 — Existing installation rehearsal

The guest script installs v1.1.10, authenticates, populates fixture applications, verifies them, then applies the locally signed update. A separate case forces a failed restart and checks automatic recovery. The ordinary updater keeps the previous service identity.

Only the additional lab cases stop that upgraded panel and switch to a clean copy of the trusted release with a SQLite snapshot and the original environment. The service switch keeps the old core tree for reversal. After exercising the separated controller, the test returns to the preceding service using a fresh copy of the current database. Both transitions restart the panel. The probe loop checks the hosted Go application independently. Separate short trials completed 49 and 43 successful HTTPS probes across the transitions. The remaining applications were checked at the boundaries.

The checks covered the original admin session, password hashes, application environment, disabled state, port, file checksums, TLS, static files, WordPress, PHP, Go, Python, Node, MariaDB, PostgreSQL, Redis, SSH, SFTP, FTP and cron. The test does not migrate a customer's custom units, all host settings, account mappings, legacy backups or every managed platform record. This earlier rehearsal used a test-only switch. Phases 37–40 exercise the packaged migration command.

## Phase 18 — Sustained load

[The load driver](../tests/testdata/sustained.py) ran eight concurrent clients for five minutes. Two authenticated requests per second each to the profile and live dashboard shared one session. Six HTTPS application endpoints each received four requests per second. Responses were checked for HTTP status and expected contents. Each run checked both service process IDs and sampled their combined RSS every five seconds. This figure excludes app workers, database servers and inactive on-demand helpers.

| Separated Full fixture | Requests | Errors | Mean RSS | Sampled maximum | Profile p95 | Live dashboard p95 | Slowest hosted endpoint p95 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Run 1 | 8,400 | 0 | 59.18 MB | 62.14 MB | 31.13 ms | 221.29 ms | 31.48 ms |
| Run 2 | 8,400 | 0 | 59.61 MB | 66.52 MB | 26.74 ms | 218.76 ms | 28.23 ms |
| Run 3 | 8,400 | 0 | 62.59 MB | 67.09 MB | 62.47 ms | 220.65 ms | 35.33 ms |

An earlier run sent 480 panel requests per minute from a single address against the 300-per-minute default. It failed the zero-error check on 901 of 2,400 panel requests. All 7,200 hosted app requests succeeded. That driver did not break down HTTP status codes. A separate 320-request burst confirmed 22 HTTP 429 responses, with the other requests returning 200. The three listed trials used 240 panel requests per minute and retained the default limit. They ran on successive working builds. Later file-worker and database-tool changes had separate functional tests. These read-heavy trials do not establish long-term capacity, large backup memory usage or peak RAM during concurrent writes.

## Phases 19–24 — Managed platforms

The separate-provision guest used a fresh Debian 12 ARM64 Full installation, loopback networking, systemd, three virtual CPUs and a disposable 5 GiB disk. All accounts, keys, repositories and apps were synthetic. Tests used authenticated requests with CSRF tokens.

| Phase | Guest observations |
| --- | --- |
| 19 | Static content, dedicated PHP-FPM, a compiled Go fixture, Node and Python served through Nginx. A missing executable rolled back. Duplicate domains, existing accounts, directory contents and a conflicting vhost were preserved. The home ACL prevented cross-site reads. |
| 20 | Website and app HTTPS worked. Tests rejected the wrong private key and a foreign domain. The panel UID could not read the live private key. A local Certbot substitute fetched the webroot challenge and returned test material for issuance and renewal. The guest verified import, replacement and deletion without contacting a public CA. |
| 21 | A local HTTPS repository exercised initial sync, a fast-forward, local edit protection, denied hooks and blocked Git metadata. A private SSH repository refused an unknown host, then accepted the generated deploy key after its host key was pinned. A busy port was refused. A failed runtime restart after a broken revision restored the working checkout and service. No Git push was used. |
| 22 | Removing the fixture vhost and requesting repair restored its contents. Adding an operator comment prevented automatic replacement. |
| 23 | ProFTPD authenticated a virtual user before and after rotation. A different platform could not change its password. Removal preserved the website and never created a second OS user. |
| 24 | A cross-platform restore was refused. The correct archive restored the original content and site ownership, and a completed pre-restore snapshot remained in the panel. A separate host archive had mode 0600 and contained the PHP pool, virtual FTP include, Nginx vhost, linked unit and worker registry. Its SQLite snapshot passed quick_check. |

A repeat of the v1.1.10 migration and five-minute workload on the provisioning, TLS, HTTPS Git and repair build completed 8,400 requests with zero errors and stable listener and controller IDs. Their combined sampled RSS averaged 60.68 MB and peaked at 68.79 MB. The separate Go application probe completed 1,126 HTTPS requests across migration, traffic and reversal. Later FTP, file restore and SSH Git checks ran separately. These figures describe the panel processes during read traffic and exclude application servers, data services and transient host jobs.

## Phases 25–29 — Package, platform and update operations

The new cases use disposable Debian 12 ARM64 Full guests. The tests pass through authenticated form handlers, the non-root controller and the socket-activated host helper. The guests have no external network adapter.

| Phase | Guest observations |
| --- | --- |
| 25 | Installed Go 1.19, Node 18 and Python 3.11 from local Debian packages. Exercised refresh, selective removal, mismatched version rejection, default link protection and unchanged host interpreter checksums. The lifecycle guest already had PHP 8.2 CLI and FPM. In a second guest with the CLI and dependencies present, the dashboard installed the missing PHP-FPM package, verified the service and preserved the CLI checksum and session. |
| 26 | Verified site rename, refused root and domain changes, maintenance persistence, Nginx upload size, and a PHP memory setting read back from a real request. Raw PHP directives were refused. |
| 27 | Switched from the python3.11 selector to python3.11.2. Both resolve to the same Debian build. Checked CPU, memory, port and environment, including a partial edit. A missing entry point restored the last working service and database values. Editing a stopped app did not restart it. |
| 28 | Refused removal with a modified systemd unit or a linked FTP login. Detached and reattached the runtime, checked HTTP 503 while detached and retired a Python app, PHP site and restricted SSH site. Verified retained files, login restrictions, database integrity and responses from other sites. |
| 29 | Exercised a local dashboard update with synthetic release tags and an ephemeral signing key. A missing key, downgrade, missing signature and invalid signature were refused. A valid signed archive preserved the original authenticated session and readable templates. The controller could read update progress without write access. |

A separate five-minute migration run using the lifecycle and dashboard updater changes completed 8,400 requests with zero errors and stable panel process IDs. Combined controller and ingress RSS averaged 63.88 MB and peaked at 71.17 MB across the five-second samples. These figures exclude databases, hosted applications and transient root jobs. The panel profile and live dashboard p95 latencies were 49.54 ms and 215.59 ms. The slowest application p95 was 26.68 ms. The service transition check completed 1,171 additional HTTPS probes and returned to the original service layout with the existing session. This run preceded the final form-preservation and PHP package plan refinements.

Coverage excludes downloading real releases, switching between different PHP branches, installing a complete PHP stack from scratch and compatibility with customer-specific dependencies. Legacy migration tests use the actual v1.1.10 fixture separately from the synthetic dashboard release.

## Phases 30–36 — Domains, shared access and host settings

The new separate-access case uses a clean Full guest, local test credentials and authenticated requests with CSRF tokens. The ordinary update path still uses separate disks and the v1.1.10 fixture. No application, password, certificate or signing key came from a customer.

| Phase | Guest observations |
| --- | --- |
| 30 | Static and runtime aliases served the expected content. Cross-site deletion, primary removal, duplicate names, a wildcard and an unmanaged Nginx conflict were refused. HTTPS on the primary continued working while a new alias awaited certificate coverage. A local Certbot substitute checked the requested names during renewal with an added alias and again after removal. |
| 31 | A real password SFTP session read and uploaded files with a distinct UID. The site owner retained write access. Shell commands, cross-site reads, foreign account changes, active-user retirement and primary deletion were refused. Password rotation worked and a locked login stayed locked. Git and restore preserved shared access. |
| 32 | The guest refreshed the offline APT metadata, refused an existing unmanaged link, selected and reset managed Go and Node defaults and kept the runtime app serving. |
| 33 | The guest tested basic authentication and its address exemptions, bot and IP blocks, an untrusted proxy header, aliases and an unaffected neighboring PHP site. |
| 34 | A timezone-only request kept the ProFTPD file unchanged. A valid address was applied and removed. Invalid input and a manual file edit prevented changes to both host and panel settings. |
| 35 | The active VCL showed the configured TTL cap. Two policies coexisted, invalid path expressions and edits to a changed include were refused and disabling both restored the original include. Cache hit ratios and live customer routing were outside this test. |
| 36 | A site UID could not access the ingress socket. A local Certbot substitute fetched an HTTP challenge and issued a test certificate. HTTPS reached the login page, including during a hostname switch. A failed change preserved the working vhost and database value. Removal retained the original login session and environment file. |

The first five-minute upgrade rehearsal in this series completed 8,400 requests without errors and 1,146 additional HTTPS probes across identity changes. Combined controller and ingress RSS averaged 60.96 MB and peaked at 69.41 MB. This run preceded the final host settings work. A separate signed switch test returned HTTP 429 on 22 of 320 burst requests. Independent rollback guests recovered both the previous release and the separated controller after deliberately failed restarts.

The second five-minute run included the new ingress socket and host settings. All 8,400 responses passed status and content checks. The 1,200 panel requests and 7,200 application requests ran with stable panel process IDs. Combined controller and ingress RSS averaged 65.42 MB and peaked at 73.03 MB. This excludes application processes, databases, Nginx, other services and transient helpers. The profile and live dashboard p95 times were 36.47 ms and 219.21 ms. The largest application p95 was 30.42 ms for WordPress. Another 1,152 HTTPS probes passed during the service transitions. Other isolated tests ran concurrently on the same hardware.

The last refinements to ID parsing, certificate lineages and retention of disabled cache settings were tested separately. The final access, lifecycle, signed dashboard and signed service switch guests passed, including 44 additional HTTPS probes during the switch. The macOS and Linux race suites, vet, module verification on macOS and binary self-test on Linux passed. No public certificate authority or external release service was used.

## Phases 37–40 — Existing panel migration and recovery

Independent ARM64 Debian 12 systemd guests exercised the former v1 migration tool. They had no network adapter or shared host directories. Releases and fixture keys stayed in the lab. Separate offline Docker builds and race tests used vendored dependencies.

| Phase | Checks |
| --- | --- |
| 37. Inspection | The signed upgrade from v1.1.10 preserved the existing service identity. A changed release file, a symlink in storage, a conflicting controller account and a held operation lock each stopped migration without restarting the original service. |
| 38. Trial | Minimal, Standard and Full retained existing listener and database helper accounts. A separate legacy guest retained administrator and restricted sessions, enforced the settings restriction and allowed logout. The trial blocked settings changes, a backup, the updater, root reconciliation and the database helper. |
| 39. Recovery | Guest-only fault injection terminated migration after account creation and immediately after directory exchange. Both recovered. An unstartable replacement caused automatic rollback. Rollback refused an edited unit. The original session survived and a logged-out session stayed revoked. Portable tests covered consumed recovery codes and an unreadable trial database. |
| 40. Acceptance | A changed user record blocked commit despite equal row counts. Interrupting commit after its durable decision completed forward on recovery. Independent update failures restored both original and separated services. A separate Full guest verified MariaDB and PostgreSQL tool login, access revocation, idle shutdown, restart and repeated table listings. |

The tenant fixture used an independent SSH, SFTP and FTP login and a separate managed site user. It checked the site directory and file inodes, modes, numeric owners, tenant write access, content and the restricted user’s platform assignment before and after each transition. The SQLite snapshot extracted from the backup passed integrity and credential comparisons. The signed reinstall passed with the restricted site account and retained the original session.

A previous fixture listed a regular shell login as an SSH-enabled managed account. The post-commit reinstall failed verification and the normal updater restored its snapshot. The migration guard now rejects a mismatched login before switching. It never changes an existing shell or group membership. The portable tests cover UID, GID, home and shell drift. The SSH preflight addition followed the load run. A separate repeat rejected a deliberately mismatched shell and then passed 140 HTTPS application probes across service transitions with the matching account. The signed reinstall and the original application checks passed again.

The five-minute Full trial completed 8,400 requests without errors. The two panel process IDs stayed fixed. The 600 profile and 600 live dashboard requests had p95 response times of 132.95 and 252.23 ms. Each of six hosted endpoints received 1,200 requests. WordPress had the highest application p95 at 90.16 ms. Combined controller and listener RSS averaged 62.17 MB and peaked at 68.42 MB across five-second samples. This excludes other host services, hosted applications and on-demand helpers. Other guests ran concurrently. Another 1,130 HTTPS checks of the hosted Go application succeeded across the switch and rollback. The panel itself restarted.

Full guests sometimes logged a Varnish service exit during VM poweroff after the suite. The package-only baseline showed the same warning. A dedicated guest received Varnish PONG replies from the same PID before migration and after rollback and commit. No production traffic, client data, public certificates or external release services were involved.

## Reproducing the guest tests

[The guest test script](../tests/systemd-vm.sh) creates system users, units, databases, local credentials, host config and test sites. Recovery replaces the fixture panel database. Never run it on a developer workstation, a shared test server or customer data.

1. Use independent disposable Debian 12 guests. This run used an Apple Silicon hypervisor, a 4 KiB-page ARM64 cloud kernel, a 7 GiB ext4 scratch disk per guest, three virtual CPUs, no NIC and no host directory shares. Boot systemd to multi-user mode with SSH available. Only loopback should exist. Reject any run with filesystem errors. Two initial scratch disks reported ext4 checksum errors. Their results were discarded. Repeated on clean disks using cached I/O and fsync, with no filesystem errors in the reported runs.
2. Before isolation, stage a private read-only Debian package mirror inside the disk. Include the package dependencies used in `scripts/linux/install.sh`, the six optional components, PHP 8.2 CLI, FPM and database drivers, both SQL clients, Node.js, restic, WordPress, OpenSSH client and server, Python 3, iproute2, procps, sudo, curl, OpenSSL, apt-utils and standard GNU tools. The WordPress Debian package must also be available as `/repo/wordpress_*.deb` inside the guest. This fixture extracts the core package without installing another HTTP server. No package server should be reachable during the test.
3. Build disposable test payloads for the guest architecture. Use Go with CGO for the panel binaries. Use the fresh v1.2 build instead of the tag and `now/` for the working tree. Each should include `deploycp`, frontend, assets, scripts, and `.env.example`. Include docs, readme and the SBOM for the signed case. Never include a real environment, database or signing key. From the repository root with a private output directory in `OUT`, the following commands prepare the auxiliary files and a read-only fixture tar for ARM64.

```bash
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o "$OUT/http-fixture" tests/testdata/http-fixture.go
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o "$OUT/db-fixture" tests/testdata/db-fixture.go
python3 scripts/release-sbom.py "$OUT/now" v9.9.9-lab
cp tests/systemd-vm.sh "$OUT/"
cp tests/testdata/sustained.py "$OUT/"
COPYFILE_DISABLE=1 tar -C "$OUT" -cf "$OUT/lab.tar" prev now http-fixture db-fixture systemd-vm.sh sustained.py
```

4. Attach the tar as read-only virtio disk `/dev/vdb`. Pass one case name as `labmode=CASE` on the kernel command line. In a root oneshot job after multi-user startup extract the trusted tar into an empty `/lab`, create the explicit marker `/lab/.disposable-deploycp-test` and run `bash /lab/systemd-vm.sh CASE`. Check its exit status, the individual assertions, the system journal and kernel logs. Power down before cloning a disk or moving the recovery volume.
5. For phases 16–18 include tests/testdata/sustained.py at the root of the read-only tar. Provide the systemd Python bindings, journal backend for Fail2Ban, bubblewrap, SSH, sudo, Redis tools, UFW and a kernel that supports unprivileged user namespaces. Run separate-ops, separate-firewall and separate-db on independent new disks. Run separate-load with the application fixtures, sustained.py and panel-auth.sh for the five-minute test. For a fifteen-minute run, set `DEPLOYCP_LOAD_SECONDS=900` in the guest test service and allow time for installation, the workload and the local update. Values below 300 are rejected. The request rates, error checks and per-endpoint minimum counts stay in force.
6. For the separate controller, use fresh disks for `separate-minimal`, `separate-expand`, `separate-full` and `separate-functional`. Use a clean copy of the stopped separate Full disk for each of `separate-update`, `separate-rollback`, `separate-db` and `separate-idle`. Include Python 3 for the socket checks.
7. Use a clean guest for each `listener`, `idle-minimal`, `idle-standard`, `idle-full`, `expand`, `upgrade`, `upgrade-signed` and `rollback` case. Run `solo-minimal`, `solo-standard` and `solo-full` one at a time on copies of the matching idle guests. Use `extended-full` for 36 five-second samples on the Full guest. Use `sweep-full` on a fresh Full clone for 66 five-second samples and a real session cleanup cycle. For `backup` attach a **new zero-filled** 512 MiB disk as `/dev/vdc`. This test formats the disk. For `restore` move only that disk to a separate fresh guest with the same fixtures. Discard all test disks and keys after verification.
8. For phases 19–24 run `separate-provision` on its own fresh disk with ACL tools, PHP 8.2 FPM, Node 18, Python 3.11, Git, SSH, ProFTPD, Certbot and the host fixtures. The script replaces Certbot temporarily inside that guest and creates a local SSH trust entry. The guest must have no external network adapter or shared host filesystems.

9. For phases 25–28 use `separate-life` with the phase 19–24 prerequisites, apt-ftparchive and a local file APT repository at /runtime-repo inside the disposable guest. Populate it with Debian 12 packages for nodejs, libnode108, python3.11-minimal, libpython3.11-minimal and libpython3.11-stdlib matching the installed dependencies. Include golang-1.19-go and golang-1.19-src Debian packages under extra-packages in the read-only tar. Leave the system Go command absent. This fixture rebuilds the local index.
10. For phase 29 run `separate-signed` on a different clean disk with the test bundle, OpenSSL and the generated SBOM. This case replaces curl inside the disposable guest with a local fixture for release downloads. Discard that guest after the test.
11. For the PHP installation case use a fresh Full guest with the same indexed repository and a matching php8.2-fpm Debian package in extra-packages. The `separate-php-package` case runs before any sites exist. It removes the guest's FPM package and requests installation through the dashboard. Use a new disposable guest only.

12. Run `separate-access` on a fresh Full disk with the phase 19–24 prerequisites, findutils, ACL tools, the OpenSSH server and client, ProFTPD and Varnish with its administration client. Ensure the guest repository includes proftpd-basic and the required modules, plus the PHP metapackages. The guest temporarily replaces Certbot. Use `separate-life` for the additional Git, runtime default and certificate checks. Each disk must be isolated from the host and other guests.


A fresh install, the authenticated dashboard expansion, a routine update, a failed update and a restore exercise different code paths. Recheck all applicable cases after modifying any of their shared scripts.


For `separate-load`, include the Debian WordPress package in `/repo` or package it in a `wordpress/` directory on the lab drive. The guest extracts WordPress core directly and uses a disposable MariaDB database.

### Offline manager test

Boot `separate-managers` on its own blank Debian 12 ARM64 guest with the Minimal package mirror, Node 18 packages and apt-ftparchive. Include `managers.tar` in the read-only payload. Its `extra/` directory holds matching Debian packages for python3.11-minimal, libpython3.11, libpython3.11-minimal, libpython3.11-stdlib, python3.11-venv, python3-pip-whl, python3-setuptools-whl, python3-distutils and python3-lib2to3. Include compatible Gunicorn and uWSGI wheels under `wheels/`, a Node 18 compatible npm distribution under `bundled/package/` and an npm cache primed for PM2 and debug 4 under `npm-cache/`. Use public packages and exclude credentials. The guest makes its own local APT index. Never add its fixture source to a real host.
