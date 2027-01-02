# Offline systemd lab for DeployCP v1.2

These commands create disposable Debian 12 ARM64 VMs on Apple Silicon. Run only from the checkout root on an APFS volume with room for the 6 GiB base, temporary Docker layers and changed blocks in each clone. Use a local Docker engine, the macOS Swift toolchain, Go with the module cache populated and a trusted Linux ARM64 package. Check the archive against a trusted digest or signature before using it. The build pulls public Debian packages. Docker builds the disk without host mounts. The actual tests run under Apple's Virtualization framework with systemd as PID 1, a virtio console, entropy, private disks and no network adapter or shared directories.

```sh
export LAB=$(mktemp -d /private/tmp/deploycp-vm.XXXXXXXX)
bash tests/vm/prepare.sh
bash tests/vm/bundle.sh dist/vm-tested-v1.2.0/deploycp-v1.2.0-linux-arm64.tar.gz
bash tests/vm/run.sh fresh separate-full 3
REBOOT_FROM=fresh bash tests/vm/run.sh source readiness-backup 3
RECOVERY_FROM=source bash tests/vm/run.sh restore readiness-restore 3
REBOOT_FROM=restore RECOVERY_FROM=restore bash tests/vm/run.sh reboot readiness-reboot 3
REBOOT_FROM=restore RECOVERY_FROM=restore bash tests/vm/run.sh platform readiness-platform 3
REBOOT_FROM=fresh bash tests/vm/run.sh load readiness-load 4 1800
REBOOT_FROM=fresh bash tests/vm/run.sh burst readiness-burst 3 600
REBOOT_FROM=fresh bash tests/vm/run.sh signature separate-signed 2
REBOOT_FROM=fresh bash tests/vm/run.sh app separate-restore 3
REBOOT_FROM=app bash tests/vm/run.sh appboot separate-restore-reboot 3
bash tests/vm/run.sh expand separate-boot 2
REBOOT_FROM=expand bash tests/vm/run.sh expandedboot separate-boot 2
REBOOT_FROM=expand bash tests/vm/run.sh runtime readiness-runtime 2
REBOOT_FROM=expand bash tests/vm/run.sh rollback separate-rollback 2
```

Use a new run name every time. Check each exit status before continuing. The last two arguments select RAM in GiB and optional load duration in seconds. Each guest gets three virtual CPUs. The first disk is a writable copy of the base or a stopped guest selected with `REBOOT_FROM`. The second is an immutable test bundle. The last is a blank 512 MiB disk or a clone selected by `RECOVERY_FROM`. Only the backup fixture formats the third disk after checking its exact size and verifying that it contains only zeros. The replacement guest receives the archive disk and a fresh OS. It has no access to the source root disk.

The installer runs against a local APT mirror. The package is deliberately unpacked with umask 077 to test the service identities. The VM uses synthetic credentials and trusted test archives. The Restic repository uses SFTP over loopback to the separate disk. The recovered server must be able to produce a new verifiable backup. The platform check mutates only a separate copy of the recovered guest. The restore helper expects two particular lab accounts and an exact test data layout. **Never run the guest scripts directly on a server** or attach an existing server disk. For an actual migration follow the [recovery runbook](../../docs/upgrade-recovery.md).

The regular and higher-rate traffic tests target 28 and 76 requests per second respectively. The clients run in the guest, so the results include local CPU contention. Both check application responses, database counters, periodic file transfers, server archives, an asynchronous Node runtime installation and service stability. Allow at least 300 seconds per load run. The normal test uses 1,800 seconds. The higher-rate run uses 600 seconds.

A successful guest prints `LAB_EXIT=0`, powers off and leaves a filtered `result.txt` and `complete` marker under its run directory. The raw serial log, guest disks and repository can contain credentials. Retain only reviewed summaries and dispose of the private test directory once no tests are running. The generated package is unsigned unless signed separately through the release process.

## Repeating the kernel and ACME checks

Use the prepared lab and trusted bundle above. Each fresh run starts from the same clean OS image. To exercise concurrent installations, start the first two commands in separate shells using the same LAB directory, eight seconds apart. Use new run names if these have already run.

