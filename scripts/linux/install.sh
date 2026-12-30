#!/usr/bin/env bash
set -euo pipefail

source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/layout.sh"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PACKAGE_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"

DISTRO_FAMILY=""
PROFTPD_CONF_DIR=""
PROFTPD_SERVICE_NAME=""
REDIS_SERVICE_NAME=""
DB_SERVICE_NAME=""
POSTGRES_SERVICE_NAME=""
VARNISH_SERVICE_NAME=""
CRON_SERVICE_NAME=""
NGINX_BINARY=""
NGINX_CONFIG_DIR=""
NGINX_CONF_D_DIR=""
NGINX_MAIN_CONF=""
NGINX_ENABLED_DIR=""
NGINX_AVAILABLE_DIR=""
SYSTEMCTL_BINARY=""
RUNUSER_BINARY=""
CERTBOT_BINARY=""
UFW_BINARY=""
FIREWALLCMD_BINARY=""
IPTABLES_BINARY=""
REDIS_SERVER_BINARY=""
VARNISH_CONFIG_DIR=""
VARNISH_MAIN_VCL=""
VARNISH_INCLUDE_VCL=""
VARNISHD_BINARY=""
VARNISHADM_BINARY=""
VARNISH_ADMIN_ADDR=""
VARNISH_SECRET_FILE=""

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
  "$PACKAGE_ROOT/deploycp" --version
}

stage_release_binary() {
  local candidate=""
  local target="${CORE_DIR}/bin/${BIN_NAME}"
  local tmp_target="${target}.new"
  for candidate in "${PACKAGE_ROOT}/${BIN_NAME}" "$(pwd)/${BIN_NAME}"; do
    if [[ -x "$candidate" && "$candidate" != "$target" ]]; then
      mkdir -p "$(dirname "$target")"
      cp "$candidate" "$tmp_target"
      chmod 0755 "$tmp_target"
      chown "$release_owner" "$tmp_target"
      if ! (cd "$(dirname "$candidate")" && "$tmp_target" --self-test) >/dev/null; then
        rm -f "$tmp_target"
        echo "release binary self-test failed" >&2
        return 1
      fi
      mv -f "$tmp_target" "$target"
      return 0
    fi
  done
  return 1
}

stage_release_assets() {
  local part source target
  # A private umask at extraction must not prevent non-root services from
  # reading release files. Match the ownership and modes used by update.sh.
  for part in frontend docs assets scripts/linux; do
    source="$PACKAGE_ROOT/$part"
    target="$CORE_DIR/$part"
    if [[ ! -d $source || -L $source ]]; then
      echo "Missing or invalid release directory: $part" >&2
      return 1
    fi
    mkdir -p "$target"
    cp -R -- "$source/." "$target/"
    chown -R "$release_owner" "$target"
    chmod -R go-w,a+rX "$target"
  done
  find "$CORE_DIR/scripts/linux" -type f -name '*.sh' -exec chmod 0755 {} +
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

run_deploycp_cli_quiet() {
  local command="$1"
  shift || true
  (
    cd "${CORE_DIR}"
    DEPLOYCP_ENV_FILE="${ENV_FILE}" \
    DEPLOYCP_DB_LOG_LEVEL=quiet \
      "${CORE_DIR}/bin/${BIN_NAME}" "$command" "$@"
  )
}

print_summary_row() {
  local label="$1"
  local value="$2"
  local width=45
  local prefix=""
  value="${value:-}"
  if [[ -z "$value" ]]; then
    printf "║ %-12s │ %-45s ║\n" "$label" ""
    return
  fi
  while [[ ${#value} -gt $width ]]; do
    prefix="${value:0:$width}"
    printf "║ %-12s │ %-45s ║\n" "$label" "$prefix"
    label=""
    value="${value:$width}"
  done
  printf "║ %-12s │ %-45s ║\n" "$label" "$value"
}

if [[ "$(id -u)" -ne 0 ]]; then
  echo "run as root" >&2
  exit 1
fi

detect_pkg_manager() {
  if command -v apt-get >/dev/null 2>&1; then echo apt; return; fi
  if command -v dnf >/dev/null 2>&1; then echo dnf; return; fi
  if command -v yum >/dev/null 2>&1; then echo yum; return; fi
  if command -v zypper >/dev/null 2>&1; then echo zypper; return; fi
  if command -v pacman >/dev/null 2>&1; then echo pacman; return; fi
  echo ""
}

detect_distro_family() {
  if [[ -r /etc/os-release ]]; then
    # shellcheck disable=SC1091
    . /etc/os-release
    case "${ID_LIKE:-${ID:-}}" in
      *debian*|*ubuntu*) echo debian; return ;;
      *rhel*|*fedora*|*centos*|*rocky*|*alma*) echo rhel; return ;;
      *suse*) echo suse; return ;;
      *arch*) echo arch; return ;;
    esac
  fi
  echo unknown
}

apt_get_install() {
  DEBIAN_FRONTEND=noninteractive PYTHONWARNINGS=ignore::SyntaxWarning apt-get "$@"
}

