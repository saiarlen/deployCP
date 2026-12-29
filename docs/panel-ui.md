# DeployCP v1.4 panel guide

## Everyday use

- Collapse the desktop sidebar with the button next to the hostname. Your browser remembers the choice. Hover or focus an icon for its label. On mobile, open the navigation drawer from the top bar and close it with the close button or Escape.
- Press **Ctrl+K** or **⌘K** to search pages and assigned platforms by name, domain, alias or runtime. Administrators can also search settings sections. Use the arrow keys to highlight a result, Enter to open it and Escape to close search. **Docker** opens the Docker workspace.
- Open the account menu at the bottom of the sidebar for **My profile**, **Security**, **Active sessions**, **Appearance** and **Sign out**. The top bar theme menu saves Light, Dark or System mode for the same account.
- The footer shows the installed version. Administrators can select it to open **Updates**.
- Select CPU, memory, disk, network or load on the dashboard. Choose a window from one hour to 90 days. Averages use stored samples. Peaks include recent live readings. CPU core details show the latest readings only. Live updates pause in hidden tabs. **Stale** means the last reading may be out of date.
- Use the platform list to check SSL coverage and the latest recorded health. An enabled platform can still be unavailable. **Unverified** means there is no conclusive recent result. Opening the dashboard does not send new requests to your sites.
- **Docker applications** shows administrators the last recorded container status and resource usage. A running container can still have a failing website. Samples older than three minutes are labeled **Last recorded** and stay visible for up to 24 hours. They do not establish current health.
- Administrators can open service, firewall, backup and certificate details from server health. Checks are shared for up to one minute. **Unavailable** means the panel could not verify that item.
- In **Platforms**, search by name, domain, alias or runtime. The **Proxy** filter includes linked runtime applications. The counters reflect the current search and runtime selection. Select **Needs attention** to find service problems, pending setup and certificate warnings. **Setup needed** means the selected runtime is waiting for its application service. Use **… → Runtime** to configure it. **Health** sorting puts those platforms first. Reload the list for the latest recorded checks.
- In **Create platform**, select a runtime and enter your domain. The panel suggests an editable SSH username and derives the platform name if you leave it blank. Managed servers set the document root automatically. Save the SSH password before submitting. If no runtime version is ready, administrators can open **Manage runtimes** to install one and then reload the form. The WordPress option enables permalink routing only. Upload WordPress separately.
- Select the platform name to manage it, the external arrow to open its domain, or the SSL status to check certificates. Expand the alias count to open another domain. If the certificate lookup fails, domain names remain visible and the external links are unavailable until the scheme can be verified. The **…** menu lists available shortcuts. Administrators also have a **Backups** shortcut. The URL preserves search, filters and sort order.
- Open a platform and choose a section in the left navigation. On narrow screens, in File Manager and in Logs, use the section picker below the platform name. **Site enabled** means maintenance mode is off. Check the service status separately.
- Use **Runtime** to configure an application, change a version or tune PHP. Autostart controls the next boot. **Domains & SSL** shows certificate coverage. **Nginx** includes the request size limit and site rules. The optional local editor uses the same validation as the text field.
- For Docker, use **Deployment** for source and validation, **Networking** for TCP relays, and **Recovery** for container backups. Website backups in **Operations → Backups** have a separate restore scope.
- **Cron jobs** supports creating and editing scheduled commands. Edits open the existing expression in custom mode. Use five numeric fields or a preset such as `@daily`. The command can span multiple lines and is limited to 4096 bytes. Times follow the server clock.
- Under **SSH & FTP**, choose **SSH users** or **FTP users**. An **Owner** label identifies the site account when SSH login is disabled. Configure visitor IP restrictions under **Security**.
- Use the left and right arrow keys to move between sub-tabs. Changing sub-tabs keeps unsaved fields on the page. Press Escape to dismiss a menu or dialog. For destructive actions, enter the exact confirmation text if prompted.
- Bookmark **Operations → Git deploy**, **Backups** or **Repair** to reopen that section directly. Use **Refresh backups** or **View latest result** after a background operation finishes.
- Choose **Profile → Appearance** for light, dark or system mode and a personal accent. Administrators can also reach this control in **Settings → General**. A failed save restores the previous choice.
- **Settings → Services** separates system services, runtimes, Docker hosting on managed hosts and installation profiles. Use **Runtimes** to install or change versions. Assignment counts show explicit platform choices. Removal also checks shell dependencies, protected versions and system defaults.
- **Settings → Users** opens a scoped editor. Choose **User** to assign one or more platforms. The account menu opens changes for review before saving.
- **Activity** filters by user, event or resource and date in the panel timezone. Filters persist through pagination. **Ports** lists runtime and relay assignments and checks TCP availability.
- **Security** controls access to DeployCP. **Firewall** shows host rules and protected ports. The SSH sync action updates Fail2ban only. Manage Docker-owned rules from the linked application.
- Open **Recent jobs** as an administrator to review operation state, stage and diagnostic details. The dialog refreshes every five seconds while a job is queued or running and the page is visible. Use **Refresh jobs** to retry after an error. Select a job to open its platform or the relevant settings when available. Check the resource before repeating a timed-out operation.
- Sign in with your username or email, password and the security check. If two-factor authentication is enabled, enter an authenticator code or an unused recovery code on the next screen. After five minutes or five incorrect codes, start again.
- Successful changes show brief confirmation. Errors remain available to dismiss. Include the reference, when shown, when asking an administrator to investigate. Keep passwords, session cookies and recovery codes private.
- Save newly issued credentials in a password manager before closing the password dialog. If you lose a generated password, use the relevant password reset action. Authenticator recovery codes still use their own protected screen.

