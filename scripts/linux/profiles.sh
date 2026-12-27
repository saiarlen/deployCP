# Sourced by the fresh installer and embedded in the panel for additions.
# Keep this file independent of the full host installer.
profile_select() {
  case "$1" in
    minimal) components=() ;;
    php|mariadb|postgres|redis|ftp|varnish) components=("$1") ;;
    standard) components=(php mariadb) ;;
    full)
      components=(php mariadb postgres redis ftp varnish)
      # Panel expansion has its own separately confirmed Docker action.
      if [[ ${3:-} == fresh ]]; then components+=(docker); fi
      ;;
    custom)
      [[ "${2:-}" =~ ^(php|mariadb|postgres|redis|ftp|varnish|docker)(,(php|mariadb|postgres|redis|ftp|varnish|docker))*$ ]] || {
        echo "Set DEPLOYCP_COMPONENTS to comma-separated component names" >&2
        return 2
      }
      [[ ${3:-} == fresh || ,$2, != *,docker,* ]] || return 2
      IFS=, read -ra components <<< "$2"
      ;;
    *) echo "Unknown installation profile" >&2; return 2 ;;
  esac
}

profile_has() {
  local item
  [[ ${#components[@]} -gt 0 ]] || return 1
  for item in "${components[@]}"; do
    [[ "$item" != "$1" ]] || return 0
  done
  return 1
}

# Resolve the installed distribution metapackage, independent of PATH,
# update-alternatives and other PHP versions selected for individual sites.
apt_php_packages=(php-cli php-mysql php-pgsql php-sqlite3 php-curl php-gd php-mbstring php-xml php-zip php-intl php-bcmath)

rpm_php_packages=(php-cli php-mysqlnd php-pgsql php-xml php-mbstring php-gd php-intl php-bcmath)

register_rpm_php() {
  local version fpm
  version=$(/usr/bin/php -n -r 'echo PHP_MAJOR_VERSION, ".", PHP_MINOR_VERSION;') || return 1
  fpm=$(/usr/sbin/php-fpm -n -v) || return 1
  [[ "$version" =~ ^[0-9]+[.][0-9]+$ && "$fpm" == "PHP $version."* ]] || return 1
  /usr/sbin/php-fpm -t || return 1
  systemctl is-active --quiet php-fpm || return 1
  register_package_php "$version" /usr/bin/php
}

apt_php_version() {
  local dependencies
  dependencies=$(dpkg-query -W -f='${Depends}' php-fpm) || return 1
  if [[ $dependencies =~ (^|[,[:space:]])php(([7-9]|[1-9][0-9])[.](0|[1-9][0-9]?))-fpm([[:space:],:]|$) ]]; then
    echo "${BASH_REMATCH[2]}"
  else
    echo "Cannot identify the distribution PHP-FPM version from php-fpm" >&2
    return 1
  fi
}

verify_apt_php() {
  local version=$1 php="/usr/bin/php$1"
  [[ -x "$php" && -x "/usr/sbin/php-fpm$version" ]] || {
    echo "Missing PHP $version CLI or FPM binary" >&2; return 1;
  }
  systemctl is-active --quiet "php$version-fpm.service" || {
    echo "PHP $version FPM is not active" >&2; return 1;
  }
  local program modules module
  for program in "$php" "/usr/sbin/php-fpm$version"; do
    [[ $("$program" -n -v) == "PHP $version."* ]] || {
      echo "Unexpected PHP version from $program" >&2; return 1;
    }
    modules=$("$program" -m) || return 1
    for module in mysqli pdo_mysql pdo_pgsql pdo_sqlite curl gd mbstring dom zip intl bcmath; do
      grep -Fxq "$module" <<< "$modules" || {
        echo "Missing PHP extension $module in $program" >&2; return 1;
      }
    done
  done
}

# Publish one complete runtime. Never replace a manually selected runtime.
register_package_php() (
  local version=$1 binary=$2 root=/var/lib/deploycp/runtimes/php dir stage
  umask 022
  for dir in /var/lib/deploycp /var/lib/deploycp/runtimes "$root"; do
    if [[ ! -e $dir ]]; then mkdir "$dir"; fi
    [[ -d $dir && ! -L $dir && $(stat -c %u "$dir") == 0 && -z $(find "$dir" -maxdepth 0 -perm /022 -print -quit) ]] || {
      echo "Unsafe runtime directory: $dir" >&2; exit 1;
    }
  done
  if [[ -e "$root/$version" || -L "$root/$version" ]]; then
    # Do not run a pre-existing wrapper as root or accept a mismatched binary.
    if [[ ! -L "$root/$version" && ! -L "$root/$version/bin" &&
          -f "$root/$version/bin/php" && -x "$root/$version/bin/php" &&
          "$root/$version/bin/php" -ef "$binary" ]]; then
      return 0
    fi
    echo "Existing PHP $version runtime needs review. It was left unchanged." >&2
    exit 1
  fi
  stage=$(mktemp -d "$root/.php-XXXXXXXX")
  trap 'rm -rf -- "$stage"' EXIT
  mkdir "$stage/bin"
  ln -s "$binary" "$stage/bin/php"
  if [[ $binary == "/usr/bin/php$version" ]]; then
    # Match hostops.Package.marker so Settings can manage this version later.
    printf 'deploycp-managed-debian-v1 php %s\n' "$version" > "$stage/.deploycp-origin"
  elif [[ $binary == /usr/bin/php ]]; then
    printf 'deploycp-managed-v2 php %s\n' "$version" > "$stage/.deploycp-origin"
  else
    printf 'mode=package\nbinary=%s\nruntime=php\nversion=%s\n' "$binary" "$version" > "$stage/.deploycp-origin"
  fi
  chmod 0755 "$stage"
  mv -Tn "$stage" "$root/$version"
  [[ ! -d $stage ]]
  echo "Registered PHP $version with PHP-FPM"
)

profile_package() {
  case "$1:$2" in
    *:php) echo php-fpm ;;
    zypper:mariadb|pacman:mariadb) echo mariadb ;;
    *:mariadb) echo mariadb-server ;;
    dnf:postgres|yum:postgres|zypper:postgres) echo postgresql-server ;;
    *:postgres) echo postgresql ;;
    apt:redis) echo redis-server ;;
    *:redis) echo redis ;;
    apt:ftp) echo proftpd-basic ;;
    *:ftp) echo proftpd ;;
    *:varnish) echo varnish ;;
    *) return 2 ;;
  esac
}

