#!/usr/bin/env bash
# Disposable offline Linux only. Exercise the actual installer with recorded
# package requests, real Nginx and a simulated service manager.
set -euo pipefail
[[ -f /.dockerenv && "${DEPLOYCP_DISPOSABLE_TEST:-}" == 1 && $EUID == 0 && ! -e /opt/deploycp && $(wc -l </proc/net/route) == 1 && ! -e /usr/local/bin/deploycp ]] || exit 2
export DEPLOYCP_PROFILE="${1:?missing profile}" DEPLOYCP_COMPONENTS=redis,postgres
export PATH="/tmp/install-tools:$PATH"
mkdir -p /tmp/install-tools /run/systemd/system /etc/systemd/system /etc/logrotate.d
export DEPLOYCP_VERSION=${DEPLOYCP_VERSION:-v1.2.0}
release=$PWD
cat >/tmp/install-tools/apt-get <<'SH'
#!/usr/bin/env bash
echo "$*" >> /tmp/requests
if [[ $* == "install -y postgresql-client" && -f /tmp/fail-db-client ]]; then
  echo 'Simulated DB client install failure' >&2
  exit 1
fi
if [[ ${DEPLOYCP_REAL_APT:-} == 1 ]]; then exec /usr/bin/apt-get "$@"; fi
SH
cat >/tmp/install-tools/systemctl <<'SH'
#!/usr/bin/env bash
set -eu
echo "$*" >> /tmp/services
if [[ -e /tmp/install-tools/ubuntu ]]; then
  case "$*" in
    'enable --now php8.5-fpm.service')
      mkdir -p /run/php
      exec /usr/sbin/php-fpm8.5 -D ;;
    'is-active --quiet php8.5-fpm.service')
      kill -0 "$(cat /run/php/php8.5-fpm.pid)" && [[ -S /run/php/php8.5-fpm.sock ]] || exit 1
      exit 0 ;;
    'start mariadb')
      install -d -o mysql -g mysql /run/mysqld
      mariadbd --user=mysql --skip-networking </dev/null >/tmp/mariadb.log 2>&1 &
      for i in {1..100}; do if mariadb-admin ping >/dev/null 2>&1; then exit 0; fi; sleep .1; done
      exit 1 ;;
    'reload php8.5-fpm') exec kill -USR2 "$(cat /run/php/php8.5-fpm.pid)" ;;
    'reload nginx') exec nginx -s reload ;;
  esac