## Profile

- **Account** shows your username, role and status. Edit your name or email, then save or cancel. Unsaved edits stay in place when switching tabs.
- **Security** lets you change your password or manage your authenticator. A new password needs at least 10 characters and must fit in 72 UTF-8 bytes. Changing it ends every session. The panel accepts up to 10 password change submissions per minute from each client IP address. Leaving the Security tab clears password and verification fields. Closing the authenticator form also clears its fields.
- **Two-factor authentication** uses a QR code or manual setup key followed by a six-digit code. Store the eight single-use recovery codes securely when shown. Enabling or disabling the authenticator signs out other devices. If enrollment is required, complete setup before continuing. You cannot disable a required authenticator.
- **Sessions** lists the current browser first. Review sign-in and expiry times and copy the IP address. Confirm before signing out another session or all other devices. To end your current session, use **Sign out** in the account menu.
- **Appearance** saves your theme and accent automatically. Settings and Profile share the same preferences.
- Open a tab with Enter or Space after moving focus with arrow keys. Existing links to `/profile#two-factor` and `/profile#active-sessions` open the relevant controls.

## Updating DeployCP

Open **Updates** as an administrator. Choose **Check for updates** to refresh the available version. **View release notes** opens the matching GitHub release when available. Review the installed and target versions before confirming **Install update**. If another check changes the target, check again and confirm the new version.

During installation the panel can disconnect briefly and managed services may restart. Progress is estimated from updater output. The page reconnects automatically. If your session expires, sign back in and open **Updates** to check the result. A connection loss alone does not indicate whether installation succeeded.

Expand **Installation log** to review the latest run. The panel shows up to the last 64 KiB. Review diagnostic output for sensitive information before sharing. If an update stops, address the reported issue and check the installed version before retrying. Live updates are disabled in development mode.

## How the panel fits together

Go and Jet serve the pages and POST forms. Vue handles navigation, search, theme controls, confirmation dialogs, feedback, the dashboard and the platform list. After sign-in, Reka UI provides search suggestions, platform action menus, filters, sorting and runtime version selection. The version picker updates the original form field so the server receives only the active runtime. Login and two-factor verification use native fields. All controls load from local assets. Existing Go handlers enforce permissions, CSRF checks and validation.

| Area | Compatibility checks |
| --- | --- |
| Setup, login and profile | Setup token, captcha, authenticator and recovery codes, account details, password changes, device sessions, database approval |
| Dashboard | Host profile, IP copy, resource counts, CPU, memory, disk, load, network, history windows and Docker summary |
| Platforms | Scoped list, aliases, runtime and status filters, sorting, SSL, quick actions, creation, SSH owner, runtime version selection, maintenance and typed deletion |
| Website management | Runtime and service controls, SSL and aliases, Vhost, Varnish, access restrictions, databases, Redis, SSH, FTP, forwarding, cron and operations |
| Docker | Engine readiness, project discovery, lifecycle controls, logs, health, storage, database tools and TCP relays |
| Files and recovery | Multi-selection, upload progress, archive operations, permissions, revision-aware Monaco editing, log filtering, backup scope and restore confirmations |
| Settings and updates | General, Security, Users, Activity, Services, Ports, Firewall, signed updates and restart recovery |

The platform directory and dashboard platform list respect the same site permissions. Server health and recent jobs require an administrator account. Dashboard event streams recheck the session on reconnect, last about 24 seconds and share eight slots. Clients fall back to the existing live metrics endpoint when streaming is unavailable. Jobs continue to use the administrator-only job history endpoint. The browser does not automatically retry changes.

For new server errors, use a typed public notice with a stable code, a summary and an actionable hint. Never use command output, credentials, raw SQL or a request body as the message. Existing validation strings are supported. The compatibility filter cannot guarantee safe handling of arbitrary diagnostic output. The JSON error field is retained for older clients.

## Build and verify

Build assets with `bash tools/frontend/build.sh` before running a development checkout. Releases contain local scripts, fonts, styles and editor assets. No frontend toolchain is required on the installed server. Use the [verification commands](stabilization.md#how-to-repeat-the-checks) for Go and browser tests.

To compare two private fixture directories generated with the same data, run `python3 tests/form-parity.py /path/to/before /path/to/after`. The comparison checks rendered controls and validation attributes. It excludes the Vue shell controls and typed confirmation input, which require browser tests. Repeated forms count once per rendered occurrence.

For an upgrade rehearsal, build the previous trusted checkout's frontend first. Set `DEPLOYCP_PRIOR_SOURCE` to that checkout when running `bash tests/isolated-linux.sh`. The lab uses the previous controller and built UI if present, with the current test installer and a simulated service manager. Verify the final signed package, reboot and service recovery on disposable systemd hosts before production rollout.