profile_unit() {
  case "$1" in
    php) echo 'php([0-9]+([.][0-9]+)?-php)?([0-9]+[.][0-9]+)?-fpm' ;;
    mariadb) echo 'mariadb|mysql|mysqld' ;;
    postgres) echo 'postgresql(-[0-9]+)?' ;;
    redis) echo 'redis-server|redis' ;;
    ftp) echo 'proftpd|proftpd-basic' ;;
    varnish) echo 'varnish' ;;
    *) return 2 ;;
  esac
}

profile_present() {
  local pattern
  pattern="$(profile_unit "$1")"
  grep -Eq "^($pattern)\.service[[:space:]]" <<< "$units"
}

profile_missing() {
  local item
  missing=()
  for item in "${components[@]}"; do
    profile_present "$item" || missing+=("$item")
  done
}

# Disabled services are preserved. Refuse to treat a broken unit as healthy.
profile_review() {
  local item pattern unit state tool_missing
  for item in "${components[@]}"; do
    profile_present "$item" || continue
    pattern="$(profile_unit "$item")"
    read -r unit state _ < <(awk -v pattern="^($pattern)[.]service$" '$1 ~ pattern {print; exit}' <<< "$units")
    case "$state" in
      disabled|masked*) echo "$item is $state. Its current state will be preserved."; continue ;;
    esac
    if ! systemctl is-active --quiet "$unit"; then
      echo "BLOCK $item has an inactive installed service. Review its status."
    fi
    tool_missing=false
    case "$item" in
      php) php -r 'exit(extension_loaded("mysqli") && extension_loaded("pdo_pgsql") ? 0 : 1);' >/dev/null 2>&1 || tool_missing=true ;;
      mariadb) command -v mariadb-dump >/dev/null || command -v mysqldump >/dev/null || tool_missing=true ;;
      postgres) command -v pg_dump >/dev/null || tool_missing=true ;;
      ftp) grep -Fxq 'TLSRequired on' /etc/proftpd/conf.d/deploycp-tls.conf 2>/dev/null || tool_missing=true ;;
      varnish) [[ -f /etc/varnish/deploycp.d/deploycp.vcl ]] || tool_missing=true ;;
    esac
    if [[ $tool_missing == true ]]; then echo "BLOCK $item needs attention. Check client tools, extensions or managed configuration."; fi
  done
}

