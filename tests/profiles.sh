#!/usr/bin/env bash
# Offline checks only. Never invoke the package manager or service controller.
set -euo pipefail
source scripts/linux/profiles.sh
(
  dpkg-query() { echo "$dependency"; }
  for version in 8.2 8.3 8.4 8.5 8.10 9.0; do
    dependency="php$version-fpm (>= 1)"
    [[ $(apt_php_version) == "$version" ]]
  done
  for dependency in '' 'php-cli' 'php8.5-fpm-other' 'php8.5-fpm/../x' 'unknown-php8.5-fpm'; do
    if apt_php_version 2>/dev/null; then exit 1; fi
  done
)
echo 'PASS distribution PHP detection and invalid dependency refusal'
profile_select minimal
[[ ${#components[@]} -eq 0 ]]
profile_select standard
[[ "${components[*]}" == "php mariadb" ]]
profile_select full
[[ "${components[*]}" == "php mariadb postgres redis ftp varnish" ]]
profile_select full '' fresh
[[ "${components[*]}" == "php mariadb postgres redis ftp varnish docker" ]] || exit 1
profile_select custom redis,docker fresh
[[ "${components[*]}" == "redis docker" ]] || exit 1
if profile_select custom redis,docker 2>/dev/null; then exit 1; fi
for profile in standard minimal; do
  profile_select "$profile" '' fresh
  if profile_has docker; then exit 1; fi
done
profile_select custom redis,php
[[ "${components[*]}" == "redis php" ]]
if profile_select custom 'unknown' 2>/dev/null; then exit 1; fi
if profile_select unsupported 2>/dev/null; then exit 1; fi
for manager in apt dnf yum pacman zypper; do
  for component in php mariadb postgres redis ftp varnish; do
    [[ -n "$(profile_package "$manager" "$component")" ]]
  done
done
profile_select full
units=$'nginx.service enabled\nphp8.2-fpm.service disabled\nmysql.service enabled\npostgresql-15.service disabled\nredis.service disabled'
profile_missing
[[ "${missing[*]}" == "ftp varnish" ]]
units=$'nginx.service enabled\nphp82-php-fpm.service disabled\nmysql.service enabled\npostgresql-15.service disabled\nredis.service disabled'
profile_missing
[[ "${missing[*]}" == "ftp varnish" ]]
(
  profile_select redis
  systemctl() { return 1; }
  units='redis.service enabled'
  [[ $(profile_review) == "BLOCK redis "* ]]
  units='redis.service disabled'
  [[ $(profile_review) == "redis is disabled."* ]]
)
echo 'PASS profile selection, manager mapping and installed service aliases'

# Both installation paths must produce the same VCL without duplicating
# hooks on a retry or replacing the original backup.
scratch="$(mktemp -d)"
trap 'rm -rf -- "$scratch"' EXIT
VARNISH_CONFIG_DIR="$scratch/deploycp.d"
VARNISH_MAIN_VCL="$scratch/default.vcl"
VARNISH_INCLUDE_VCL="$VARNISH_CONFIG_DIR/deploycp.vcl"
cat >"$VARNISH_MAIN_VCL" <<'VCL'
vcl 4.1;
backend default { .host = "127.0.0.1"; }
sub vcl_recv {
    set req.http.X-Fixture = "keep";
}
VCL
cp "$VARNISH_MAIN_VCL" "$scratch/original"
ensure_varnish_integration
cp "$VARNISH_MAIN_VCL" "$scratch/first"
ensure_varnish_integration
cmp "$scratch/first" "$VARNISH_MAIN_VCL"
cmp "$scratch/original" "$VARNISH_MAIN_VCL.deploycp.bak"
grep -Fq 'set req.http.X-Fixture = "keep";' "$VARNISH_MAIN_VCL"
grep -Fq "$VARNISH_INCLUDE_VCL" "$VARNISH_MAIN_VCL"
grep -Fq 'call deploycp_recv;' "$VARNISH_MAIN_VCL"
grep -Fq 'call deploycp_backend_response;' "$VARNISH_MAIN_VCL"
echo 'PASS Varnish include, backup and repeat integration'

# Use the read-only entry point, with no dependency on the developer's host.
(
  systemctl() {
    case "$2:$4" in
      ssh.socket:ActiveState) printf '%s\n' "$active" ;;
      ssh.socket:Listen) printf '%s\n' "$listen" ;;
      ssh.service:MainPID) printf '%s\n' "$master" ;;
    esac
  }
  sshd() { printf '%s\n' "$fixture_config"; }
  ss() { printf '%s\n' 'LISTEN 0 100 [::]:2222 *:* users:(("sshd",pid=912,fd=3))' \
                      'LISTEN 0 100 127.0.0.1:8888 *:* users:(("sshd",pid=1912,fd=4))'; }
  observed() ( source scripts/linux/ssh-protection.sh ports )
  fixture_config='port 22'
  active=active master=912 listen='[::]:7722 (Stream) 0.0.0.0:7722 (Stream) [::]:2200 (Stream)'
  [[ $(observed) == 2200,7722 ]] || exit 1
  for listen in '' '0 (Stream)' '65536 (Stream)' '*:22,80 (Stream)' '22 (Datagram)'; do
    if observed >/dev/null 2>&1; then exit 1; fi
  done
  active=inactive
  [[ $(observed) == 2222 ]] || exit 1
  master=0
  [[ $(observed) == 22 ]] || exit 1
  fixture_config=$'port 7722\nport 9922'
  [[ $(observed) == 7722,9922 ]] || exit 1
  fixture_config=''
  if observed >/dev/null 2>&1; then exit 1; fi
)
echo 'PASS SSH socket, master PID, multiple ports, effective config and unsafe listener refusal'