install_packages() {
  local manager="$1" item extra=(git)
  for item in "${components[@]}"; do
    [[ "$item" == php || "$item" == docker ]] || extra+=("$(profile_package "$manager" "$item")")
  done
  case "$manager" in
    apt)
      extra+=(openssh-client)
      if profile_has php; then extra+=(php-fpm "${apt_php_packages[@]}"); fi
      if profile_has ftp; then
        extra+=(proftpd-mod-crypto)
        guard_new_proftpd
      fi
      apt_get_install update -y
      apt_get_install install -y nginx certbot curl tar sqlite3 ca-certificates tzdata openssl procps cron sudo bubblewrap util-linux "${extra[@]}" ufw fail2ban logrotate acl
      ;;
    dnf)
      # EL minimal images provide curl-minimal, which conflicts with curl.
      command -v curl >/dev/null || extra+=(curl)
      dnf install -y nginx certbot tar sqlite sqlite-libs ca-certificates tzdata openssl procps-ng cronie openssh-clients sudo bubblewrap util-linux "${extra[@]}" firewalld fail2ban logrotate acl
      ;;
    yum)
      yum install -y nginx certbot curl tar sqlite ca-certificates tzdata openssl procps-ng cronie openssh-clients sudo bubblewrap util-linux "${extra[@]}" firewalld fail2ban logrotate acl
      ;;
    zypper)
      zypper --non-interactive install nginx certbot curl tar sqlite3 ca-certificates openssl procps cron openssh sudo bubblewrap util-linux "${extra[@]}" firewalld fail2ban logrotate acl
      ;;
    pacman)
      pacman -Sy --noconfirm nginx certbot curl tar sqlite ca-certificates tzdata openssl procps-ng cronie openssh sudo bubblewrap util-linux "${extra[@]}" ufw fail2ban logrotate acl
      ;;
    *)
      echo "unsupported package manager" >&2
      exit 1
      ;;
  esac
}

package_available() {
  local manager="$1"
  local pkg="$2"
  case "$manager" in
    apt) apt-cache show "$pkg" >/dev/null 2>&1 ;;
    dnf) dnf info "$pkg" >/dev/null 2>&1 ;;
    yum) yum info "$pkg" >/dev/null 2>&1 ;;
    zypper) zypper --non-interactive info "$pkg" >/dev/null 2>&1 ;;
    pacman) pacman -Si "$pkg" >/dev/null 2>&1 ;;
    *) return 1 ;;
  esac
}

install_named_packages() {
  local manager="$1"
  shift
  [[ $# -gt 0 ]] || return 0
  case "$manager" in
    apt)
      apt_get_install install -y "$@"
      ;;
    dnf) dnf install -y "$@" ;;
    yum) yum install -y "$@" ;;
    zypper) zypper --non-interactive install "$@" ;;
    pacman) pacman -Sy --noconfirm "$@" ;;
  esac
}

install_optional_packages() {
  local manager="$1"
  shift
  local pkg available=()
  for pkg in "$@"; do
    if package_available "$manager" "$pkg"; then
      available+=("$pkg")
    fi
  done
  [[ ${#available[@]} -gt 0 ]] || return 0
  install_named_packages "$manager" "${available[@]}"
}

install_first_available_package() {
  local manager="$1"
  shift
  local pkg
  for pkg in "$@"; do
    if package_available "$manager" "$pkg"; then
      install_named_packages "$manager" "$pkg"
      return 0
    fi
  done
  return 0
}

install_db_ui_helper_packages() {
  local manager="$1"
  case "$manager" in
    apt)
      # The distribution PHP packages are installed together in install_packages.
      return 0
      ;;
    dnf|yum)
      install_first_available_package "$manager" php-cli php
      install_first_available_package "$manager" php-mysqlnd php-mysql
      install_first_available_package "$manager" php-pgsql
      install_first_available_package "$manager" php-sqlite3 php-pdo
      ;;
    zypper)
      install_first_available_package "$manager" php8-cli php-cli php8 php
      install_first_available_package "$manager" php8-mysql php-mysql
      install_first_available_package "$manager" php8-pgsql php-pgsql
      install_first_available_package "$manager" php8-sqlite php-sqlite3
      ;;
    pacman)
      install_first_available_package "$manager" php
      install_optional_packages "$manager" php-pgsql php-sqlite
      ;;
    *)
      install_first_available_package "$manager" php-cli php8-cli php php8
      install_optional_packages "$manager" php-mysql php-pgsql php-sqlite3
      ;;
  esac
}

install_backup_tool_packages() {
  local manager="$1"
  case "$manager" in
    apt)
      install_first_available_package "$manager" mariadb-client default-mysql-client mysql-client
      install_first_available_package "$manager" postgresql-client
      ;;
    dnf|yum)
      install_first_available_package "$manager" mariadb postgresql
      ;;
    zypper)
      install_first_available_package "$manager" mariadb-client mariadb
      install_first_available_package "$manager" postgresql
      ;;
    pacman)
      install_optional_packages "$manager" mariadb postgresql
      ;;
    *)
      install_optional_packages "$manager" mariadb-client default-mysql-client mysql-client postgresql-client mariadb postgresql
      ;;
  esac
}

install_default_php_runtime() {
  local manager=$1 version
  case "$manager" in
    apt)
      version=$(apt_php_version)
      systemctl daemon-reload
      systemctl enable --now "php$version-fpm.service"
      verify_apt_php "$version"
      register_package_php "$version" "/usr/bin/php$version"
      ;;
    dnf|yum)
      # The separated worker manages the active native stream and its
      # php-fpm.service. Never silently select a parallel repository tree.
      install_named_packages "$manager" php-fpm "${rpm_php_packages[@]}"
      systemctl daemon-reload
      systemctl enable --now php-fpm.service
      register_rpm_php
      ;;
  esac
}

command_path() {
  local fallback="$1"
  shift
  local candidate
  for candidate in "$@"; do
    if [[ -n "$candidate" ]] && command -v "$candidate" >/dev/null 2>&1; then
      command -v "$candidate"
      return
    fi
  done
  echo "$fallback"
}

is_public_ipv4() {
  local ip="$1"
  [[ "$ip" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]] || return 1
  case "$ip" in
    10.*|127.*|169.254.*|172.16.*|172.17.*|172.18.*|172.19.*|172.2[0-9].*|172.3[0-1].*|192.168.*|0.*)
      return 1
      ;;
  esac
  return 0
}

normalize_display_host() {
  local host="$1"
  host="${host#http://}"
  host="${host#https://}"
  host="${host%%/*}"
  host="${host%%:*}"
  host="${host#[}"
  host="${host%]}"
  echo "$host"
}