# For dashboards, the caller supplies only validated component identifiers.
# Preserve installed services even when inactive or deliberately disabled.
profile_expand() {
  local target="$1" expected="$2" manager="" item pkg unit pattern php_version=""
  local units packages=() components=() missing=() added=()
  local VARNISH_CONFIG_DIR=/etc/varnish/deploycp.d VARNISH_MAIN_VCL=/etc/varnish/default.vcl
  local VARNISH_INCLUDE_VCL="$VARNISH_CONFIG_DIR/deploycp.vcl"
  case "$target" in standard|full|php|mariadb|postgres|redis|ftp|varnish) ;; *) return 2 ;; esac
  profile_select "$target"
  units="$(systemctl list-unit-files --type=service --no-legend --no-pager)"
  [[ -n "$units" ]] || { echo "Service inventory unavailable"; return 1; }
  profile_missing
  [[ "${missing[*]}" == "$expected" ]] || { echo "Inventory changed. Refresh the preview."; return 1; }
  [[ ${#missing[@]} -gt 0 ]] || return 0
  local review free
  review="$(profile_review)"
  if grep -q '^BLOCK ' <<< "$review"; then echo "$review"; return 1; fi
  free=$(df -Pk /var | awk 'END {print $4}')
  [[ "$free" =~ ^[0-9]+$ && "$free" -ge 262144 ]] || { echo "Insufficient package staging space"; return 1; }
  for pkg in apt-get dnf yum zypper pacman; do
    if command -v "$pkg" >/dev/null; then manager="${pkg%-get}"; break; fi
  done
  [[ -n "$manager" ]] || { echo "No supported package manager"; return 1; }
  for item in "${missing[@]}"; do
    case "$item" in
      mariadb) [[ ! -d /var/lib/mysql/mysql ]] && ! command -v mysqld >/dev/null || { echo "Existing SQL data or service needs review"; return 1; } ;;
      postgres) ! compgen -G '/var/lib/postgresql/*/main/PG_VERSION' >/dev/null && [[ ! -f /var/lib/pgsql/data/PG_VERSION ]] || { echo "Existing PostgreSQL data needs review"; return 1; } ;;
      varnish)
        if [[ -e "$VARNISH_MAIN_VCL" || -L "$VARNISH_MAIN_VCL" || -e "$VARNISH_INCLUDE_VCL" ]]; then
          echo "Existing Varnish configuration needs review before installation"
          return 1
        fi ;;
      php)
        case "$manager" in
          apt) packages+=("${apt_php_packages[@]}") ;;
          dnf|yum) packages+=("${rpm_php_packages[@]}") ;;
          zypper) packages+=(php8-cli php8-mysql php8-pgsql) ;;
          pacman) packages+=(php php-pgsql) ;;
        esac ;;
    esac
    packages+=("$(profile_package "$manager" "$item")")
  done
  case "$manager" in
    apt)
      if [[ " $expected " == *" ftp "* ]]; then
        packages+=(proftpd-mod-crypto)
        guard_new_proftpd
      fi
      apt-get update
      DEBIAN_FRONTEND=noninteractive apt-get install -y --no-remove --no-upgrade "${packages[@]}" ;;
    dnf|yum) "$manager" install -y "${packages[@]}" ;;
    zypper) zypper --non-interactive install --no-force-resolution "${packages[@]}" ;;
    pacman) pacman -S --needed --noconfirm "${packages[@]}" ;;
  esac
  systemctl daemon-reload
  units="$(systemctl list-unit-files --type=service --no-legend --no-pager)"
  for item in "${missing[@]}"; do
    pattern="$(profile_unit "$item")"
    unit="$(awk -v pattern="^($pattern)[.]service$" '$1 ~ pattern {print $1; exit}' <<< "$units")"
    if [[ "$manager" == apt && "$item" == php ]]; then
      php_version=$(apt_php_version)
      unit="php$php_version-fpm.service"
    elif [[ $item == php && ( $manager == dnf || $manager == yum ) ]]; then
      unit=php-fpm.service
    fi
    [[ -n "$unit" ]] || { echo "No service unit found for $item"; return 1; }
    if [[ "$item" == postgres && ! -f /var/lib/pgsql/data/PG_VERSION ]] && command -v postgresql-setup >/dev/null; then
      postgresql-setup --initdb
    fi
    if [[ "$item" == mariadb && ! -d /var/lib/mysql/mysql ]] && command -v mariadb-install-db >/dev/null; then
      mariadb-install-db --user=mysql
    fi
    if [[ "$item" == varnish && -f "$VARNISH_MAIN_VCL" ]]; then
      # Only the just-installed distribution configuration is eligible.
      (umask 022; ensure_varnish_integration)
      configure_new_varnish_shutdown "$manager"
      varnishd -C -f "$VARNISH_MAIN_VCL" >/dev/null 2>&1 || {
        echo "Varnish configuration failed validation"
        cp -p "${VARNISH_MAIN_VCL}.deploycp.bak" "$VARNISH_MAIN_VCL"
        return 1
      }
      systemctl restart "$unit"
    fi
    if [[ $item == ftp ]]; then configure_managed_ftps; fi
    systemctl enable --now "$unit"
    if [[ $item == php && -n $php_version ]]; then
      # A later service may fail. A retry only installs still-missing units.
      verify_apt_php "$php_version"
      register_package_php "$php_version" "/usr/bin/php$php_version"
    elif [[ $item == php && ( $manager == dnf || $manager == yum ) ]]; then
      register_rpm_php
    fi
    added+=("$unit")
  done
  # Type=simple can report active briefly even if the new daemon exits at startup.
  sleep 2
  for unit in "${added[@]}"; do
    systemctl is-active --quiet "$unit" || { echo "$unit did not stay active"; return 1; }
  done
}

