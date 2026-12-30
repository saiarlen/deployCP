# Panel security

## First administrator

The installer sets `SETUP_TOKEN_REQUIRED=true`. Use the private token shown in an interactive installation terminal within 60 minutes. The installer suppresses the value when output is redirected. To replace a lost or expired token, run `sudo deploycp setup-token` in a private server terminal. This invalidates the previous token. Setup removes the file and subsequent rotation is refused once an administrator exists. Never include the token in a URL.

Explicit bootstrap credentials still support unattended provisioning. The development example disables token setup. Replace its example session secret before use. Fresh managed installations create independent random `SESSION_SECRET` and `DATA_SECRET` values. Back up the environment file and database together under access controls.

### Rotating the login key

1. Keep SSH open. Take and verify a protected server backup. Stop ingress and the controller during the change.
2. Check for `DATA_SECRET` in the root-only environment. On an installation that lacks it, preserve the **exact old session key** as the data key in the same edit that changes the session key. Otherwise keep the existing data key unchanged. Use a private editor. Keep secrets out of terminal history and logs.
3. Assign an independent random 32-byte value encoded as hex to `SESSION_SECRET`. Restart the controller and ingress. Previous browser sessions will require sign-in. Verify a new login, second factor, managed application environment and a test database backup. If any check fails, stop changes and restore the paired settings.

This rotates the login key only. The data key protects stored credentials, TOTP seeds, application variables and archive authentication. Replacing that key without a migration makes existing data unusable. On upgrades from a build with unkeyed session fingerprints, sign in again.

## SSH protection

DeployCP v1.2.2 detects SSH listeners from active systemd sockets or the SSH master process. It falls back to the effective OpenSSH configuration when neither is active. A new UFW firewall must allow all detected SSH ports before activation. Existing UFW rules restricting SSH by source are preserved.

An update checks the stock DeployCP Fail2ban jail after the panel is healthy. The administrator action **Settings → Firewall → Sync SSH ports** repeats the check after a port change. It accepts no port input. Both paths leave the SSH listener, authentication methods and firewall access rules alone. The check skips customized jails and refuses a change if an established connection overlaps an SSH ban. A failed validation or reload restores the previous jail file. Use `sudo deploycp verify-host` to check the running jail.

Keep your existing connection open and verify a second key-based login before restricting password access. Keep an independent recovery console available. If a jail was customized, review its configured ports and ban action manually.

## Sign-in and sessions

Settings → Security → Two-factor authentication lets administrators require enrollment for administrators or everyone. Optional is the initial policy. People covered by the policy must enroll before continuing, including those already signed in. They cannot disable their factor while the policy applies. Keep recovery codes available before enforcement.

If a v1.2.1 HTTPS enrollment failed with a security token error and the panel keeps returning to Profile, the two-factor policy is still active. Once v1.2.2 is published, upgrade over SSH with `sudo bash /opt/deploycp/scripts/linux/install-remote.sh --update` if the dashboard is unavailable. Open the upgraded panel in a fresh tab and scan the new QR code. Keep the same panel address throughout. Required enrollment shows only setup and sign-out until verification succeeds. The confirmation form uses a same-origin referrer and the original CSRF checks.

Profile → Two-factor authentication lets each user enable an authenticator with the current password, a locally generated QR code and a six-digit code. Enrollment expires in ten minutes. Save all eight single-use recovery codes offline when shown. Sign in with your password and expand the verification field for the current authenticator code or one recovery code. A code used to enroll cannot also be used to sign in. Keep the server clock synchronized. When the policy permits it, disable and enroll again to replace depleted recovery codes. Enabling or disabling verification signs out other devices.

Profile → Active sessions shows browser, address and expiry when available. Revoke one session or all other devices. Already running requests may finish. The default lifetime is 24 hours. Set `SESSION_HOURS` from 1 to 720 for new logins. The login attempt limit applies by client and normalized account identifier. Audit entries include login outcomes after the captcha, session revocations, factor changes and recovery use.

## Database tools

In Settings → Security → Database tools, an administrator can restrict MariaDB Adminer, PostgreSQL Adminer and Redis info independently. Choose users with existing platform access, administrators only, or disabled. These controls apply to the panel routes, including requests from open tabs. They do not change native database permissions, application connections or independently exposed database tools. Both SQL engines use Adminer.

By default all three tools require administrator access. Automatic sign-in and periodic reconfirmation are off.

Optional confirmation applies to the current panel session and requires the second factor if enrolled. After expiry reopen the tool before submitting changes. Turning off credential injection alone does not terminate prior Adminer sessions. Disable the tool to block further panel requests. Keep any custom helper private and trusted, since automatic sign-in sends it database credentials. The bundled helper binds to loopback and checks panel-signed requests. Its files are private to the service account. A third-party helper must implement its own engine restrictions.

## Panel access by IP

Fresh installations try `https://SERVER_IP:8103/setup` when they have an allowed source. The installer uses the SSH client IPv4 address when available. If you connect through a bastion, VPN or a different internet connection, specify the browser's source address. You can pass these variables after `sudo` and before `bash deploycp-install.sh`.

| Variable | Values |
| --- | --- |
| `DEPLOYCP_PANEL_IP` | `auto` (default), an explicit server IPv4 address, or `off` for tunnel-only setup |
| `DEPLOYCP_PANEL_ALLOW` | An IPv4 address, up to 16 comma-separated IPv4 addresses or canonical networks, or explicit `any` for unrestricted IPv4 access |

