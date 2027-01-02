# Contribute to DeployCP

We welcome contributions to the Go control panel, Vue interface, Linux integrations and documentation. For a first change, try keyboard navigation at a small screen size, improve an installation error message or add a minimal deployment recipe.

1. Check [open issues](https://github.com/saiarlen/deployCP/issues), especially **good first issue** and **help wanted**. Describe a larger change in an issue before building it. Share a minimal example and a test plan.
2. Fork the repository, clone your fork and create a branch from main. Work on a disposable host or in dry-run mode. Never run an installer or recovery test against a production machine.
3. Make a focused change. Preserve server-side validation, role and site checks, session protections, accessibility and existing installations. Keep secrets out of errors, logs, screenshots and fixtures.
4. Add a regression test. Explain the behavior before and after, checks run, omitted checks and any recovery steps. For visual changes include desktop and mobile screenshots using synthetic data.
5. Open a pull request against main. Do not include generated vendor directories, local databases, packages, access keys or deployment artifacts. Contributions to DeployCP are covered by the [MIT license](LICENSE). Respect third-party license notices.

For a possible vulnerability, follow [private reporting guidance](SECURITY.md).

## Documentation

GitHub Pages serves the static files in docs. Preview with `python3 -m http.server 8000 --bind 127.0.0.1 --directory docs` and open http://127.0.0.1:8000/. Keep links relative to the project, including nested GitHub Pages paths. Update search-index.js for changed headings, llms.txt and sitemap.xml for new pages, and check anchors with JavaScript disabled. Use synthetic data for screenshots.

For a new release, update pinned examples only after checking the actual installer digest on GitHub. Verify both the version and SHA-256 in the installation guide, README and generated commands. Check the offline docs included in release archives.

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
VERSION=v1.4.5 DEPLOYCP_TEST_RELEASE=1 bash scripts/linux/build-release.sh arm64

# Build all three targets
bash scripts/linux/build-release.sh
```

For signing key replacement, repository moves and policy renewal, follow the [recovery runbook](docs/upgrade-recovery.md#key-rotation-and-repository-migration). Only the regular release key belongs in GitHub Actions. Keep the recovery private key offline.

Archives and checksums go into `dist/`. Local signing is optional. See [signature verification and key setup](docs/upgrade-recovery.md#release-verification) before using any package.