# Debian's foreground manager reports status 64 if systemd signals its child
# at the same time. Let the manager stop its own children. The final timeout
# still covers the entire cgroup. Never replace an operator's unit or drop-ins.
configure_new_varnish_shutdown() {
  local dir=/etc/systemd/system/varnish.service.d unit=varnish.service fragment
  [[ $1 == apt && ! -e $dir && ! -L $dir ]] || return 0
  fragment=$(systemctl show "$unit" -p FragmentPath --value) || return 0
  case "$fragment" in
    /lib/systemd/system/varnish.service|/usr/lib/systemd/system/varnish.service) ;;
    *) return 0 ;;
  esac
  [[ $(systemctl show "$unit" -p Type --value) == simple &&
     $(systemctl show "$unit" -p KillMode --value) == control-group &&
     -z $(systemctl show "$unit" -p DropInPaths --value) ]] || return 0
  grep -q '^ExecStart=/usr/sbin/varnishd ' "$fragment" || return 0
  (
    umask 022
    mkdir "$dir"
    printf '[Service]\nKillMode=mixed\n' >"$dir/50-deploycp.conf"
  )
  systemctl daemon-reload
}

ensure_varnish_integration() {
  mkdir -p "$VARNISH_CONFIG_DIR"
  if [[ ! -f "$VARNISH_INCLUDE_VCL" ]]; then
    cat >"$VARNISH_INCLUDE_VCL" <<'EOF'
sub deploycp_recv {
}

sub deploycp_backend_response {
}
EOF
  fi
  if [[ ! -f "$VARNISH_MAIN_VCL" ]]; then
    return
  fi
  if [[ ! -f "${VARNISH_MAIN_VCL}.deploycp.bak" ]]; then
    cp "$VARNISH_MAIN_VCL" "${VARNISH_MAIN_VCL}.deploycp.bak"
  fi
  if ! grep -Fq "$VARNISH_INCLUDE_VCL" "$VARNISH_MAIN_VCL"; then
    awk -v include_line="include \"${VARNISH_INCLUDE_VCL}\";" '
      BEGIN { inserted=0 }
      {
        print
        if (!inserted && $0 ~ /^vcl[[:space:]]+[0-9.]+;/) {
          print include_line
          inserted=1
        }
      }
      END {
        if (!inserted) print include_line
      }
    ' "$VARNISH_MAIN_VCL" >"${VARNISH_MAIN_VCL}.tmp"
    mv "${VARNISH_MAIN_VCL}.tmp" "$VARNISH_MAIN_VCL"
  fi
  if ! grep -Fq "call deploycp_recv;" "$VARNISH_MAIN_VCL"; then
    awk '
      BEGIN { in_recv=0; injected=0 }
      {
        if ($0 ~ /^sub[[:space:]]+vcl_recv[[:space:]]*\{/) {
          print
          in_recv=1
          next
        }
        if (in_recv && $0 ~ /^[[:space:]]*\}/) {
          print "    call deploycp_recv;"
          print
          in_recv=0
          injected=1
          next
        }
        print
      }
      END {
        if (!injected) {
          print ""
          print "sub vcl_recv {"
          print "    call deploycp_recv;"
          print "}"
        }
      }
    ' "$VARNISH_MAIN_VCL" >"${VARNISH_MAIN_VCL}.tmp"
    mv "${VARNISH_MAIN_VCL}.tmp" "$VARNISH_MAIN_VCL"
  fi
  if ! grep -Fq "call deploycp_backend_response;" "$VARNISH_MAIN_VCL"; then
    awk '
      BEGIN { in_backend=0; injected=0 }
      {
        if ($0 ~ /^sub[[:space:]]+vcl_backend_response[[:space:]]*\{/) {
          print
          in_backend=1
          next
        }
        if (in_backend && $0 ~ /^[[:space:]]*\}/) {
          print "    call deploycp_backend_response;"
          print
          in_backend=0
          injected=1
          next
        }
        print
      }
      END {
        if (!injected) {
          print ""
          print "sub vcl_backend_response {"
          print "    call deploycp_backend_response;"
          print "}"
        }
      }
    ' "$VARNISH_MAIN_VCL" >"${VARNISH_MAIN_VCL}.tmp"
    mv "${VARNISH_MAIN_VCL}.tmp" "$VARNISH_MAIN_VCL"
  fi
}

