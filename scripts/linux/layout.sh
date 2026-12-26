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
