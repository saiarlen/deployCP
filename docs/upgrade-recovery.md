# Upgrade and recovery runbook

DeployCP v1.4.3 retains the managed v1.2 installation layout. Older v1.1 installations require a separate migration. Keep an independent backup and test recovery before updates.

## Verify v1.4.3

An upgrade leaves the existing panel address and firewall unchanged. To add HTTPS by IP, open **Settings → General → Panel access by IP**. Test a new login before retiring an old access route. If a backup was restored on a different server, check the configured IPv4, certificate, trusted CA and firewall sources. See [panel access by IP](panel-security.md#panel-access-by-ip).

Check that existing sites and runtimes remain available. Upgrades leave Docker unchanged, even for an existing Full profile. Use Settings → Services → Docker hosting to enable its dedicated rootless engine. Check the [Docker hosting and recovery guide](docker-hosting.md) before enabling it. Recover the pre-upgrade database together with its matching binary if rolling back the migration.

Existing Docker projects keep their active release, port, volumes, and retention settings during the panel upgrade. Reconnect restricted SSH sessions for the new site-scoped log commands. Check **Docker → Logs** and the active release before a new deployment. Use **Deploy latest changes** for source edits. The advanced rebuild action uses the saved release.

## Verify the v1.2.9 fixes

The dashboard Services total should match **Settings → Services**, including stopped services. In **Settings → Users**, search for a platform and check that clearing the search keeps the selection.

**Settings → Port Info** measures regular files in the registered runtime working directory. A leading ≥ marks a partial scan. “Unavailable” means the directory could not be verified or measured. Check the site registration and host helper before retrying. Leave site permissions unchanged.

## Review panel accounts when upgrading to v1.2.8

Review **Settings → Users** for accounts created on earlier versions. An account intended to start inactive could have been saved as active. An internal administrator flag could also have been set on a user or site manager, although the panel uses the explicit role for access checks. The upgrade preserves existing accounts because it cannot infer the intended status.

Check each account's role, assigned sites and status. Save any corrections with the password field blank to keep the current password. Saving an account also synchronizes its administrator flag with the selected role and ends its existing sessions.

## Managed status pages in v1.2.8

New sites receive the pages automatically. For managed vhosts without an explicit request size, the upgrade sets the panel default of `5M`. Review the site limit if you previously relied on a different global Nginx setting. During an upgrade DeployCP validates the registered site owner and the previous Nginx configuration before replacing a managed file. It validates Nginx and reloads once for the batch. Site files, application processes and IP exceptions stay in place. A failed update restores the previous configuration together with the controller and database.

If the updater warns that a site was left unchanged, check the named file in /etc/nginx/sites-enabled and the site account. DeployCP skips missing, edited or unverified vhosts. Review differences and back up local edits before using the managed repair procedure below. Avoid copying a generated vhost from another domain.

## Restricted SSH after upgrading to v1.2.7

Existing v1.2.6 sites keep their saved runtime selections. The updater refreshes the SSH helper and its configuration. Open a new SSH session to pick up the selected version. No site recreation or global default change is required. With an SSH-enabled site, run `sudo deploycp verify-host` from the administrator account and check the [site commands](separated-panel.md#platform-access-and-recovery-in-v127) from the restricted account.

## Resume an interrupted installation

For fresh installations started with v1.2.2 or newer, correct the error shown by the installer. Keep the original installer and SSH session. If APT reports an interrupted transaction, follow its repair instructions first. From the private directory containing the trusted installer, run these commands one at a time.

```bash
sudo bash deploycp-install.sh --resume
sudo deploycp verify-host
```

The downloader verifies the original version again using the saved public key. With a verified extracted copy of the same release, run `sudo bash scripts/linux/install.sh --resume` from its root instead. After staging completes, `sudo bash /opt/deploycp/scripts/linux/install.sh --resume` works without downloading another archive. If you still need the setup token, run `sudo deploycp setup-token` on the server. This replaces any previous token and works only before administrator setup.

The root-only file `/etc/deploycp/install.pending` records the next step, original profile, selected components and release identity. The installer removes it after panel startup and host verification. It does not store passwords or the setup token. Do not edit it, delete the database or rerun a fresh install over a configured panel. If preflight failed before a checkpoint was created and the host remains fresh, retry the original install command. An older interrupted installation without a checkpoint requires individual review. Use the usual update procedure for a working v1.2.1 server.

Resume checks both release binaries and the local configuration. It also checks that the selected services are active before clearing the checkpoint. If a service is inactive, inspect its status and journal, correct the problem and start the service before retrying. If setup already finished, use the existing administrator account.

### ProFTPD on Ubuntu

Full and custom FTP installations, dashboard FTP additions and updates of managed FTPS hosts check the distribution ProFTPD AppArmor profile. Where present, DeployCP adds read access in `/etc/apparmor.d/local/proftpd` for the certificate, key and virtual FTP user file. Existing local rules remain in place. An unsuccessful policy reload restores the previous override. Keep AppArmor enabled. Existing manual rules for the certificate and key can stay.

```bash
sudo proftpd -t
sudo systemctl is-active proftpd
sudo journalctl -k -b --no-pager | grep -i proftpd | tail -20
```

For new APT installations of ProFTPD, a systemd drop-in at `/etc/systemd/system/proftpd.service.d/deploycp-ftps.conf` prevents startup until the managed TLS configuration exists. If installation stops at the credential check, verify the certificate has not expired and matches the key. Keep the key owned by root with mode `0600` or `0400`. Review new denials or custom profiles before resuming. Keep plaintext FTP disabled.

## Before making changes

Keep an independent tested backup, the current release, the replacement release and the environment file. Check free space on the system and database filesystems. The updater needs space for the previous release, SQLite snapshot and a staged restore. The release package must include both the updater and its adjacent `sqlite-snapshot.sh`. Linux requires Bash, GNU coreutils, GNU tar, flock and sqlite3.

Run `sudo deploycp inventory` to use the installed controller identity. This reads the platform and runtime inventory, counts database references and queries live system service status on Linux. Unprofiled servers are reported as custom. A database reference may be remote. Never use the report alone to remove services.

Run `sudo deploycp reconcile-managed --preview` or add `--platform 42` to restrict the scope. The controller opens SQLite read-only. Preview checks the selected sites against the host registry, including Nginx configuration, runtime environment and managed service files. Missing generated files can be repaired. Review operator edits and unmanaged entries first. The preview lists other types of work without testing every dependent resource.

For routine repairs, use the website repair action to recreate missing managed Nginx, PHP-FPM pool or service files. It leaves stopped apps stopped and refuses conflicting edits. For disaster recovery, apply the CLI repair by omitting `--preview`. Start with a single platform whenever possible. The host worker can recreate missing managed files, reload Nginx and start a linked runtime. Full reconciliation also checks cron, Varnish, virtual FTP logins, dedicated Redis and enabled firewall rules. Each operation is validated separately. A later failure stops the batch and leaves earlier successful repairs in place. Check the last reported resource before retrying.

The scheduled data export needs room under `/var/lib/deploycp/panel-backups` for a temporary private copy of the SQLite snapshot. Allow additional space on the backup volume for the plain SQL dumps and the archive. The SQL export rejects remote connections. Test the restored data with the corresponding database clients.

## Release verification

Obtain `deploycp-install.sh` from a trusted official release. The script itself establishes trust on first use. A substituted installer could also substitute the key. Operators with an independently trusted copy of the key can verify `deploycp-install.sh.sig` before running the script. Run `bash deploycp-install.sh --print-public-key` to inspect the embedded public key without root.

Fresh remote installations verify the signed checksum and archive before extraction. The installer also checks the recovery public key fingerprint, the signed policy and the package signer. A direct installation from a local archive assumes that you have independently verified the archive. For an explicit first-install pin, use an absolute `DEPLOYCP_RELEASE_PUBLIC_KEY` path to a protected root-owned regular file. The public key must agree with the policy.

The panel and the installed remote updater check `deploycp-channel.json` on the approved repository's latest GitHub release. Only the recovery signer can authorize a different repository, release public key, minimum release or expiry. Managed updates require a newer stable `vX.Y.Z` tag at or above that minimum. An unavailable or expired policy blocks new downloads for installation. Running sites and logins do not depend on the update service. Use a synchronized system clock.

The updater stages a complete replacement inside `/opt/.deploycp-update`. Keep it intact through recovery. A single Linux directory exchange switches both binaries and the associated assets. The filesystem must support RENAME_EXCHANGE. A separate root-only journal records the SQLite and configuration snapshots. Recovery checks the previous directory identity before switching it back.

The tag workflow requires the PEM secret `DEPLOYCP_RELEASE_SIGNING_KEY`. Publication stops if its public half differs from the installer key or if the three packaged installers or policies differ. The workflow publishes the tested bootstrap and its detached signature alongside the archives and the signed public policy. The local builder supports `DEPLOYCP_SIGNING_KEY_FILE` pointing to a private PEM file outside the source tree and output directory. Use an absolute path. Keep private keys off panel servers. Each signed asset has a `.tar.gz.sha256.sig` file next to its checksum. Test with the intended public key before publishing or rotating a key. Release archives include `sbom.cdx.json` for the linked Go modules, Go standard library and bundled Adminer. System libraries, host packages and frontend dependencies still require separate inventory.

## Key rotation and repository migration

### Server administrators

A routine change needs no manual key installation. Use the dashboard or `sudo bash /opt/deploycp/scripts/linux/install-remote.sh --update`. If the old repository disappears, obtain the new public `deploycp-channel.json` from the maintainer, then run these commands as an administrator.

```bash
sudo deploycp release-channel import /path/to/deploycp-channel.json
sudo bash /opt/deploycp/scripts/linux/install-remote.sh --update
```

Import verifies the document locally using the existing recovery key. It can skip generations. A conflicting generation, a lower minimum, an older generation or an expired document is rejected. Importing the same valid policy can repair a missing or mismatched release key after an interrupted write. The subsequent download needs access to the new GitHub release. Editing `DEPLOYCP_REPO` cannot authorize a different source.

Keep these three root-owned files in a consistent, protected backup. A package rollback preserves the newest accepted generation.

- `/var/lib/deploycp/recovery-public.pem` stores the recovery public key.
- `/var/lib/deploycp/deploycp-channel.json` stores the current signed policy.
- `/etc/deploycp/release-public.pem` stores the authorized release key.

If the recovery public key or policy is missing, restore trusted state from backup. After restoring an old server snapshot, import the latest independently confirmed policy before updating. An old snapshot may have lost newer rotation history. Never delete trust files to force enrollment.

Servers that predate this feature need a transition release signed by the original release key, installed while that key and repository are still usable. If that route is already unavailable, the administrator must independently authenticate the transition release and its recovery key before a manual upgrade. A key change cannot repair a server that already executed a malicious package.

### Release maintainers

Keep two tested, encrypted backups of the recovery private key in separate offline locations. Never add it to GitHub, a deployment host, a release archive or CI. Only the ordinary release signing key goes into the repository secret `DEPLOYCP_RELEASE_SIGNING_KEY`. Losing the recovery private key requires an independently authenticated change of trust for existing clients.

Generation 1 expires at **2028-12-31 00:00 UTC**. Issue a higher generation well before expiry, even when the repository and signer stay the same. A client with expired state can still locate and verify a newer live policy. Check the current deadline and destination from a trusted checkout with `go run ./cmd/release-channel`.

1. For rotation, create a new RSA release key outside the checkout. Keep the private half protected and export its public half in PEM format. For a repository-only change or expiry extension, reuse the existing public half. Use a separate RSA key of 3072 to 8192 bits for releases.
2. Build the maintainer tool from reviewed source with `go build -o release-channel ./cmd/release-channel`. Take the tool, the current trusted `scripts/linux/recovery-public.pem` and `scripts/linux/deploycp-channel.json`, and the proposed release public key to the offline machine. Verify the destination and key fingerprint separately. Run the tool from the directory containing `scripts/`. Use a protected PKCS#8 recovery PEM with mode 0600. Write to a new file, keeping the current policy intact.

```bash
./release-channel -sign /offline/recovery-private.pem \
  -public /offline/release-public.pem -generation 2 \
  -repo owner/repository -minimum v1.2.1 \
  -expires 2030-01-01T00:00:00Z > next-channel.json
```

3. Replace the example values. Always increase the generation. Never reuse it for a different document or reduce the minimum. For a signer or repository change, set the minimum to the first stable release built for that policy. Review the signed document. Return only the public result to the source checkout.

```bash
cp next-channel.json scripts/linux/deploycp-channel.json
go run ./cmd/release-channel -sync
go run ./cmd/release-channel
git diff -- scripts/linux/install-remote.sh scripts/linux/deploycp-channel.json
```

4. Review and include both updated files in the release. Configure the matching ordinary signing secret at the destination. Publish a higher stable tag there first. Check that its latest release serves the signed policy and matching packages for every architecture. Keep the same policy on subsequent releases until its replacement.
5. When moving repositories, make the identical signed document available at `https://github.com/OLD_OWNER/OLD_REPO/releases/latest/download/deploycp-channel.json`. Use a transition release there if existing assets cannot be replaced. Leave this route available for clients that update later. Test from a host still using the old policy before retiring the old location. If the route is lost, distribute the signed file for manual import.

The recovery signature authenticates changes in trust. A party controlling the download location could still block updates or withhold a new policy until the old one expires. If a release key is suspected compromised, stop publication, secure repository access, distribute the new policy promptly and check affected machines independently.

## Updating

Use the usual dashboard or release updater. The panel stops briefly. Routine updates do not run reconciliation. The updater saves the prior release, environment, managed SSH files, registered Nginx site files and a checked SQLite snapshot. Unrelated Nginx files stay outside rollback. The shared operation lock serializes managed changes and scheduled backups. A conflicting panel action returns HTTP 409. Retry after the earlier operation finishes. Never unlink a lock file to clear contention.

The root-only recovery directory is under `/var/lib/deploycp/updates`. It contains secrets. Normal failures trigger rollback on script exit. A failed rollback retains its journal. After a process kill or reboot, use the **same downloaded release** from outside the installed tree with the original installation variables. For a default installation run the following from that extracted directory.

```bash
sudo bash scripts/linux/update.sh --recover-only
sudo systemctl status deploycp
sudo deploycp verify-host
```

A new update attempt with a pending journal runs recovery first and exits so that the operator can check the restored version. When reverting an applied update, recovery verifies both saved payloads and restores the previous database and release. If the panel was active, recovery restarts it and waits for the local HTTP listener before clearing the journal.

If the HTTP check fails after restoration, check `deploycp` and `deploycp-ingress` and the configured panel port. Once the listener works, repeat `--recover-only`. The restored stage retries service readiness without replacing the database again. If the saved payloads fail verification, retain the journal and stop. Restore the matching release and database from an independently verified backup. Do not clear pending markers manually. System package changes, hosted application data and outside edits are outside updater rollback.

## Scheduled backups

The scheduled job and updater take the existing operations lock. Both use the controller account for SQLite's online backup and integrity check. The controller writes into an isolated staging directory and verifies a separate read-only copy. The privileged launcher publishes the checked copy only if the checker exits successfully and returns `ok`. A missing, empty or incorrectly protected database or a missing or linked lock stops the job. The scheduled script validates the archive and includes the snapshot at the original database path without live WAL files.

Allow room for two temporary copies of the database, including committed WAL changes, on the filesystem holding `/var/lib/deploycp`. The archive and SQL dump storage are additional. The directory `/var/lib/deploycp/db` must have mode 1770 and ownership `root:deploycp-panel`. The installer reserves `deploycp.sqlite` and `deploycp.sqlite.operations.lock` as regular files with the same ownership and mode 0660. If validation fails, inspect ownership and links first. Never replace a lock while another operation might hold it.

Protect backup access because the archive contains the environment file. The scheduled archive does not capture a consistent transaction across active application files, MariaDB, PostgreSQL and Redis. Retain application-specific backups separately.

### Scheduled application database dumps

Set `BACKUP_INCLUDE_DATABASES=true` in the installed environment to include the registered local MariaDB/MySQL and PostgreSQL connections and eligible dedicated local Redis endpoints. Fresh installs enable this. An absent option on an older installation still means off. Shared, external or unverified endpoints require independent backups and may block the job. Install the matching dump clients and test the stored account privileges first. The script reads connection records from the panel snapshot. Each `deploycp-databases/<connection-id>.sql` maps to that snapshot's `database_connections` row. MariaDB uses a single transaction for transactional tables. PostgreSQL uses a logical dump. Avoid schema changes during a dump and quiesce workloads when consistency across files or databases matters. Budget space for uncompressed dumps and the archive. A failed dump, remote connection, unsupported database name or unusable credential stops publication. The automatic job only accepts `127.0.0.1`, `::1` and `localhost`. Redis exports use the connection ID and the suffix `.redis.json`. Use separate procedures for remote or shared stores, database roles, grants and nontransactional tables.

Restore into newly provisioned empty databases in isolation. Review the SQL before loading. PostgreSQL dumps can contain DROP statements. Check application reads and writes, owners and grants, file permissions, TLS material, cron jobs and runtime binaries before switching traffic. Keep the old server and backups intact. Rebuild native binaries on the destination architecture.

### Encrypted server backups

The scheduled job keeps an unencrypted owner-only local archive with the environment and panel data. Store it on a protected volume. To add an encrypted copy, install restic and [prepare a repository](https://restic.readthedocs.io/en/stable/030_preparing_a_new_repo.html) outside the backup tree. The script never initializes one. As the backup user (normally root), create `/etc/deploycp/restic` with mode 0700. Use regular files owned by that user with mode 0600. Put the repository URL or path in `repository` and the repository password in `password`. For S3, an optional `credentials` file supplies AWS shared credentials. For SFTP configure a restricted SSH identity and verified host key for the backup user. Keep a separate recoverable copy of these credentials. Set `BACKUP_RESTIC_ENABLED=true` in the panel environment and run a manual backup. A failed upload marks the job failed and leaves the completed local copy available in the default mode.

For repository-only retention also set `BACKUP_RESTIC_ONLY=true`. A private plaintext staging file exists during the job. The exit handler removes it even if the upload fails. The job publishes no local archive, and existing local archives remain untouched. Monitor failures, inspect staging after abrupt shutdown and manage repository retention separately. Platform archives have their own storage and are outside this option.

From the installed core directory, [check the repository](https://restic.readthedocs.io/en/stable/045_working_with_repos.html) and recover to a new directory under a trusted parent.

```bash
sudo bash scripts/linux/recovery-repository.sh list
sudo bash scripts/linux/recovery-repository.sh verify
sudo bash scripts/linux/recovery-repository.sh recover SNAPSHOT_ID /root/deploycp-rehearsal
```

Use the hexadecimal ID from the list. Verification reads all repository data and may incur remote transfer costs. Recovery checks the tar listing and stages `deploycp.tar.gz` without writing into live paths. The local retention setting defaults to 14 days and applies only to local host archives. Configure and test repository retention and immutability separately. Restic receives a compressed archive stream, so incremental storage savings can be limited. A successful backup status alone does not prove restorability.

### Moving to a different Linux host

Before copying files onto the replacement host, run `sudo bash scripts/linux/check-backup.sh /private/recovered/deploycp.tar.gz` from a verified release on an isolated Linux machine. The offline check uses Python 3, SQLite and util-linux. It drops privileges, checks the gzip stream, required metadata, SQLite integrity and exported file inventory. For each active Docker proxy in a site-content backup, it checks the project key, core export entries and a nonempty archive for every named volume listed in the export. The project restore verifies the full file manifest, including volume data. It needs temporary space for the snapshot. It cannot authenticate a local archive or prove that an import will succeed. Use a known-good protected copy. Older archives without the recovery manifest require manual checks.

Compare `deploycp-recovery.info` and `deploycp-identities` with the new installation. Check architecture, scope, UID/GID conflicts and the site roots before restoring. Recover into private staging and inspect symlinks before promoting individual files. Never unpack an archive over a live system. Reinstall the matching runtime packages, recover database roles and test imports, and verify TLS files, virtual FTPS credentials, ACLs and service definitions before cutover.

Before restoring /etc/deploycp/config.env, record the listener and database helper accounts provisioned on the destination. Keep the source data key (the original session key on older installations) with its SQLite snapshot so encrypted database and deploy credentials remain usable. Preserve the destination's verified `PANEL_RUN_AS` and `ADMINER_RUN_AS` values when names differ. Audit `SITE_RUN_AS_OWNER` against the restored primary site users before running management tasks. Verify each UID, GID, home, group and service definition. A matching name alone is insufficient. An account mismatch can block application setup or map files to the wrong tenant. Check the ownership of the repository independently if moving the SFTP server itself. Avoid blanket ownership changes across tenant directories.

After starting the panel, confirm the listening process uses the expected identity, old credentials work, SQLite integrity passes and each restored application can read and write the intended database. Verify new backups before retiring the source. Use the [panel security guide](panel-security.md) for the process and permission checks.

## Regression test

Run `bash tests/upgrade-linux.sh` in a fresh Debian container with no host mounts, networking disabled, matching local Linux binaries named deploycp and deploycp-ingress in the release root and `DEPLOYCP_DISPOSABLE_TEST=1`. The test uses real Nginx, SQLite, OpenSSH tools, logrotate, curl and service accounts. It simulates systemd and package requests. It forces restart failure and interruption, verifies rollback and damaged-snapshot refusal, checks the authenticated session after a successful update and exercises a live WAL backup.

## Platform file recovery

Platform backups skip private SSH history and caches in the site root’s `.deploycp-user-state` directory. A files-only backup skips linked data stores, including during the safety copy before a file restore. New managed archives use a stable platform directory and authentication tied to the site and backup IDs. In the platform's Operations tab, open **Backups** and choose **Restore** on a completed backup. Keep the default files-only scope and confirm **Restore files**. This replaces the entire `htdocs` directory. It removes files added since the backup and can briefly interrupt a running app. Pause external writes and check that the restored code will work with the current database schema. Check free space for a new safety archive and a staged copy of the document root.

The administrator's POST to `/platforms/:ref/manage/ops/restore` includes the CSRF token, `backup_id` and `scope=files`. A request without an explicit scope is refused for backups or platforms with attached data stores. The controller verifies the platform, archive location, size and status and takes a pre-restore backup. If an attached database cannot be dumped, resolve that error before retrying. A pre-restore archive can exist even if the subsequent restore fails.

The controller checks the source gzip checksum and matching manifest before finishing the new stream. The worker receives a minimal manifest and the document root. SQL dumps, Redis payloads, logs, settings and files elsewhere in the home stay out of the stream. Links inside the document root are refused. The app's entry point, selected runtime, environment and service configuration stay at their current values. Sites without an attached service can restore files directly. For an intentionally stopped service, the operation is refused. Start it only when appropriate.

The tenant process exchanges directories atomically and retains the prior files during app startup. The host worker checks for an active registered service and a listener owned by its site account. If startup fails it requests reversal and waits for confirmation before restarting the old version. Verify application behavior over HTTP after the job finishes. A successful listener check cannot establish application or data compatibility.

After a crash, timeout or failed reversal, inspect the job, service journal, current `htdocs`, any `.incoming-*` directory in the site home and the pre-restore archive before retrying. Preserve all copies until the working version has been verified.

## Platform data recovery

Under **Operations → Backups**, choose **Restore** on an authenticated platform archive with attached data. Pause writes and acknowledge the selected scope. Changing scope clears the acknowledgement. **Data only** leaves files unchanged. **Files and data** applies the data first and then replaces `htdocs` using the file recovery procedure above. Settings, runtime configuration and other home directories remain unchanged.

1. Pause application writes, including queues and scheduled work. The confirmation records an operator decision. It does not stop writers. Take an independent protected copy. Allow room for both archives, both sets of uncompressed dumps and any staged files.
2. Verify the target site and backup date. A restore requires the same connections, creation timestamps, server details, database names and users or Redis indexes. The controller uses current credentials. Only registered local MariaDB and PostgreSQL databases and dedicated managed Redis instances are supported. A stopped managed app, a shared endpoint, changed connection ownership or any unsupported attachment prevents data recovery for the whole set.
3. Select the scope, confirm replacement and wait for the job to finish. The administrator POST requires CSRF protection, `backup_id`, `scope=data` or `scope=full` and `confirm_data=replace`. Keep the panel session secret protected with the corresponding SQLite snapshot. A different key or missing authentication record prevents automated data import. Earlier unsigned archives retain the file-only option.
4. Check application behavior, database schema and important records, expiry times and permissions before resuming writes. Review the job and audit entry. Keep the verified pre-restore archive.

The controller checks the archive authentication code before extraction and again while staging. It checks the host registry and takes and verifies a safety backup before importing. PostgreSQL uses a custom-format dump and a single transaction per database. MariaDB DDL can commit individually. Imports replay dumped objects and may leave objects created after the backup. Redis replaces the selected logical database, including deletion of newer keys. The backup uses a live scan and restores saved relative lifetimes. Separate stores do not share a point-in-time snapshot.

On an import or file replacement failure the controller tries to reapply the safety dumps in reverse order, including the failed target. A crash, a failed rollback or an ambiguous worker response requires manual checks. Leave writes paused, retain the original archive and the safety backup, and verify every store, file tree and app process before retrying. For unsupported stores, restore into separate empty databases under the appropriate owner and validate the result before switching traffic.

## Retiring managed resources

Use the normal uninstaller to keep applications and customer data. Use `sudo deploycp teardown-managed --preview` for a read-only inventory. This does not simulate every dependency check. Only `sudo deploycp teardown-managed --confirm` requests destructive retirement. Back up the server independently and check that you can restore it. Review inventory, additional logins, databases, Redis, virtual FTP accounts, cron jobs, cache bindings and active firewall rules before retiring a server.

The installed command checks the controller database, site owners and linked dependencies. Resolve these dependencies separately before retrying. Retirement can remove firewall rules, retire sites and linked runtimes, drop managed local databases, remove Redis instances and delete connection records. Site documents move to `/home/deploycp-sites/.retired` and the owner's UID remains reserved. Standalone legacy certificate files and unrelated service units require separate operator review. A late failure can leave earlier operations applied. Never use teardown as an update recovery step.