# A missing TLS module must never silently enable plaintext transfers.
# Ubuntu confines proftpd even during its root-run configuration test. Only
# grant reads of the exact DeployCP files used by mod_tls and AuthUserFile.
configure_proftpd_apparmor() (
  set -e
  local base=/etc/apparmor.d profile=/etc/apparmor.d/proftpd
  local override=$base/local/proftpd file rule tmp
  [[ -e $profile || -L $profile ]] || return 0
  [[ ! -L $base && -f $profile && ! -L $profile && ! -L $base/local && ! -L $override ]] || exit 1
  grep -Eq '^[[:space:]]*#?include[[:space:]]+(if[[:space:]]+exists[[:space:]]+)?<local/proftpd>' "$profile" || {
    echo "Review ProFTPD AppArmor profile: missing local/proftpd include" >&2
    exit 1
  }
  mkdir -p "$base/local"
  for file in "$base" "$base/local" "$profile" "$override"; do
    [[ -e $file ]] || continue
    [[ $(stat -c %u "$file") == 0 && -z $(find "$file" -maxdepth 0 -perm /022 -print -quit) ]] || exit 1
  done
  [[ ! -e $override || -f $override ]] || exit 1
  tmp=$(mktemp -d "$base/local/.deploycp.XXXXXXXX")
  trap 'rm -rf -- "$tmp"' EXIT
  if [[ -f $override ]]; then
    cp -p "$override" "$tmp/new"
  else
    install -m 0644 /dev/null "$tmp/new"
  fi
  for file in /etc/deploycp/ftps/server.{crt,key} /var/lib/deploycp/registry/ftp.passwd; do
    rule="$file r,"
    grep -Fxq "$rule" "$tmp/new" || printf '\n%s\n' "$rule" >>"$tmp/new"
  done
  if ! cmp -s "$tmp/new" "$override"; then
    if [[ -f $override ]]; then cp -p "$override" "$tmp/old"; fi
    mv -T "$tmp/new" "$override"
  fi
  # A previous attempt may have stopped between publishing and loading.
  if [[ -r /sys/module/apparmor/parameters/enabled ]] && grep -q '^Y' /sys/module/apparmor/parameters/enabled; then
    if ! apparmor_parser -T -r "$profile"; then
      if [[ -e $tmp/old ]]; then mv -T "$tmp/old" "$override"
      elif [[ ! -e $tmp/new ]]; then unlink "$override"; fi
      echo "Failed to load ProFTPD AppArmor policy" >&2
      exit 1
    fi
  fi
)