fi
panel_active() {
  local role pid
  for role in controller ingress; do
    pid=$(cat "/tmp/$role.pid") || return 1
    kill -0 "$pid" || return 1
    awk '$3 == "Z" {exit 1}' "/proc/$pid/stat" || return 1
  done
}
case "$1" in
  cat) exit 1 ;;
  list-unit-files) echo "$2 enabled" ;;
  is-active)
    if [[ ${!#} == deploycp ]]; then
      panel_active
    fi ;;
  stop)
    if [[ $2 == deploycp ]]; then
      for service in ingress controller; do
        [[ -e /tmp/$service.pid ]] || continue
        pid=$(cat /tmp/$service.pid)
        kill "$pid" || true
        for _ in {1..100}; do
          [[ ! -e /proc/$pid/stat || $(awk '{print $3}' /proc/$pid/stat 2>/dev/null || :) == Z ]] && break
          sleep .05
        done
        unlink "/tmp/$service.pid"
      done
      for file in /run/deploycp/{controller,ingress}/*; do
        if [[ -S $file || -f $file ]]; then unlink "$file"; fi
      done
    fi ;;
  start)
    if [[ $2 == nginx ]]; then nginx; fi
    [[ $2 == deploycp ]] || exit 0
    if [[ -f /tmp/fail ]]; then unlink /tmp/fail; exit 1; fi
    if [[ -f /tmp/interrupt ]]; then unlink /tmp/interrupt; kill -KILL "$PPID"; exit 1; fi
    # Like systemd, keep an already-running pair on a repeated start.
    # Refuse a partially running pair instead of losing its remaining PID.
    if [[ -e /tmp/controller.pid || -e /tmp/ingress.pid ]]; then
      panel_active
      exit 0
    fi
    cd /opt/deploycp
    if [[ ! -e /tmp/controller-started ]]; then
      db=/var/lib/deploycp/db/deploycp.sqlite
      [[ -f $db && ! -s $db && ! -e $db-wal && ! -e $db-shm ]]
      [[ $(stat -c %u:%G:%a "$db") == 0:deploycp-panel:660 ]]
      touch /tmp/controller-started
    fi
    bash scripts/linux/prepare-journals.sh
    mkdir -p /run/deploycp
    for role in controller ingress; do
      cmd=(./bin/deploycp-ingress)
      user=deploycp-web
      env_args=()
      if [[ $role == controller ]]; then
        cmd=(./bin/deploycp panel-controller)
        user=deploycp-panel
        mapfile -t env_args < <(grep -vE '^(MARIADB|POSTGRES)_ADMIN_PASSWORD=' /etc/deploycp/config.env)
      fi
      install -d -o "$user" -g "$user" -m0711 "/run/deploycp/$role"
      (umask 077; exec setpriv --reuid="$user" --regid="$user" --clear-groups --no-new-privs env -i \
        "PATH=$PATH" HOME=/nonexistent RUNTIME_DIRECTORY="/run/deploycp/$role" "${env_args[@]}" \
        "${cmd[@]}") </dev/null >>/tmp/panel.log 2>&1 8>&- 9>&- &
      echo "$!" > "/tmp/$role.pid"
    done
    for _ in {1..100}; do
      if curl -fsS http://127.0.0.1:2024/robots.txt >/dev/null 2>&1; then exit 0; fi
      sleep .1
    done
    exit 1 ;;
esac
SH
chmod 755 /tmp/install-tools/*
if [[ ${DEPLOYCP_REAL_APT:-} == 1 ]]; then
  touch /tmp/install-tools/ubuntu
  mv /usr/bin/systemctl /usr/bin/systemctl.orig
  ln -s /tmp/install-tools/systemctl /usr/bin/systemctl
else
  ln -s /bin/false /tmp/install-tools/apt-cache
fi
cat >/tmp/install-tools/ufw <<'SH'
#!/usr/bin/env bash
echo "$*" >>/tmp/firewall-requests
SH
chmod 755 /tmp/install-tools/ufw
# ProFTPD requires a resolvable local hostname even with Docker networking disabled.
getent hosts "$(hostname)" >/dev/null || printf '127.0.0.1 %s\n' "$(hostname)" >> /etc/hosts
# Equivalent to unpacking the release in private staging with umask 077.
chmod -R go-rwx frontend assets docs scripts/linux
installer=(bash scripts/linux/install.sh)
if [[ ${DEPLOYCP_TEST_REMOTE_INSTALL:-} == 1 ]]; then
  installer=(bash scripts/linux/install-remote.sh --profile "$DEPLOYCP_PROFILE")
fi
if [[ $1 == standard && ${DEPLOYCP_REAL_APT:-} != 1 ]]; then
  # A failed optional client download must not leave a partial installation.
  ln -sf /bin/true /tmp/install-tools/apt-cache
  touch /tmp/fail-db-client
  if "${installer[@]}" >/tmp/failed-install.log 2>&1; then exit 1; fi
  grep -q 'Simulated DB client install failure' /tmp/failed-install.log
  [[ ! -e /var/lib/deploycp && ! -e /etc/deploycp/config.env && ! -e /opt/deploycp ]]
  unlink /tmp/fail-db-client
  echo 'PASS failed database dependency leaves installer ready to retry'
fi
if ! "${installer[@]}" >/tmp/install.log 2>&1; then
 ls -ln /var/lib/deploycp/db 2>/dev/null || :
 tail -15 /tmp/install.log; tail -5 /tmp/panel.log 2>/dev/null || true
 exit 1
fi
cd /opt/deploycp
source scripts/linux/layout.sh
require_managed_install
[[ $(stat -c '%u:%g:%a' /etc/deploycp/release-public.pem) == 0:0:644 ]]
bash "$release/scripts/linux/install-remote.sh" --print-public-key | cmp - /etc/deploycp/release-public.pem
echo 'PASS automatic root-owned release key'
grep -qx 'allow 443/tcp' /tmp/firewall-requests
if grep -qx 'allow 2024/tcp' /tmp/firewall-requests; then exit 1; fi
echo 'PASS loopback panel port excluded from public firewall rules'
[[ $(stat -c %a "$DATA_DIR/backups") == 700 ]]
curl -fsS http://127.0.0.1:2024/setup >/dev/null
for asset in utilities.css jquery.min.js lucide.min.js notyf.min.{js,css} chart.umd.min.js \
             vs/{loader.js,editor/editor.main.js,editor/editor.main.css,base/worker/workerMain.js}; do
  curl -fsS "http://127.0.0.1:2024/assets/vendor/$asset" | cmp - "$release/frontend/assets/vendor/$asset"
done
echo 'PASS local panel and editor assets through installed ingress'
runuser -u deploycp-panel -- test -r "$CORE_DIR/frontend/templates/auth_login.jet.html"
runuser -u deploycp-panel -- test -r "$CORE_DIR/assets/adminer/adminer.php"
db=$DATA_DIR/db/deploycp.sqlite
[[ -s $db && -e /tmp/controller-started ]]
if bin/deploycp bootstrap-host --fresh >/tmp/rebootstrap.log 2>&1; then exit 1; fi
grep -q 'fresh bootstrap requires an absent database' /tmp/rebootstrap.log
echo 'PASS controller database initialization and repeat bootstrap refusal'
[[ ! -e storage && ! -e .env && ! -e /home/deploycp ]]
for service in controller ingress; do
  pid=$(cat /tmp/$service.pid)
  uid=$(awk '/^Uid:/ {print $2}' "/proc/$pid/status")
  [[ $uid != 0 ]]
  grep -Eq '^NoNewPrivs:[[:space:]]+1$' "/proc/$pid/status"
  if [[ $service == controller ]]; then
    [[ $uid == "$(id -u deploycp-panel)" ]]
  else
    [[ $uid == "$(id -u deploycp-web)" ]]
  fi
done
if runuser -u deploycp-web -- test -r "$db"; then exit 1; fi
if runuser -u deploycp-panel -- test -r "$ENV_FILE"; then exit 1; fi
if bin/deploycp serve 2>/tmp/root; then exit 1; fi
grep -q 'refusing to start HTTP as root' /tmp/root
if bash "$release/scripts/linux/install.sh" >/tmp/repeat 2>&1; then exit 1; fi
grep -q 'Existing installation detected' /tmp/repeat
grep -Fxq APP_HOST=127.0.0.1 "$ENV_FILE"
grep -Fxq BACKUP_INCLUDE_DATABASES=true "$ENV_FILE"
if [[ $1 == full ]]; then
  grep -Fxq 'TLSRequired on' /etc/proftpd/conf.d/deploycp-tls.conf
  /usr/sbin/proftpd -t
  /usr/sbin/proftpd -n >/tmp/proftpd-test.log 2>&1 &
  ftpid=$!
  python3 - <<'FTPS'
from ftplib import FTP_TLS, error_perm
from time import sleep
import ssl
for attempt in range(40):
    client=FTP_TLS(context=ssl.create_default_context(cafile='/etc/deploycp/ftps/server.crt'))
    client.context.check_hostname=False
    try:
        client.connect('127.0.0.1',21,timeout=4)
        break
    except ConnectionRefusedError:
        sleep(.1)
else:
    raise RuntimeError('ProFTPD did not start')
try:
    client.sendcmd("USER fixture")
except error_perm as e:
    assert "TLS" in str(e), e
else:
    raise RuntimeError('plaintext authentication was accepted')
client.auth()
assert client.sock.version() in ('TLSv1.2','TLSv1.3')
client.close()
FTPS
  kill "$ftpid"
  wait "$ftpid" || true
  echo 'PASS FTPS handshake and plaintext refusal'
fi
grep -qx "DEPLOYCP_PROFILE=$1" "$ENV_FILE"
grep -qx "ADMINER_RUN_AS=deploycp-dbui" "$ENV_FILE"
grep -qx "PANEL_RUN_AS=deploycp-web" "$ENV_FILE"
grep -qx "SITE_RUN_AS_OWNER=true" "$ENV_FILE"
[[ "$(stat -c %a "$DATA_DIR/db/setup-token")" == 600 && "$(stat -c %a "$ENV_FILE")" == 600 ]]
grep -q 'Setup token' /tmp/install.log
curl -fsS http://127.0.0.1:2024/setup | grep -q 'name="setup_token"'
case "$1" in
 minimal) want="" ;;
 standard) want="mariadb-server" ;;
 full) want="mariadb-server postgresql redis-server proftpd-basic varnish" ;;
 custom) want="postgresql redis-server" ;;
esac
for package in mariadb-server postgresql redis-server proftpd-basic varnish;do
 if [[ " $want " == *" $package "* ]]; then
   grep -Eq "(^| )$package( |$)" /tmp/requests
 elif grep -Eq "(^| )$package( |$)" /tmp/requests; then
   echo "Unexpected package $package"; exit 1
 fi
done
if [[ "$1" == minimal ]]; then
 if grep -Eq '^start (mariadb|mysql|postgresql|redis|proftpd|varnish)' /tmp/services; then exit 1; fi
fi
if [[ $1 == standard || $1 == full ]]; then
  version=$(php -r 'echo PHP_MAJOR_VERSION, ".", PHP_MINOR_VERSION;')
  [[ "$("$DATA_DIR/runtimes/php/$version/bin/php" -r 'echo PHP_VERSION;')" == "$(php -r 'echo PHP_VERSION;')" ]]
  grep -qw php-fpm /tmp/requests
  grep -qx "is-active --quiet php$version-fpm.service" /tmp/services
  echo "PASS distribution PHP $version CLI and FPM registration"
elif grep -qw php-fpm /tmp/requests; then
  echo 'Unexpected PHP-FPM installation'; exit 1
fi
echo "PASS fresh install $1"
logrotate -d /etc/logrotate.d/deploycp >/tmp/rotation 2>&1
url=http://127.0.0.1:2024
sql() { sqlite3 -cmd '.timeout 10000' "$db" "$1"; }
source "$release/tests/testdata/panel-auth.sh"
auth
systemctl stop deploycp
systemctl start deploycp
page /profile
echo 'PASS authenticated session survives controller and ingress restart'

if [[ $0 == tests/install-linux.sh ]]; then
  # Authenticated requests to the actual panel through its ingress. The
  # installer records optional package requests, so this measures panel only.
  grep -Eq '^DATA_SECRET=[0-9a-f]{64}$' "$ENV_FILE"
  [[ "$(awk -F= '/^(SESSION_SECRET|DATA_SECRET)=/{print $2}' "$ENV_FILE" | sort -u | wc -l)" == 2 ]]
  for i in {1..40}; do
    curl -fsS --max-time 8 -b /tmp/jar -o /dev/null -w '%{http_code} %{time_total}\n' "$url/profile"
  done > /tmp/profile-times
  [[ $(grep -c '^200 ' /tmp/profile-times) == 40 ]]
  sort -n -k2 /tmp/profile-times | awk 'NR==38{printf "profile p95 %.1f ms, ", $2*1000}'
  printf 'memory limit %s bytes, ' "$(cat /sys/fs/cgroup/memory.max 2>/dev/null || echo unknown)"
  awk '/^VmRSS:/{rss+=$2} END{printf "controller and ingress RSS %.1f MiB\n",rss/1024}' /proc/"$(cat /tmp/controller.pid)"/status /proc/"$(cat /tmp/ingress.pid)"/status
  if [[ $1 == standard ]]; then
    systemctl stop deploycp
    sed -i "s/^SESSION_SECRET=.*/SESSION_SECRET=$(openssl rand -hex 32)/" "$ENV_FILE"
    systemctl start deploycp
    [[ $(curl -sS -b /tmp/jar -o /dev/null -w '%{http_code}' "$url/profile") == 302 ]]
    auth
    echo 'PASS session secret rotation invalidates previous login'
  fi
fi
