#!/usr/bin/env bash
set -euo pipefail

source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/layout.sh"
require_managed_install

read_env_value() {
  local file="$1"
  local key="$2"
  if [[ ! -f "$file" ]]; then
    return
  fi
  awk -F= -v key="$key" '$1 == key { print substr($0, index($0, "=") + 1); exit }' "$file"
}

env_or_default() {
  local key="$1"
  local fallback="$2"
  local value
  value="$(read_env_value "$ENV_FILE" "$key")"
  value="${value%$'\r'}"
  case "$value" in
    \"*\") value="${value:1:${#value}-2}" ;;
    \'*\') value="${value:1:${#value}-2}" ;;
  esac
  if [[ -n "$value" ]]; then
    printf '%s\n' "$value"
    return
  fi
  printf '%s\n' "$fallback"
}

normalize_bool() {
  case "$(printf '%s' "${1:-}" | tr '[:upper:]' '[:lower:]')" in
    1|true|yes|on) echo "true" ;;
    *) echo "false" ;;
  esac
}

run_hook() {
  local hook_path="$1"
  if [[ -z "$hook_path" ]]; then
    return 0
  fi
  if [[ ! -x "$hook_path" ]]; then
    echo "backup hook is not executable: $hook_path" >&2
    return 1
  fi
  "$hook_path"
}

TARGET_DIR="$(env_or_default "BACKUP_TARGET_DIR" "${DATA_DIR}/backups")"
RETENTION_DAYS="$(env_or_default "BACKUP_RETENTION_DAYS" "14")"
INCLUDE_SITE_CONTENT="$(normalize_bool "$(env_or_default "BACKUP_INCLUDE_SITE_CONTENT" "true")")"
INCLUDE_PLATFORM_LOGS="$(normalize_bool "$(env_or_default "BACKUP_INCLUDE_PLATFORM_LOGS" "false")")"
PRE_HOOK="$(env_or_default "BACKUP_PRE_HOOK" "")"
POST_HOOK="$(env_or_default "BACKUP_POST_HOOK" "")"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "$SCRIPT_DIR/sqlite-snapshot.sh"
backup_option() {
  case "$(env_or_default "$1" false | tr '[:upper:]' '[:lower:]')" in
    true|yes|on|1) echo true ;;
    false|no|off|0) echo false ;;
    *) echo "Invalid boolean option $1" >&2; return 1 ;;
  esac
}
RESTIC_ENABLED="$(backup_option BACKUP_RESTIC_ENABLED)"
INCLUDE_DATABASES="$(backup_option BACKUP_INCLUDE_DATABASES)"
RESTIC_ONLY="$(backup_option BACKUP_RESTIC_ONLY)"
if [[ $RESTIC_ONLY == true && $RESTIC_ENABLED != true ]]; then
  echo "Encrypted-only backups require a configured Restic repository" >&2
  exit 1
fi
umask 077
# Record only the outcome and UTC timestamp, never paths or credentials.
record_backup() {
  local dir="${LOG_DIR}/system" partial
  mkdir -p "$dir" || return 1
  partial="$(mktemp "$dir/.backup-status.XXXXXXXX")" || return 1
  if getent group deploycp-panel >/dev/null; then
    chgrp deploycp-panel "$partial" && chmod 0640 "$partial" || return 1
  fi
  printf '%s %s %s\n' "$1" "$(date -u +%s)" "$RESTIC_ENABLED" > "$partial" && mv -f "$partial" "$dir/backup.status"
}
finish_backup() {
  local status=$?
  trap - EXIT
  if [[ "$status" == 0 ]]; then record_backup complete || true; else record_backup failed || true; fi
  if [[ -n "${WORK:-}" ]]; then rm -rf -- "$WORK"; fi
  exit "$status"
}
WORK=""
trap finish_backup EXIT
DB="$(panel_database)"
lock_operations "$DB"
[[ ! -e "$DB.update-pending" ]] || { echo "Recover the interrupted update before backing up" >&2; exit 1; }
mkdir -p "$TARGET_DIR"
TARGET_DIR="$(realpath -e -- "$TARGET_DIR")"
WORK="$(mktemp -d "$TARGET_DIR/.deploycp-backup.XXXXXXXX")"
record_backup running || true

TIMESTAMP="$(date -u +%Y%m%dT%H%M%SZ)"
ARCHIVE_PATH="${TARGET_DIR}/deploycp-backup-${TIMESTAMP}.tar.gz"