For example, replace the documentation addresses in `sudo DEPLOYCP_PANEL_IP=203.0.113.10 DEPLOYCP_PANEL_ALLOW=198.51.100.7 bash deploycp-install.sh`. With automatic detection the installer can query ipify or ifconfig.me for the public address behind NAT. Verify the result and forward both TCP 80 and the chosen HTTPS port to the same host. The installer cannot change a router or cloud firewall.

- **Public IPv4** uses the built-in Go ACME client and the Let's Encrypt short-lived profile. Keep inbound TCP 80 reachable for [HTTP-01 validation](https://letsencrypt.org/docs/challenge-types/). The IP's HTTP server only serves challenge files. Existing domain certificate handling is independent. The renewal task checks after startup and every 12 hours, renews within 60 hours of expiry and retries failures hourly. Check General and Activity if renewal fails.
- **Private IPv4** requires a trusted IP certificate with a matching IP subject alternative name. Supply root-owned regular files `/etc/deploycp/panel-ip/IP/fullchain.pem` and `privkey.pem` with the key at mode 0600. Both the host and the browser must trust the issuing CA. Replace the files before expiry. DeployCP rechecks them during renewal.
- **No direct access** is the fallback when the source is unknown, a port is occupied or a certificate or firewall check fails. Use the printed SSH command. Keep TCP 2024 private. Never enter credentials into a public HTTP page or bypass a TLS warning.

After setup use `https://SERVER_IP:8103/`. **Settings → General → Panel access by IP** controls the port and source list independently of the panel domain. The panel security policy still applies. Use the managed proxy with secure cookies set to auto or true. Open Settings through a working panel domain or the local SSH tunnel before disabling IP access, changing its address or port, or excluding your current source. The root recovery command `sudo deploycp panel-ip-disable` removes managed IP access. Check your alternative route first. New upgrades leave this feature off unless previously enabled.

Nginx enforces the source list alongside the managed host firewall. Check cloud firewall rules independently. UFW and firewalld store persistent rules. The iptables fallback rechecks its volatile rules at the renewal check after startup. If the server moves, verify the address through SSH and update Settings manually. DeployCP does not silently publish a replacement address.

## Trusted proxies and HTTPS

The Linux installer binds the panel to 127.0.0.1. For tunnel setup, run `ssh -N -L 2024:127.0.0.1:2024 user@your-server` and open `http://127.0.0.1:2024/setup` locally. On shared hosts other local users may still reach the port. The ingress strips forwarded headers on loopback TCP. The managed TLS proxy uses a separate Unix socket with a peer identity check. On existing servers, leaving `PANEL_TRUSTED_PROXIES` unset preserves prior proxy handling unless HTTPS enforcement is enabled. To opt in, set a comma-separated list of the exact proxy IPs or CIDRs. An empty value trusts no proxies. Allow only proxies that overwrite both `X-Real-IP` and `X-Forwarded-Proto` using values they validated. Check the address recorded in the panel before changing IP allowlists. Never trust loopback on a multi-user host where untrusted workloads can reach the panel locally and impersonate the proxy. Isolate that listener first.

With a working TLS endpoint, set `PANEL_REQUIRE_HTTPS=true` and restart the service. HTTP requests then receive 403 and cookies require HTTPS. A loopback GET to `/robots.txt` remains available for the installer probe. Verify access from a separate browser while keeping SSH open. If the proxy is misconfigured, restore the prior environment over SSH and restart the panel. No hosted application URL needs to change.

## Site IP access

Open **Platforms → select a site → Security → IP Access Control**. Each managed site has its own policy. Existing blocked IPs remain blocked after upgrade. New sites start public.

- **Public** removes site IP restrictions. Basic Authentication and bot rules still apply.
- **Block selected IPs** returns HTTP 403 to listed addresses and networks.
- **Allow only selected IPs** returns HTTP 403 to everyone outside the list. Add the addresses used by your team, monitoring and webhooks. An allowed visitor still needs to pass other site checks. The dedicated certificate challenge path remains available for validation.

Use one address or CIDR network per line. Check the address shown by **Add my IP** before saving, especially when using a proxy or VPN. This button uses the address the panel sees. It is hidden for loopback and known Cloudflare proxy addresses. Switch back to Public from the dashboard if you exclude yourself. These settings leave dashboard access, SSH, firewall rules and Docker TCP relays unchanged.

Disable the managed Varnish policy before editing. For proxied Cloudflare sites, enable real visitor IP restoration. Bypass caching and purge stored responses on any external CDN or reverse proxy before restricting access. A cache can serve a response without contacting Nginx. Keep backend ports private. Verify the domain and aliases from allowed and unlisted networks after saving. A denied external health check can show an access warning.

## Process and file boundaries

The [controller and ingress](separated-panel.md) use separate non-login accounts. A socket-activated root helper handles privileged operations. The installer refuses to repurpose a pre-existing controller account. Restrict write access to the release, system units, configuration and backup hooks.

The controller can read and write panel data. It receives configuration through systemd. The ingress receives no panel secrets and cannot read the database. Database tools use a third identity, normally deploycp-dbui. Managed site processes and Git commands run as tenant users.

Keep the matching encryption key with each protected database snapshot. Backups and root-owned runtime configuration may contain sensitive data.