is_local_display_host() {
  local host="$1"
  case "${host,,}" in
    ""|"localhost"|"0.0.0.0"|"::"|"[::]"|127.*)
      return 0
      ;;
  esac
  return 1
}

detected_external_ipv4() {
  local candidate=""
  local endpoint=""
  for endpoint in https://api.ipify.org https://ifconfig.me/ip; do
    candidate="$(curl -fsS --max-time 3 "$endpoint" 2>/dev/null || true)"
    candidate="${candidate//$'\n'/}"
    candidate="${candidate//$'\r'/}"
    if is_public_ipv4 "$candidate"; then
      echo "$candidate"
      return
    fi
  done
}

detect_display_host() {
  local candidate=""
  local env_base_host=""
  local env_host=""

  env_base_host="$(normalize_display_host "$(read_env_value "${ENV_FILE}" "APP_BASE_URL" 2>/dev/null || true)")"
  if ! is_local_display_host "$env_base_host"; then
    echo "$env_base_host"
    return
  fi

  candidate="$(detected_external_ipv4)"
  if [[ -n "$candidate" ]]; then
    echo "$candidate"
    return
  fi

  env_host="$(normalize_display_host "$(read_env_value "${ENV_FILE}" "APP_HOST" 2>/dev/null || true)")"
  if ! is_local_display_host "$env_host"; then
    echo "$env_host"
    return
  fi

  if command -v ip >/dev/null 2>&1; then
    while IFS= read -r candidate; do
      candidate="${candidate%%/*}"
      if is_public_ipv4 "$candidate"; then
        echo "$candidate"
        return
      fi
    done < <(ip -4 -o addr show scope global 2>/dev/null | awk '{print $4}')
  fi

  for candidate in $(hostname -I 2>/dev/null); do
    if is_public_ipv4 "$candidate"; then
      echo "$candidate"
      return
    fi
  done

  candidate="$(hostname -f 2>/dev/null || true)"
  if [[ -n "$candidate" && "$candidate" != "localhost" ]]; then
    echo "$candidate"
    return
  fi

  for candidate in $(hostname -I 2>/dev/null); do
    if [[ -n "$candidate" ]]; then
      echo "$candidate"
      return
    fi
  done

  echo "your-server-ip"
}

systemd_unit_exists() {
  local name="$1"
  systemctl list-unit-files "${name}.service" --no-legend 2>/dev/null | grep -q "${name}.service"
}

first_service_name() {
  local fallback="$1"
  shift
  local candidate
  for candidate in "$@"; do
    if systemd_unit_exists "$candidate"; then
      echo "$candidate"
      return
    fi
  done
  echo "$fallback"
}

configure_platform_defaults() {
  DISTRO_FAMILY="$(detect_distro_family)"
  case "$DISTRO_FAMILY" in
    debian) PROFTPD_CONF_DIR="/etc/proftpd/conf.d" ;;
    rhel) PROFTPD_CONF_DIR="/etc/proftpd.d" ;;
    suse) PROFTPD_CONF_DIR="/etc/proftpd/conf.d" ;;
    arch) PROFTPD_CONF_DIR="/etc/proftpd" ;;
    *) PROFTPD_CONF_DIR="/etc/proftpd/conf.d" ;;
  esac

  NGINX_BINARY="$(command_path /usr/sbin/nginx nginx /usr/sbin/nginx /usr/bin/nginx)"
  NGINX_CONFIG_DIR="/etc/nginx"
  NGINX_CONF_D_DIR="${NGINX_CONFIG_DIR}/conf.d"
  NGINX_MAIN_CONF="${NGINX_CONFIG_DIR}/nginx.conf"
  NGINX_ENABLED_DIR="${NGINX_CONFIG_DIR}/sites-enabled"
  NGINX_AVAILABLE_DIR="${NGINX_CONFIG_DIR}/sites-available"
  SYSTEMCTL_BINARY="$(command_path /bin/systemctl systemctl /bin/systemctl /usr/bin/systemctl)"
  RUNUSER_BINARY="$(command_path /usr/sbin/runuser runuser /usr/sbin/runuser /bin/runuser)"
  CERTBOT_BINARY="$(command_path /usr/bin/certbot certbot /usr/bin/certbot /usr/local/bin/certbot)"
  UFW_BINARY="$(command_path /usr/sbin/ufw ufw /usr/sbin/ufw /usr/bin/ufw)"
  FIREWALLCMD_BINARY="$(command_path /usr/bin/firewall-cmd firewall-cmd /usr/bin/firewall-cmd /bin/firewall-cmd)"
  IPTABLES_BINARY="$(command_path /usr/sbin/iptables iptables /usr/sbin/iptables /bin/iptables)"
  REDIS_SERVER_BINARY="$(command_path /usr/bin/redis-server redis-server /usr/bin/redis-server /usr/sbin/redis-server)"
  VARNISHD_BINARY="$(command_path /usr/sbin/varnishd varnishd /usr/sbin/varnishd /usr/bin/varnishd)"
  VARNISHADM_BINARY="$(command_path /usr/bin/varnishadm varnishadm /usr/bin/varnishadm /usr/sbin/varnishadm)"

  PROFTPD_SERVICE_NAME="$(first_service_name proftpd proftpd proftpd-basic)"
  REDIS_SERVICE_NAME="$(first_service_name redis-server redis-server redis)"
  DB_SERVICE_NAME="$(first_service_name mariadb mariadb mysql mysqld)"
  POSTGRES_SERVICE_NAME="$(first_service_name postgresql postgresql)"
  VARNISH_SERVICE_NAME="$(first_service_name varnish varnish)"
  CRON_SERVICE_NAME="$(first_service_name cron cron crond)"

  VARNISH_CONFIG_DIR="/etc/varnish/deploycp.d"
  VARNISH_MAIN_VCL="/etc/varnish/default.vcl"
  VARNISH_INCLUDE_VCL="${VARNISH_CONFIG_DIR}/deploycp.vcl"
  VARNISH_ADMIN_ADDR="127.0.0.1:6082"
  VARNISH_SECRET_FILE="/etc/varnish/secret"
}