# APT may start ProFTPD before the installer reaches TLS configuration.
# Keep a new unit closed across package failures, SIGKILL and reboots.
guard_new_proftpd() (
  local dir=/etc/systemd/system/proftpd.service.d tmp
  if command -v proftpd >/dev/null || systemctl cat proftpd.service &>/dev/null; then return 0; fi
  [[ ! -L $dir ]] || exit 1
  mkdir -p "$dir"
  tmp=$(mktemp "$dir/.deploycp.XXXXXXXX")
  trap 'rm -f -- "$tmp"' EXIT
  printf '%s\n' '[Unit]' 'ConditionPathExists=/etc/proftpd/conf.d/deploycp-tls.conf' >"$tmp"
  chmod 0644 "$tmp"
  local target=$dir/deploycp-ftps.conf
  if [[ -e $target || -L $target ]]; then
    [[ -f $target && ! -L $target ]] && cmp -s "$tmp" "$target" || exit 1
  else
    mv -T "$tmp" "$target"
  fi
  systemctl daemon-reload
)

valid_ftps_pair() {
  local key=$1/server.key cert=$1/server.crt key_pub cert_pub
  [[ -f $key && ! -L $key && $(stat -c %u:%a:%h "$key") =~ ^0:[46]00:1$ &&
     -f $cert && ! -L $cert && $(stat -c %u "$cert") == 0 && -z $(find "$cert" -perm /022 -print -quit) ]] || return 1
  openssl x509 -in "$cert" -checkend 0 -noout >/dev/null || return 1
  key_pub=$(openssl pkey -in "$key" -passin pass: -pubout) || return 1
  cert_pub=$(openssl x509 -in "$cert" -pubkey -noout) || return 1
  [[ -n $key_pub && $key_pub == "$cert_pub" ]]
}

configure_managed_ftps() (
  # A package can auto-start a plaintext daemon. Fail closed on every error.
  trap 'systemctl stop proftpd || true' EXIT
  local dir=/etc/deploycp/ftps target=/etc/proftpd/conf.d/deploycp-tls.conf tmp
  [[ -d /etc/proftpd/conf.d && ! -L /etc/proftpd/conf.d && ! -L $dir ]] || return 1
  if [[ ! -e $dir ]]; then
    # Publish the pair together, even if key generation is interrupted.
    (
      tmp=$(mktemp -d /etc/deploycp/.ftps.XXXXXXXX)
      trap 'rm -rf -- "$tmp"' EXIT
      openssl req -x509 -newkey rsa:3072 -nodes -days 365 -subj '/CN=DeployCP FTPS' \
        -keyout "$tmp/server.key" -out "$tmp/server.crt" 2>/dev/null
      mv -Tn "$tmp" "$dir"
      [[ ! -e $tmp ]]
    )
  fi
  [[ -d $dir && $(stat -c %u:%a "$dir") == 0:700 &&
     ! -L $target && ( ! -e $target || -f $target ) ]] && valid_ftps_pair "$dir" || {
    echo "Review existing DeployCP FTPS credentials or configuration" >&2
    return 1
  }
  if [[ ! -e $target && ! -L $target ]]; then
    (
      tmp=$(mktemp /etc/proftpd/.deploycp-tls.XXXXXXXX)
      trap 'rm -f -- "$tmp"' EXIT
      cat >"$tmp" <<'FTPS'
<IfModule !mod_tls.c>
  LoadModule mod_tls.c
</IfModule>
TLSEngine on
TLSRequired on
TLSProtocol TLSv1.2 TLSv1.3
TLSRSACertificateFile /etc/deploycp/ftps/server.crt
TLSRSACertificateKeyFile /etc/deploycp/ftps/server.key
FTPS
      chmod 0644 "$tmp"
      mv -Tn "$tmp" "$target"
    )
  fi
  configure_proftpd_apparmor
  grep -Fxq 'TLSEngine on' "$target"
  grep -Fxq 'TLSRequired on' "$target"
  /usr/sbin/proftpd -t
  systemctl reload-or-restart proftpd
  trap - EXIT
)
