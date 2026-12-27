#!/usr/bin/env bash
set -euo pipefail

source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/layout.sh"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PACKAGE_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"

resolved_release_version() {
  local candidate="${DEPLOYCP_VERSION:-}"
  if [[ -n "$candidate" ]]; then
    echo "$candidate"
    return
  fi
  candidate="$(basename "$PACKAGE_ROOT")"
  if [[ "$candidate" =~ ^deploycp-(v[^-]+)-linux- ]]; then
    echo "${BASH_REMATCH[1]}"
    return
  fi
  echo ""
}

set_env_value() {
  local file="$1"
  local key="$2"
  local value="$3"
  if [[ ! -f "$file" ]]; then
    return
  fi
  if grep -q "^${key}=" "$file"; then
    sed -i "s|^${key}=.*|${key}=${value}|" "$file"
  else
    printf '%s=%s\n' "$key" "$value" >>"$file"
  fi
}

read_env_value() {
  local file="$1"
  local key="$2"
  if [[ ! -f "$file" ]]; then
    return
  fi
  awk -F= -v key="$key" '$1 == key { print substr($0, index($0, "=") + 1); exit }' "$file"
}

# Keep recovery independent of /tmp, the installed scripts and the live .env.
# Only snapshot files this updater or prepare-update can change. In particular
# customer applications, system cron schedules, logrotate and fail2ban are out of scope.
source "$SCRIPT_DIR/sqlite-snapshot.sh"

record_stage() {
  printf '%s\n' "$1" > "$ROLLBACK_DIR/stage.new"
  mv -f "$ROLLBACK_DIR/stage.new" "$ROLLBACK_DIR/stage"
  sync -f "$ROLLBACK_DIR"
  if [[ "$1" == committed ]]; then rm -f -- "$DB.update-pending"; fi
}