validate_nginx_config() {
  if [[ ! -x "$NGINX_BINARY" || ! -f "$NGINX_MAIN_CONF" ]]; then
    return 0
  fi
  "$NGINX_BINARY" -t -c "$NGINX_MAIN_CONF" >/dev/null 2>&1
}

ensure_nginx_integration() {
  local include_glob include_line snippet_path backup_path tmp_path

  mkdir -p "$NGINX_AVAILABLE_DIR" "$NGINX_ENABLED_DIR"

  if [[ ! -f "$NGINX_MAIN_CONF" ]]; then
    return
  fi

  include_glob="${NGINX_ENABLED_DIR}/*.conf"
  include_line="include ${include_glob};"
  snippet_path="${NGINX_CONF_D_DIR}/deploycp-sites-enabled.conf"
  backup_path="${NGINX_MAIN_CONF}.deploycp.bak"
  tmp_path="${NGINX_MAIN_CONF}.tmp"

  if grep -Fq "$NGINX_ENABLED_DIR/" "$NGINX_MAIN_CONF"; then
    validate_nginx_config || {
      echo "nginx config validation failed" >&2
      exit 1
    }
    return
  fi

  if [[ -d "$NGINX_CONF_D_DIR" ]] && grep -Fq "$NGINX_CONF_D_DIR" "$NGINX_MAIN_CONF"; then
    printf '%s\n' "$include_line" >"$snippet_path"
    if validate_nginx_config; then
      return
    fi
    rm -f "$snippet_path"
    echo "failed to validate nginx after writing ${snippet_path}" >&2
    exit 1
  fi

  if [[ ! -f "$backup_path" ]]; then
    cp "$NGINX_MAIN_CONF" "$backup_path"
  fi

  if ! awk -v include_line="    ${include_line}" '
    BEGIN { inserted=0 }
    {
      print
      if (!inserted && $0 ~ /^[[:space:]]*http[[:space:]]*\{/) {
        print include_line
        inserted=1
      }
    }
    END {
      if (!inserted) exit 7
    }
  ' "$NGINX_MAIN_CONF" >"$tmp_path"; then
    rm -f "$tmp_path"
    echo "failed to patch nginx config: could not find http block in ${NGINX_MAIN_CONF}" >&2
    exit 1
  fi

  mv "$tmp_path" "$NGINX_MAIN_CONF"
  if validate_nginx_config; then
    return
  fi

  cp "$backup_path" "$NGINX_MAIN_CONF"
  echo "failed to validate nginx after patching ${NGINX_MAIN_CONF}; restored backup" >&2
  exit 1
}

ensure_service_enabled() {
  local service="$1"
  systemctl enable "$service"
  systemctl start "$service"
  systemctl is-active --quiet "$service" || install_error "Service $service did not start."
}

read_env_value() {
  local file="$1"
  local key="$2"
  if [[ ! -f "$file" ]]; then
    return
  fi
  awk -F= -v key="$key" '$1 == key { print substr($0, index($0, "=") + 1); exit }' "$file"
}

ensure_firewall_access() {
  # The panel listens only on loopback. Public HTTPS goes through Nginx.
  local ssh_port ports port ufw_status session_port
  local -a ssh_ports
  ports=$(bash "$CORE_DIR/scripts/linux/ssh-protection.sh" ports)
  IFS=, read -ra ssh_ports <<<"$ports"
  # Refuse to activate a new firewall on an incomplete SSH inventory.
  # The session port is evidence to check, never an instruction to open a port.
  read -r _ _ _ session_port <<<"${SSH_CONNECTION:-}" || true
  if [[ -n $session_port && ( ! $session_port =~ ^[1-9][0-9]{0,4}$ || ,$ports, != *",$session_port,"* ) ]]; then
    install_error "SSH session port does not match the detected SSH listeners. Check the active SSH service and resume before enabling the firewall."
  fi
  if [[ ,$ports, == *,80,* || ,$ports, == *,443,* ]]; then
    install_error "SSH already uses a web port. Resolve the conflict before enabling HTTP and HTTPS."
  fi
  if command -v "$UFW_BINARY" >/dev/null 2>&1; then
    ufw_status=$(LC_ALL=C "$UFW_BINARY" status)
    # An active firewall may already restrict SSH by source. Leave those
    # rules alone. Never enable a new firewall if an allow command failed.
    if [[ $ufw_status == "Status: inactive"* ]]; then
      for ssh_port in "${ssh_ports[@]}"; do "$UFW_BINARY" allow "$ssh_port/tcp"; done
    fi
    "$UFW_BINARY" allow 80/tcp
    "$UFW_BINARY" allow 443/tcp
    if [[ $ufw_status == "Status: inactive"* ]]; then "$UFW_BINARY" --force enable; fi
    return
  fi
  if command -v "$FIREWALLCMD_BINARY" >/dev/null 2>&1; then
    if ! systemctl is-active --quiet firewalld; then
      for ssh_port in "${ssh_ports[@]}" 80 443; do firewall-offline-cmd --add-port="$ssh_port/tcp"; done
      systemctl enable --now firewalld
    else
      for port in 80 443; do
        "$FIREWALLCMD_BINARY" --permanent --add-port="$port/tcp"
        "$FIREWALLCMD_BINARY" --add-port="$port/tcp"
      done
    fi
    return
  fi
  if command -v "$IPTABLES_BINARY" >/dev/null 2>&1; then
    for port in 80 443; do
      "$IPTABLES_BINARY" -C INPUT -p tcp --dport "$port" -j ACCEPT 2>/dev/null ||
        "$IPTABLES_BINARY" -I INPUT -p tcp --dport "$port" -j ACCEPT
    done
  fi
}

initialize_databases() {
  if profile_has postgres; then
    if command -v postgresql-setup >/dev/null 2>&1; then
      postgresql-setup --initdb >/dev/null 2>&1 || true
    elif compgen -G "/usr/bin/postgresql-*-setup" >/dev/null 2>&1; then
      local setup_bin
      setup_bin="$(ls /usr/bin/postgresql-*-setup 2>/dev/null | head -n1)"
      "$setup_bin" --initdb >/dev/null 2>&1 || true
    fi
  fi
  if profile_has mariadb && command -v mariadb-install-db >/dev/null 2>&1 && [[ ! -d /var/lib/mysql/mysql ]]; then
    mariadb-install-db --user=mysql >/dev/null 2>&1 || true
  fi
}

# Pin the exact signer used by the trusted bootstrap. A separately verified
# local archive carries the same public key in its copy of install-remote.sh.
release_pin="$CONFIG_DIR/release-public.pem"
read_release_key() {
  local path=$1
  if [[ $path != /* || -L $path || ! -f $path || $(stat -c %u "$path") != 0 || -n $(find "$path" -maxdepth 0 -perm /022 -print -quit) ]]; then
    echo "Unsafe release public key at $path" >&2
    return 1
  fi
  openssl pkey -pubin -in "$path" -pubout
}

prepare_release_key() {
  local existing=""
  if [[ -e $release_pin || -L $release_pin ]]; then
    existing=$(read_release_key "$release_pin")
  fi
  if [[ -n ${DEPLOYCP_RELEASE_PUBLIC_KEY:-} ]]; then
    release_pem=$(read_release_key "$DEPLOYCP_RELEASE_PUBLIC_KEY")
  elif [[ -n $existing ]]; then
    release_pem=$existing
  else
    release_pem=$(bash "$SCRIPT_DIR/install-remote.sh" --print-public-key | openssl pkey -pubin -pubout)
  fi
  if [[ -n $existing && $existing != "$release_pem" ]]; then
    echo "Refusing to replace the existing release public key" >&2
    return 1
  fi
}

install_release_key() (
  if [[ -e $release_pin || -L $release_pin ]]; then
    [[ $(read_release_key "$release_pin") == "$release_pem" ]] || exit 1
    exit 0
  fi
  local tmp
  tmp=$(mktemp "$CONFIG_DIR/.release-public.XXXXXXXX")
  trap 'rm -f -- "$tmp"' EXIT
  printf '%s\n' "$release_pem" > "$tmp"
  chown root:root "$tmp"
  chmod 0644 "$tmp"
  ln -T "$tmp" "$release_pin"
)


source "$SCRIPT_DIR/profiles.sh"
source "$SCRIPT_DIR/separated-panel.sh"
source "$SCRIPT_DIR/install-state.sh"

write_install_config() {
  local tmp session_secret data_secret
  session_secret=$(openssl rand -hex 32)
  data_secret=$(openssl rand -hex 32)
  tmp=$(mktemp "$CONFIG_DIR/.env.XXXXXXXX")
  cat >"$tmp" <<EOF
APP_NAME=DeployCP
PANEL_RUN_AS=$panel_listener
SITE_RUN_AS_OWNER=true
DEPLOYCP_PROFILE=$profile
APP_ENV=production
APP_HOST=127.0.0.1
APP_PORT=2024
APP_BASE_URL=http://localhost:2024
APP_VERSION=$version
DEPLOYCP_REPO=${DEPLOYCP_REPO:-saiarlen/deployCP}
SQLITE_PATH=${DATA_DIR}/db/deploycp.sqlite
SESSION_SECRET=$session_secret
DATA_SECRET=$data_secret
SESSION_COOKIE_NAME=deploycp_session
SESSION_SECURE_COOKIES=auto
SESSION_HOURS=24
SETUP_TOKEN_REQUIRED=true
PANEL_TRUSTED_PROXIES=127.0.0.1,::1
PANEL_REQUIRE_HTTPS=false
CSRF_ENABLED=true
LOGIN_RATE_LIMIT_PER_MIN=20
STORAGE_ROOT=${DATA_DIR}
DEFAULT_SITE_ROOT=${SITES_DIR}
LOG_ROOT=${LOG_DIR}
RUNTIME_ROOT=${DATA_DIR}/runtimes
HTPASSWD_ROOT=${DATA_DIR}/generated/htpasswd
CRON_DIR=/etc/cron.d
NGINX_BINARY=${NGINX_BINARY}
NGINX_CONFIG_DIR=${NGINX_CONFIG_DIR}
NGINX_ENABLED_DIR=${NGINX_ENABLED_DIR}
NGINX_AVAILABLE_DIR=${NGINX_AVAILABLE_DIR}
SYSTEMCTL_BINARY=${SYSTEMCTL_BINARY}
RESTRICTED_SHELL_PATH=/usr/local/bin/deploycp-rshell
RUNUSER_BINARY=${RUNUSER_BINARY}
CERTBOT_BINARY=${CERTBOT_BINARY}
UFW_BINARY=${UFW_BINARY}
FIREWALLCMD_BINARY=${FIREWALLCMD_BINARY}
IPTABLES_BINARY=${IPTABLES_BINARY}
PLATFORM_MODE=auto
FEATURE_SERVICE_MANAGE=true
FEATURE_NGINX_MANAGE=true
MARIADB_ADMIN_USER=root
MARIADB_ADMIN_PASSWORD=
MARIADB_ADMIN_HOST=127.0.0.1
MARIADB_ADMIN_PORT=3306
POSTGRES_ADMIN_USER=postgres
POSTGRES_ADMIN_PASSWORD=
POSTGRES_ADMIN_HOST=127.0.0.1
POSTGRES_ADMIN_PORT=5432
POSTGRES_ADMIN_DB=postgres
ADMINER_RUN_AS=$helper_user
ADMINER_URL=http://127.0.0.1:8081
ALERT_WEBHOOK_URL=
FTP_NOLOGIN_SHELL=/usr/sbin/nologin
PROFTPD_CONF_DIR=${PROFTPD_CONF_DIR}
PROFTPD_SERVICE_NAME=${PROFTPD_SERVICE_NAME}
REDIS_SERVER_BINARY=${REDIS_SERVER_BINARY}
VARNISH_CONFIG_DIR=${VARNISH_CONFIG_DIR}
VARNISH_SERVICE_NAME=${VARNISH_SERVICE_NAME}
VARNISH_MAIN_VCL=${VARNISH_MAIN_VCL}
VARNISH_INCLUDE_VCL=${VARNISH_INCLUDE_VCL}
VARNISHD_BINARY=${VARNISHD_BINARY}
VARNISHADM_BINARY=${VARNISHADM_BINARY}
VARNISH_ADMIN_ADDR=${VARNISH_ADMIN_ADDR}
VARNISH_SECRET_FILE=${VARNISH_SECRET_FILE}
BACKUP_TARGET_DIR=${DATA_DIR}/backups
BACKUP_RETENTION_DAYS=14
BACKUP_RESTIC_ENABLED=false
BACKUP_INCLUDE_DATABASES=true
BACKUP_RESTIC_ONLY=false
BACKUP_INCLUDE_SITE_CONTENT=true
BACKUP_INCLUDE_PLATFORM_LOGS=false
BACKUP_PRE_HOOK=
BACKUP_POST_HOOK=
EOF
  mv -T "$tmp" "$ENV_FILE"
}

[[ $EUID == 0 && -d /run/systemd/system ]] || install_error "Requires root on a systemd host."
[[ $# == 0 || ( $# == 1 && $1 == --resume ) ]] || install_error "Usage: install.sh [--resume]"
umask 022
# A dedicated file under root-owned /run avoids locking other system tools.
exec 6>>/run/deploycp-install.lock
flock -n 6 || install_error "Another installer is running."
release_owner=root:root
pkg_manager=$(detect_pkg_manager)
package_bin=$PACKAGE_ROOT/deploycp
if [[ ${1:-} == --resume ]]; then
  resume_checkpoint
  if [[ $PACKAGE_ROOT == "$CORE_DIR" ]]; then
    [[ $phase != packages && $phase != stage ]] || install_error "Resume staging from the original release archive."
    package_bin=$CORE_DIR/bin/deploycp
  fi
else
  if [[ -e $pending || -L $pending ]]; then
    install_error "Installation interrupted. Use the same installer with --resume."
  fi
  if [[ -e $ENV_FILE ]]; then
    install_error "Existing installation detected. Use --update or Settings > Services to add components."
  fi
  profile="${DEPLOYCP_PROFILE:-standard}"
  case "$profile" in minimal|standard|full|custom) ;; *) install_error "Unknown installation profile" ;; esac
  if [[ $profile == custom && -z ${DEPLOYCP_COMPONENTS:-} && -t 0 ]]; then
    choices=(php mariadb postgres redis ftp varnish docker)
    selected=()
    echo "Choose components. Docker adds the signed Docker CE repository when needed."
    while true; do
      for i in "${!choices[@]}"; do
        printf ' %s [%s] %s\n' "$((i+1))" "${selected[i]:- }" "${choices[i]}"
      done
      read -rp 'Toggle a number or press Enter to continue: ' answer
      [[ -n $answer ]] || break
      [[ $answer =~ ^[1-7]$ ]] || continue
      i=$((answer-1))
      if [[ -n ${selected[i]:-} ]]; then unset 'selected[i]'; else selected[i]=x; fi
    done
    for i in "${!selected[@]}"; do DEPLOYCP_COMPONENTS="${DEPLOYCP_COMPONENTS:+$DEPLOYCP_COMPONENTS,}${choices[i]}"; done
  fi
  profile_select "$profile" "${DEPLOYCP_COMPONENTS:-}" fresh
  version=$(resolved_release_version)
  selection=$(selected_components)
  digest=$(install_digest "$PACKAGE_ROOT") || install_error "Incomplete release."
  phase=preflight
fi

[[ $phase == preflight || $(install_digest "$(dirname "$package_bin")") == "$digest" ]] ||
  install_error "Use the original complete DeployCP release."
check_ingress_binary "$(dirname "$package_bin")"
prepare_release_key
expected_pem=$("$package_bin" release-channel preflight "$SCRIPT_DIR" "$version")
[[ "$expected_pem" == "$release_pem" ]] || install_error "Signer differs from recovery-authorized key."
if [[ $phase == preflight ]]; then
  check_separated_install
  # Allow for the unpacked release, database, logs and package manager.
  require_space / "$(( $(du -sk "$PACKAGE_ROOT" | cut -f1) + 262144 ))"
  if [[ -d /opt ]]; then require_space /opt "$(( $(du -sk "$PACKAGE_ROOT" | cut -f1) + 65536 ))"; fi
  require_space /var 262144
  new_varnish=no
  if profile_has varnish && [[ $pkg_manager == apt && ! -e /etc/varnish && ! -L /etc/varnish ]] &&
     ! command -v varnishd >/dev/null && [[ $(systemctl show varnish.service -p LoadState --value) == not-found ]]; then
    new_varnish=yes
  fi
  mkdir -p "$CONFIG_DIR"
  install_release_key
  panel_listener=$(unused_identity deploycp-web)
  helper_user=$(unused_identity deploycp-dbui)
  checkpoint packages
fi
trap 'rc=$?; if [[ $rc != 0 && -f $pending ]]; then echo "Installation paused at $phase. Fix the error and run the same installer with --resume." >&2; fi' EXIT
if [[ $phase == packages ]]; then
  check_separated_install
  install_packages "$pkg_manager"
  if profile_has mariadb || profile_has postgres; then install_backup_tool_packages "$pkg_manager"; fi
  checkpoint stage
fi
configure_platform_defaults
verified_repo=
if [[ $phase == stage ]]; then
  [[ ! -e $ENV_FILE && ! -L $ENV_FILE ]] || install_error "Unexpected configuration during staging."
  initialize_databases
  if profile_has php; then
    install_db_ui_helper_packages "$pkg_manager"
    # Fail before reserving panel users or writing configuration if PHP is unusable.
    install_default_php_runtime "$pkg_manager"
  fi
  mkdir -p \
    "$CORE_DIR"/{assets,bin,scripts,docs} "$CONFIG_DIR" "$SITES_DIR" "$LOG_DIR"/{system,panel} \
    "$DATA_DIR"/{db,generated/htpasswd,ssl,runtimes,backups,tmp} \
    "$NGINX_AVAILABLE_DIR" \
    "$NGINX_ENABLED_DIR" \
    "$PROFTPD_CONF_DIR"

  channel_op=init
  if [[ -e $DATA_DIR/recovery-public.pem ]]; then channel_op=resume-init; fi
  verified_repo=$("$package_bin" release-channel "$channel_op" "$SCRIPT_DIR")
  install -o root -g root -m 0600 /dev/null "$CORE_DIR/.deploycp-v2"
  chmod 755 "$CORE_DIR" "$DATA_DIR" "${SITES_DIR}" "${LOG_DIR}" "${DATA_DIR}/tmp"
  chmod 0700 "${DATA_DIR}/backups"
  ensure_nginx_integration
  if profile_has varnish; then
    (umask 022; ensure_varnish_integration)
    if [[ $new_varnish == yes ]]; then configure_new_varnish_shutdown "$pkg_manager"; fi
  fi
  stage_release_binary
  install -m 0755 -o root -g root "$PACKAGE_ROOT/deploycp-ingress" "$CORE_DIR/bin/deploycp-ingress"
  ensure_cli_wrapper
  stage_release_assets
  ensure_bundled_adminer
  reset_adminer_helper

  checkpoint configure
fi

require_managed_install
if [[ $phase == configure ]]; then
  # An interrupted run can resume directly at configure, after enrollment.
  if [[ -z $verified_repo ]]; then verified_repo=$("$package_bin" release-channel repo); fi
  DEPLOYCP_REPO=$verified_repo
  ensure_install_user "$APP_USER"
  ensure_install_user "$panel_listener"
  ensure_install_user "$helper_user"
  ensure_install_user deploycp-panel
  chmod 0700 "$DATA_DIR/db" "$DATA_DIR/ssl"
  if [[ ! -e $DATA_DIR/setup-token && ! -L $DATA_DIR/setup-token ]]; then
    [[ ! -e $ENV_FILE ]] || install_error "Missing setup token."
    token=$(mktemp "$DATA_DIR/.token.XXXXXXXX")
    openssl rand -hex 24 >"$token"
    mv -T "$token" "$DATA_DIR/setup-token"
  fi
  if [[ ! -e $ENV_FILE && ! -L $ENV_FILE ]]; then
    write_install_config
  fi
  check_install_config
  write_separated_units /etc/systemd/system
  install_catalog_schedule || echo "WARNING: Could not schedule daily runtime catalogs." >&2
  bash "${CORE_DIR}/scripts/linux/harden-host.sh"
  install_site_log_rotation

  ensure_firewall_access

  systemctl daemon-reload
  checkpoint services
fi
check_install_config
if [[ $phase == services || $phase == bootstrap ]]; then
  private_file "$DATA_DIR/setup-token" && valid_token "$DATA_DIR/setup-token" || install_error "Missing setup token."
fi
services=(nginx "$CRON_SERVICE_NAME")
if profile_has redis; then services+=("$REDIS_SERVICE_NAME"); fi
if profile_has ftp; then services+=("$PROFTPD_SERVICE_NAME"); fi
if profile_has mariadb; then services+=("$DB_SERVICE_NAME"); fi
if profile_has postgres; then services+=("$POSTGRES_SERVICE_NAME"); fi
if profile_has varnish; then services+=("$VARNISH_SERVICE_NAME"); fi
docker_status="Check in Settings > Services"
if [[ $phase == services ]]; then
  if profile_has ftp; then configure_managed_ftps; fi
  for service in "${services[@]}"; do ensure_service_enabled "$service"; done
  if profile_has docker; then
    echo "Setting up rootless Docker hosting with signed packages..."
    if /bin/bash "$CORE_DIR/scripts/linux/docker-hosting.sh"; then
      docker_status="Ready (rootless)"
    else
      docker_status="Setup failed - retry in Settings > Services"
      echo "WARNING: Docker hosting is not ready. Continuing with the panel. Retry in Settings > Services > Docker hosting." >&2
    fi
  fi
  checkpoint bootstrap
fi
if [[ $phase == bootstrap ]]; then
  run_deploycp_cli_quiet bootstrap-host --fresh
  checkpoint database
fi
if [[ $phase == database ]]; then
  # Only the controller initializes SQLite. A retry may find the reserved
  # empty inode, never truncate it or adopt an existing database.
  if [[ ! -e $db && ! -L $db ]]; then
    (set -C; umask 077; : > "$db")
  fi
  check_reserved_state
  prepare_panel_state
  checkpoint start
fi
source "$SCRIPT_DIR/sqlite-snapshot.sh"
panel_state_file "$db" && panel_state_file "$db.operations.lock" ||
  install_error "Review unexpected database or lock metadata."
[[ ! -L $DATA_DIR/db && $(stat -c %u:%G:%a "$DATA_DIR/db") == 0:deploycp-panel:1770 ]] ||
  install_error "Unsafe database directory."
setup_path="$DATA_DIR/db/setup-token"
if [[ -e $setup_path || -L $setup_path ]]; then
  valid_token "$setup_path" && [[ $(stat -c %U "$setup_path") == deploycp-panel ]] ||
    install_error "Unsafe setup token."
elif [[ ! -s $db ]]; then
  install_error "Missing setup token."
fi
systemctl enable "$SERVICE_NAME"
systemctl start "${SERVICE_NAME}"
systemctl is-active --quiet "${SERVICE_NAME}"
APP_PORT="$(read_env_value "${ENV_FILE}" APP_PORT)"
APP_PORT="${APP_PORT:-2024}"
page=setup
if [[ ! -e $setup_path && -s $db ]]; then page=login; fi
panel_ready=0
for _ in {1..20}; do
  if [[ $(curl -s --max-time 3 -o /dev/null -w '%{http_code}' "http://127.0.0.1:${APP_PORT}/$page") == 200 ]]; then
    panel_ready=1
    break
  fi
  sleep 1
done
if [[ "$panel_ready" -ne 1 ]]; then
  echo "DeployCP setup page readiness check failed on 127.0.0.1:${APP_PORT}" >&2
  exit 1
fi
run_deploycp_cli_quiet verify-host
# A late resume can skip the service stage, including after a reboot.
if [[ $pkg_manager == apt ]] && profile_has php; then
  php_version=$(apt_php_version)
  services+=("php$php_version-fpm.service")
fi
for service in "${services[@]}" deploycp deploycp-ingress; do
  systemctl is-active --quiet "$service" || install_error "Service $service is inactive."
done
unlink "$pending"

# Resolve display values for the post-install message.
DISPLAY_PORT="$(read_env_value "${ENV_FILE}" "APP_PORT")"
DISPLAY_PORT="${DISPLAY_PORT:-2024}"
SERVER_IP=127.0.0.1
DISPLAY_VERSION="$(read_env_value "${ENV_FILE}" "APP_VERSION")"
DISPLAY_VERSION="${DISPLAY_VERSION:-$(resolved_release_version)}"
DISPLAY_VERSION="${DISPLAY_VERSION:-dev}"
PANEL_URL="http://${SERVER_IP}:${DISPLAY_PORT}"
# Fresh install only. Never widen access when sudo stripped the SSH identity.
setup_host=""
ssh_port=""
read -r ssh_client _ ssh_server ssh_port <<<"${SSH_CONNECTION:-}" || true
if [[ -z $ssh_client && -t 1 ]]; then
  ssh_client=$(who -m --ips 2>/dev/null | awk '{gsub(/[()]/,"",$NF); print $NF}' || true)
fi
if [[ ! $ssh_client =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ || $ssh_client == 127.* || $ssh_client == 0.* ]]; then ssh_client=""; fi
panel_allow="${DEPLOYCP_PANEL_ALLOW:-$ssh_client}"
if [[ -f "$setup_path" && ${DEPLOYCP_PANEL_IP:-auto} != off && -n $panel_allow && $ssh_port != 8103 ]]; then
  candidate="${DEPLOYCP_PANEL_IP:-}"
  if [[ -z $candidate || $candidate == auto ]]; then
    candidate=""
    if is_public_ipv4 "$ssh_server"; then
      candidate="$ssh_server"
    elif [[ $ssh_server =~ ^[0-9.]+$ && -f /etc/deploycp/panel-ip/$ssh_server/fullchain.pem ]]; then
      candidate="$ssh_server"
    else
      candidate=$(detected_external_ipv4 || true)
    fi
  fi
  # The HTTP-01 challenge must reach this machine even behind NAT.
  if [[ -n $candidate ]] && "$CORE_DIR/bin/deploycp" panel-ip-init "$candidate" "$panel_allow"; then
    setup_host=$candidate
    PANEL_URL="https://$setup_host:8103"
  fi
fi

echo ""
echo "╔══════════════════════════════════════════════════════════════╗"
echo "║                    DeployCP Installation Completed :)        ║"
echo "╠══════════════════════════════════════════════════════════════╣"
print_summary_row "Name" "DeployCP"
print_summary_row "Version" "${DISPLAY_VERSION}"
if profile_has docker; then print_summary_row "Docker" "$docker_status"; fi
print_summary_row "Panel URL" "${PANEL_URL}"
print_summary_row "Config" "${ENV_FILE}"
print_summary_row "Service" "systemctl status ${SERVICE_NAME}"
print_summary_row "Logs" "journalctl -u ${SERVICE_NAME} -f"
echo "╠══════════════════════════════════════════════════════════════╣"
if [[ -f "$setup_path" ]]; then
  if [[ -n $setup_host ]]; then
    echo "Open $PANEL_URL/setup"
    echo "Allowed IPv4 sources: $panel_allow"
    echo "If needed, allow TCP 8103 from these sources in your cloud firewall."
    echo "Keep this address or add a panel domain in Settings > General."
  else
    echo "Direct HTTPS was not configured. Use the SSH tunnel below."
    if [[ -z $panel_allow ]]; then echo "No trusted SSH client IPv4 detected. Set allowed addresses in Settings > General."; fi
    if [[ $ssh_port == 8103 ]]; then echo "Port 8103 is in use by SSH. Choose another HTTPS port in Settings > General."; fi
  fi
  set +x
  if [[ -t 1 && -t 2 ]] && setup_secret=$("$CORE_DIR/bin/deploycp" setup-token) && [[ $setup_secret =~ ^[0-9a-f]{48}$ ]]; then
    printf 'One-time setup token (60 minutes): %s\n' "$setup_secret"
  fi
  unset setup_secret
  echo "Setup token recovery: sudo deploycp setup-token"
  if [[ ! $ssh_port =~ ^[1-9][0-9]{0,4}$ ]]; then
    ssh_port=$(bash "$CORE_DIR/scripts/linux/ssh-protection.sh" ports 2>/dev/null || true)
    ssh_port=${ssh_port%%,*}
  fi
  echo "SSH fallback from your computer"
  echo "ssh -N -p ${ssh_port:-22} -L $DISPLAY_PORT:127.0.0.1:$DISPLAY_PORT user@your-server"
  echo "Then open http://127.0.0.1:$DISPLAY_PORT/setup"

fi
echo "╚══════════════════════════════════════════════════════════════╝"
echo ""
