# DeployCP v1.2 stabilization and verification

This report covers the working copy of DeployCP for fresh installations and subsequent managed updates. The Go controller, ingress, host worker, SQLite ledger, Jet templates and systemd services remain in place. There is no migration from a legacy installation. No production host, registry, release signing key or customer database was used.

## Release decision

Treat this build as a **local test candidate**. The [systemd qualification report](v1.2-systemd-readiness.md) covers Debian 12 ARM64 installation, backup, replacement-host recovery and sustained load. The Docker results below cover additional cases with a simulated service manager. Public certificate renewal, other host environments and signed delivery still need independent validation.

## Phase coverage

| Phase | Implementation and evidence | Boundary |
| --- | --- | --- |
| 77 · Baseline | Collected source separately from the live workspace, including untracked code, assets, tests, configuration examples and migrations. Built a prior controller from a separate pre-change source copy. | HEAD was `5355c02`. The working tree already contained significant uncommitted work. The test input was a source snapshot. A clean clone from that commit alone lacks necessary files. |
| 78 · Administrator security | Fresh managed installs use a loopback listener, one-time setup token, independent login and data keys, and production configuration checks. The repository serializes first-admin creation. Password updates compare the previous hash. Profile edits only change name and email. Security changes revoke registered sessions. ORM logging omits bound parameters. | Existing encrypted data needs the original key. See [login key rotation](panel-security.md#rotating-the-login-key). This change provides no bulk data-key re-encryption. |
| 79 · Access boundaries | Preserved controller and site identities. Ingress discards forwarded headers on loopback TCP. Database access settings propagate read errors. External HTTP probes and alert delivery check resolved destinations and refuse redirects. Managed ProFTPD requires explicit TLS. | Tested a real TLS handshake and rejection of a plaintext login attempt. A generated FTPS certificate still needs out-of-band verification. Git and package fetches run under site identities and have network access. |
| 80 · Operation recovery | Added resource IDs and sanitized failure guidance to job history, preserved the shared operation lock and added bounded shutdown handling. Added `teardown-managed --preview` and required `--confirm` for retirement. | Preview reports inventory. Final checks can still block removal. Host writes and SQLite commits can diverge after a crash. Inspect before reconciliation. |
| 81 · Platform backup | New managed archives use stable platform directories. Archive authentication binds the backup and site IDs. Files-only backup and restore skip database exports, including the pre-restore safety copy. Data-only recovery and combined recovery retain their separate confirmations. | Tests cover archive boundaries, metadata, invalid links, tampering, cross-site refusal, renamed records and interrupted restore recovery. Legacy name-based archives may lack authentication. |
| 82 · Server backup | New installs enable scheduled local SQL and eligible Redis exports. The archive records scope, build, architecture and managed account mappings. Added owner-only staging, Restic-only retention and [offline inspection](../scripts/linux/check-backup.sh). | The verifier checks stream integrity, required entries, SQLite and export inventory. A local tarball is sensitive and unauthenticated. Restic-only mode still needs temporary plaintext space. Full server reconstruction remains operator-led. |
| 83 · Installation | Standard is the fresh default. Administrators can preview Standard, Full or individual components. Expansion checks the approved plan, service state, supporting tools and available staging space. Disabled services are preserved. | Simulated fresh Minimal, Standard, Full and Custom requests. Exercised stale plans, concurrent work, retry, missing components and refusal to stop a required database. Package manager changes can require manual repair. |
| 84 · Runtime and Git | Added relative working directories, nested Python dependency tracking with bounded input, staged Node dependencies, generated-tree rollback checks and managed environment refresh on restart-enabled Git deploys. A static site no longer requests an app restart by default. | Owner-supplied modules are preserved. Checkout still requires clean fast-forward history under `htdocs`. Real external dependency installation and every systemd restart failure combination remain unverified. |
| 85 · Site workflows | Restored managed maintenance exceptions and alias controls. Managed Let's Encrypt certificates enter a renewal schedule. Existing access rules still apply during maintenance. Preserved restricted vhost editing and Varnish integration. | Real Nginx served primary and alias fixtures. Exempt clients received 200, other clients 503 and explicitly blocked clients 403. A supplied real-IP header did not grant access. Public ACME and external DNS were outside the run. |
| 86 · Browser and dashboard | Shipped local styles, icons, scripts, charts and editor modules. Deferred editor initialization. Fixed tab selection and compact layout. Dashboard collection stops on shutdown. | Chrome loaded five synthetic authenticated views at 390 and 1280 pixels, including the editor module. The check covers rendering, assets and selected tabs. It does not drive every mutation form. |
| 87 · Simplification | Separated archive processing and backup operations from the platform operations service. Reused one Git form and shared domain controls across platform views. Kept a single controller and existing journal. | Restricted management operations remain explicit. Unrestricted shell hooks, arbitrary vhost text and automatic legacy adoption remain excluded. |
| 88 · Performance | Exercised memory-limited Docker profiles, authenticated requests and local microbenchmarks. See measurements below. | Brief samples cannot establish whole-server or overnight performance. |
| 89 · Packaging | Added matching `--version` output to both executables, an explicit script list, an inventory of packaged frontend libraries and a version check against the archive name. Tested different controller builds across the update boundary. | The `.deploycp-v2` file is an internal disk-layout marker required by the previous rollback binary. Product and package labels use v1.2. The previous controller ran with the harness installer and ingress. This was not a pair of independently published releases. |
| 90 · Verification | Exercised module checks, vet, Go tests, race detection, shell checks, profile fixtures, browser rendering, advisory scanning, a packaged Linux ARM64 build and disposable service tests. | No external infrastructure, native AMD64 or AWS Graviton runs. No published or production-signed artifacts. |

## What the verification caught

- A private extraction umask left templates unreadable by the non-root controller. The old readiness probe accepted a working robots endpoint even when setup returned 500. The installer now applies the same release permissions as the updater, limits the default backup directory to root and requires a 200 from the setup page.

- A renamed on-disk marker prevented the prior controller from accepting a rollback. Preserving the marker restored recovery.
- The first release allowlist referenced a nonexistent Adminer script. The package test caught this even though the Go tests passed.
- Loading a nonexistent local editor loader and activating the wrong website tab both passed static template checks. The browser check now loads the editor module and verifies the active tab.
- A profile write could overwrite a newer password hash. A regression test writes a stale profile after changing credentials and checks that the new hash survives.
- An earlier archive fixture encrypted SQL passwords with the login key. It now uses a distinct storage key and checks that neither secret appears in the exported SQL.
- The first dependency scan identified five package-level and three module-level advisories outside detected call paths. Patched Fiber, fasthttp, x/crypto and compression dependencies passed in a separate source copy before adoption. The minimum Go version is now 1.26. The toolchain pin is 1.26.12.

## Measurements

The following figures come from disposable Debian ARM64 containers on a shared Apple Silicon development machine. The harness issues 40 sequential authenticated requests to `/profile` through the ingress after restarting the panel. It records the 38th ordered duration and sums `VmRSS` for the controller and ingress at the end. Other builds were running concurrently. RSS includes shared pages and these samples do not measure idle memory, total system memory or a fully provisioned stack.

| Simulated profile | Container cap | Panel RSS after requests | Request p95 |
| --- | ---: | ---: | ---: |
| Minimal | 1 GiB | 44.8 MiB | 5.7 ms |
| Standard | 2 GiB | 49.8 MiB | 30.8 ms |
| Full | 4 GiB | 45.6 MiB | 24.0 ms |
| Custom | 2 GiB | 48.7 MiB | 68.0 ms |

The Full sample was below the proposed 80 MB panel threshold. The spread in latency warrants a dedicated unloaded run before comparing profiles. Native macOS ARM64 benchmarks measured 49.1 µs per current-schema check, 26.5 µs per large-log tail and 97 ns per cached dashboard sample. The cache benchmark excludes HTTP, rendering and collection.

## Verification record

- The final Go module checks, vet, uncached tests, race tests, profile fixtures and shell parsing passed. The Go advisory scan on the macOS source and npm advisory check on the frontend lockfile reported no vulnerabilities. These tools cover their own databases and scopes. They cannot establish the safety of the host OS, Adminer, external repositories or site dependencies.
- The lockfile installed offline with install scripts disabled. Chrome verified local assets, tab activation, viewport width and Monaco loading. The browser test used synthetic data.
- Cross-compiled the ingress for Linux AMD64, ARM64 and ARMv7. The full controller package was tested on Linux ARM64 only.
- The unsigned Linux ARM64 v1.2.0 archive passed both self-tests and version checks. Both binaries report Go 1.26.12 and passed binary-mode govulncheck. The archive had 267 unique entries and a 55-component CycloneDX inventory. Bundled UI and Adminer files matched the workspace byte-for-byte. The verified SHA-256 is `62dce2116d916674d3e6b188ece9448aff1e81fb024c6fe84d1a83da2ec096b2`.
- The final Docker suite exited successfully with `PASS isolated Linux integration suite`. Tests used loopback networking, zero host mounts and disposable fixtures. The suite covered browser authentication through the real ingress, ProFTPD, Nginx, local Adminer isolation, SQL export and independent imports, platform SQL and Redis restoration, rejection of corrupted inputs, Restic verification, and failed and interrupted upgrades. Its signature tests used local fixture keys and simulated downloads.

## How to repeat the checks

Run from the project root using the pinned toolchain with CGO available. Use only trusted dependency caches and a disposable Docker runtime. The suite builds the Debian test images before starting network-isolated containers without host mounts. Set `DEPLOYCP_PRIOR_SOURCE` to a trusted, separate source root for a distinct controller. Without it the upgrade drill uses the current build on both sides.

```sh
go mod verify
go vet ./...
go test -count=1 ./...
go test -race -count=1 ./...
go test ./internal/bootstrap ./internal/utils ./internal/services -run '^$' -bench 'Benchmark(SchemaCurrent|TailLargeLog|DashboardCachedLive)' -benchmem -benchtime=500ms
go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
bash tests/profiles.sh
bash tests/isolated-linux.sh
```

For the browser fixture use Node.js 22, Chrome and `playwright-core` 1.57.0 available on the Node module search path. The test uses synthetic pages generated by the panel test harness. The output directory should be new and private. To test a packaged or installed asset tree, set `DEPLOYCP_TEST_ASSETS` to its absolute `frontend/assets` directory.

```sh
bash tools/frontend/build.sh
export DEPLOYCP_RENDER_FIXTURES="$(mktemp -d)"
go test -count=1 -run '^TestOfflineHostingViews$' ./internal/bootstrap
node tests/offline-ui.cjs
node tests/panel-ui.cjs
```

## Before production use

1. Include source, templates, frontend manifests, lockfile, build scripts, workflow and tests in a reviewed revision. Rebuild from a clean checkout and compare the package inventory. The generated vendor tree belongs in the archive and is ignored by Git.
2. Test public certificate renewal and a signed upgrade between distinct releases on representative hosts. The local rollback drill used a deliberately rejected test version.
3. Repeat the [recovery drill](upgrade-recovery.md) with production-scale, sanitized data, separately managed repository credentials and explicit recovery objectives. The small lab fixture covers managed resources on a replacement OS.
4. Compare sustained traffic against the intended concurrency, latency and memory budgets on production-sized hosts. Include off-host latency and an overnight run for capacity planning.
5. Validate supported CPU targets and the signed delivery path before publication. Keep the private signing key outside test containers.