prepare_update_rollback() {
  local shell_path path
  shell_path="$(read_env_value "$ENV_FILE" RESTRICTED_SHELL_PATH)"
  shell_path="${shell_path%\"}"
  shell_path="${shell_path#\"}"
  shell_path="${shell_path:-/usr/local/bin/deploycp-rshell}"
  [[ "$shell_path" == /* && ! -d "$shell_path" ]] || { echo "Invalid restricted shell path" >&2; return 1; }
  printf '%s\n' "$DB" > "$ROLLBACK_DIR/database"
  if systemctl is-active --quiet "$SERVICE_NAME"; then
    touch "$ROLLBACK_DIR/active"
  fi
  local files=(
    "$ENV_FILE"
    "${DATA_DIR}/generated/adminer-helper/adminer.php"
    "${DATA_DIR}/generated/adminer-helper/index.php"
    "${DATA_DIR}/generated/adminer-helper/adminer-source.txt"
    /etc/ssh/sshd_config /etc/ssh/sshd_config.d/99-deploycp.conf
    /etc/shells /etc/sudoers.d/deploycp-transfer /etc/deploycp/restricted-shell.json
    "$shell_path" "/usr/local/bin/$BIN_NAME"
    /usr/local/libexec/deploycp-transfer /usr/local/libexec/deploycp-shell.rc
  )
  # Only managed job wrappers may change during runtime pin migration.
  for path in /var/lib/deploycp/cron/deploycp-website-*.sh; do
    if [[ "$path" =~ /deploycp-website-[1-9][0-9]*-[1-9][0-9]*\.sh$ && -f "$path" && ! -L "$path" && -O "$path" ]]; then
      files+=("$path")
    fi
  done
  # Keep managed vhosts in the same recovery journal as the binary and DB.
  local record name
  for record in /var/lib/deploycp/registry/dcp-*.json; do
    [[ -f "$record" && ! -L "$record" ]] || continue
    name="$(basename "$record" .json)"
    [[ "$name" =~ ^dcp-[1-9][0-9]*$ ]] || continue
    path="/etc/nginx/sites-enabled/$name.conf"
    if [[ -f "$path" && ! -L "$path" && -O "$path" ]]; then
      files+=("$path")
      touch "$ROLLBACK_DIR/nginx"
    fi
  done
  if [[ -f "$ROLLBACK_DIR/nginx" ]]; then nginx -t; fi
  # Untuned managed FPM pools may receive defaults during prepare-update.
  local unit
  for path in /etc/php/*/fpm/pool.d/dcp-*.conf /etc/php-fpm.d/dcp-*.conf /var/lib/deploycp/runtimes/php/*/etc/pool.d/dcp-*.conf; do
    [[ -f "$path" && ! -L "$path" && -O "$path" && "$path" =~ /dcp-([1-9][0-9]*)\.conf$ ]] || continue
    [[ -f "/var/lib/deploycp/registry/dcp-${BASH_REMATCH[1]}.json" ]] || continue
    if [[ "$path" =~ ^/etc/php/([0-9]+\.[0-9]+)/ ]]; then
      unit="php${BASH_REMATCH[1]}-fpm"
    elif [[ "$path" =~ ^/var/lib/deploycp/runtimes/php/([0-9]+\.[0-9]+)/ ]]; then
      unit="deploycp-php${BASH_REMATCH[1]}-fpm"
    elif [[ "$path" == /etc/php-fpm.d/* ]]; then
      unit=php-fpm
    else
      continue
    fi
    files+=("$path")
    touch "$ROLLBACK_DIR/$unit.service"
  done
  for path in "${files[@]}"; do
    if [[ -e "$path" || -L "$path" ]]; then
      printf '%s\0' "${path#/}" >> "$ROLLBACK_DIR/present"
    else
      printf '%s\0' "$path" >> "$ROLLBACK_DIR/absent"
    fi
  done
  tar -C / --acls --xattrs --selinux -cf "$ROLLBACK_DIR/release.tar" --null -T "$ROLLBACK_DIR/present"
  record_stage stopping
}

recover_update() {
  local stage path
  stage="$(cat "$ROLLBACK_DIR/stage")"
  case "$stage" in
    applying|verifying)
      echo "Restoring previous DeployCP release" >&2
      (cd "$ROLLBACK_DIR" && sha256sum -c checksums)
      systemctl stop "$SERVICE_NAME"
      # Stage the database on its own filesystem before replacing anything.
      local restored
      restored="$(mktemp "$DB.restore.XXXXXXXX")"
      cp -p "$ROLLBACK_DIR/snapshot" "$restored"
      rm -f -- "$DB-wal" "$DB-shm" "$DB-journal"
      mv -f -- "$restored" "$DB"
      restore_release
      if [[ -f "$ROLLBACK_DIR/absent" ]]; then
        while IFS= read -r -d '' path; do
          [[ ! -d "$path" ]] || continue
          rm -f -- "$path"
        done < "$ROLLBACK_DIR/absent"
      fi
      tar -C / --acls --xattrs --selinux -xpf "$ROLLBACK_DIR/release.tar"
      systemctl daemon-reload
      systemctl reload ssh >/dev/null 2>&1 || systemctl reload sshd >/dev/null 2>&1 || true
      record_stage restored
      ;;
    stopping|restored) ;; # No payload to restore. Only recover service state.
    committed) rm -f -- "$DB.update-pending"; return 0 ;;
    *) echo "Unknown update journal state, preserving $ROLLBACK_DIR" >&2; return 1 ;;
  esac
  if [[ -f "$ROLLBACK_DIR/active" ]]; then
    systemctl start "$SERVICE_NAME"
    systemctl is-active --quiet "$SERVICE_NAME"
    # The ingress starts after the controller. Keep recovery pending until it serves HTTP.
    verify_panel_http
  fi
  # Bring the prior controller back even if Nginx is temporarily unavailable.
  # Keep the journal for --recover-only until the restored vhosts are loaded.
  if [[ "$stage" != stopping ]]; then
    local marker unit
    for marker in "$ROLLBACK_DIR"/php*-fpm.service "$ROLLBACK_DIR"/deploycp-php*-fpm.service; do
      [[ -f "$marker" ]] || continue
      unit="${marker##*/}"
      [[ "$unit" =~ ^(deploycp-)?php([0-9]+\.[0-9]+)?-fpm\.service$ ]] || return 1
      if systemctl is-active --quiet "$unit"; then systemctl reload "$unit"; fi
    done
  fi
  if [[ "$stage" != stopping && -f "$ROLLBACK_DIR/nginx" ]]; then
    nginx -t
    systemctl reload nginx
  fi
  record_stage committed
}

finish_update() {
  local status=$?
  trap - EXIT
  if [[ -f "$ROLLBACK_DIR/stage" ]]; then
    recover_update
  fi
  cleanup_stage
  rm -rf -- "$ROLLBACK_DIR"
  exit "$status"
}

readonly SWAP=/opt/.deploycp-update
readonly NEXT=$SWAP/release

stage_release() {
  local part
  mkdir -m 0700 "$SWAP"
  printf '%s\n' v1.2 >"$SWAP/managed"
  stat -c '%d:%i' "$CORE_DIR" >"$SWAP/previous"
  # Copy local additions without following symlinks. Replace all managed
  # components in private staging while the previous release stays live.
  cp -a -- "$CORE_DIR" "$NEXT"
  for part in bin scripts; do
    [[ -d $NEXT/$part && ! -L $NEXT/$part ]] || return 1
  done
  for part in deploycp deploycp-ingress; do
    [[ -x $PACKAGE_ROOT/$part && -f $PACKAGE_ROOT/$part && ! -L $PACKAGE_ROOT/$part ]] || return 1
    install -m 0755 -o root -g root "$PACKAGE_ROOT/$part" "$NEXT/bin/$part"
  done
  for part in frontend assets docs scripts/linux; do
    [[ -d $PACKAGE_ROOT/$part && ! -L $PACKAGE_ROOT/$part ]] || return 1
    rm -rf -- "$NEXT/$part"
    cp -R -- "$PACKAGE_ROOT/$part" "$NEXT/$part"
    chown -R root:root "$NEXT/$part"
    chmod -R go-w,a+rX "$NEXT/$part"
  done
  find "$NEXT/scripts/linux" -type f -name '*.sh' -exec chmod 0755 {} +
  (cd "$NEXT" && bin/deploycp --self-test)
  sync -f "$SWAP"
}

restore_release() {
  # A loss of power can occur on either side of the exchange. Identify
  # the old tree by device and inode before attempting a second exchange.
  local previous
  previous=$(cat "$SWAP/previous")
  if [[ $(stat -c '%d:%i' "$CORE_DIR") == "$previous" ]]; then return 0; fi
  [[ $(stat -c '%d:%i' "$NEXT") == "$previous" ]] || { echo "Previous release not found" >&2; return 1; }
  "$NEXT/bin/deploycp" exchange-release
  sync -f "$CORE_DIR"
}

cleanup_stage() {
  if [[ -d "$SWAP" && ! -L "$SWAP" && $(stat -c '%u:%a' "$SWAP") == 0:700 && -f "$SWAP/managed" && ! -L "$SWAP/managed" ]] && grep -Fqx v1.2 "$SWAP/managed"; then
    rm -rf -- "$SWAP"
  fi
}

ensure_bundled_adminer() {
  local target="${CORE_DIR}/assets/adminer/adminer.php"
  local expected=f8b1cdc676d72e88d2d470dd05f2dcb7212bf6cdcf78f1eadb7fc292f4cefd39
  if [[ ! -f "$target" || "$(sha256sum < "$target" | cut -d' ' -f1)" != "$expected" ]]; then
    echo "Missing or unexpected bundled Adminer 5.4.2. Check the release archive." >&2
    return 1
  fi
}

reset_adminer_helper() {
  rm -f \
    "${DATA_DIR}/generated/adminer-helper/adminer.php" \
    "${DATA_DIR}/generated/adminer-helper/index.php" \
    "${DATA_DIR}/generated/adminer-helper/adminer-source.txt"
}

verify_panel_http() {
  local app_port
  app_port="$(read_env_value "${ENV_FILE}" "APP_PORT")"
  app_port="${app_port%\"}"
  app_port="${app_port#\"}"
  [[ "$app_port" =~ ^[0-9]+$ ]] || app_port=2024
  local attempt
  for attempt in {1..20}; do
    if curl -fsS --max-time 3 "http://127.0.0.1:${app_port}/robots.txt" >/dev/null 2>&1; then
      return 0
    fi
    sleep 1
  done
  echo "DeployCP HTTP readiness check failed on 127.0.0.1:${app_port}" >&2
  return 1
}

if [[ "$(id -u)" -ne 0 ]]; then
  echo "run as root" >&2
  exit 1
fi

require_managed_install
[[ ! -e $CONFIG_DIR/install.pending && ! -L $CONFIG_DIR/install.pending ]] || { echo "Finish installation with --resume before updating" >&2; exit 1; }
install -d -m 0700 /var/lib/deploycp/updates
key="$(printf '%s' "$CORE_DIR" | sha256sum | cut -d' ' -f1)"
ROLLBACK_DIR="/var/lib/deploycp/updates/$key"
exec 8>>"$ROLLBACK_DIR.lock"
flock -n 8 || { echo "An update is already running" >&2; exit 1; }
if [[ -f "$ROLLBACK_DIR/stage" ]]; then
  DB="$(cat "$ROLLBACK_DIR/database")"
  [[ "$DB" == /* && "$DB" != / ]] || exit 1
  lock_operations "$DB"
  echo "Found a previous update journal, completing recovery first" >&2
  recover_update
  cleanup_stage
  rm -rf -- "$ROLLBACK_DIR"
  status=/var/lib/deploycp/updater/self-update.status
  if [[ -f "$status" ]] && grep -q '^STATE=running$' "$status"; then
    sed -i -e 's/^STATE=.*/STATE=failed/' -e 's/^MESSAGE=.*/MESSAGE=Recovered an interrupted update. Check the installed version before retrying./' "$status"
  fi
  if [[ "${1:-}" != --recover-only ]]; then
    echo "Recovery complete. Retry the update separately." >&2
    exit 1
  fi
  exit 0
fi
if [[ "${1:-}" == --recover-only ]]; then
  echo "No pending update"
  exit 0
fi
[[ -f "$ENV_FILE" && -x "$CORE_DIR/bin/$BIN_NAME" ]] || { echo "Existing installation required" >&2; exit 1; }
DB="$(panel_database)"
lock_operations "$DB"
# Enroll a pre-channel v1.2 host once, while the original release key is trusted.
if [[ ! -e $DATA_DIR/deploycp-channel.json && ! -e $CORE_DIR/scripts/linux/deploycp-channel.json ]]; then
  "$PACKAGE_ROOT/deploycp" release-channel enroll "$SCRIPT_DIR"
fi
cmp -s "$DATA_DIR/recovery-public.pem" "$SCRIPT_DIR/recovery-public.pem" || { echo "Recovery root mismatch" >&2; exit 1; }
cmp -s "$DATA_DIR/deploycp-channel.json" "$SCRIPT_DIR/deploycp-channel.json" || { echo "Package channel mismatch" >&2; exit 1; }
approved_repo=$("$PACKAGE_ROOT/deploycp" release-channel target "$(read_env_value "$ENV_FILE" APP_VERSION)" "$(resolved_release_version)")
check_ingress_binary "$PACKAGE_ROOT"
# Existing managed FTPS installations need the same local policy on upgrade.
if grep -Fxq 'TLSRSACertificateFile /etc/deploycp/ftps/server.crt' /etc/proftpd/conf.d/deploycp-tls.conf 2>/dev/null; then
  (source "$SCRIPT_DIR/profiles.sh"; configure_proftpd_apparmor)
fi
umask 022
# Reserve space for staging, a snapshot, its restore copy and the WAL.
size=$(du -sk "$CORE_DIR" "$PACKAGE_ROOT" | awk '{s+=$1} END{print s}')
reserve=$(( 2 * ($(stat -c %s "$DB") / 1024 + 1) + 65536 ))
if [[ -f $DB-wal ]]; then reserve=$((reserve + 2 * $(stat -c %s "$DB-wal") / 1024)); fi
require_space /opt "$((size + 65536))"
require_space "$DATA_DIR" "$reserve"
cleanup_stage
[[ ! -e "$SWAP" && ! -L "$SWAP" ]] || { echo "Unexpected staging directory" >&2; exit 1; }

# An incomplete preflight without a stage marker cannot have changed the release.
rm -rf -- "$ROLLBACK_DIR"
mkdir -m 0700 "$ROLLBACK_DIR"
trap finish_update EXIT
stage_release
require_space "$DATA_DIR" "$reserve"
prepare_update_rollback
if [[ -f "$ROLLBACK_DIR/active" ]]; then
  echo "Stopping DeployCP panel for update" >&2
  systemctl stop "$SERVICE_NAME"
fi
echo "Creating consistent SQLite rollback snapshot" >&2
snapshot_sqlite "$DB" "$ROLLBACK_DIR/snapshot"
(cd "$ROLLBACK_DIR" && sha256sum release.tar snapshot > checksums)
record_stage applying
# The separated controller can create SQLite journal files in this directory.
# Create the recovery marker exclusively, without following an existing link.
(umask 077; set -C; : > "$DB.update-pending")
"$NEXT/bin/deploycp" exchange-release
# A staged tree can inherit a different type before the atomic exchange.
if [[ -e /sys/fs/selinux/enforce ]]; then restorecon "$CORE_DIR/bin" "$CORE_DIR/bin/deploycp"; fi
sync -f "$CORE_DIR"
ensure_bundled_adminer
reset_adminer_helper

if [[ ! -x "${CORE_DIR}/bin/${BIN_NAME}" ]]; then
  echo "binary not found at ${CORE_DIR}/bin/${BIN_NAME}" >&2
  exit 1
fi
ensure_cli_wrapper

version="$(resolved_release_version)"
if [[ -n "$version" ]]; then set_env_value "$ENV_FILE" APP_VERSION "$version"; fi
set_env_value "$ENV_FILE" DEPLOYCP_REPO "$approved_repo"
if ! grep -q "^ALERT_WEBHOOK_URL=" "${ENV_FILE}"; then
  printf '%s\n' "ALERT_WEBHOOK_URL=" >>"${ENV_FILE}"
fi
systemctl daemon-reload
(
  cd "${CORE_DIR}"
  DEPLOYCP_ENV_FILE="${ENV_FILE}" "${CORE_DIR}/bin/${BIN_NAME}" prepare-update
)
record_stage verifying
systemctl start "${SERVICE_NAME}"
systemctl is-active --quiet "${SERVICE_NAME}"
verify_panel_http
(
  cd "${CORE_DIR}"
  DEPLOYCP_ENV_FILE="${ENV_FILE}" "${CORE_DIR}/bin/${BIN_NAME}" verify-host
)
systemctl is-active --quiet "${SERVICE_NAME}"
verify_panel_http
systemctl status "${SERVICE_NAME}" --no-pager
record_stage committed
install_site_log_rotation || echo "WARNING: Could not configure site log rotation." >&2
install_catalog_schedule || echo "WARNING: Could not schedule daily runtime catalogs." >&2

# A host protection repair is independent of the panel release transaction.
# Never alter sshd, socket units, the firewall or administrator-managed jails.
if [[ -f /etc/fail2ban/jail.d/deploycp.local ]]; then
  if ports=$(bash "$CORE_DIR/scripts/linux/ssh-protection.sh" upgrade); then
    echo "Fail2ban protects SSH on TCP $ports"
  else
    echo "WARNING: Check SSH protection in Settings > Firewall." >&2
  fi
fi
