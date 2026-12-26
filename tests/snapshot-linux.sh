#!/usr/bin/env bash
# Offline, disposable Debian only. The installer fixture checks the container
# and network before creating any service users or installed paths.
set -euo pipefail
source tests/install-linux.sh minimal
scratch="$(mktemp -d)"
install -d -m0700 -o deploycp-panel -g deploycp-panel /tmp/snapshot-proof
cat >/tmp/install-tools/sqlite3 <<'SH'
#!/usr/bin/env bash
set -euo pipefail
[[ $(id -un) == deploycp-panel && $(id -gn) == deploycp-panel && $(id -G | wc -w) == 1 ]]
[[ ! -e /proc/self/fd/8 && ! -e /proc/self/fd/9 && ! -v DEPLOYCP_SENTINEL ]]
grep -Eq '^NoNewPrivs:[[:space:]]+1$' /proc/self/status
grep -Eq '^CapEff:[[:space:]]+0+$' /proc/self/status
grep -Eq '^CapBnd:[[:space:]]+0+$' /proc/self/status
case "${!#}" in
  ".backup "*) echo copy >>/tmp/snapshot-proof/steps ;;
  'PRAGMA quick_check;')
    [[ "${*: -2:1}" == file:*/checked.*?immutable=1 ]]
    readonly_file="${*: -2:1}"
    readonly_file="${readonly_file#file:}"
    [[ ! -w ${readonly_file%\?immutable=1} ]]
    echo check >>/tmp/snapshot-proof/steps
    if [[ -e /tmp/snapshot-proof/fail-after-output ]]; then echo ok; exit 1; fi ;;
  *) exit 1 ;;
esac
exec /usr/bin/sqlite3 "$@"
SH
chmod 0755 /tmp/install-tools/sqlite3
export DEPLOYCP_SENTINEL=fixture
backup() { bash "$release/scripts/linux/backup.sh" 8</dev/null; }
archive=$(backup)
[[ $(cat /tmp/snapshot-proof/steps) == $'copy\ncheck' ]]
tar -xOf "$archive" "${db#/}" >"$scratch/saved"
[[ $(/usr/bin/sqlite3 "$scratch/saved" 'PRAGMA integrity_check') == ok ]]
[[ $(/usr/bin/sqlite3 "$scratch/saved" 'SELECT COUNT(*) FROM users') -gt 0 ]]
echo 'PASS controller-only snapshot and validation without inherited locks or settings'
# With the shared service stopped, a misconfigured database or missing lock
# must block the job without any fallback to a root database client.
systemctl stop deploycp
chmod 0600 "$db"
if backup; then exit 1; fi
chmod 0660 "$db"
mv "$db.operations.lock" "$scratch/lock"
if backup; then exit 1; fi
[[ ! -e $db.operations.lock ]]
ln -s "$scratch/lock" "$db.operations.lock"
if backup; then exit 1; fi
unlink "$db.operations.lock"
mv "$scratch/lock" "$db.operations.lock"
[[ $(cat /tmp/snapshot-proof/steps) == $'copy\ncheck' ]]
touch /tmp/snapshot-proof/fail-after-output
if backup 2>"$scratch/failure"; then exit 1; fi
grep -q 'Failed to create and validate SQLite snapshot' "$scratch/failure"
[[ $(grep -c '^check$' /tmp/snapshot-proof/steps) == 4 ]]
echo 'PASS failed checker cannot publish even if it printed ok'
[[ $(find "$(dirname "$archive")" -type f -name '*.tar.gz' | wc -l) == 1 ]]
if compgen -G "$DATA_DIR/.sqlite-snapshot.*" >/dev/null; then exit 1; fi
systemctl start deploycp
page /profile
echo 'PASS root-only database, missing lock and linked lock refused with no partial backup'
