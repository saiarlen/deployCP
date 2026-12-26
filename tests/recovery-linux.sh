#!/usr/bin/env bash
set -euo pipefail
[[ -f /.dockerenv && "${DEPLOYCP_DISPOSABLE_TEST:-}" == 1 ]] || exit 2
umask 077
base="$(mktemp -d)"
source scripts/linux/layout.sh
[[ $EUID == 0 && ! -e "$CORE_DIR" && ! -e "$DATA_DIR" && ! -e "$ENV_FILE" && $(wc -l </proc/net/route) == 1 ]] || exit 2
mkdir -p "$CORE_DIR" "$DATA_DIR/db" "$CONFIG_DIR" "$LOG_DIR" "$SITES_DIR"
touch "$CORE_DIR/.deploycp-v2"
export DEPLOYCP_RESTIC_CONFIG="$base/private"
mkdir -p "$DEPLOYCP_RESTIC_CONFIG" "$base/content"
printf '%s\n' "$base/repository" > "$DEPLOYCP_RESTIC_CONFIG/repository"
openssl rand -hex 32 > "$DEPLOYCP_RESTIC_CONFIG/password"
restic -r "$base/repository" --password-file "$DEPLOYCP_RESTIC_CONFIG/password" init >/dev/null
db="$DATA_DIR/db/deploycp.sqlite"
sqlite3 "$db" "CREATE TABLE fixtures(name TEXT); INSERT INTO fixtures VALUES ('first');"
# Exercise the same service identity, sticky directory and shared lock as a fresh install.
useradd --system --user-group --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin deploycp-panel
chmod 0755 "$DATA_DIR"
touch "$db.operations.lock"
source scripts/linux/separated-panel.sh
prepare_panel_state
echo "fixture-content" > "$base/content/htdocs"
slot="$DATA_DIR/runtimes/php/8.4"
mkdir -p "$slot/etc/pool.d"
printf '8.4\n' > "$slot/.deploycp-fpm"
printf '[site]\n' > "$slot/etc/pool.d/dcp-1.conf"
unit=/etc/systemd/system/deploycp-php8.4-fpm.service
printf '[Unit]\nDescription=Backup fixture\n' > "$unit"
install_catalog_schedule
cat >"$ENV_FILE" <<ENV
SQLITE_PATH="$db"
BACKUP_TARGET_DIR=$base/archives
DEFAULT_SITE_ROOT=$base/content
BACKUP_RESTIC_ENABLED=true
ENV
archive="$(bash scripts/linux/backup.sh)"
grep -Eq '^complete [0-9]+ true$' "$LOG_DIR/system/backup.status"
repo=scripts/linux/recovery-repository.sh
snapshot="$(bash "$repo" list | awk '/^[a-f0-9]+ / {print $1; exit}')"
[[ -n "$snapshot" ]]
bash "$repo" verify >/dev/null
sqlite3 "$db" "UPDATE fixtures SET name='changed'"
out="$(bash "$repo" recover "$snapshot" "$base/restore")"
cmp "$archive" "$out"
for file in "$slot/.deploycp-fpm" "$slot/etc/pool.d/dcp-1.conf" "$unit" /etc/cron.d/deploycp-catalog; do
  tar -xOf "$out" "${file#/}" | cmp - "$file"
done
echo 'PASS private PHP pools, FPM unit and runtime refresh schedule recovered'
bash scripts/linux/check-backup.sh "$out"
head -c 128 "$out" > "$base/incomplete"
if bash scripts/linux/check-backup.sh "$base/incomplete"; then exit 1; fi
[[ "$(tar -tzf "$out" | grep -Fxc "${db#/}")" == 1 ]]
tar -xOf "$out" "${db#/}" > "$base/snapshot.sqlite"
[[ "$(sqlite3 "$base/snapshot.sqlite" "select name from fixtures")" == first ]]
[[ "$(sqlite3 "$db" "select name from fixtures")" == changed ]]
if bash "$repo" recover "$snapshot" "$base/restore"; then exit 1; fi
echo 'BACKUP_RESTIC_ONLY=true' >> "$ENV_FILE"
bash scripts/linux/backup.sh >/dev/null
[[ $(find "$base/archives" -type f | wc -l) == 1 && -f "$archive" ]]
[[ $(bash "$repo" list | grep -Ec '^[a-f0-9]{8} ') == 2 ]]
bash "$repo" verify >/dev/null
echo 'PASS encrypted-only backup leaves no second plaintext archive'
chmod 0644 "$DEPLOYCP_RESTIC_CONFIG/password"
if bash "$repo" list; then exit 1; fi
echo 'PASS encrypted repository, data verification, recovery, permissions and no overwrite'
