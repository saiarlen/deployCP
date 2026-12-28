# DeployCP v1.4 panel guide

## Everyday use

- Use the sidebar or press **Ctrl+K** or **⌘K** to find a page or an assigned platform. **Docker** opens the platform list with its Docker filter applied.
- Select a dashboard metric or change the time window. The CPU chart includes peak core samples when available. Expand the core details for the latest values. Live data pauses when the tab is hidden.
- Choose **Profile → Appearance** for light, dark or system mode and a personal accent. Administrators can also reach this control in **Settings → General**. A failed save restores the previous choice.
- Open **Recent jobs** as an administrator to review operation state, stage and diagnostic details. Check the resource before repeating a timed-out operation.
- Successful changes show brief confirmation. Errors remain available to dismiss. Include the reference, when shown, when asking an administrator to investigate. Keep passwords, session cookies and recovery codes private.
- Save newly issued credentials in a password manager before closing the password dialog. If you lose a generated password, use the relevant password reset action. Authenticator recovery codes still use their own protected screen.

## How the panel fits together

Go and Jet serve the existing pages and POST forms. Vue owns the shared navigation, search, theme controls, confirmation dialog, feedback and dashboard. Native browser controls handle the site editor and operational forms. This keeps URLs, CSRF checks, role enforcement and server validation in the existing Go handlers. A page reload still occurs on navigation and many form submissions.

| Area | Compatibility checks |
| --- | --- |
| Setup, login and profile | Setup token, captcha, authenticator and recovery codes, account details, password changes, device sessions, database approval |
| Dashboard | Host profile, IP copy, resource counts, CPU, memory, disk, load, network, history windows and Docker summary |
| Platforms | Scoped list, search, type filters, creation, SSH owner, runtime version selection, maintenance and typed deletion |
| Website management | Runtime and service controls, SSL and aliases, Vhost, Varnish, access restrictions, databases, Redis, SSH, FTP, forwarding, cron and operations |
| Docker | Engine readiness, project discovery, lifecycle controls, logs, health, storage, database tools and TCP relays |
| Files and recovery | Multi-selection, upload progress, archive operations, permissions, revision-aware Monaco editing, log filtering, backup scope and restore confirmations |
| Settings and updates | General, Security, Users, Events, Services, Port Info, Firewall, signed updates and restart recovery |

Two authenticated GET routes supplement the previous endpoints. The platform directory returns only display fields and authorized links. Dashboard event streams recheck the session on reconnect, last about 24 seconds and share eight slots. Clients fall back to the existing live metrics endpoint when streaming is unavailable. Jobs continue to use the administrator-only job history endpoint. The browser does not automatically retry changes.

For new server errors, use a typed public notice with a stable code, a summary and an actionable hint. Never use command output, credentials, raw SQL or a request body as the message. Existing validation strings are supported. The compatibility filter cannot guarantee safe handling of arbitrary diagnostic output. The JSON error field is retained for older clients.

## Build and verify

Build assets with `bash tools/frontend/build.sh` before running a development checkout. Releases contain local scripts, fonts, styles and editor assets. No frontend toolchain is required on the installed server. Use the [verification commands](stabilization.md#how-to-repeat-the-checks) for Go and browser tests.

To compare two private fixture directories generated with the same data, run `python3 tests/form-parity.py /path/to/before /path/to/after`. The comparison checks rendered controls and validation attributes. It excludes the Vue shell controls and typed confirmation input, which require browser tests. Repeated forms count once per rendered occurrence.

For an upgrade rehearsal, build the previous trusted checkout's frontend first. Set `DEPLOYCP_PRIOR_SOURCE` to that checkout when running `bash tests/isolated-linux.sh`. The lab uses the previous controller and built UI if present, with the current test installer and a simulated service manager. Verify the final signed package, reboot and service recovery on disposable systemd hosts before production rollout.
