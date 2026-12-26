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

set_env_value() {
  local file="$1"
  local key="$2"
  local value="$3"
  if [[ ! -f "$file" ]]; then
    return
  fi
  if grep -q "^${key}=" "$file"; then
    sed -i.bak "s|^${key}=.*|${key}=${value}|" "$file"
    rm -f "${file}.bak"
  else
    printf '%s=%s\n' "$key" "$value" >>"$file"
  fi
}

ensure_default_envs() {
  if [[ ! -f "$ENV_FILE" ]]; then
    return
  fi
  if [[ -z "$(read_env_value "$ENV_FILE" "BACKUP_TARGET_DIR")" ]]; then
    set_env_value "$ENV_FILE" "BACKUP_TARGET_DIR" "${DATA_DIR}/backups"
  fi
  if [[ -z "$(read_env_value "$ENV_FILE" "BACKUP_RETENTION_DAYS")" ]]; then
    set_env_value "$ENV_FILE" "BACKUP_RETENTION_DAYS" "14"
  fi
  if [[ -z "$(read_env_value "$ENV_FILE" "BACKUP_INCLUDE_SITE_CONTENT")" ]]; then
    set_env_value "$ENV_FILE" "BACKUP_INCLUDE_SITE_CONTENT" "true"
  fi
  if [[ -z "$(read_env_value "$ENV_FILE" "BACKUP_INCLUDE_PLATFORM_LOGS")" ]]; then
    set_env_value "$ENV_FILE" "BACKUP_INCLUDE_PLATFORM_LOGS" "false"
  fi
  if [[ -z "$(read_env_value "$ENV_FILE" "BACKUP_PRE_HOOK")" ]]; then
    set_env_value "$ENV_FILE" "BACKUP_PRE_HOOK" ""
  fi
  if [[ -z "$(read_env_value "$ENV_FILE" "BACKUP_POST_HOOK")" ]]; then
    set_env_value "$ENV_FILE" "BACKUP_POST_HOOK" ""
  fi
}

ensure_logrotate() {
  cat >/etc/logrotate.d/deploycp <<EOF
${LOG_DIR}/system/*.log
${LOG_DIR}/system/*/*.log
{
    daily
    rotate 14
    missingok
    notifempty
    compress
    delaycompress
    copytruncate
    su root root
}
${LOG_DIR}/controller/*.log
${LOG_DIR}/controller/*/*.log
{
    daily
    rotate 14
    missingok
    notifempty
    compress
    delaycompress
    copytruncate
    su deploycp-panel deploycp-panel
}
${LOG_DIR}/panel/*.log
${LOG_DIR}/apps/*/*.log
${LOG_DIR}/sites/*/*.log
${SITES_DIR}/*/logs/*.log
{
    daily
    rotate 14
    missingok
    notifempty
    compress
    delaycompress
    copytruncate
    su ${APP_USER} ${APP_USER}
    create 0640 ${APP_USER} ${APP_USER}
}
EOF
}

ensure_backup_job() {
  local backup_script="${CORE_DIR}/scripts/linux/backup.sh"
  local backup_target
  backup_target="$(read_env_value "$ENV_FILE" "BACKUP_TARGET_DIR")"
  if [[ -z "$backup_target" ]]; then
    backup_target="${DATA_DIR}/backups"
  fi
  mkdir -p "$backup_target"
  if [[ "$backup_target" == "$DATA_DIR/backups" ]]; then
    chown root:root "$backup_target"
    chmod 0700 "$backup_target"
  fi

  if [[ -x "$backup_script" ]]; then
    cat >/etc/cron.d/deploycp-backup <<EOF
SHELL=/bin/bash
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
17 3 * * * root ${backup_script} >> ${LOG_DIR}/system/backup.log 2>&1
EOF
    chmod 0644 /etc/cron.d/deploycp-backup
  fi
}

if [[ "$(id -u)" -ne 0 ]]; then
  echo "run as root" >&2
  exit 1
fi

ensure_default_envs
mkdir -p "${LOG_DIR}/system" "${LOG_DIR}/panel" "${DATA_DIR}/backups"
if [[ ! -d /run/sshd ]]; then install -d -o root -g root -m 0755 /run/sshd; fi
ports=$(bash "$CORE_DIR/scripts/linux/ssh-protection.sh" install)
echo "Fail2ban protects SSH on TCP $ports"
ensure_logrotate
ensure_backup_job
echo "host hardening applied"