# Quiesce applications before taking any snapshots, including container volumes.
export DEPLOYCP_BACKUP_TARGET="$ARCHIVE_PATH"
export DEPLOYCP_BACKUP_TARGET_DIR="$TARGET_DIR"
run_hook "$PRE_HOOK"

INCLUDE_LIST=()

add_path() {
  local candidate="$1"
  [[ "$candidate" == /* ]] || candidate="$CORE_DIR/$candidate"
  if [[ -e "$candidate" ]]; then
    INCLUDE_LIST+=("$candidate")
  fi
}

add_path "${ENV_FILE}"
add_path /etc/deploycp/release-public.pem
add_path /etc/deploycp/panel-ip
add_path /var/lib/deploycp/recovery-public.pem
add_path /var/lib/deploycp/deploycp-channel.json
# Preserve supplemental files and never copy the live SQLite file or its journal.
for path in "${DATA_DIR}/db/"*; do
  case "$path" in
    "$DB"|"$DB-wal"|"$DB-shm"|"$DB-journal"|"$DB.operations.lock") continue ;;
  esac
  [[ "$path" -ef "$DB" ]] || add_path "$path"
done
add_path "${DATA_DIR}/generated"
add_path "${DATA_DIR}/ssl"
add_path "/etc/systemd/system/deploycp.service"
add_path /var/lib/deploycp/registry
add_path /etc/nginx/deploycp-auth
add_path /etc/varnish/deploycp.d/deploycp.vcl
add_path /etc/systemd/system/varnish.service.d/50-deploycp.conf
add_path /var/lib/deploycp/cron
add_path /etc/cron.d/deploycp-catalog
for path in /var/lib/deploycp/runtimes/php/[0-9]*; do
  [[ -f "$path/.deploycp-fpm" && ! -L "$path" ]] && add_path "$path"
done
for path in /etc/systemd/system/deploycp-php*-fpm.service /etc/php-fpm.d/dcp-[0-9]*.conf /etc/cron.d/deploycp-website-[0-9]* /etc/systemd/system/deploycp-redis-[0-9]*.service \
  /etc/systemd/system/deploycp-app-*.service /etc/php/*/fpm/pool.d/dcp-[0-9]*.conf \
  /etc/proftpd/conf.d/deploycp.conf /etc/proftpd/conf.d/deploycp-virtual.conf; do
  [[ -f "$path" && ! -L "$path" ]] && add_path "$path"
done
for unit in deploycp-ingress.service deploycp-host.socket deploycp-host@.service deploycp-dbui.service; do
  add_path "/etc/systemd/system/$unit"
done
add_path "$(env_or_default NGINX_AVAILABLE_DIR /etc/nginx/sites-available)"
add_path "$(env_or_default NGINX_ENABLED_DIR /etc/nginx/sites-enabled)"
add_path /etc/deploycp/ftps
add_path /etc/proftpd/conf.d/deploycp-tls.conf
add_path /etc/cron.d/deploycp-certificates
add_path "/etc/cron.d/deploycp-backup"
add_path "/etc/logrotate.d/deploycp"
add_path "/etc/logrotate.d/deploycp-site-logs"
add_path "/etc/fail2ban/jail.d/deploycp.local"

if [[ "$INCLUDE_SITE_CONTENT" == "true" ]]; then
  docker_exports=""
  if [[ -d /var/lib/deploycp-docker/projects ]]; then
    [[ ! -L /var/lib/deploycp-docker && ! -L /var/lib/deploycp-docker/projects ]]
    docker_uid="$(id -u deploycp-docker)"
    [[ $docker_uid -ge 1000 && $(getent passwd deploycp-docker | cut -d: -f6) == /var/lib/deploycp-docker ]]
    docker_exports="$(runuser -u deploycp-docker -- env -i HOME=/var/lib/deploycp-docker USER=deploycp-docker \
      PATH=/usr/bin:/bin XDG_RUNTIME_DIR="/run/user/$docker_uid" DOCKER_HOST="unix:///run/user/$docker_uid/docker.sock" \
      COMPOSE_DISABLE_ENV_FILE=1 "$CORE_DIR/bin/deploycp" docker-export)"
    add_path /var/lib/deploycp-docker/projects
  fi
  # A missing engine data directory must not silently produce a partial backup.
  for record in "$DATA_DIR"/registry/dcp-*.json; do
    [[ -f $record && ! -L $record ]] || continue
    if grep -Fq '"ContainerProxy":true' "$record"; then
      project="$(basename "$record" .json)"
      grep -Fxq -- "$project" <<<"$docker_exports" || { echo "Missing Docker export for $project" >&2; exit 1; }
    fi
  done
  add_path "$(env_or_default DEFAULT_SITE_ROOT "${SITES_DIR}")"
fi
if [[ "$INCLUDE_PLATFORM_LOGS" == "true" ]]; then
  add_path "$(env_or_default LOG_ROOT "${LOG_DIR}")"
  add_path "$DATA_DIR/site-logs"
elif [[ -d $DATA_DIR/site-logs && ! -L $DATA_DIR/site-logs ]]; then
  # Nginx needs the directory on recovery even when logs are excluded.
  INCLUDE_LIST+=(--no-recursion "$DATA_DIR/site-logs" --recursion)
fi

if [[ "${#INCLUDE_LIST[@]}" -eq 0 ]]; then
  echo "nothing to back up" >&2
  exit 1
fi

mkdir -p "$WORK/tree$(dirname "$DB")"
snapshot_sqlite "$DB" "$WORK/tree$DB"
snapshot_files=("${DB#/}")
if [[ "$INCLUDE_DATABASES" == true ]]; then
  "$CORE_DIR/bin/${BIN_NAME:-deploycp}" backup-databases "$ENV_FILE" "$WORK/tree$DB" "$WORK/tree/deploycp-databases"
  snapshot_files+=(deploycp-databases)
fi
{
  printf 'format=1\nrelease=%s\narchitecture=%s\nsite_content=%s\nlocal_sql_and_redis=%s\nlogs=%s\n' \
    "$(env_or_default APP_VERSION unknown)" "$(uname -m)" "$INCLUDE_SITE_CONTENT" "$INCLUDE_DATABASES" "$INCLUDE_PLATFORM_LOGS"
  printf 'consistency=online-per-resource\n'
} > "$WORK/tree/deploycp-recovery.info"
snapshot_files+=(deploycp-recovery.info)
# Record only identities linked to managed homes. Never archive /etc/shadow.
awk -F: '$6 ~ /^\/home\/deploycp-sites\// {print $1 ":" $3 ":" $4 ":" $6 ":" $7}' /etc/passwd > "$WORK/tree/deploycp-identities"
snapshot_files+=(deploycp-identities)
# Serialize the public policy and key snapshot with trust changes.
if [[ -e /etc/deploycp/.release-channel.lock ]]; then
  exec 7</etc/deploycp/.release-channel.lock
  flock -s -w 10 7 || { echo "Release channel busy" >&2; exit 1; }
fi
tar --acls --xattrs -czf "$WORK/archive" --no-wildcards --anchored \
  --exclude="$DB" --exclude="$DB-wal" --exclude="$DB-shm" --exclude="$DB-journal" --exclude="$DB.operations.lock" \
  --exclude="$TARGET_DIR" --exclude="${TARGET_DIR#/}" \
  "${INCLUDE_LIST[@]}" -C "$WORK/tree" "${snapshot_files[@]}"
exec 7>&-
tar -tzf "$WORK/archive" >/dev/null
# The repository receives the private staging file directly in encrypted-only mode.
if [[ $RESTIC_ONLY == true ]]; then
  bash "$SCRIPT_DIR/recovery-repository.sh" save "$WORK/archive"
  unset DEPLOYCP_BACKUP_TARGET
  run_hook "$POST_HOOK"
  echo "Encrypted repository backup completed"
  exit 0
fi
# Publish only a complete archive, without overwriting a same-second backup.
mv -n "$WORK/archive" "$ARCHIVE_PATH"
[[ ! -e "$WORK/archive" ]] || { echo "Backup already exists: $ARCHIVE_PATH" >&2; exit 1; }

if [[ "$RESTIC_ENABLED" == true ]]; then
  bash "$SCRIPT_DIR/recovery-repository.sh" save "$ARCHIVE_PATH"
fi

if [[ "$RETENTION_DAYS" =~ ^[0-9]+$ ]] && [[ "$RETENTION_DAYS" -gt 0 ]]; then
  find "$TARGET_DIR" -maxdepth 1 -type f ! -samefile "$ARCHIVE_PATH" -name 'deploycp-backup-*.tar.gz' -mtime "+${RETENTION_DAYS}" -delete
fi

run_hook "$POST_HOOK"
echo "$ARCHIVE_PATH"