```sh
bash tests/vm/run.sh first separate-full 3
bash tests/vm/run.sh second readiness-kernel 4
bash tests/vm/run.sh third readiness-kernel 3
bash tests/vm/run.sh fourth readiness-kernel 3
for guest in first second third fourth; do
  REBOOT_FROM="$guest" bash tests/vm/run.sh "boot-$guest" readiness-kernel 3 || break
done
```

Each `readiness-kernel` run performs 20 systemd manager reloads, 20 transient service executions and four controller restarts. An active session must survive. The test checks service state and kernel taint. The host checks the serial output for kernel faults including during shutdown. A panic stops the affected guest and prevents a success marker. Keep the private console log if a fault recurs. Compare the kernel build, elapsed boot time and first complete stack trace before attributing the cause.

The optional CA builder fetches Pebble v2.8.0 over the network during setup. The test VM has no external interface. Its own Certbot configuration points at the test authority on loopback. The temporary trust store, short-lived certificates and credentials exist only inside the disposable guest disk.

```sh
bash tests/vm/pebble.sh
REBOOT_FROM=first bash tests/vm/run.sh tls readiness-acme 3
```

Allow about six minutes for the controller's real five-minute startup timer. The test covers the primary hostname, an alias, the panel and a self-signed control. It also requests an additional unresolvable alias to verify failed validation preserves the original certificate. The client verifies the certificate chain, hostnames, HTTPS content and changed serials from live Nginx handshakes. Never install the lab CA on a real server or workstation. This test cannot validate public DNS, public CA acceptance or inbound routing.

## Ubuntu 26.04 SSH protection, FTPS and interrupted installation

The lab sets the systemd SSH socket to TCP 7722 while leaving the SSH configuration at its default. It holds an authenticated loopback session across installation or upgrade, checks the Fail2ban action and `verify-host`, and opens a second session. The upgrade also checks that UFW rules stay unchanged and that the Firewall settings action repairs a stale jail using the live port.

The reboot case checks the running jail again and serves the panel at `panel.test` with a temporary certificate trusted only by the guest test client. It requires two-factor authentication for the lab administrator, follows the enrollment flow through Nginx and the ingress socket, checks recovery code delivery, and opens Settings and Platforms. This tests local HTTPS. Public certificate issuance and renewal require separate validation.

Use a separate empty LAB directory, Apple Silicon, Docker, Swift, Python 3, zstd and a trusted ARM64 release. The guest uses the Ubuntu kernel, systemd, an offline package mirror and the distribution's enforcing ProFTPD profile. The Ubuntu image builder applies the base libc updates before boot.

```sh
export LAB=$(mktemp -d /private/tmp/deploycp-ubuntu.XXXXXXXX)
bash tests/vm/prepare.sh ubuntu
bash tests/vm/bundle.sh dist/deploycp-v1.4.4-linux-arm64.tar.gz
bash tests/vm/run.sh fresh ubuntu-full 4
bash tests/vm/run.sh interrupted ubuntu-resume 4
REBOOT_FROM=interrupted bash tests/vm/run.sh restarted ubuntu-reboot 4
```

The recovery case deliberately fails a policy reload, verifies that the old override remains intact, checks that systemd refuses to start ProFTPD without its TLS configuration, reproduces the kernel denial, then runs the installed installer with `--resume`. It compares the credentials, setup token and environment before testing a real FTPS handshake and plaintext rejection.

For the upgrade case, use a separately verified v1.3.2 ARM64 release. The guest creates a lab admin and checks the session, FTPS keys, firewall and SSH protection after updating. The older v1.2.1 baseline also exercises the manual FTPS workaround.

```sh
mkdir "$LAB/bundle/previous"
tar -xzf dist/deploycp-v1.3.2-linux-arm64.tar.gz --strip-components 1 -C "$LAB/bundle/previous"
bash tests/vm/run.sh upgraded ubuntu-upgrade 4
```

Both the upgrade and the HTTPS enrollment case run `panel-ui.sh`. It checks the signed-in pages, compares installed scripts, styles, fonts and chart chunks with the release files, saves appearance preferences, checks rejection of a missing CSRF token and requires multiple dashboard samples within six seconds. This catches buffering anywhere along the tested request path.
