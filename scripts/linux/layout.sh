# Fixed v1.2 host layout. Never derive a privileged target from the caller's home.
# .deploycp-v2 is the on-disk layout marker checked by the rollback binary.
readonly APP_USER=deploycp BIN_NAME=deploycp SERVICE_NAME=deploycp
readonly CORE_DIR=/opt/deploycp
readonly CONFIG_DIR=/etc/deploycp ENV_FILE=/etc/deploycp/config.env
readonly DATA_DIR=/var/lib/deploycp LOG_DIR=/var/log/deploycp
readonly SITES_DIR=/home/deploycp-sites

require_managed_install() {
  local path
  for path in "$CORE_DIR" "$CONFIG_DIR" "$DATA_DIR" "$LOG_DIR" "$SITES_DIR" "$CORE_DIR/.deploycp-v2"; do
    if [[ -L $path || ! -e $path || $(stat -c %u "$path") != 0 || -n $(find "$path" -maxdepth 0 -perm /022 -print -quit) ]]; then
      echo "Expected a root-owned DeployCP v1.2 installation at $path" >&2
      return 1
    fi
  done
  [[ -f "$CORE_DIR/.deploycp-v2" ]] || return 1
}

check_ingress_binary() {
  local source="$1/deploycp-ingress"
  [[ -f "$source" && ! -L "$source" && -x "$source" && $("$source" --self-test) == "deploycp-ingress v1.2.0" ]] || {
    echo "Missing or invalid v1.2 ingress binary" >&2
    return 1
  }
}

require_space() {
  local target=$1 needed=$2 available
  available=$(df -Pk -- "$target" | awk 'END {print $4}')
  if [[ ! $available =~ ^[0-9]+$ ]] || ((available < needed)); then
    echo "Insufficient disk space on $target (need at least $needed KiB available)" >&2
    return 1
  fi
}

# Replace a legacy link to the controller itself without writing through it.
ensure_cli_wrapper() (
  local wrapper="/usr/local/bin/$BIN_NAME" target="$CORE_DIR/bin/$BIN_NAME" tmp
  [[ -x $target ]] || return 1
  if [[ -L $wrapper ]]; then
    [[ $(readlink "$wrapper") == "$target" ]] || {
      echo "Skipping unmanaged link $wrapper" >&2
      return 0
    }
  elif [[ -e $wrapper ]]; then
    [[ -f $wrapper ]] && grep -Fxq '# Managed by DeployCP CLI wrapper. Do not edit.' "$wrapper" || {
      echo "Skipping unmanaged command $wrapper" >&2
      return 0
    }
  fi
  tmp=$(mktemp "$wrapper.XXXXXXXX")
  trap 'rm -f -- "$tmp"' EXIT
  cat >"$tmp" <<EOF
#!/usr/bin/env bash
# Managed by DeployCP CLI wrapper. Do not edit.
export DEPLOYCP_ENV_FILE="${ENV_FILE}"
exec "${target}" "\$@"
EOF
  chmod 0755 "$tmp"
  mv -T "$tmp" "$wrapper"
)

# Keep the extra rule separate so updates preserve existing logrotate edits.
install_site_log_rotation() (
  local path=/etc/logrotate.d/deploycp-site-logs tmp
  [[ ! -e $path && ! -L $path ]] || return 0
  tmp=$(mktemp /etc/logrotate.d/.deploycp-site-logs.XXXXXXXX) || return 1
  trap 'rm -f -- "$tmp"' EXIT
  cat >"$tmp" <<'EOF' || return 1
/var/lib/deploycp/site-logs/*.log {
    daily
    rotate 14
    missingok
    notifempty
    compress
    delaycompress
    copytruncate
    su root root
}
EOF
  chmod 0644 "$tmp" && ln -T "$tmp" "$path"
)

# Use the same daily job for fresh installations and existing v1.2 hosts.
# Preserve an administrator's custom schedule or disabled job.
install_catalog_schedule() {
  local path=/etc/cron.d/deploycp-catalog
  [[ -d /etc/cron.d ]] || return 1
  [[ ! -e $path && ! -L $path ]] || return 0
  local tmp
  tmp=$(mktemp /etc/cron.d/.deploycp-catalog.XXXXXXXX) || return 1
  if ! printf '41 4 * * * root %s/bin/deploycp refresh-runtime-catalogs\n' "$CORE_DIR" >"$tmp" ||
     ! chmod 0644 "$tmp" || ! ln -T "$tmp" "$path"; then
    unlink "$tmp"
    return 1
  fi
  unlink "$tmp"
}
