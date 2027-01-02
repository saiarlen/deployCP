# DeployCP

**An open-source Linux hosting control panel for your own VPS.** Run WordPress, PHP, Node.js, Python, Go, static sites and Docker Compose projects side by side. Manage Nginx, SSL certificates, databases, SSH access, logs and backups from one self-hosted dashboard.

[![Latest release](https://img.shields.io/github/v/release/saiarlen/deployCP?color=00795b)](https://github.com/saiarlen/deployCP/releases/latest)
[![Release workflow](https://github.com/saiarlen/deployCP/actions/workflows/release.yml/badge.svg)](https://github.com/saiarlen/deployCP/actions/workflows/release.yml)
[![License MIT](https://img.shields.io/badge/license-MIT-00795b)](LICENSE)
[![Contributions welcome](https://img.shields.io/badge/contributions-welcome-2860bb)](CONTRIBUTING.md)
[![Sponsor saiarlen](https://img.shields.io/badge/Sponsor-%E2%99%A5-d44b85?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/saiarlen)

**[Install on a VPS](https://saiarlen.github.io/deployCP/install.html)** · [Documentation](https://saiarlen.github.io/deployCP/) · [First website](https://saiarlen.github.io/deployCP/platforms.html) · [Docker guide](https://saiarlen.github.io/deployCP/docker.html) · [Contribute](CONTRIBUTING.md)

[![DeployCP dashboard showing CPU, memory, traffic, services and website status with sample data](docs/media/overview.png)](https://saiarlen.github.io/deployCP/)

## Why DeployCP?

Keep the stack that fits each project. Run a PHP store with MariaDB, a Go API under systemd and a Compose stack with its own PostgreSQL volume on the same Linux host.

- **Native apps and containers together.** Choose a runtime per site. Add rootless Docker when a project needs it.
- **See what will ship.** Review a captured Docker source snapshot before deploying. Check the active release and distinguish a new deployment from a rebuild.
- **Keep databases private.** Use the panel’s database tools or grant a site SSH login access to a specific localhost relay.
- **Manage the web server with context.** Check certificate coverage for aliases, test Nginx rules, compare changes and inspect history.
- **Investigate and recover.** Filter retained logs by local date, inspect recent jobs and choose files, application data or Docker volume recovery.
- **Serve the UI locally.** The Go controller and ingress use bundled browser assets. The installed panel needs no external frontend CDN.

## Install DeployCP v1.4.4

Start with a **fresh systemd Linux server** you control, SSH and sudo access, Bash, curl, OpenSSL, tar and coreutils. Keep the provider console available. The installer configures system packages, accounts, Nginx and host safeguards. Take a snapshot before proceeding.

[Choose a profile and copy a verified command](https://saiarlen.github.io/deployCP/install.html#pinned-install) or use the Standard profile below for PHP and MariaDB. Review the [release](https://github.com/saiarlen/deployCP/releases/tag/v1.4.4) and [installer](https://github.com/saiarlen/deployCP/blob/v1.4.4/scripts/linux/install-remote.sh) before granting root access.

```bash
(
  set -eu
  work=$(mktemp -d "$HOME/deploycp-install.XXXXXXXX")
  cd "$work"
  echo "Installer saved in $work"
  curl -fsSL --proto '=https' --proto-redir '=https' \
    https://github.com/saiarlen/deployCP/releases/download/v1.4.4/deploycp-install.sh \
    -o deploycp-install.sh
  echo '1d3fe83feadf7a046182b35d10e10e3f6f6a0c57d8a83c3f3f3d2511902b58eb  deploycp-install.sh' | sha256sum -c -
  sudo DEPLOYCP_VERSION=v1.4.4 bash deploycp-install.sh --profile standard
)
```

1. Open the installer’s HTTPS setup link from the permitted IPv4 address, usually `https://SERVER_IP:8103/setup`. Use the printed SSH tunnel if direct HTTPS is unavailable. Keep TCP 2024 private.
2. Enter the separate, single-use token within 60 minutes. Create the administrator and enable two-factor authentication. Never share the token or bypass certificate warnings.
3. Run `sudo deploycp verify-host`, verify another SSH login, configure off-host backups and [publish your first site](https://saiarlen.github.io/deployCP/platforms.html).

**Already installed?** Read [updates and recovery](https://saiarlen.github.io/deployCP/recovery.html) before changing versions. For interrupted installations, preserve the original private installer directory and [follow the resume procedure](docs/upgrade-recovery.md#resume-an-interrupted-installation).

| Profile | Includes |
| --- | --- |
| Minimal | Panel, Nginx, SQLite, TLS tools and host safeguards |
| Standard | Minimal plus PHP-FPM and MariaDB |
| Full | Standard plus PostgreSQL, Redis, FTPS, Varnish and rootless Docker |
| Custom | Minimal plus your selected components |

Linux archives target amd64, arm64 and armv7. Packages and host features vary by distribution. See [installation requirements](https://saiarlen.github.io/deployCP/install.html) and [lab coverage](docs/production-readiness.md).

## What can I host?

| Goal | Guide |
| --- | --- |
| Publish static files, PHP or WordPress with MariaDB | [Websites, domains and SSL](https://saiarlen.github.io/deployCP/platforms.html) |
| Launch a Node.js server, Flask app, Go service or binary | [Runtime examples](https://saiarlen.github.io/deployCP/runtimes.html) |
| Deploy Compose, a Dockerfile or a public image | [Docker, health checks, databases and TCP relays](https://saiarlen.github.io/deployCP/docker.html) |
| Edit files, sync Git, schedule cron jobs and inspect logs | [Platform tools](https://saiarlen.github.io/deployCP/operations.html) |
| Manage users, branding, SSH, firewall and services | [Panel settings](https://saiarlen.github.io/deployCP/panel.html) · [Access controls](https://saiarlen.github.io/deployCP/security.html) |
| Diagnose failures, repair a platform or restore data | [Troubleshooting](https://saiarlen.github.io/deployCP/troubleshooting.html) · [Operator reference and CLI](docs/operator-reference.md) |

<details>
<summary>See the Docker workspace and release review</summary>

![Docker container status and per-service controls with sample data](docs/media/docker.png)

![Docker deployment review with sample data](docs/media/review.png)

</details>

## Security and deployment scope

DeployCP targets **trusted applications on one server**. Managed installations separate the non-root ingress, controller and privileged host worker. Sites have dedicated Linux identities. Signed release checksums support verified updates. The initial installer and its published checksum still require a trusted source.

Projects share a host kernel and managed Docker engine. Use stronger isolation for mutually untrusted tenants. Restrict panel access, patch your applications and test recovery independently. Review [process boundaries](docs/separated-panel.md), [release verification](docs/upgrade-recovery.md#release-verification) and [open readiness checks](docs/production-readiness.md) before a production rollout. Report security concerns [privately](SECURITY.md).

## Help build DeployCP

We welcome Linux testers, Go and Vue contributors, technical writers and people willing to try an installation on a fresh VPS. A reproducible bug report or a tested recipe is a useful first contribution.

[Contributor guide](CONTRIBUTING.md) · [Good first issues](https://github.com/saiarlen/deployCP/issues?q=is%3Aissue+is%3Aopen+label%3A%22good+first+issue%22) · [Report a bug or suggest a feature](https://github.com/saiarlen/deployCP/issues/new/choose)

If DeployCP helps you run a server, **star this repository** so others can find it. [Sponsor @saiarlen](https://github.com/sponsors/saiarlen) to support development and maintenance.

## License

DeployCP is available under the [MIT license](LICENSE). Bundled third-party software and assets retain their respective licenses, including [Adminer](https://www.adminer.org/), [Inter](docs/media/Inter-LICENSE.txt), [Lucide](docs/media/Lucide-LICENSE.txt) and the [runtime icons](tools/frontend/src/runtime-icons/LICENSE.md).
