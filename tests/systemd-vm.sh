#!/usr/bin/env bash
# Destructive, offline Debian 12 VM test. Never run on an installed server.
set -Eeuo pipefail
mode="${1:?provide test case}"
[[ $EUID == 0 && $(cat /proc/1/comm) == systemd && $(ls /sys/class/net) == lo ]]
[[ $(systemd-detect-virt --vm) != none && -b /dev/vdb && -f /lab/now/deploycp ]]
grep -qw "labmode=$mode" /proc/cmdline
[[ -e /lab/.disposable-deploycp-test ]]
cd /lab
# Match the release archive when the lab tarball includes Go sources.
if [[ -f now/scripts/linux/embed.go ]]; then unlink now/scripts/linux/embed.go; fi
# Minimal guest images may lack syslog. Give the sshd jail a fixture log.
if [[ ! -e /var/log/auth.log ]] && systemctl cat fail2ban >/dev/null 2>&1; then
  if [[ -f /lab/systemd.deb ]]; then dpkg -i /lab/systemd.deb; fi
  touch /var/log/auth.log
  systemctl restart fail2ban
fi
export TERM=dumb SYSTEMD_COLORS=0 DEBIAN_FRONTEND=noninteractive
umask 022
core=/opt/deploycp
db=/var/lib/deploycp/db/deploycp.sqlite
url=http://127.0.0.1:2024
trap 'echo "Failed at line $LINENO"; systemctl --failed --no-pager; tail -10 /tmp/dcp-log 2>/dev/null | grep -viE "password|token|secret" || :' ERR
sql() { sqlite3 -cmd '.timeout 10000' "$db" "$1"; }
source /lab/panel-auth.sh
check_services() {
  local profile=$1 needed='nginx ssh cron fail2ban deploycp' service
  if [[ $profile != minimal ]]; then needed+=' mariadb php8.2-fpm'; fi
  if [[ $profile == full ]]; then needed+=' postgresql@15-main redis-server proftpd varnish'; fi
  for service in $needed; do
    systemctl is-active --quiet "$service" || { echo "Inactive $service"; if [[ $service == fail2ban ]]; then tail -12 /var/log/fail2ban.log; fi; journalctl -u "$service" -n 4; return 1; }
  done
  if [[ $profile == minimal ]]; then
    for service in mariadb php8.2-fpm postgresql redis-server proftpd varnish; do
      if systemctl cat "$service" >/dev/null 2>&1; then echo "Unexpected $service"; return 1; fi
    done
  fi
  echo "PASS $profile services"
  sleep 3
  awk '/MemTotal:/{total=$2} /MemAvailable:/{print "MemTotal - MemAvailable KiB", total-$2}' /proc/meminfo
  grep VmRSS /proc/"$(systemctl show deploycp -p MainPID --value)"/status
}
expand() {
  local target=$1 expected=$2 state=missing
  page "/settings?tab=services&profile=$target"
  [[ $(field components) == "$expected" ]]
  submit /settings/services/expand '/settings?tab=services#installation' -d "profile=$target" --data-urlencode "components=$expected"
  for i in {1..300}; do
    state=$(sql "SELECT value FROM settings WHERE key='profile_operation'")
    [[ $state != running ]] && break
    sleep 1
  done
  [[ $state == complete && $(sql "SELECT value FROM settings WHERE key='installed_profile'") == "$target" ]] || {
    echo "Expansion status $state"; tail -14 /var/log/deploycp/{controller,system}/profile-install.log 2>/dev/null || :; journalctl -u varnish -n 14; return 1;
  }
  page /profile
  check_services "$target"
}

check_listener() {
  local worker parent listener uid f
  listener=$(sed -n 's/^PANEL_RUN_AS=//p' "/etc/deploycp/config.env")
  [[ $listener =~ ^deploycp-web(-[0-9a-f]{8})?$ ]]
  parent=$(systemctl show deploycp -p MainPID --value)
  uid=$(id -u "$listener")
    worker=$(systemctl show deploycp-ingress -p MainPID --value)
    [[ $worker -gt 1 && $(stat -c %u "/proc/$worker") == "$uid" ]]
    [[ $(stat -c %u "/proc/$parent") == "$(id -u deploycp-panel)" ]]
    grep -Eq '^NoNewPrivs:[[:space:]]+1$' "/proc/$parent/status"
    grep -Eq '^CapEff:[[:space:]]+0+$' "/proc/$parent/status"
    [[ $(stat -c %a /run/deploycp/host.sock) == 600 ]]
    for f in "/etc/deploycp/config.env" "$core/bin/deploycp" "$core/scripts" /etc/systemd/system /etc/nginx; do
      if runuser -u deploycp-panel -- test -w "$f"; then return 1; fi
    done
    if runuser -u "$listener" -- test -w /run/deploycp/host.sock; then return 1; fi
    if tr '\0' '\n' <"/proc/$worker/environ" | grep -qE '^(SESSION_SECRET|DATA_SECRET|SQLITE_PATH|MARIADB_ADMIN_PASSWORD|POSTGRES_ADMIN_PASSWORD)='; then return 1; fi
    echo 'PASS unprivileged controller, ingress and restricted host socket'
  [[ $uid -gt 0 && $worker =~ ^[0-9]+$ ]]
  [[ $(readlink "/proc/$worker/exe") == "$core/bin/deploycp-ingress" ]]
  [[ $(ss -4 -H -lntp 'sport = :2024') == *"pid=$worker,"* ]]
  [[ -z $(ss -6 -H -lnt 'sport = :2024') ]]
  grep -Eq '^NoNewPrivs:[[:space:]]+1$' "/proc/$worker/status"
  grep -Eq '^CapEff:[[:space:]]+0+$' "/proc/$worker/status"
  for f in "/etc/deploycp/config.env" "$db" "$core/bin/deploycp" "/var/lib/deploycp/db"; do
    if runuser -u "$listener" -- test -w "$f"; then return 1; fi
  done
  for f in "/etc/deploycp/config.env" "$db"; do
    if runuser -u "$listener" -- test -r "$f"; then return 1; fi
  done
  for f in "$db" "$db-wal" "$db-shm" "$db.operations.lock"; do
    [[ $(stat -c %u:%G:%a "$f") == 0:deploycp-panel:660 ]]
  done
  sql "BEGIN IMMEDIATE; ROLLBACK;"
  echo 'PASS unprivileged HTTP listener, groups, capabilities and private data'
}
listener_recovery() {
  local rc
  curl -fsS "$url/assets/css/app.css" | cmp - "$core/frontend/assets/css/app.css"
  [[ $(curl -sS -o /dev/null -w '%{http_code}' "$url/profile") == 302 ]]
  [[ $(curl -sS -o /dev/null -w '%{http_code}' -H 'Accept: application/json' -b /tmp/jar -d '_csrf=invalid' "$url/logout") == 403 ]]
  page /profile
  systemctl stop deploycp
  cp -p "/etc/deploycp/config.env" /root/saved.env
  sed -i 's/^PANEL_RUN_AS=.*/PANEL_RUN_AS=root/' "/etc/deploycp/config.env"
  rc=0
  (cd "$core"; timeout 8 bin/deploycp serve) >/tmp/rejected 2>&1 || rc=$?
  [[ $rc == 1 && -z $(ss -H -lnt 'sport = :2024') ]]
  grep -q 'refusing to start HTTP as root' /tmp/rejected
  cp -p /root/saved.env "/etc/deploycp/config.env"
  systemctl start deploycp
  for i in {1..50}; do curl -fs "$url/robots.txt" >/dev/null && break; sleep .2; done
  check_listener
  page /profile
  echo 'PASS static assets, login protection, CSRF, unsafe identity refusal and session recovery'
}
check_ownership() {
  check_listener
  local f user
  [[ -f $core/.deploycp-v2 ]]
  for f in /etc/deploycp/config.env /var/lib/deploycp{,/db,/generated} /var/log/deploycp "$core" "$core"/{bin,bin/deploycp,scripts,scripts/linux,scripts/linux/backup.sh,frontend}; do
    [[ $(stat -c %u "$f") == 0 ]]
    for user in deploycp deploycp-dbui; do
      if runuser -u "$user" -- test -w "$f"; then echo "Writable as $user: $f"; return 1; fi
    done
  done
  [[ $(stat -c %a "/etc/deploycp/config.env") == 600 && $(stat -c %a /var/lib/deploycp/backups) == 700 ]]
  if runuser -u deploycp-dbui -- test -r "$db"; then return 1; fi
  logrotate --debug /etc/logrotate.d/deploycp >/tmp/dcp-log 2>&1
  echo 'PASS privileged files, panel secrets and rotation config'
}
check_split_actions() {
  local oldpid newpid p
  page /profile
  [[ $(curl -sS -w '%{http_code}' -o /tmp/denied -b /tmp/jar --data-urlencode "_csrf=$(field _csrf)" "$url/websites") == 501 ]]
  [[ $(sql 'SELECT count(*) FROM platforms') == 0 ]]
  page /profile
  oldpid=$(systemctl show redis-server -p MainPID --value)
  submit /services/redis-server/actions/restart '/settings?tab=services'
  newpid=$(systemctl show redis-server -p MainPID --value)
  [[ $oldpid -gt 1 && $newpid -gt 1 && $oldpid != "$newpid" ]]
  page /services/redis-server/logs
  echo 'PASS dashboard service restart, journal and rejected unsupported write'
  # A synthetic existing application. Only a root-owned, unmodified unit
  # running as a non-root site account is eligible for service control.
  local home=/home/deploycp-sites/check
  useradd -M -d "$home" -s /usr/sbin/nologin appcheck
  install -d -m 0750 -o appcheck -g appcheck "$home"
  cat >/etc/systemd/system/deploycp-app-check.service <<'UNIT'
[Service]
User=appcheck
ExecStart=/usr/bin/sleep 900
UNIT
  sed '/^User=/d' /etc/systemd/system/deploycp-app-check.service >/etc/systemd/system/deploycp-app-unsafe.service
  systemctl daemon-reload
  runuser -u deploycp-panel -- python3 - <<'PY'
import json, socket, struct
def request(obj):
    with socket.socket(socket.AF_UNIX) as s:
        s.settimeout(12)
        s.connect('/run/deploycp/host.sock')
        message=json.dumps(obj).encode()
        s.sendall(struct.pack('!H',len(message))+message)
        return s.makefile().read()
assert not request({'Operation':'start','Unit':'not-catalogued'})
assert json.loads(request({'Operation':'expand','Profile':'standard','Components':'php'}))['Failed']
assert json.loads(request({'Operation':'start','Unit':'deploycp-app-unsafe'}))['Failed']
assert not json.loads(request({'Operation':'start','Unit':'deploycp-app-check'}))['Failed']
assert not json.loads(request({'Operation':'adminer'}))['Failed']
PY
  systemctl is-active --quiet deploycp-app-check
  if systemctl is-active --quiet deploycp-app-unsafe; then return 1; fi
  echo 'PASS existing site unit control and root unit refusal'
  for i in {1..30}; do curl -sS -o /dev/null http://127.0.0.1:8081/ 2>/dev/null && break; sleep .2; done
  p=$(systemctl show deploycp-dbui -p MainPID --value)
  [[ $p -gt 1 && $(stat -c %u "/proc/$p") == "$(id -u deploycp-dbui)" ]]
  [[ $(ss -H -lntp 'sport = :8081') == *"127.0.0.1:8081"*"pid=$p,"* ]]
  if tr '\0' '\n' <"/proc/$p/environ" | grep -qE '^(SESSION_SECRET|DATA_SECRET)='; then return 1; fi
  grep -Eq '^CapEff:[[:space:]]+0+$' "/proc/$p/status"
  echo 'PASS service allowlist, lock requirement and dedicated database helper'
  for p in mariadbd postgres redis-server varnishd php-fpm8.2; do
    local files=() pid
    for pid in $(pgrep -x "$p"); do files+=("/proc/$pid/smaps_rollup"); done
    if ((${#files[@]})); then awk -v name="$p" '/^Pss:/{sum+=$2}END{print "workload-kib",name,sum}' "${files[@]}"; fi
  done
}

measure_idle() {
  local pid first last i start end samples=13 cg before after
  : >/tmp/rss-samples
  if [[ $mode == extended-full ]]; then samples=36; fi
  if [[ $mode == sweep-full ]]; then
    samples=66
    sql "INSERT INTO fiber_sessions(k,v,e) VALUES('expired-lab',X'00',1)"
  fi
  pid=$(systemctl show deploycp -p MainPID --value)
  sleep 5
  cg=/sys/fs/cgroup$(systemctl show deploycp -p ControlGroup --value)
  local groups=("$cg")
  {
    groups+=("/sys/fs/cgroup$(systemctl show deploycp-ingress -p ControlGroup --value)")
    if systemctl is-active --quiet deploycp-dbui; then groups+=("/sys/fs/cgroup$(systemctl show deploycp-dbui -p ControlGroup --value)"); fi
    # Include all resident helper processes. These units are short-lived.
    [[ -z $(systemctl list-units --no-legend --state=running 'deploycp-host@*.service') ]]
  }
  before=$(awk '$1=="usage_usec"{n+=$2} END{print n}' "${groups[@]/%//cpu.stat}")
  start=$(date +%s)
  first=$(awk '{print $14+$15}' "/proc/$pid/stat")
  for ((i=0; i<samples; i++)); do
    sleep 5
    awk '{print "process-ticks",$14,$15}' "/proc/$pid/stat"
    awk '/MemTotal:/{total=$2} /MemAvailable:/{print "sample",total-$2}' /proc/meminfo
    awk '/VmRSS:/{print "rss",$2}' "/proc/$pid/status"
    awk '/^Rss:/{r+=$2} /^Pss:/{p+=$2} END{print "group-kib",r,p}' $(sed 's|.*|/proc/&/smaps_rollup|' "${groups[@]/%//cgroup.procs}") | tee -a /tmp/rss-samples
    awk '$1=="usage_usec"{n+=$2} END{print "group-us",n}' "${groups[@]/%//cpu.stat}"
  done
  last=$(awk '{print $14+$15}' "/proc/$pid/stat")
  end=$(date +%s)
  after=$(awk '$1=="usage_usec"{n+=$2} END{print n}' "${groups[@]/%//cpu.stat}")
  if [[ $mode == separate-* ]]; then
    [[ -z $(systemctl list-units --no-legend --state=running 'deploycp-host@*.service') ]]
    [[ $(systemctl show deploycp -p MainPID --value) == "$pid" ]]
    page /profile
  fi
  echo "service-usec=$((after-before))"
  echo "elapsed=$((end-start))"
  echo "ticks=$((last-first)) hz=$(getconf CLK_TCK)"
  awk -v profile="$profile" -v usec="$((after-before))" -v seconds="$((end-start))" '
    {total+=$2; if ($2>peak) peak=$2}
    END {printf "idle %s RSS mean=%.2f MB peak=%.2f MB CPU=%.3f%%\n",profile,total/NR*.001024,peak*.001024,usec/seconds/10000}' /tmp/rss-samples
  if [[ $mode == sweep-full ]]; then
    [[ $(sql "SELECT count(*) FROM fiber_sessions WHERE k='expired-lab'") == 0 ]]
    page /profile
    echo 'PASS expired row cleanup and retained active login'
  fi
  check_services "$profile"
}
signed_update() (
  # Package and sign with an ephemeral test key. Keep the entire check offline.
  local arch=arm64
  if [[ $(uname -m) == x86_64 ]]; then arch=amd64; fi
  local name="deploycp-$DEPLOYCP_VERSION-linux-$arch"
  mkdir -p /tmp/packages/bin "/tmp/packages/$name/scripts/linux"
  cp -R now/{.env.example,readme.md,sbom.cdx.json,assets,frontend,docs,deploycp,deploycp-ingress} "/tmp/packages/$name/"
  cp now/scripts/linux/{*.sh,recovery-public.pem,deploycp-channel.json} "/tmp/packages/$name/scripts/linux/"
  cd /tmp/packages
  tar czf "$name.tar.gz" "$name"
  sha256sum "$name.tar.gz" >"$name.tar.gz.sha256"
  umask 077
  openssl dgst -sha256 -sign /root/fixture-key -out "$name.tar.gz.sha256.sig" "$name.tar.gz.sha256"
  cat >bin/curl <<'MOCK'
#!/bin/bash
set -eu
if [[ "$*" == *https://github.com/* ]]; then
  for arg in "$@"; do
    if [[ $arg == https://github.com/* ]]; then src="/tmp/packages/${arg##*/}"; fi
  done
  while [[ $1 != -o ]]; do shift; done
  cp "$src" "$2"
else
  exec /usr/bin/curl "$@"
fi
MOCK
  chmod +x bin/curl
  export PATH="/tmp/packages/bin:$PATH" DEPLOYCP_RELEASE_PUBLIC_KEY=/tmp/public.pem
  umask 022
  if [[ $mode == separate-signed ]]; then
    # The transient job has its own /tmp. Only this disposable guest sees
    # the synthetic download client, package and signing key.
    local state=/var/lib/deploycp/updater target=/var/lib/fixture-downloads
    install -d -m700 "$target" /etc/deploycp
    cp "$name.tar.gz" "$name.tar.gz.sha256" "$name/scripts/linux/deploycp-channel.json" "$target/"
    mv /usr/bin/curl /usr/bin/fixture-curl
    sed 's|/tmp/packages/|/var/lib/fixture-downloads/|g; s|/usr/bin/curl|/usr/bin/fixture-curl|' bin/curl >/usr/bin/curl
    chmod 755 /usr/bin/curl
    dashboard_update() {
      local code
      sql "INSERT INTO settings(key,value) VALUES('deploycp_update_latest_version','$1') ON CONFLICT(key) DO UPDATE SET value=excluded.value"
      page /profile
      code=$(curl -sS -o /tmp/result -b /tmp/jar -H 'Accept: application/json' -w '%{http_code}' --data-urlencode "_csrf=$(field _csrf)" "$url/updates/install")
      [[ $code == "$2" ]] || { echo "Unexpected update status $code"; head -c250 /tmp/result; return 1; }
    }
    wait_update() {
      for _ in {1..180}; do
        if grep -qs "^STATE=$1$" "$state/self-update.status" && ! systemctl is-active --quiet deploycp-self-update; then return 0; fi
        sleep 1
      done
      grep '^STATE=' "$state/self-update.status"
      return 1
    }
    # Simulate lost trust on a fresh install before switching this lab to its disposable signer.
    if [[ -e /etc/deploycp/release-public.pem ]]; then
      bash "$core/scripts/linux/install-remote.sh" --print-public-key | cmp - /etc/deploycp/release-public.pem
      mv /etc/deploycp/release-public.pem /root/original-release-public.pem
    fi
    dashboard_update v9.9.9 400
    [[ ! -e $state/self-update.status ]]
    install -m644 /tmp/public.pem /etc/deploycp/release-public.pem
    dashboard_update v1.1.9 400
    dashboard_update v9.9.9 200
    wait_update failed
    grep -q '^APP_VERSION=v1.2.0$' "/etc/deploycp/config.env"
    echo "PASS no key, downgrade and unsigned release rejected"
    printf invalid >"$target/$name.tar.gz.sha256.sig"
    dashboard_update v9.9.9 200
    sleep 1
    wait_update failed
    grep -q '^APP_VERSION=v1.2.0$' "/etc/deploycp/config.env"
    echo "PASS invalid release signature rejected"
    cp "$name.tar.gz.sha256.sig" "$target/"
    dashboard_update v9.9.9 200
    wait_update success
    grep -q '^APP_VERSION=v9.9.9$' "/etc/deploycp/config.env"
    runuser -u deploycp-panel -- test ! -w "$state/self-update.log"
    runuser -u deploycp-panel -- test ! -w "$state"
    runuser -u deploycp-panel -- test -x "$core/frontend"
    runuser -u deploycp-panel -- test -r "$state/self-update.log"
    page /updates/status
    grep -q '"state":"success"' /tmp/page
    page /profile
    check_listener
    [[ $(sql 'pragma quick_check') == ok ]]
    echo "PASS signed offline dashboard update, private status, original session and controller identity"
    exit 0
  fi
  mv "$name.tar.gz.sha256.sig" hold
  if bash /lab/now/scripts/linux/install-remote.sh --update; then exit 1; fi
  cmp /lab/now/deploycp "$core/bin/deploycp"
  mv hold "$name.tar.gz.sha256.sig"
  bash /lab/now/scripts/linux/install-remote.sh --update
)
wordpress() {
  # Run distribution WordPress core without installing a second web server.
  mkdir /tmp/wp
  if [[ -d /lab/wordpress ]]; then
    dpkg-deb -x /lab/wordpress/wordpress_*deb /tmp/wp
  else
    dpkg-deb -x /repo/wordpress_*deb /tmp/wp
  fi
  mv /tmp/wp/usr/share/wordpress /var/www/specimen/wp
  chmod -R a+rX /var/www/specimen/wp
  mariadb <<'SQL'
CREATE DATABASE wpfixture;
CREATE USER 'wptest'@'localhost' IDENTIFIED BY 'Lab-only-5533';
GRANT ALL ON wpfixture.* TO 'wptest'@'localhost';
SQL
  cat >/var/www/specimen/wp/wp-config.php <<'PHP'
<?php
define('DB_NAME', 'wpfixture');
define('DB_USER', 'wptest');
define('DB_PASSWORD', 'Lab-only-5533');
define('DB_HOST', 'localhost');
define('WP_HTTP_BLOCK_EXTERNAL', true);
define('DISABLE_WP_CRON', true);
define('WP_CONTENT_DIR', __DIR__.'/wp-content');
$table_prefix='wp_';
require __DIR__.'/wp-settings.php';
PHP
  cat >/tmp/wp-init.php <<'PHP'
<?php
define('WP_INSTALLING', true);
$_SERVER['HTTP_HOST']='localhost:19443';
$_SERVER['REQUEST_URI']='/wp/';
$_SERVER['HTTPS']='on';
$_SERVER['SERVER_PROTOCOL']='HTTP/1.1';
require '/var/www/specimen/wp/wp-load.php';
require ABSPATH.'wp-admin/includes/upgrade.php';
wp_install('WP-test','labblog','lab@example.invalid',false,'','Lab-Only-Wordpress-123!');
update_option('lab_value','wp-sentinel');
PHP
  php /tmp/wp-init.php >/tmp/dcp-log 2>&1
  cat >/var/www/specimen/wpcheck.php <<'PHP'
<?php
require __DIR__.'/wp/wp-load.php';
echo get_option('lab_value');
PHP
}
prepare_sites() {
  apt-get install -y --no-install-recommends nodejs >/tmp/dcp-log 2>&1
  mkdir -p /var/www/specimen
  chmod 755 /var/www/specimen
  echo 'static-fixture' >/var/www/specimen/index.html
  echo '<?php echo "php-fixture";' >/var/www/specimen/test.php
  echo 'require("http").createServer((r,s)=>s.end("node-fixture")).listen(19002,"127.0.0.1")' >/var/www/specimen/server.js
  chmod 644 /var/www/specimen/*
  install -m755 /lab/http-fixture /usr/local/bin/test-go
  useradd -r -s /usr/sbin/nologin labruntime
  systemd-run -q -p CPUQuota=50% -p MemoryMax=64M --unit=sample-go --uid=labruntime /usr/local/bin/test-go
  systemd-run -q --unit=sample-python --uid=labruntime /usr/bin/python3 -m http.server 19001 --bind 127.0.0.1 --directory /var/www/specimen
  systemd-run -q --unit=sample-node --uid=labruntime /usr/bin/node /var/www/specimen/server.js
  openssl req -x509 -nodes -newkey rsa:2048 -days 1 -subj /CN=localhost -addext subjectAltName=DNS:localhost \
    -keyout /etc/ssl/private/specimen.key -out /etc/ssl/specimen.crt 2>/dev/null
  cat > /etc/nginx/conf.d/specimen.conf <<'NGINX'
server {
    listen 127.0.0.1:19443 ssl;
    server_name localhost;
    root /var/www/specimen;
    ssl_certificate /etc/ssl/specimen.crt;
    ssl_certificate_key /etc/ssl/private/specimen.key;
    location /node { proxy_pass http://127.0.0.1:19002; }
    location /python { proxy_pass http://127.0.0.1:19001/; }
    location /go { proxy_pass http://127.0.0.1:19003; }
    location ~ \.php$ {
        include fastcgi.conf;
        fastcgi_pass unix:/run/php/php8.2-fpm.sock;
    }
}
NGINX
  nginx -t
  systemctl reload nginx
  echo '* * * * * root date +\%s >> /run/deploycp-cron-test' >/etc/cron.d/specimen
  chmod 644 /etc/cron.d/specimen
  mariadb -e 'CREATE DATABASE specimen; CREATE TABLE specimen.content (n int); INSERT INTO specimen.content VALUES (42)'
  runuser -u postgres -- psql -X -v ON_ERROR_STOP=1 -qc 'CREATE TABLE specimen (n int); INSERT INTO specimen VALUES (93)'
  redis-cli set fixture preserved
  useradd -ms /bin/bash labuser
  echo 'labuser:Lab-Only-89344' | chpasswd
  install -d -m700 -o labuser -g labuser /home/labuser/.ssh
  ssh-keygen -q -t ed25519 -N '' -f /tmp/testkey
  install -m600 -o labuser -g labuser /tmp/testkey.pub /home/labuser/.ssh/authorized_keys
  install -m644 /var/www/specimen/index.html /home/labuser/data
  { printf '127.0.0.1 '; cat /etc/ssh/ssh_host_ed25519_key.pub; } >/tmp/hosts
  sql "INSERT INTO platforms(name,type,app_runtime,root_path,port,enabled) VALUES('disabled','proxy','go','/srv/disabled/htdocs',3210,0);"
  local fixture_id
  fixture_id=$(sql "SELECT id FROM platforms WHERE name='disabled'")
  sql "INSERT INTO app_env_vars(go_app_id,key,value) VALUES($fixture_id,'CLIENT','$(/lab/db-fixture "$fixture_id")');"
  if [[ $mode == separate-load ]]; then
    sql "INSERT INTO users(username,password_hash,name,email,role,is_admin,is_active)
         SELECT 'fixtureuser',password_hash,'Fixture','user@lab.invalid','user',0,1 FROM users WHERE username='labadmin'"
  fi
  sql "SELECT username,password_hash FROM users ORDER BY id" >/tmp/original-user
  grep '^SESSION_SECRET=' "/etc/deploycp/config.env" >/tmp/secret
  sha256sum /var/www/specimen/* /etc/nginx/conf.d/specimen.conf /etc/ssl/specimen.crt /etc/cron.d/specimen /home/labuser/.ssh/authorized_keys >/tmp/site-hashes
  if [[ $mode == readiness-load ]]; then load_database; else wordpress; fi
  sleep 1
}
site_get() {
  curl -4fsS --max-time 5 --cacert /etc/ssl/specimen.crt "https://localhost:19443/$1"
}
ftps_get() {
  # The local certificate uses a synthetic CN. Pin its public key on loopback.
  openssl x509 -in /etc/deploycp/ftps/server.crt -noout -pubkey >/tmp/ftps.pub
  curl -kfsS --max-time 10 --ssl-reqd --pinnedpubkey /tmp/ftps.pub --user "$1" "ftp://127.0.0.1/$2"
}
check_sites() {
  [[ $(site_get wpcheck.php) == wp-sentinel ]]
  [[ $(site_get index.html) == static-fixture && $(site_get test.php) == php-fixture ]]
  [[ $(site_get node) == node-fixture && $(site_get go) == go-fixture && $(site_get python) == static-fixture ]]
  [[ $(mariadb -N -e 'SELECT n FROM specimen.content') == 42 ]]
  [[ $(runuser -u postgres -- psql -XAtqc 'SELECT n FROM specimen') == 93 ]]
  [[ $(redis-cli get fixture) == preserved ]]
  grep -qx '50000 100000' /sys/fs/cgroup/system.slice/sample-go.service/cpu.max
  grep -qx 67108864 /sys/fs/cgroup/system.slice/sample-go.service/memory.max
  sha256sum --check --quiet /tmp/site-hashes
  local opts=(-o BatchMode=yes -o UserKnownHostsFile=/tmp/hosts -o ConnectTimeout=5 -i /tmp/testkey)
  [[ $(ssh "${opts[@]}" labuser@127.0.0.1 id -un) == labuser ]]
  sftp -q "${opts[@]}" -b - labuser@127.0.0.1 <<< 'get data /tmp/received'
  cmp /tmp/received /home/labuser/data
  [[ $(ftps_get labuser:Lab-Only-89344 data) == static-fixture ]]
  [[ $(sql 'PRAGMA integrity_check') == ok ]]
  [[ $(sql "SELECT port,enabled FROM platforms WHERE name='disabled'") == '3210|0' ]]
  /lab/db-fixture "$(sql "SELECT id FROM platforms WHERE name='disabled'")" "$(sql "SELECT value FROM app_env_vars WHERE key='CLIENT'")"
  if [[ -e /tmp/tenant-modes ]]; then
    local site=/home/deploycp-sites/legacy.test
    cmp /tmp/tenant-modes <(stat -c '%i %u:%g %a' "$site" "$site/htdocs" "$site/htdocs/index.html")
    runuser -u legacysite -- test -w "$site/htdocs/index.html"
    [[ $(runuser -u legacysite -- cat "$site/htdocs/index.html") == static-fixture ]]
    [[ $(sql "SELECT $uid_col,$gid_col FROM site_users WHERE username='legacysite'") == "$(id -u legacysite)|$(id -g legacysite)" ]]
    [[ $(sql "SELECT platform_id FROM user_platform_accesses JOIN users ON users.id=user_id WHERE users.username='fixtureuser'") == "$tenant_id" ]]
    [[ $(curl -fsS -H 'Host: legacy.test' http://127.0.0.1/) == static-fixture ]]
  fi
  cmp /tmp/original-user <(sql 'SELECT username,password_hash FROM users ORDER BY id')
  cmp /tmp/secret <(grep '^SESSION_SECRET=' "/etc/deploycp/config.env")
  page /profile
  echo 'PASS TLS, WordPress, static, PHP, Node, Python, Go, SQL, Redis, SSH, SFTP, FTP and authenticated session'
}
load_fixture() {
  local uid_col gid_col tenant_id site=/home/deploycp-sites/legacy.test
  # Provision through v1.2 so both the controller and the host know this login.
  page /profile
  submit /platforms "/platforms/$(printf website:1 | base64 | tr -d '=')" \
    -d 'create_kind=static&application_domain=legacy.test&site_username=legacysite&site_password=Long-Test-Only-123'
  tenant_id=$(sql "SELECT p.id FROM platforms p JOIN site_users u ON u.id=p.site_user_id WHERE u.username='legacysite' AND u.ssh_enabled=1 AND p.root_path='$site/htdocs'")
  [[ $tenant_id == 1 ]]
  prepare_sites
  runuser -u legacysite -- sh -c 'cat /var/www/specimen/index.html > "$1/htdocs/index.html"' sh "$site"
  uid_col=$(sql "SELECT name FROM pragma_table_info('site_users') WHERE replace(name,'_','')='uid'")
  gid_col=$(sql "SELECT name FROM pragma_table_info('site_users') WHERE replace(name,'_','')='gid'")
  sql "INSERT INTO user_platform_accesses(user_id,platform_id) SELECT id,$tenant_id FROM users WHERE username='fixtureuser';"
  stat -c '%i %u:%g %a' "$site" "$site/htdocs" "$site/htdocs/index.html" >/tmp/tenant-modes
  check_sites
  mv /tmp/jar /tmp/adminjar
  auth fixtureuser
  [[ $(curl -sS -H "Accept: application/json" -o /dev/null -b /tmp/jar -w '%{http_code}' "$url/settings") == 403 ]]
  mv /tmp/jar /tmp/restricted
  mv /tmp/adminjar /tmp/jar
  # An unregistered restricted login must force rollback, never automatic adoption.
  cp -p /etc/deploycp/config.env /root/pre-update.env
  useradd -M -U -G deploycp-site-users -d /home/deploycp-sites/unregistered.test -s /usr/local/bin/deploycp-rshell orphancheck
  if DEPLOYCP_VERSION=v1.2.1 bash now/scripts/linux/update.sh >/tmp/dcp-log 2>&1; then return 1; fi
  grep -Fq '[FAIL] restricted_ssh: verify installed SSH accounts' /tmp/dcp-log
  grep -Fq 'Restoring previous DeployCP release' /tmp/dcp-log
  cmp /root/pre-update.env /etc/deploycp/config.env
  [[ ! -e $db.update-pending && $(getent passwd orphancheck | cut -d: -f7) == /usr/local/bin/deploycp-rshell ]]
  userdel orphancheck
  check_ownership
  check_sites
  [[ $(curl -sS -o /dev/null -b /tmp/restricted -w '%{http_code}' "$url/profile") == 200 ]]
  echo 'PASS unregistered restricted login rejected, rollback preserved both sessions, site ownership and data'
  bash "$core/scripts/linux/verify-host.sh" >/tmp/dcp-log 2>&1
  grep -Fq '[OK] restricted_ssh:' /tmp/dcp-log
  python3 /lab/sustained.py
  check_sites
  DEPLOYCP_VERSION=v1.2.1 bash now/scripts/linux/update.sh >/tmp/dcp-log 2>&1
  grep -qx 'APP_VERSION=v1.2.1' /etc/deploycp/config.env
  check_ownership
  check_sites
  [[ $(curl -sS -o /dev/null -b /tmp/restricted -w '%{http_code}' "$url/profile") == 200 ]]
}
check_separate_ops() {
  local home=/home/deploycp-sites/fixture ref id base engine dbid name path
  ref="/platforms/$(printf website:121 | base64 | tr -d '=')"
  useradd -U -M -d "$home" -s /usr/sbin/nologin fixture
  install -d -m0750 -o fixture -g fixture "$home" "$home/htdocs"
  sql "INSERT INTO site_users(id,username,home_directory,allowed_root,shell) VALUES(121,'fixture','$home','$home/htdocs','/usr/sbin/nologin');
    INSERT INTO platforms(id,name,type,root_path,site_user_id,enabled) VALUES(121,'fixture','static','$home/htdocs',121,1);"
  base=/websites/121/manage
  usermod -a -G deploycp-site-users -s /usr/local/bin/deploycp-rshell fixture
  echo 'fixture:Lab-Only-89344' | chpasswd
  local original gid_col uid_col
  uid_col=$(sql "SELECT name FROM pragma_table_info('site_users') WHERE replace(name,'_','')='uid'")
  gid_col=$(sql "SELECT name FROM pragma_table_info('site_users') WHERE replace(name,'_','')='gid'")
  sql "UPDATE site_users SET $uid_col=$(id -u fixture), $gid_col=$(id -g fixture), shell='/usr/local/bin/deploycp-rshell' WHERE id=121"
  original=$(getent shadow fixture)
  page /profile
  submit "$base/site-user/121/password" "$ref#ssh" -d 'password=Changed-Lab-124!'
  [[ $(getent shadow fixture) != "$original" ]]
  passwd -l fixture
  original=$(getent shadow fixture)
  page /profile
  submit "$base/site-user/password" "$ref#settings" -d 'password=Changed-Lab-125!'
  [[ $(getent shadow fixture) == "$original" ]]
  passwd -u fixture
  echo 'PASS scoped account password change and locked account refusal'
  page /profile
  submit "$base/cron-jobs" "$ref#cron-jobs" --data-urlencode 'schedule=* * * * *' --data-urlencode 'command=id -un > cron-owner'
  id=$(sql 'SELECT id FROM cron_jobs WHERE website_id=121')
  path="/etc/cron.d/deploycp-website-121-$id"
  [[ -n $id && -f $path ]]
  grep -q ' fixture /bin/bash ' "$path"
  page /profile
  [[ $(curl -sS -o /tmp/wrong -b /tmp/jar -w '%{http_code}' --data-urlencode "_csrf=$(field _csrf)" "$url/websites/122/manage/cron-jobs/$id/delete") == 404 ]]
  [[ -f $path ]]
  echo 'PASS rejected cron deletion from a different site'
  local manager=/websites/121/elfinder target
  page "$manager?cmd=open&init=1"
  grep -q '"cwd"' /tmp/page
  page /profile
  curl -fsS -b /tmp/jar -o /tmp/result --data-urlencode "_csrf=$(field _csrf)" -d 'cmd=mkfile&name=owned' "$url$manager"
  [[ $(stat -c %U "$home/owned") == fixture ]]
  target=l1_$(printf /owned | base64 | tr '+/' '-_')
  curl -fsS -b /tmp/jar -o /tmp/result --data-urlencode "_csrf=$(field _csrf)" -d "cmd=put&target=$target&content=fixture-data" "$url$manager"
  [[ $(cat "$home/owned") == fixture-data ]]
  page "$manager?cmd=get&target=$target"
  grep -Fq fixture-data /tmp/page
  ln -s /etc/passwd "$home/escape"
  target=l1_$(printf /escape | base64 | tr '+/' '-_')
  page "$manager?cmd=get&target=$target"
  grep -Fq '"error"' /tmp/page
  echo 'PASS sandboxed file open, create, write, read and outside link refusal'
  for engine in mariadb postgres; do
    name="fixture_$engine"
    page /profile
    submit "$base/database" "$ref#databases" -d "engine=$engine&database=$name&username=$name&password=First-1345"
    dbid=$(sql "SELECT id FROM database_connections WHERE website_id=121 AND engine='$engine'")
    [[ -n $dbid ]]
    page /profile
    submit "$base/database/$dbid/password" "$ref#databases" -d 'password=Next-1345'
    if [[ $engine == postgres ]]; then
      PGPASSWORD=Next-1345 psql -X -h 127.0.0.1 -U "$name" -d "$name" -v ON_ERROR_STOP=1 -qc 'CREATE TABLE witness(n int)'
    else
      MYSQL_PWD=Next-1345 mariadb -h127.0.0.1 -u"$name" "$name" -e 'CREATE TABLE witness(n int)'
    fi
    page /profile
    submit "$base/database/$dbid/delete" "$ref#databases" --data-urlencode "confirm_database=$name"
    [[ $(sql "SELECT COUNT(*) FROM database_connections WHERE id=$dbid") == 0 ]]
    [[ ! -e /var/lib/deploycp/registry/db-$engine-$name ]]
    echo "PASS $engine provision, rotate password, write and remove"
  done
  mariadb -e "CREATE DATABASE legacy_db; CREATE TABLE legacy_db.sentinel(n int); INSERT INTO legacy_db.sentinel VALUES (17); CREATE USER 'preserved'@'localhost' IDENTIFIED BY 'Keep-1345';"
  page /profile
  submit "$base/database" "$ref#databases" -d "engine=mariadb&database=legacy_db&username=collision&password=First-1345"
  [[ $(mariadb -N -e 'SELECT n FROM legacy_db.sentinel') == 17 ]]
  [[ $(mariadb -N -e "SELECT COUNT(*) FROM mysql.user WHERE User='collision'") == 0 ]]
  page /profile
  submit "$base/database" "$ref#databases" -d "engine=mariadb&database=spare&username=preserved&password=First-1345"
  [[ $(MYSQL_PWD=Keep-1345 mariadb -upreserved -N -e 'SELECT 1') == 1 ]]
  [[ $(mariadb -N -e "SELECT COUNT(*) FROM mysql.user WHERE User='preserved'") == 1 ]]
  [[ $(sql 'SELECT COUNT(*) FROM database_connections') == 0 ]]
  echo 'PASS existing database and partial account collisions preserved'
  local rid unit pid
  page /profile
  submit "$base/redis" "$ref#databases" -d 'port=16392&password=First-1345&db=2'
  rid=$(sql "SELECT id FROM redis_connections WHERE website_id=121")
  [[ -n $rid ]]
  unit=deploycp-redis-$rid
  pid=$(systemctl show "$unit" -p MainPID --value)
  [[ $pid -gt 1 && $(stat -c %u "/proc/$pid") -gt 0 ]]
  grep -Eq '^CapEff:[[:space:]]+0+$' "/proc/$pid/status"
  [[ $(REDISCLI_AUTH=First-1345 redis-cli -p 16392 -n 2 set retained data) == OK ]]
  page /profile
  submit "$base/redis/$rid/password" "$ref#databases" -d 'password=Next-1345'
  [[ $(REDISCLI_AUTH=Next-1345 redis-cli -p 16392 -n 2 get retained) == data ]]
  local bundle
  bundle=$(bash "$core/scripts/linux/backup.sh")
  tar -tzf "$bundle" > /tmp/fixture-list
  for member in "etc/cron.d/deploycp-website-121-$id" "var/lib/deploycp/cron/deploycp-website-121-$id.sh" "var/lib/deploycp/registry/$unit.conf" "etc/systemd/system/$unit.service"; do
    grep -Fxq "$member" /tmp/fixture-list
  done
  echo 'PASS scheduled job and managed Redis backup metadata'
  page /profile
  submit "$base/redis/$rid/delete" "$ref#databases"
  [[ ! -e /etc/systemd/system/$unit.service && ! -e /var/lib/deploycp/registry/$unit.conf ]]
  [[ -z $(ss -lntH 'sport = :16392') ]]
  [[ $(redis-cli ping) == PONG ]]
  echo 'PASS non-root managed Redis, credentials, data retention, delete and host Redis'
  for i in {1..72}; do [[ -s $home/cron-owner ]] && break; sleep 1; done
  [[ $(cat "$home/cron-owner") == fixture ]]
  page /profile
  submit "$base/cron-jobs/$id/delete" "$ref#cron-jobs"
  [[ ! -e $path && ! -e /var/lib/deploycp/cron/deploycp-website-121-$id.sh ]]
  echo 'PASS real site-user cron execution and removal'
  runuser -u fixture -- bash -c 'cd "$HOME"; umask 077; echo fixture-content > htdocs/sample; mkdir -p .deploycp/deploy; echo private >.deploycp/deploy/id_deploy'
  page /profile
  submit "$ref/manage/ops/backup" "$ref#backups"
  local archive
  archive=$(sql "SELECT file_path FROM platform_backups WHERE website_id=121 AND status='completed' ORDER BY id DESC LIMIT 1")
  [[ -n $archive && $(stat -c %a "$archive") == 600 ]]
  [[ $(tar -xOzf "$archive" htdocs/sample) == fixture-content ]]
  tar -tzf "$archive" >/tmp/archived
  grep -q '^.deploycp-backup/manifest.json$' /tmp/archived
  if grep -q id_deploy /tmp/archived; then return 1; fi
  if runuser -u deploycp-panel -- test -r "$home/htdocs/sample"; then return 1; fi
  echo 'PASS site-account backup, metadata, private file read and deploy key exclusion'
}

check_separate_firewall() {
  local rule id
  rule='name=isolated&protocol=tcp&port=28082&source=192.0.2.4&action=allow&status=active'
  page /profile
  submit /settings/firewall '/settings?tab=firewall' -d "$rule"
  id=$(sql "SELECT id FROM panel_firewall_rules WHERE name='isolated'")
  [[ -n $id ]]
  ufw show added | grep -F deploycp-tcp-28082
  page /profile
  submit "/settings/firewall/$id" '/settings?tab=firewall' -d "${rule/28082/22}"
  ufw show added | grep -F deploycp-tcp-28082
  [[ $(sql "SELECT port FROM panel_firewall_rules WHERE id=$id") == 28082 ]]
  page /profile
  submit "/settings/firewall/$id" '/settings?tab=firewall' -d "${rule/28082/28083}"
  ufw show added | grep -F deploycp-tcp-28083
  page /profile
  submit "/settings/firewall/$id/delete" '/settings?tab=firewall'
  [[ $(sql "SELECT COUNT(*) FROM panel_firewall_rules WHERE name='isolated'") == 0 ]]
  [[ $(ufw show added) != *deploycp-tcp-2808* ]]
  page /profile
  echo 'PASS scoped UFW create, SSH refusal, rollback, replace and delete'
}

submit_job() {
  local kind=$1 path=$2 job state submitted=
  shift 2
  if [[ $mode == readiness-load ]]; then submitted=$(date +%s%3N); fi
  job=$(curl -fsS -b /tmp/jar -H 'Prefer: respond-async' --data-urlencode "_csrf=$(field _csrf)" "$@" "$url$path" | python3 -c 'import sys,json;print(int(json.load(sys.stdin)["job"]))')
  for attempt in {1..240}; do
    state=$(sql "SELECT state FROM operation_jobs WHERE id=$job AND kind='$kind'")
    if [[ -n $submitted && ( $state == running || $state == complete ) ]]; then
      echo "SOAK $kind submit_to_first_nonqueued_ms=$(($(date +%s%3N)-submitted))"
      submitted=
    fi
    case "$state" in
      complete) echo "PASS detached $kind"; return 0 ;;
      queued|running) sleep .25 ;;
      *) echo "Unexpected $kind state $state"; return 1 ;;
    esac
  done
  return 1
}

runtime_action() {
  local kind=$1 op=$2 ver=$3 want=$4 status
  page /profile
  status=$(curl -sS -b /tmp/jar -o /tmp/runtime-result -w '%{http_code}' -H 'X-DeployCP-Async: runtime' --data-urlencode "_csrf=$(field _csrf)" --data-urlencode "version=$ver" "$url/settings/runtime-versions/$kind/$op")
  [[ $status == "$want" ]] || { echo "unexpected $kind $op status $status"; head -c 350 /tmp/runtime-result; return 1; }
}
check_packages() {
  local root=/var/lib/deploycp/runtimes old
  # Exercise coexistence with a preinstalled system interpreter.
  apt-get install -y --no-install-recommends nodejs >/tmp/dcp-log 2>&1
  old=$(sha256sum /usr/bin/node /usr/bin/python3.11 /usr/bin/php)
  cp /lab/extra-packages/golang-1.19-*.deb /runtime-repo/
  (cd /runtime-repo && apt-ftparchive packages . >Packages)
  apt-get update >/dev/null
  local sources
  sources=$(sha256sum /etc/apt/sources.list)
  runtime_action php repository "" 200
  [[ $sources == "$(sha256sum /etc/apt/sources.list)" ]]
  page /profile
  local job
  job=$(curl -fsS -b /tmp/jar -H 'Prefer: respond-async' --data-urlencode "_csrf=$(field _csrf)" -d version=go1.19 "$url/settings/runtime-versions/go/add" | python3 -c 'import sys,json;print(int(json.load(sys.stdin)["job"]))')
  for attempt in {1..240}; do
    [[ $(sql "SELECT state FROM operation_jobs WHERE id=$job") == complete ]] && break
    sleep .25
  done
  [[ $(sql "SELECT stage FROM operation_jobs WHERE id=$job AND state='complete'") == catalog ]]
  curl -fsS -b /tmp/jar "$url/settings/jobs" | grep -q '"kind":"runtime.install"'
  echo "PASS detached runtime installation and authenticated job history"
  runuser -u deploycp-panel -- "$root/go/go1.19/bin/go" version | grep -F 'go1.19.'
  [[ ! -e /usr/local/bin/go && ! -e /usr/bin/go ]]
  ln -s "$root/go/go1.19/bin/go" /usr/local/bin/go
  runtime_action go add go1.19 400
  runtime_action go remove go1.19 400
  runtime_action go default go1.19 400
  [[ $(readlink /usr/local/bin/go) == "$root/go/go1.19/bin/go" ]]
  unlink /usr/local/bin/go
  runtime_action go default go1.19 200
  [[ $(readlink /usr/local/bin/go) == "$root/go/go1.19/bin/go" ]]
  runtime_action go remove go1.19 400
  runtime_action go default system 200
  [[ ! -L /usr/local/bin/go ]]
  runtime_action go remove go1.19 200
  [[ ! -e $root/go/go1.19 ]]
  if [[ -e $root/php/8.2 ]]; then
    runtime_action php add 8.2 400
  else
    runtime_action php add 8.2 200
    "$root/php/8.2/bin/php" -v |grep 'PHP 8.2'
  fi
  runtime_action php remove 8.2 400
  systemctl is-active --quiet php8.2-fpm
  echo "PASS Go install, default link refusal and removal, PHP CLI and FPM preserved"
  runtime_action python add 'python3.11/../other' 400
  runtime_action python add python3.11 200
  runtime_action node add node18 200
  runtime_action python add python3.11.2 200
  runtime_action python add python3.11.999 400
  [[ ! -e $root/python/python3.11.999 ]]
  runuser -u deploycp-panel -- "$root/python/python3.11/bin/python3" -c 'import http.server, ssl, sqlite3'
  runuser -u deploycp-panel -- "$root/node/node18/bin/node" --version
  runtime_action python add python3.11.2 200
  [[ $old == "$(sha256sum /usr/bin/node /usr/bin/python3.11 /usr/bin/php)" ]]
  echo "PASS managed package install, side-by-side version, refresh, mismatch and unchanged host interpreters"
}

check_web_rules() {
  local web root id other cfg
  web="/platforms/$(printf website:1 | base64 | tr -d '=')"
  other="/platforms/$(printf website:2 | base64 | tr -d '=')"
  root=/websites/1/manage/security
  cfg=/etc/nginx/sites-enabled/dcp-1.conf
  page /profile
  submit "$root/ip-block" "$web#security" --data-urlencode 'ip=127.0.0.1; deny all'
  page /profile
  submit "$root/bot-block" "$web#security" --data-urlencode 'bot_name=.*'
  [[ $(sql 'select count(*) from ip_blocks') == 0 && $(sql 'select count(*) from bot_blocks') == 0 ]]
  page /profile
  submit "$root/ip-block" "$web#security" -d ip=127.0.0.1
  id=$(sql 'select id from ip_blocks where website_id=1')
  [[ -n $id ]]
  sleep 0.4
  [[ $(curl -s -o /dev/null -w '%{http_code}' -H 'Host: pending.test' http://127.0.0.1/) == 403 ]]
  [[ $(curl -fsS -H 'Host: second.test' http://127.0.0.1/) == 42 ]]
  page /profile
  submit "/websites/2/manage/security/ip-block/$id/delete" "$other#security"
  [[ $(sql 'select count(*) from ip_blocks') == 1 ]]
  page /profile
  submit "$root/ip-block/$id/delete" "$web#security"
  page /profile
  submit "$root/bot-block" "$web#security" -d bot_name=ExampleBot
  id=$(sql 'select id from bot_blocks where website_id=1')
  [[ -n $id ]]
  sleep 0.5
  [[ $(curl -s -o /dev/null -w '%{http_code}' -H 'Host: first.test' -A examplebot/1.0 http://127.0.0.1/) == 403 ]]
  [[ $(curl -fsS -H 'Host: first.test' http://127.0.0.1/) == preserved ]]
  page /profile
  submit "$root/bot-block/$id/delete" "$web#security"
  page /profile
  submit "$root/cloudflare" "$web#security" -d enabled=on
  grep -q 'real_ip_header CF-Connecting-IP' "$cfg"
  page /profile
  submit "$root/basic-auth" "$web#security" -d 'enabled=on&username=viewer&password=Test-Lab-3456&whitelisted_ips=192.0.2.3'
  sleep 0.5
  local file
  file=$(awk '/auth_basic_user_file/{gsub(";", "", $2);print $2;exit}' "$cfg")
  [[ -n $file && $(stat -c '%U:%G:%a' "$file") == root:www-data:640 ]]
  [[ $(curl -s -o /dev/null -w '%{http_code}' -H 'Host: first.test' -H 'CF-Connecting-IP: 192.0.2.3' http://127.0.0.1/) == 401 ]]
  [[ $(curl -fsS -H 'Host: pending.test' -u viewer:Test-Lab-3456 http://127.0.0.1/) == preserved ]]
  page /profile
  submit "$root/basic-auth" "$web#security" -d 'enabled=on&username=viewer&whitelisted_ips=127.0.0.1'
  sleep 0.4
  [[ ! -e $file && $(curl -fsS -H 'Host: first.test' http://127.0.0.1/) == preserved ]]
  page /profile
  submit "$root/basic-auth" "$web#security" -d enabled=0
  page /profile
  submit "$root/cloudflare" "$web#security" -d enabled=0
  if grep -qE 'auth_basic|set_real_ip_from' "$cfg";then return 1;fi
  [[ $(sql 'pragma quick_check') == ok ]]
  echo "PASS scoped IP, literal bot matching, Cloudflare trust and private basic authentication with alias coverage"
}

check_additional_ssh() {
  local web app root owner id other appid state p0 link
  web="/platforms/$(printf website:1 | base64 | tr -d '=')"
  app="/platforms/$(printf app:3 | base64 | tr -d '=')"
  root=/home/deploycp-sites/first.test
  owner=$(sql 'select site_user_id from platforms where id=1')
  p0=$(getent shadow firstuser)
  state=$(sha256sum "$root/htdocs/index.html")
  link=$(stat -c '%U:%G:%a' "$root")
  page /profile
  submit /websites/1/manage/site-user "$web#ssh" -d 'username=www-data&password=Extra-Lab-Only-42'
  page /profile
  submit /websites/1/manage/site-user "$web#ssh" -d 'username=badpass&password=short'
  if id badpass &>/dev/null; then return 1; fi
  [[ $(sql 'select count(*) from site_users') == 3 ]]
  page /profile
  submit /websites/1/manage/site-user "$web#ssh" -d 'username=editorone&password=Extra-Lab-Only-42'
  id=$(sql "select id from site_users where username='editorone' and website_id=1")
  [[ -n $id && $(id -u editorone) != $(id -u firstuser) ]]
  [[ $(stat -c '%U:%G:%a' "$root") == "$link" && $state == "$(sha256sum "$root/htdocs/index.html")" ]]
  if runuser -u editorone -- test -r /home/deploycp-sites/second.test/htdocs/index.php; then return 1; fi
  if runuser -u editorone -- test -w "$root"; then return 1; fi
  runuser -u editorone -- test -w "$root/htdocs/index.html"
  printf '#!/bin/sh\nprintf "%%s\\n" "$LAB_PASSWORD"\n' >/tmp/askpass
  chmod 700 /tmp/askpass
  local opts=(-o UserKnownHostsFile=/tmp/lab-hosts -o StrictHostKeyChecking=accept-new -o NumberOfPasswordPrompts=1 -o ConnectTimeout=6 -o PreferredAuthentications=password)
  export SSH_ASKPASS=/tmp/askpass SSH_ASKPASS_REQUIRE=force DISPLAY=:0 LAB_PASSWORD=Extra-Lab-Only-42
  printf 'uploaded\n' >/tmp/upload
  sftp -q "${opts[@]}" editorone@127.0.0.1 <<'SFTP'
get /htdocs/index.html /tmp/received
put /tmp/upload /htdocs/shared.txt
SFTP
  cmp /tmp/received "$root/htdocs/index.html"
  [[ $(stat -c %U "$root/htdocs/shared.txt") == editorone ]]
  runuser -u firstuser -- test -w "$root/htdocs/shared.txt"
  if ssh "${opts[@]}" editorone@127.0.0.1 id </dev/null; then return 1;fi
  page /profile
  submit_job site.backup "$web/manage/ops/backup"
  local backup
  backup=$(sql "select id from platform_backups where website_id=1 and status='completed' order by id desc limit 1")
  [[ -n $backup ]]
  runuser -u editorone -- sh -c "echo changed >$root/htdocs/index.html"
  page /profile
  submit_job site.restore "$web/manage/ops/restore" -d "backup_id=$backup"
  [[ $(cat "$root/htdocs/index.html") == preserved ]]
  runuser -u editorone -- test -w "$root/htdocs/index.html"
  echo 'PASS restricted SSH, distinct UID, SFTP write, owner access, restore and cross-site denial'
  page /profile
  submit /apps/3/manage/site-user "$app#ssh" -d 'username=secondeditor&password=Extra-Lab-Only-43'
  appid=$(sql "select id from site_users where username='secondeditor' and website_id=3")
  [[ -n $appid ]]
  page /profile
  submit /websites/1/delete /platforms -d "confirm_domain=first.test&backups=keep"
  [[ $(sql 'select site_user_id from platforms where id=1') == "$owner" ]]
  page /profile
  local before=$(getent shadow editorone)
  for path in "/apps/3/manage/site-user/$id/delete" "/websites/1/manage/site-user/$appid/delete" "/apps/3/manage/site-user/$id/password" "/websites/1/manage/site-user/$owner/delete";do
    local status
    status=$(curl -sS -b /tmp/jar -o /dev/null -w '%{http_code}' --data-urlencode "_csrf=$(field _csrf)" -d password=Refused-Lab-345 "$url$path")
    [[ $status == 404 || $status == 403 ]]
  done
  [[ $(getent shadow editorone) == "$before" && $(getent shadow firstuser) == "$p0" ]]
  page /profile
  submit "/websites/1/manage/site-user/$id/password" "$web#ssh" -d password=Changed-Extra-245
  [[ $(getent shadow editorone) != "$before" ]]
  LAB_PASSWORD=Changed-Extra-245 sftp -q "${opts[@]}" editorone@127.0.0.1 <<< 'get /htdocs/shared.txt /tmp/recheck'
  cmp /tmp/recheck /tmp/upload
  passwd -l secondeditor
  before=$(getent shadow secondeditor)
  page /profile
  submit "/apps/3/manage/site-user/$appid/password" "$app#ssh" -d password=Blocked-Extra-123
  [[ $(getent shadow secondeditor) == "$before" ]]
  passwd -u secondeditor
  runuser -u secondeditor -- sleep 4 &
  local session=$!
  sleep 0.2
  page /profile
  submit "/apps/3/manage/site-user/$appid/delete" "$app#ssh"
  if wait "$session"; then echo 'Expected the removed login session to terminate'; return 1; fi
  page /profile
  submit "/websites/1/manage/site-user/$id/delete" "$web#ssh"
  [[ $(sql "select count(*) from site_users where id in ($id,$appid)") == 0 ]]
  for login in editorone secondeditor; do
    if getent passwd "$login" || getent group "$login"; then return 1; fi
  done
  unset SSH_ASKPASS SSH_ASKPASS_REQUIRE DISPLAY LAB_PASSWORD
  [[ $(getent shadow firstuser) == "$p0" && $(sql 'pragma quick_check') == ok ]]
  [[ $(curl -fsS -H 'Host: first.test' http://127.0.0.1/shared.txt) == uploaded ]]
  [[ $(curl -fsS -H 'Host: api.third.test' http://127.0.0.1/) == go-fixture ]]
  echo 'PASS account binding, primary protection, password rotation, lock preservation and retirement with files intact'
}

check_panel_domain() {
  local file=/etc/nginx/sites-enabled/deploycp-control.conf envsum domain web saved
  envsum=$(sha256sum "/etc/deploycp/config.env")
  web="/platforms/$(printf website:1 | base64 | tr -d '=')"
  [[ -S /run/deploycp/ingress/nginx.sock && ! -e $file ]]
  if runuser -u firstuser -- curl -sf --unix-socket /run/deploycp/ingress/nginx.sock -H 'X-Real-IP: 127.0.0.1' http://localhost/login >/dev/null;then return 1;fi
  mv /usr/bin/certbot /usr/bin/certbot.lab
  cat >/usr/bin/certbot <<'MOCK'
#!/bin/bash
set -eu
while [[ $# -gt 0 ]];do
  case "$1" in
    --cert-name) name=$2;shift;;
    --config-dir) cfg=$2;shift;;
    -d) host=$2;shift;;
  esac
  shift
done
[[ "$host" == control.test || "$host" == other.control.test ]]
[[ $name == "panel-$host" ]]
path="$cfg/live/$name"
mkdir -p "$path" /var/lib/deploycp/acme/.well-known/acme-challenge
echo fixture >/var/lib/deploycp/acme/.well-known/acme-challenge/offline
sleep 0.4
[[ $(curl -fsS -H "Host: $host" http://127.0.0.1/.well-known/acme-challenge/offline) == fixture ]]
if [[ $host == other.control.test ]];then
  curl -ksf --resolve control.test:443:127.0.0.1 https://control.test/login >/dev/null
fi
openssl req -x509 -nodes -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -keyout "$path/privkey.pem" -out "$path/fullchain.pem" -days 3 -subj "/CN=$host" -addext "subjectAltName=DNS:$host" 2>/dev/null
MOCK
  chmod 755 /usr/bin/certbot
  for domain in first.test pending.test '*.invalid.test' fail.test;do
    page /profile
    submit /settings/general '/settings?tab=general' -d "panel_custom_domain=$domain"
    [[ ! -e $file && -z $(sql "select value from settings where key='panel_custom_domain'") ]]
  done
  for domain in control.test other.control.test; do
    page /profile
    submit /settings/general '/settings?tab=general' -d "panel_custom_domain=$domain"
    sleep 0.5
    [[ $(sql "select value from settings where key='panel_custom_domain'") == "$domain" ]]
    curl --resolve "$domain:443:127.0.0.1" --cacert "/var/lib/deploycp/registry/acme/live/panel-$domain/fullchain.pem" -fsS "https://$domain/login" > /tmp/domain-login
    grep -Fq '_csrf' /tmp/domain-login
    [[ $(curl -sS -H "Host: $domain" -w '%{http_code}' -o /dev/null http://127.0.0.1/login) == 301 ]]
    saved=$(sha256sum "$file")
    page /profile
    submit /settings/general '/settings?tab=general' -d panel_custom_domain=refused.test
    [[ $(sha256sum "$file") == "$saved" && $(sql "select value from settings where key='panel_custom_domain'") == "$domain" ]]
    page /profile
    submit /websites/1/manage/domain "$web#domains" -d "domain=$domain"
    [[ $(sql "select count(*) from website_domains where domain='$domain'") == 0 ]]
  done
  page /profile
  submit /settings/general '/settings?tab=general' -d 'panel_custom_domain='
  [[ ! -e $file && -z $(sql "select value from settings where key='panel_custom_domain'") && $(sha256sum "/etc/deploycp/config.env") == "$envsum" ]]
  mv /usr/bin/certbot.lab /usr/bin/certbot
  page /profile
  [[ $(curl -fsS -H 'Host: first.test' http://127.0.0.1/) == preserved ]]
  echo 'PASS hostname via private ingress, ACME fixture, collision refusal, switching, rollback and original login'
}

check_cache_rules() {
  local file=/etc/varnish/deploycp.d/deploycp.vcl web other active old
  web="/platforms/$(printf website:1 | base64 | tr -d '=')"
  other="/platforms/$(printf website:2 | base64 | tr -d '=')"
  old=$(sha256sum "$file")
  page /profile
  submit /websites/1/manage/varnish "$web#varnish" -d 'enabled=on&cache_lifetime=600&cache_tag_prefix=site1&excludes=/admin&excluded_params=noCache'
  grep -F 'first[.]test' "$file"
  grep -F 'pending[.]test' "$file"
  active=$(varnishadm vcl.list | awk '/^active/ {print $NF}')
  varnishadm vcl.show -v "$active" | grep -F 'beresp.ttl > 600s' > /dev/null
  page /profile
  submit /websites/2/manage/varnish "$other#varnish" -d 'enabled=on&cache_lifetime=300'
  grep -F 'second[.]test' "$file"
  grep -F 'first[.]test' "$file"
  local before=$(sha256sum "$file")
  page /profile
  submit /websites/1/manage/varnish "$web#varnish" -d 'enabled=on&cache_lifetime=120&excludes=/.*'
  [[ $(sha256sum "$file") == "$before" && $(sql 'select cache_lifetime from varnish_configs where website_id=1') == 600 ]]
  page /profile
  submit /websites/1/manage/domain "$web#domains" -d domain=denied.test
  [[ $(sql "select count(*) from website_domains where domain='denied.test'") == 0 ]]
  cp -p "$file" /tmp/managed.vcl
  echo '# manual edit' >>"$file"
  page /profile
  submit /websites/1/manage/varnish "$web#varnish" -d enabled=0
  grep -F '# manual edit' "$file"
  [[ $(sql 'select enabled from varnish_configs where website_id=1') == 1 ]]
  cp -p /tmp/managed.vcl "$file"
  page /profile
  submit /websites/1/manage/varnish "$web#varnish" -d enabled=0
  grep -F 'second[.]test' "$file"
  if grep -Fq 'first[.]test' "$file"; then return 1;fi
  page /profile
  submit /websites/2/manage/varnish "$other#varnish" -d enabled=0
  [[ $(sha256sum "$file") == "$old" ]]
  [[ $(sql 'select cache_lifetime from varnish_configs where website_id=1 and enabled=0') == 600 ]]
  systemctl is-active --quiet varnish
  echo 'PASS real Varnish reload, site isolation, unchanged manual edit, exclusion guard and reset'
}

check_managed_general() {
  local path=/etc/proftpd/conf.d/deploycp.conf original
  original=$(sha256sum "$path")
  page /profile
  submit /settings/general '/settings?tab=general' -d panel_timezone=Asia/Kolkata
  [[ $(sql "select value from settings where key='panel_timezone'") == Asia/Kolkata ]]
  [[ $(timedatectl show -p Timezone --value) == Asia/Kolkata && $(date +%z) == +0530 ]]
  [[ $(sha256sum "$path") == "$original" ]]
  for change in 'panel_custom_domain=first.test' 'proftpd_masquerade_address=bad%0ADefaultRoot%20/' 'proftpd_masquerade_address=127.0.0.1';do
    page /profile
    submit /settings/general '/settings?tab=general' -d "$change&panel_timezone=UTC"
    [[ $(sql "select value from settings where key='panel_timezone'") == Asia/Kolkata ]]
    [[ $(sha256sum "$path") == "$original" ]]
  done
  page /profile
  submit /settings/general '/settings?tab=general' -d 'proftpd_masquerade_address=192.0.2.29'
  grep -Fx 'MasqueradeAddress 192.0.2.29' "$path"
  cp -p "$path" /tmp/ftp-good
  echo '# preserved' >>"$path"
  page /profile
  submit /settings/general '/settings?tab=general' -d 'proftpd_masquerade_address='
  grep -Fx '# preserved' "$path"
  [[ $(sql "select value from settings where key='proftpd_masquerade_address'") == 192.0.2.29 ]]
  [[ $(sql "select value from settings where key='panel_timezone'") == Asia/Kolkata ]]
  cp -p /tmp/ftp-good "$path"
  page /profile
  submit /settings/general '/settings?tab=general' -d 'proftpd_masquerade_address='
  [[ $(sha256sum "$path") == "$original" ]]
  page /profile
  submit /settings/general '/settings?tab=general' -d panel_timezone=UTC
  [[ $(timedatectl show -p Timezone --value) == UTC && $(date +%z) == +0000 ]]
  [[ $(sql "select value from settings where key='panel_timezone'") == UTC ]]
  systemctl is-active --quiet proftpd
  echo 'PASS panel timezone, scoped FTP changes, unchanged operator file and database rollback'
}

check_aliases() {
  local web app primary alias cert pid conf
  web="/platforms/$(printf website:1 | base64 | tr -d '=')"
  app="/platforms/$(printf app:3 | base64 | tr -d '=')"
  primary=$(sql "select id from website_domains where domain='first.test'")
  pid=$(systemctl show -p MainPID --value deploycp-app-third-test)
  page /profile
  submit /websites/1/manage/domain "$web#domains" -d domain=WWW.First.test
  alias=$(sql "select id from website_domains where domain='www.first.test'")
  [[ -n $primary && -n $alias ]]
  sleep 0.4
  [[ $(curl -fsS -H 'Host: www.first.test' http://127.0.0.1/) == preserved ]]
  page /profile
  submit /apps/3/manage/domain "$app#domains" -d domain=api.third.test
  sleep 0.4
  [[ $(curl -fsS -H 'Host: api.third.test' http://127.0.0.1/) == go-fixture ]]
  conf=$(sha256sum /etc/nginx/sites-enabled/dcp-1.conf)
  echo 'server { listen 80; server_name taken.test; }' >/etc/nginx/sites-enabled/unmanaged.conf
  for name in first.test www.first.test second.test api.third.test taken.test '*.test' 'bad..name.test'; do
    page /profile
    submit /websites/1/manage/domain "$web#domains" --data-urlencode "domain=$name"
  done
  unlink /etc/nginx/sites-enabled/unmanaged.conf
  page /profile
  submit "/websites/1/manage/domain/$primary/delete" "$web#domains"
  page /profile
  submit "/apps/3/manage/domain/$alias/delete" "$app#domains"
  [[ $(sql 'select count(*) from website_domains') == 5 && $conf == "$(sha256sum /etc/nginx/sites-enabled/dcp-1.conf)" ]]
  page /profile
  submit_job certificate /websites/1/manage/ssl/self-signed
  sleep 0.5
  cert=$(sql "select cert_path from ssl_certificates where domain='first.test'")
  [[ $(curl --cacert "$cert" --resolve www.first.test:443:127.0.0.1 -fsS https://www.first.test/) == preserved ]]
  page /profile
  submit /websites/1/manage/domain "$web#domains" -d domain=pending.test
  sleep 0.5
  [[ $(curl --cacert "$cert" --resolve first.test:443:127.0.0.1 -fsS https://first.test/) == preserved ]]
  [[ $(curl -fsS -H 'Host: pending.test' http://127.0.0.1/) == preserved ]]
  if curl --resolve pending.test:443:127.0.0.1 -kfSs https://pending.test/ 2>/dev/null; then return 1; fi
  page /profile
  submit /websites/1/manage/ssl/self-signed "$web#ssl" -d domain=pending.test
  sleep 0.4
  cert=$(sql "select cert_path from ssl_certificates where domain='first.test'")
  [[ $(curl --cacert "$cert" --resolve pending.test:443:127.0.0.1 -fsS https://pending.test/) == preserved ]]
  page /profile
  submit /websites/1 "$web" -d 'name=aliasdemo&type=static&enabled=on&domains=pending.test,first.test,www.first.test'
  [[ $(sql 'select name from platforms where id=1') == aliasdemo ]]
  page /profile
  submit "/websites/1/manage/domain/$alias/delete" "$web#domains"
  [[ $(sql "select count(*) from website_domains where id=$alias") == 0 ]]
  [[ $(sql "select id from website_domains where domain='first.test'") == "$primary" ]]
  if grep -q 'www.first.test' /etc/nginx/sites-enabled/dcp-1.conf; then return 1; fi
  [[ $pid == "$(systemctl show -p MainPID --value deploycp-app-third-test)" ]]
  [[ $(sql 'pragma quick_check') == ok ]]
  echo 'PASS static and app aliases, collisions, primary identity, pending HTTPS, SAN coverage and scoped deletion'
}

check_manager_http() {
  local domain=$1 user=$2 body expected
  expected=$(id -u "$user")
  # Nginx retires its old workers asynchronously after a configuration reload.
  for attempt in {1..30}; do
    if body=$(curl --max-time 2 -fs -H "Host: $domain" http://127.0.0.1/) && [[ $body == "$expected" ]]; then return 0; fi
    sleep .2
  done
  journalctl --no-pager -u "deploycp-app-${domain//./-}" -n 10
  return 1
}

# The read-only fixture drive supplies Python venv packages, wheels, npm
# and a primed npm cache. No registry requests leave this guest.
check_process_managers() {
  local root=/home/deploycp-sites runtimes=/var/lib/deploycp/runtimes py node ref app service
  py=$root/wsgi.test
  node=$root/process.test
  mkdir /lab/offline
  tar -C /lab/offline --no-same-owner -xf /lab/managers.tar
  apt-get install -y --no-install-recommends nodejs /lab/offline/extra/libpython3.11_*.deb >/tmp/dcp-log 2>&1
  cp -R /lab/offline/bundled/package /usr/lib/npm-fixture
  ln -s /usr/lib/npm-fixture/bin/npm-cli.js /usr/bin/npm
  mkdir -p /runtime-repo
  cp /lab/offline/extra/*.deb /runtime-repo/
  echo 'deb [trusted=yes] file:/runtime-repo ./' > /etc/apt/sources.list.d/fixture.list
  (cd /runtime-repo && apt-ftparchive packages . >Packages)
  apt-get update >/dev/null
  runtime_action python add python3.11 200
  runtime_action node add node18 200
  [[ -f "$runtimes/python/python3.11/usr/lib/python3.11/ensurepip/__init__.py" ]]
  [[ -f "$runtimes/node/node18/.deploycp-origin" ]]
  ref="/platforms/$(printf website:1 | base64 | tr -d '=')"
  app="/platforms/$(printf app:1 | base64 | tr -d '=')"
  service=deploycp-app-wsgi-test
  page /profile
  submit /platforms "$ref" -d 'create_kind=python&runtime_version=python3.11&application_domain=wsgi.test'
  cp -R /lab/offline/wheels "$py/.deploycp/"
  cat >"$py/htdocs/app.py" <<'APP'
import os
def app(environ, start_response):
    print("wsgi-log-proof", flush=True)
    start_response('200 OK', [('Content-Type','text/plain')])
    return [str(os.getuid()).encode()]
if __name__ == '__main__':
    import gunicorn
    from wsgiref.simple_server import make_server
    make_server('127.0.0.1', int(os.environ['PORT']), app).serve_forever()
APP
  page /profile
  submit /websites/1/manage/create-app "$ref#runtime" -d 'port=19101&process_manager=gunicorn&workers=2&worker_class=sync&timeout=40&entry_point=app.py'
  [[ $(sql "SELECT process_manager FROM platforms WHERE id=1") == gunicorn ]]
  [[ $(stat -c %U "$py/.deploycp/managers/python3.11-gunicorn/.ready") == dcp1 ]]
  check_manager_http wsgi.test dcp1
  grep -q -- '--workers 2 --timeout 40 --worker-class sync app:app' "/etc/systemd/system/$service.service"
  echo 'PASS Gunicorn setup and WSGI response as site owner'
  page /profile
  submit /apps/1/manage/runtime-settings "$app#runtime" -d 'process_manager=uwsgi&workers=2&timeout=30'
  [[ $(sql "SELECT process_manager FROM platforms WHERE id=1") == uwsgi ]]
  check_manager_http wsgi.test dcp1
  grep -q -- '--module app:app --processes 2 --harakiri 30' "/etc/systemd/system/$service.service"
  echo 'PASS uWSGI manager switch, process count and timeout'
  page /profile
  submit /apps/1 "$app" -d 'name=bad&entry_point=missing.py&port=19101&enabled=on'
  [[ $(sql "SELECT entry_point FROM platforms WHERE id=1") == app:app ]]
  grep -q -- '--module app:app' "/etc/systemd/system/$service.service"
  check_manager_http wsgi.test dcp1
  echo 'PASS missing WSGI module rolled back to working service'
  page /profile
  submit /apps/1/manage/runtime-settings "$app#runtime" -d 'process_manager=pm2&workers=2'
  [[ $(sql "SELECT process_manager FROM platforms WHERE id=1") == uwsgi ]]
  check_manager_http wsgi.test dcp1
  ref="/platforms/$(printf website:2 | base64 | tr -d '=')"
  page /profile
  submit /platforms "$ref" -d 'create_kind=node&runtime_version=node18&application_domain=process.test'
  cp -R /lab/offline/npm-cache "$node/.deploycp/"
  chown -R dcp2:dcp2 "$node/.deploycp/npm-cache"
  echo '{"name":"hello","version":"1.0.0","dependencies":{"debug":"^4.3.0"},"scripts":{"postinstall":"exit 1"}}' > "$node/htdocs/package.json"
  echo 'require("debug");require("http").createServer((r,s)=>s.end(String(process.getuid()))).listen(Number(process.env.PORT),"127.0.0.1")' > "$node/htdocs/index.js"
  page /profile
  submit /websites/2/manage/create-app "$ref#runtime" -d 'port=19102&process_manager=pm2&workers=2&exec_mode=cluster'
  [[ $(sql "SELECT process_manager FROM platforms WHERE id=2") == pm2 ]]
  [[ $(stat -c %U "$node/.deploycp/managers/node18-pm2/.ready") == dcp2 ]]
  [[ $(stat -c %U "$node/node_modules/debug/package.json") == dcp2 ]]
  [[ ! -e "$node/htdocs/package-lock.json" && ! -e "$node/htdocs/node_modules" ]]
  page /profile
  submit /apps/2/manage/runtime-settings "/platforms/$(printf app:2 | base64 | tr -d '=')#runtime" -d 'cpu_quota=60'
  [[ $(sql "SELECT process_manager FROM platforms WHERE id=2") == pm2 ]]
  grep -q '^CPUQuota=60%' /etc/systemd/system/deploycp-app-process-test.service
  check_manager_http process.test dcp2
  check_manager_http wsgi.test dcp1
  echo 'PASS PM2 runs as site owner and incompatible manager was refused'
  curl -fsS -H 'Host: wsgi.test' http://127.0.0.1/only-python >/dev/null
  curl -fsS -H 'Host: process.test' http://127.0.0.1/only-node >/dev/null
  page /websites/1/manage/log-files
  grep -q runtime-journal.log /tmp/page
  page '/websites/1/manage/log-content?file=access.log&lines=1'
  grep -q only-python /tmp/page
  if grep -q only-node /tmp/page; then return 1; fi
  page '/apps/2/manage/log-content?file=access.log'
  grep -q only-node /tmp/page
  if grep -q only-python /tmp/page; then return 1; fi
  page '/apps/1/manage/log-content?file=error.log'
  page '/websites/1/manage/log-content?file=runtime-journal.log'
  grep -q wsgi-log-proof /tmp/page
  page '/apps/2/manage/log-content?file=runtime-journal.log'
  if grep -q wsgi-log-proof /tmp/page; then return 1; fi
  page '/websites/1/manage/log-content?file=nginx-vhost.conf'
  grep -q 'server_name wsgi.test' /tmp/page
  page '/apps/2/manage/log-content?file=runtime-systemd-unit.conf'
  grep -q 'User=dcp2' /tmp/page
  if runuser -u deploycp-panel -- ls /var/log/deploycp/system/sites >/dev/null 2>&1; then return 1; fi
  if curl -fs -b /tmp/jar "$url/apps/1/manage/log-content?file=../access.log" >/dev/null; then return 1; fi
  echo 'PASS distinct access logs, UID-filtered journals and verified app unit'
  page /profile
  submit_job site.backup "$ref/manage/ops/backup"
  tar tzf "$(sql "SELECT file_path FROM platform_backups WHERE website_id=2 AND status='completed' ORDER BY id DESC LIMIT 1")" >/tmp/pm-entries
  if grep -Eq '^.deploycp/(managers|npm-cache)' /tmp/pm-entries;then return 1;fi
  echo 'PASS manager caches and sockets excluded from site archive'
  echo gunicorn > "$py/htdocs/requirements.txt"
  page /profile
  submit /apps/1/manage/runtime-settings "$app#runtime" -d 'process_manager=systemd'
  [[ $(sql "SELECT process_manager FROM platforms WHERE id=1") == systemd ]]
  grep -q 'python3.11-venv-.*/bin/python ' "/etc/systemd/system/$service.service"
  check_manager_http wsgi.test dcp1
  echo unavailable-dependency > "$py/htdocs/requirements.txt"
  page /profile
  submit /apps/1/manage/runtime-settings "$app#runtime" -d 'port=19103'
  [[ $(sql "SELECT port FROM platforms WHERE id=1") == 19101 ]]
  check_manager_http wsgi.test dcp1
  check_manager_http process.test dcp2
  echo 'PASS direct Python requirements, failed dependency edit and preserved apps'
}

check_varnish_shutdown() {
  [[ $(systemctl show varnish -p KillMode --value) == mixed ]]
  systemctl stop varnish
  [[ $(systemctl show varnish -p Result --value) == success ]]
  systemctl start varnish
  systemctl is-active --quiet varnish
  echo 'PASS clean Varnish shutdown and restart'
}

check_restore_reboot() {
  local web php backup archive sites=/home/deploycp-sites
  web="/platforms/$(printf website:1 | base64 | tr -d '=')"
  php="/platforms/$(printf website:2 | base64 | tr -d '=')"
  [[ $(cat "$sites/third.test/htdocs/version") == healthy ]]
  [[ $(mariadb -N -e 'SELECT n FROM dcp_sample.payload') == 456 ]]
  [[ $(runuser -u postgres -- psql -d dcp_sample -Atc 'SELECT n FROM payload') == 890 ]]
  [[ $(redis-cli -n 4 GET fixture) == after ]]
  [[ $(curl -fsS -H 'Host: third.test' http://127.0.0.1/) == go-fixture ]]
  echo 'PASS recovered app and databases after cold boot'
  page /profile
  submit_job site.backup "$web/manage/ops/backup"
  backup=$(sql "SELECT max(id) FROM platform_backups WHERE website_id=1 AND status='completed'")
  runuser -u firstuser -- sh -c 'echo changed > "$HOME/htdocs/index.html"'
  page /profile
  submit "$php/manage/ops/restore" "$php#backups" -d "scope=files&backup_id=$backup"
  [[ $(sql "SELECT state FROM operation_jobs WHERE kind='site.restore' ORDER BY id DESC LIMIT 1") == failed ]]
  [[ $(curl -fsS -H 'Host: second.test' http://127.0.0.1/) == 42 ]]
  page /profile
  submit_job site.restore "$web/manage/ops/restore" -d "backup_id=$backup"
  [[ $(curl -fsS -H 'Host: first.test' http://127.0.0.1/) == preserved ]]
  echo 'PASS foreign restore refused and original static restore contract retained'
  page /profile
  submit_job site.backup "$php/manage/ops/backup"
  backup=$(sql "SELECT max(id) FROM platform_backups WHERE website_id=2 AND status='completed'")
  runuser -u dcp2 -- sh -c 'echo changed > "$HOME/htdocs/index.php"'
  page /profile
  submit_job site.restore "$php/manage/ops/restore" -d "scope=files&backup_id=$backup"
  [[ $(curl -fsS -H 'Host: second.test' http://127.0.0.1/) == 42 ]]
  [[ $(stat -c %U "$sites/second.test/htdocs/index.php") == dcp2 ]]
  archive=$(sql "SELECT file_path FROM platform_backups WHERE id=$backup")
  [[ $archive == /var/lib/deploycp/panel-backups/*/*.tar.gz ]]
  python3 - "$archive" <<'CORRUPT'
import sys
with open(sys.argv[1], "r+b") as stream:
    stream.seek(-8, 2)
    byte = stream.read(1)[0]
    stream.seek(-8, 2)
    stream.write(bytes([byte ^ 1]))
CORRUPT
  runuser -u dcp2 -- sh -c 'echo keep > "$HOME/htdocs/sentinel"'
  page /profile
  submit "$php/manage/ops/restore" "$php#backups" -d "scope=files&backup_id=$backup"
  [[ $(sql "SELECT state FROM operation_jobs WHERE kind='site.restore' ORDER BY id DESC LIMIT 1") == failed ]]
  [[ $(cat "$sites/second.test/htdocs/sentinel") == keep && $(sql 'PRAGMA quick_check') == ok ]]
  [[ $(curl -fsS -H 'Host: second.test' http://127.0.0.1/) == 42 ]]
  echo 'PASS PHP restore, owner, corrupt archive refusal and panel consistency'
}

check_app_restore() {
  local ref=$1 dir=/home/deploycp-sites/third.test/htdocs unit=deploycp-app-third-test backup before broken
  sample_databases
  sql "UPDATE database_connections SET website_id=3;
    INSERT INTO redis_connections(label,host,port,db,website_id) VALUES('cache','127.0.0.1',6379,4,3);"
  redis-cli -n 4 SET fixture before >/dev/null
  redis-cli -n 4 SET $'binary-\xff' test EX 600 >/dev/null
  # Put more data into the backup than the panel's normal live heap.
  python3 - <<'REDIS' | redis-cli -n 4 --pipe >/tmp/redis-pipeline
import os,sys
sys.stdout.buffer.write(b"*2\r\n$6\r\nSELECT\r\n$1\r\n4\r\n")
for n in range(512):
    key=("bulk-%03d"%n).encode()
    sys.stdout.buffer.write(b"*3\r\n$3\r\nSET\r\n$8\r\n"+key+b"\r\n$65536\r\n"+os.urandom(65536)+b"\r\n")
REDIS
  [[ $(redis-cli -n 4 DBSIZE) == 514 ]]
  runuser -u dcp3 -- sh -c 'echo original > "$HOME/htdocs/version";echo keep > "$HOME/logs/demo"'
  page /profile
  submit_job site.backup "$ref/manage/ops/backup"
  backup=$(sql "SELECT max(id) FROM platform_backups WHERE website_id=3 AND status='completed'")
  [[ -n $backup ]]
  tar tzf "$(sql "SELECT file_path FROM platform_backups WHERE id=$backup")" >/tmp/entries
  [[ $(grep -c '^.deploycp-backup/databases/' /tmp/entries) == 2 ]]
  grep -q '^.deploycp-backup/redis/' /tmp/entries
  tar xOzf "$(sql "SELECT file_path FROM platform_backups WHERE id=$backup")" "$(grep '^.deploycp-backup/redis/' /tmp/entries)" |
    python3 -c 'import base64,json,sys
entries=json.load(sys.stdin)
assert len({e["key"] for e in entries if e["key"].startswith("bulk-")})==512
assert any(base64.b64decode(e.get("key_base64",""))==b"binary-\xff" and 0<e["ttl_millis"]<=600000 for e in entries)
assert any(e["key"]=="fixture" and e["ttl_millis"]==0 for e in entries)'
  [[ $(redis-cli -n 4 DBSIZE) == 514 ]]
  echo "Controller peak through 32 MiB backup (KiB): $(awk '/^VmHWM:/{print $2}' /proc/$(systemctl show deploycp -p MainPID --value)/status)"
  redis-cli -n 4 --scan --pattern 'bulk-*' | xargs -r redis-cli -n 4 DEL >/dev/null
  echo "PASS binary Redis keys, expiry and persistent values in backup"
  redis-cli -n 4 SET fixture after >/dev/null
  mariadb -e 'UPDATE dcp_sample.payload SET n=456'
  runuser -u postgres -- psql -d dcp_sample -c 'UPDATE payload SET n=890'
  runuser -u dcp3 -- sh -c 'echo current > "$HOME/htdocs/version";echo current > "$HOME/logs/demo"'
  before=$(systemctl show -p MainPID --value "$unit")
  page /profile
  submit_job site.restore "$ref/manage/ops/restore" -d "scope=files&backup_id=$backup"
  [[ $(cat "$dir/version") == original && $(cat "$dir/../logs/demo") == current && -x $dir/server ]]
  [[ $(stat -c %U "$dir/server") == dcp3 && $(systemctl show -p MainPID --value "$unit") != "$before" ]]
  [[ $(curl -fsS -H 'Host: third.test' http://127.0.0.1/) == go-fixture ]]
  echo 'PASS restored app files and restarted service under site UID'
  runuser -u dcp3 -- mv "$dir/server" "$dir/missing"
  page /profile
  submit_job site.backup "$ref/manage/ops/backup"
  broken=$(sql "SELECT max(id) FROM platform_backups WHERE website_id=3 AND status='completed'")
  runuser -u dcp3 -- mv "$dir/missing" "$dir/server"
  runuser -u dcp3 -- sh -c 'echo healthy > "$HOME/htdocs/version"'
  page /profile
  submit "$ref/manage/ops/restore" "$ref#backups" -d "scope=files&backup_id=$broken"
  [[ $(sql "SELECT state FROM operation_jobs WHERE kind='site.restore' ORDER BY id DESC LIMIT 1") == failed ]]
  [[ $(cat "$dir/version") == healthy && -x $dir/server && ! -e $dir/missing ]]
  systemctl is-active --quiet "$unit"
  [[ $(curl -fsS -H 'Host: third.test' http://127.0.0.1/) == go-fixture ]]
  echo 'PASS failed startup reverted to previous app and working listener'
  systemctl stop "$unit"
  page /profile
  submit "$ref/manage/ops/restore" "$ref#backups" -d "scope=files&backup_id=$backup"
  [[ $(systemctl show -p ActiveState --value "$unit") == inactive && $(cat "$dir/version") == healthy ]]
  [[ $(mariadb -N -e 'SELECT n FROM dcp_sample.payload') == 456 ]]
  [[ $(runuser -u postgres -- psql -d dcp_sample -Atc 'SELECT n FROM payload') == 890 ]]
  [[ $(redis-cli -n 4 GET fixture) == after ]]
  [[ $(sql "SELECT count(*) FROM platform_backups WHERE website_id=3 AND kind='pre-restore-files' AND status='completed'") -ge 2 ]]
  [[ $(redis-cli -n 4 DBSIZE) == 2 ]]
  systemctl is-active --quiet varnish
  systemctl is-active --quiet fail2ban
  check_varnish_shutdown
  cat /proc/sys/kernel/random/boot_id >/root/restore-boot-id
  echo 'PASS stopped app stayed stopped and MariaDB, PostgreSQL and Redis retained later data'
}

check_separate_provision() {
  local sites=/home/deploycp-sites web php app resp
  web="/platforms/$(printf website:1 | base64 | tr -d '=')"
  php="/platforms/$(printf website:2 | base64 | tr -d '=')"
  app="/platforms/$(printf website:3 | base64 | tr -d '=')"
  stat -c '%U %a %n' /home "$sites" /usr/local/bin/deploycp-rshell
  getent group deploycp-site-users
  page /profile
  submit_job site.provision /platforms -d 'create_kind=static&application_domain=first.test&site_username=firstuser&site_password=Long-Test-Only-123'
  runuser -u firstuser -- sh -c "echo preserved > $sites/first.test/htdocs/index.html"
  sleep 0.3
  [[ $(curl -fsS -H 'Host: first.test' http://127.0.0.1/) == preserved ]]
  page /profile
  submit /platforms /platforms/new -d 'create_kind=static&application_domain=first.test&site_username=collision'
  ! id collision
  mkdir "$sites/existing.test"
  echo kept >"$sites/existing.test/old"
  page /profile
  submit /platforms /platforms/new -d 'create_kind=static&application_domain=existing.test&site_username=existing'
  [[ $(cat "$sites/existing.test/old") == kept ]]
  page /profile
  submit /platforms /platforms/new -d 'create_kind=static&application_domain=blocked.test&site_username=www-data'
  [[ ! -e $sites/blocked.test ]]
  echo 'server { listen 80; server_name conflict.test; }' >/etc/nginx/sites-enabled/conflict.conf
  page /profile
  submit /platforms /platforms/new -d 'create_kind=static&application_domain=conflict.test&site_username=collision'
  [[ ! -e $sites/conflict.test && $(sql 'select count(*) from platforms') == 1 ]]
  ! id collision
  rm /etc/nginx/sites-enabled/conflict.conf
  page /profile
  submit /platforms "$php" -d 'create_kind=php&application_domain=second.test&php_version=8.2'
  runuser -u dcp2 -- sh -c "echo '<?php echo 6*7;' > $sites/second.test/htdocs/index.php"
  sleep 1
  [[ $(curl -fsS -H 'Host: second.test' http://127.0.0.1/) == 42 ]]
  echo "PASS static, PHP, account and vhost collision rollback"
  page /profile
  submit /platforms "$app" -d 'create_kind=binary&application_domain=third.test'
  install -m755 -o dcp3 /lab/http-fixture "$sites/third.test/htdocs/server"
  sleep 0.3
  [[ $(curl -s -o /dev/null -w '%{http_code}' -H 'Host: third.test' http://127.0.0.1/server) == 503 ]]
  page /profile
  submit /websites/3/manage/create-app "$app#runtime" -d "port=19003&binary_path=$sites/third.test/htdocs/missing"
  [[ $(sql "select type from platforms where id=3") == static && ! -e /etc/systemd/system/deploycp-app-third-test.service ]]
  page /profile
  submit /websites/3/manage/create-app "$app#runtime" -d "port=19003&binary_path=$sites/third.test/htdocs/server"
  [[ $(sql "select type from platforms where id=3") == proxy ]]
  [[ $(ps -o user= -p "$(systemctl show -p MainPID --value deploycp-app-third-test)") == dcp3 ]]
  sleep 0.3
  [[ $(curl -fsS -H 'Host: third.test' http://127.0.0.1/) == go-fixture ]]
  sleep 0.3
  [[ $(curl -fsS -H 'Host: first.test' http://127.0.0.1/) == preserved ]]
  echo "PASS runtime rollback, site identity and HTTP proxy"
  if [[ $mode == separate-provision ]];then
    apt-get install -y --no-install-recommends nodejs >/tmp/dcp-log 2>&1
    local before
    before=$(systemctl show -p MainPID --value deploycp-app-third-test)
    if runuser -u dcp3 -- /opt/deploycp/bin/deploycp runtime restart --platform 3; then return 1; fi
    [[ $(systemctl show -p MainPID --value deploycp-app-third-test) == "$before" ]]
    (cd "$sites/third.test/htdocs" && /usr/local/bin/deploycp runtime restart)
    [[ $(systemctl show -p MainPID --value deploycp-app-third-test) != "$before" ]]
    echo '127.0.0.1 third.test' >>/etc/hosts
    DEPLOYCP_PLATFORM=third.test /usr/local/bin/deploycp health-check | grep -F '[OK] platform 3'
    /usr/local/bin/deploycp reconcile-managed --platform 3
    [[ $(curl -fsS -H 'Host: third.test' http://127.0.0.1/) == go-fixture ]]
    page /profile
    echo 'PASS restricted CLI restart, health, repair and tenant refusal'
  fi
  if [[ $mode == separate-restore ]]; then check_app_restore "$app"; return; fi
  if [[ $mode == separate-access ]]; then check_aliases; check_additional_ssh; check_web_rules; check_managed_general; check_cache_rules; check_panel_domain; return;fi
  check_managed_ssl "$web" "/platforms/$(printf app:3 | base64 | tr -d '=')"
}

check_managed_ssl() {
  local web=$1 app=$2 cert key
  page /profile
  submit_job certificate /websites/1/manage/ssl/self-signed
  sleep 0.4
  cert=$(sql "select cert_path from ssl_certificates where domain='first.test'")
  key=$(sql "select key_path from ssl_certificates where domain='first.test'")
  [[ -f $cert && $(stat -c %U:%a "$key") == root:600 ]]
  if runuser -u deploycp-panel -- test -r "$key"; then return 1; fi
  [[ $(curl --cacert "$cert" --resolve first.test:443:127.0.0.1 -fsS https://first.test/) == preserved ]]
  page /profile
  submit /apps/3/manage/ssl/self-signed "$app#ssl" -d domain=first.test
  [[ $(sql 'select count(*) from ssl_certificates') == 1 ]]
  page /profile
  submit /apps/3/manage/ssl/self-signed "$app#ssl" -d domain=third.test
  sleep 0.3
  [[ $(curl --resolve third.test:443:127.0.0.1 -kfsS https://third.test/) == go-fixture ]]
  openssl req -x509 -nodes -newkey rsa:2048 -days 2 -subj /CN=first.test -addext subjectAltName=DNS:first.test -keyout /tmp/first.key -out /tmp/first.crt 2>/dev/null
  page /profile
  submit /websites/1/manage/ssl/import "$web#ssl" --data-urlencode "private_key@$key" --data-urlencode certificate@/tmp/first.crt
  [[ $(sql 'select cert_path from ssl_certificates where id=1') == "$cert" ]]
  [[ $(curl --cacert "$cert" --resolve first.test:443:127.0.0.1 -fsS https://first.test/) == preserved ]]
  page /profile
  submit /websites/1/manage/ssl/import "$web#ssl" --data-urlencode private_key@/tmp/first.key --data-urlencode certificate@/tmp/first.crt
  sleep 0.4
  [[ ! -e $key && $(curl --cacert /tmp/first.crt --resolve first.test:443:127.0.0.1 -fsS https://first.test/) == preserved ]]
  # Offline stand-in verifies the challenge URL and outputs local material.
  mv /usr/bin/certbot /usr/bin/certbot.lab
  cat >/usr/bin/certbot <<'MOCK'
#!/bin/bash
set -eu
[[ "$*" == *'--webroot -w /var/lib/deploycp/acme '* ]]
case "$*" in
  *'--cert-name dcp-1 -d first.test') name=dcp-1 ;;
  *'--cert-name dcp-1-san-'*' -d first.test -d alt.first.test')
    name=$(printf 'first.test\nalt.first.test' | sha256sum | cut -c1-32)
    name=dcp-1-san-$name ;;
  *) exit 1 ;;
esac
path=/var/lib/deploycp/registry/acme/live/$name
mkdir -p "$path" /var/lib/deploycp/acme/.well-known/acme-challenge
echo test >/var/lib/deploycp/acme/.well-known/acme-challenge/offline
[[ $(curl -fsS -H 'Host: first.test' http://127.0.0.1/.well-known/acme-challenge/offline) == test ]]
if [[ $name == dcp-1 ]]; then
  cp /tmp/first.crt "$path/fullchain.pem"
  cp /tmp/first.key "$path/privkey.pem"
else
  [[ $(curl -fsS -H 'Host: alt.first.test' http://127.0.0.1/.well-known/acme-challenge/offline) == test ]]
  openssl req -x509 -nodes -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -keyout "$path/privkey.pem" -out "$path/fullchain.pem" -days 3 -subj /CN=first.test -addext subjectAltName=DNS:first.test,DNS:alt.first.test 2>/dev/null
fi
echo "$name" >>/tmp/cert-calls
MOCK
  chmod 755 /usr/bin/certbot
  page /profile
  submit /websites/1/manage/ssl/letsencrypt "$web#ssl"
  page /profile
  submit /websites/1/manage/ssl/1/renew "$web#ssl"
  [[ $(wc -l </tmp/cert-calls) == 2 ]]
  page /profile
  submit /websites/1/manage/domain "$web#domains" -d domain=alt.first.test
  sleep 0.5
  page /profile
  submit /websites/1/manage/ssl/1/renew "$web#ssl"
  sleep 0.5
  local altcert altid
  altcert=$(sql 'select cert_path from ssl_certificates where id=1')
  altid=$(sql "select id from website_domains where domain='alt.first.test'")
  [[ -n $altid && $(curl --cacert "$altcert" --resolve alt.first.test:443:127.0.0.1 -fsS https://alt.first.test/) == preserved ]]
  page /profile
  submit "/websites/1/manage/domain/$altid/delete" "$web#domains"
  page /profile
  submit /websites/1/manage/ssl/1/renew "$web#ssl"
  [[ $(wc -l </tmp/cert-calls) == 4 && $(tail -1 /tmp/cert-calls) == dcp-1 ]]
  sleep 0.4
  [[ $(curl --cacert /tmp/first.crt --resolve first.test:443:127.0.0.1 -fsS https://first.test/) == preserved ]]
  echo 'PASS offline certificate expansion and renewal after removing an alias'
  mv /usr/bin/certbot.lab /usr/bin/certbot
  page /profile
  submit /websites/1/manage/ssl/1/delete "$web#ssl"
  [[ $(sql 'select count(*) from ssl_certificates where id=1') == 0 ]]
  sleep 0.3
  [[ $(curl -fsS -H 'Host: first.test' http://127.0.0.1/) == preserved ]]
  echo "PASS site and app TLS, rejected mismatches, import, offline issue, renewal and removal"
  check_managed_git
}

check_managed_git() {
  local web dir=/home/deploycp-sites/git.test/htdocs repo=https://source.test:19444/repo.git
  web="/platforms/$(printf website:4 | base64 | tr -d '=')"
  echo '127.0.0.1 source.test' >>/etc/hosts
  openssl req -x509 -nodes -newkey rsa:2048 -days 1 -subj /CN=source.test -addext subjectAltName=DNS:source.test -keyout /tmp/source.key -out /usr/local/share/ca-certificates/lab.crt 2>/dev/null
  update-ca-certificates >/dev/null
  mkdir /tmp/origin
  git -C /tmp/origin init -b main
  echo one >/tmp/origin/index.html
  git -C /tmp/origin add index.html
  git -C /tmp/origin -c user.email=test@example.invalid -c user.name=Fixture commit -m first
  git -C /tmp/origin update-server-info
  echo 'server { listen 127.0.0.1:19444 ssl; server_name source.test; ssl_certificate /usr/local/share/ca-certificates/lab.crt; ssl_certificate_key /tmp/source.key; location /repo.git/ { alias /tmp/origin/.git/; } }' >/etc/nginx/sites-enabled/source.conf
  systemctl reload nginx
  page /profile
  submit /platforms "$web" -d 'create_kind=static&application_domain=git.test'
  page /profile
  submit /websites/4/manage/domain "$web#domains" -d domain=also.git.test
  page /profile
  submit /websites/4/manage/site-user "$web#ssh" -d 'username=giteditor&password=Private-Lab-Only-38'
  page /profile
  submit "$web/manage/ops/deploy-config" "$web#git-deploy" -d "repo_url=$repo&branch=main&deploy_command=unsupported"
  [[ $(sql 'select count(*) from platform_deploy_configs') == 0 ]]
  page /profile
  submit "$web/manage/ops/deploy-config" "$web#git-deploy" -d "repo_url=$repo&branch=main&deploy_config_action=save_deploy"
  [[ $(sql 'select last_deploy_status from platform_deploy_configs where website_id=4') == success ]]
  [[ $(stat -c %U "$dir/index.html") == dcp4 ]]
  [[ $(curl -fsS -H 'Host: git.test' http://127.0.0.1/) == one ]]
  [[ $(curl -s -H 'Host: git.test' -o /dev/null -w '%{http_code}' http://127.0.0.1/.git/config) == 403 ]]
  echo two >/tmp/origin/index.html
  git -C /tmp/origin -c user.email=test@example.invalid -c user.name=Fixture commit -am second
  git -C /tmp/origin update-server-info
  page /profile
  submit_job git.deploy "$web/manage/ops/deploy" -d branch=main
  [[ $(curl -fsS -H 'Host: git.test' http://127.0.0.1/) == two ]]
  runuser -u giteditor -- test -w "$dir/index.html"
  [[ $(curl -fsS -H 'Host: also.git.test' http://127.0.0.1/) == two ]]
  echo 'PASS alias routing and shared access after Git tree replacement'
  if [[ $mode == separate-provision ]]; then
    DEPLOYCP_BRANCH=main /usr/local/bin/deploycp deploy --platform git.test
    [[ $(stat -c %U "$dir/index.html") == dcp4 ]]
    [[ $(curl -fsS -H 'Host: git.test' http://127.0.0.1/) == two ]]
    echo 'PASS CLI Git sync with restricted site worker'
  fi
  runuser -u dcp4 -- sh -c "echo local > $dir/index.html"
  page /profile
  submit "$web/manage/ops/deploy" "$web#git-deploy" -d branch=main
  [[ $(sql 'select last_deploy_status from platform_deploy_configs where website_id=4') == failed ]]
  [[ $(cat "$dir/index.html") == local ]]
  [[ $(curl -fsS -H 'Host: first.test' http://127.0.0.1/) == preserved ]]
  echo "PASS isolated HTTPS Git sync, fast-forward, site ownership, denied hooks and preserved local edits"
  check_more_runtimes
}

check_more_runtimes() {
  local ref name id ver port dir kind
  ref="/platforms/$(printf website:3 | base64 | tr -d '=')"
  mv /etc/nginx/sites-enabled/dcp-3.conf /tmp/expected
  page /profile
  submit "$ref/manage/ops/repair" "$ref#repair"
  cmp /tmp/expected /etc/nginx/sites-enabled/dcp-3.conf
  echo '# operator change' >>/etc/nginx/sites-enabled/dcp-3.conf
  page /profile
  submit "$ref/manage/ops/repair" "$ref#repair"
  grep -q 'operator change' /etc/nginx/sites-enabled/dcp-3.conf
  mv /tmp/expected /etc/nginx/sites-enabled/dcp-3.conf
  if runuser -u dcp2 -- cat /home/deploycp-sites/first.test/htdocs/index.html; then return 1; fi
  echo 'PASS missing vhost repair, retained operator edits and separate home permissions'
  for kind in node python; do
    if [[ $kind == node ]]; then id=5; name=node; ver=node18; port=19005; else id=6; name=python3; ver=python3.11; port=19006; fi
    dir=/var/lib/deploycp/runtimes/$kind/$ver/bin
    mkdir -p "$dir"
    if [[ $mode != separate-life ]]; then ln -s "/usr/bin/$name" "$dir/$name"; fi
    ref="/platforms/$(printf "website:%s" "$id" | base64 | tr -d '=')"
    page /profile
    submit /platforms "$ref" -d "create_kind=$kind&runtime_version=$ver&application_domain=$kind.test"
    dir=/home/deploycp-sites/$kind.test/htdocs
    if [[ $kind == node ]]; then
      echo 'require("http").createServer((r,s)=>s.end("node")).listen(Number(process.env.PORT),"127.0.0.1")' > "$dir/index.js"
    else
      echo 'import http.server as h, os
h.HTTPServer(("127.0.0.1",int(os.environ["PORT"])),h.SimpleHTTPRequestHandler).serve_forever()' >"$dir/app.py"
      echo python >"$dir/index.html"
    fi
    page /profile
    submit "/websites/$id/manage/create-app" "$ref#runtime" -d "port=$port&cpu_quota=50&max_memory=128M"
    sleep 0.5
    [[ $(systemctl show --value --property=User "deploycp-app-$kind-test") == "dcp$id" ]]
    [[ $(curl -fsS -H "Host: $kind.test" http://127.0.0.1/) == "$kind" ]]
    echo "PASS $kind runtime with managed interpreter and site UID"
  done
  page '/settings?tab=ports'
  for port in 19003 19005 19006; do
    sed -n "/127\.0\.0\.1:$port</,/<\\/article>/p" /tmp/page | grep -E '<span>Disk</span><strong>[1-9]' >/dev/null
  done
  echo 'PASS nonzero binary, Node and Python working directory sizes through the panel'
  check_virtual_ftp
}

check_virtual_ftp() {
  local web path first
  web="/platforms/$(printf website:1 | base64 | tr -d '=')"
  path=/websites/1/manage/ftp-users
  page /profile
  submit "$path" "$web#ftp" -d 'username=labvirtual&password=Virtual-Only-123'
  [[ $(sql 'select count(*) from ftp_users where website_id=1') == 1 ]]
  if getent passwd labvirtual; then return 1; fi
  sleep 1
  [[ $(ftps_get labvirtual:Virtual-Only-123 index.html) == preserved ]]
  first=$(stat -c %i /var/lib/deploycp/registry/ftp.passwd)
  page /profile
  [[ $(curl -s -o /dev/null -b /tmp/jar -w '%{http_code}' --data-urlencode "_csrf=$(field _csrf)" -d 'password=Invalid-Other-123' "$url/websites/2/manage/ftp-users/1/password") == 404 ]]
  [[ $(stat -c %i /var/lib/deploycp/registry/ftp.passwd) == "$first" ]]
  page /profile
  submit "$path/1/password" "$web#ftp" -d 'password=Changed-Only-123'
  [[ $(ftps_get labvirtual:Changed-Only-123 index.html) == preserved ]]
  page /profile
  submit "$path/1/delete" "$web#ftp"
  [[ $(sql 'select count(*) from ftp_users') == 0 && ! -s /var/lib/deploycp/registry/ftp.passwd ]]
  [[ $(curl -fsS -H 'Host: first.test' http://127.0.0.1/) == preserved ]]
  echo "PASS virtual FTP login, cross-site denial, password rotation and deletion without Unix account changes"
  page /profile
  submit_job site.backup "$web/manage/ops/backup"
  [[ $(sql 'select status from platform_backups where id=1') == completed ]]
  local root=/home/deploycp-sites/first.test/htdocs other
  other="/platforms/$(printf website:2 | base64 | tr -d '=')"
  runuser -u firstuser -- sh -c "echo edited >$root/index.html"
  page /profile
  submit "$other/manage/ops/restore" "$other#backups" -d backup_id=1
  [[ $(cat "$root/index.html") == edited ]]
  [[ $(curl -fsS -H 'Host: second.test' http://127.0.0.1/) == 42 ]]
  page /profile
  submit_job site.restore "$web/manage/ops/restore" -d backup_id=1
  [[ $(sql "select count(*) from platform_backups where kind='pre-restore-files' and status='completed'") == 1 ]]
  [[ $(curl -fsS -H 'Host: first.test' http://127.0.0.1/) == preserved ]]
  [[ $(stat -c %U "$root/index.html") == firstuser ]]
  echo "PASS file-only restore under site UID, foreign backup denial and pre-restore snapshot"
  check_private_git
}

check_private_git() {
  local web dir=/home/deploycp-sites/private.test/htdocs
  web="/platforms/$(printf website:7 | base64 | tr -d '=')"
  useradd -m -s /bin/sh git
  install -d -o git -g git -m700 /home/git/.ssh
  cp -a /tmp/origin/.git /home/git/fixture.git
  chown -R git:git /home/git/fixture.git
  systemctl start ssh
  page /profile
  submit /platforms "$web" -d 'create_kind=static&application_domain=private.test'
  page /profile
  submit "$web/manage/ops/deploy-config" "$web#git-deploy" -d 'repo_url=git@source.test:fixture.git&branch=main&deploy_key_action=generate'
  local pub
  pub=$(sql 'select deploy_key_public from platform_deploy_configs where website_id=7')
  [[ $pub == ssh-ed25519* ]]
  printf 'restrict,command="git-upload-pack /home/git/fixture.git" %s\n' "$pub" >/home/git/.ssh/authorized_keys
  chown git:git /home/git/.ssh/authorized_keys
  page /profile
  submit "$web/manage/ops/deploy" "$web#git-deploy" -d branch=main
  [[ ! -e $dir/index.html && $(sql 'select last_deploy_status from platform_deploy_configs where website_id=7') == failed ]]
  echo "source.test $(cat /etc/ssh/ssh_host_ed25519_key.pub)" >/etc/ssh/ssh_known_hosts
  page /profile
  submit "$web/manage/ops/deploy" "$web#git-deploy" -d branch=main
  [[ $(sql 'select last_deploy_status from platform_deploy_configs where website_id=7') == success ]]
  [[ $(curl -fsS -H 'Host: private.test' http://127.0.0.1/) == two ]]
  [[ ! -e $dir/../.deploycp/deploy/id_deploy ]]
  echo "PASS private Git fetch, unknown host refusal and pinned SSH with ephemeral deploy key"
  check_runtime_git
}

check_runtime_git() {
  local web repo=https://source.test:19444/repo.git
  web="/platforms/$(printf website:8 | base64 | tr -d '=')"
  git -C /tmp/origin switch -c runtime
  echo 'import http.server as h, os
h.HTTPServer(("127.0.0.1",int(os.environ["PORT"])),h.SimpleHTTPRequestHandler).serve_forever()' >/tmp/origin/app.py
  git -C /tmp/origin add app.py
  git -C /tmp/origin -c user.email=test@example.invalid -c user.name=Fixture commit -m working
  git -C /tmp/origin update-server-info
  page /profile
  submit /platforms "$web" -d 'create_kind=python&runtime_version=python3.11&application_domain=rollback.test'
  page /profile
  submit "$web/manage/ops/deploy-config" "$web#git-deploy" -d "repo_url=$repo&branch=runtime&deploy_config_action=save_deploy"
  [[ $(sql 'select last_deploy_status from platform_deploy_configs where website_id=8') == success ]]
  page /profile
  submit /websites/8/manage/create-app "$web#runtime" -d 'port=19006'
  [[ $(sql 'select type from platforms where id=8') == static ]]
  page /profile
  submit /websites/8/manage/create-app "$web#runtime" -d 'port=19008'
  sleep 0.4
  [[ $(curl -fsS -H 'Host: rollback.test' http://127.0.0.1/) == two ]]
  echo 'raise SystemExit(1)' >/tmp/origin/app.py
  git -C /tmp/origin -c user.email=test@example.invalid -c user.name=Fixture commit -am broken
  git -C /tmp/origin update-server-info
  page /profile
  submit "$web/manage/ops/deploy-config" "$web#git-deploy" -d "repo_url=$repo&branch=runtime&restart_after_deploy=on&deploy_config_action=save_deploy"
  [[ $(sql 'select last_deploy_status from platform_deploy_configs where website_id=8') == failed ]]
  sleep 1
  [[ $(curl -fsS -H 'Host: rollback.test' http://127.0.0.1/) == two ]]
  [[ $(curl -fsS -H 'Host: python.test' http://127.0.0.1/) == python ]]
  echo "PASS occupied port refusal and rollback to a working runtime after failed Git restart"
  local archive file
  archive=$(bash "$core/scripts/linux/backup.sh")
  [[ $(stat -c %a "$archive") == 600 ]]
  tar -tzf "$archive" >/tmp/managed-files
  for file in etc/systemd/system/deploycp-app-rollback-test.service etc/php/8.2/fpm/pool.d/dcp-2.conf etc/proftpd/conf.d/deploycp-virtual.conf var/lib/deploycp/registry/dcp-3.json etc/nginx/sites-enabled/dcp-3.conf; do
    grep -Fxq "$file" /tmp/managed-files
  done
  tar -Oxzf "$archive" var/lib/deploycp/db/deploycp.sqlite >/tmp/managed.sqlite
  [[ $(sqlite3 /tmp/managed.sqlite 'PRAGMA quick_check') == ok ]]
  echo "PASS private host backup with managed services, registry, vhosts and valid SQLite snapshot"
}

check_managed_edits() {
  local first php app runtime site=/home/deploycp-sites
  first="/platforms/$(printf website:1 | base64 | tr -d '=')"
  php="/platforms/$(printf website:2 | base64 | tr -d '=')"
  app="/platforms/$(printf app:6 | base64 | tr -d '=')"
  runtime="/platforms/$(printf website:6 | base64 | tr -d '=')"
  page /profile
  submit /websites/1 "$first" -d 'name=renamed&type=static&enabled=on'
  [[ $(sql 'select name from platforms where id=1') == renamed ]]
  page /profile
  submit /websites/1 "$first" -d "name=bad&type=static&root_path=$site/second.test/htdocs"
  [[ $(sql 'select name from platforms where id=1') == renamed ]]
  page "$first#vhost"
  original_revision=$(field revision)
  [[ $original_revision =~ ^[0-9]+$ ]]
  submit /websites/1/manage/vhost "$first#vhost" -d "revision=$original_revision" --data-urlencode 'directives=gzip on;'
  grep -q 'gzip on;' /etc/nginx/sites-enabled/dcp-1.conf
  page "$first#vhost"
  [[ $(field revision) != "$original_revision" ]]
  submit /websites/1/manage/vhost "$first#vhost" -d "revision=$original_revision" --data-urlencode 'directives=etag on;'
  [[ $(sql 'SELECT custom_directives FROM platforms WHERE id=1') == 'gzip on;' ]]
  page "$first#vhost"
  submit /websites/1/manage/vhost "$first#vhost" -d "revision=$(field revision)" --data-urlencode 'directives=include foo;'
  [[ $(sql 'SELECT custom_directives FROM platforms WHERE id=1') == 'gzip on;' ]]
  page "$first#vhost"
  submit /websites/1/manage/upload-limit "$first#vhost" -d "revision=$(field revision)" -d client_max_body_size=22M
  grep -q 'gzip on;' /etc/nginx/sites-enabled/dcp-1.conf
  echo 'PASS validated vhost edits, invalid directive refusal and preservation'
  grep -q 'client_max_body_size 22M;' /etc/nginx/sites-enabled/dcp-1.conf
  page /profile
  submit /websites/1/toggle "$first" -d enabled=0
  sleep 0.5
  [[ $(curl -s -o /dev/null -w '%{http_code}' -H 'Host: first.test' http://127.0.0.1/) == 503 ]]
  page /profile
  submit /websites/1 "$first" -d 'name=bad&domains=second.test'
  [[ $(sql 'select name from platforms where id=1') == renamed ]]
  page /profile
  submit /websites/1 "$first" -d 'name=maintenance'
  [[ $(sql "select count(*) from platforms where id=1 and name='maintenance' and enabled=0") == 1 ]]
  page /profile
  submit /websites/1/toggle "$first" -d enabled=on
  sleep 0.5
  [[ $(curl -fsS -H 'Host: first.test' http://127.0.0.1/) == preserved ]]
  page /profile
  submit /websites/2/manage/php-settings "$php#runtime" -d 'php_version=8.2&memory_limit=112M'
  echo '<?php echo ini_get("memory_limit");' > "$site/second.test/htdocs/limit.php"
  sleep 1
  [[ $(curl -fsS -H 'Host: second.test' http://127.0.0.1/limit.php) == 112M ]]
  page /profile
  submit /websites/2/manage/php-settings "$php#runtime" -d 'php_version=8.2&memory_limit=113M&additional_directives=display_errors=on'
  [[ $(curl -fsS -H 'Host: second.test' http://127.0.0.1/limit.php) == 112M ]]
  echo "PASS site rename, ownership guard, maintenance, upload limit and isolated PHP pool tuning"
  runtime_action python remove python3.11 400
  runtime_action python add python3.11 400
  page /profile
  submit /websites/6/manage/platform-runtime "$runtime#runtime" -d 'runtime_version=python3.11.2'
  [[ $(sql 'select shell_runtime_version from platforms where id=6') == python3.11.2 ]]
  page /profile
  submit /apps/6/manage/runtime-settings "$app#runtime" -d 'runtime_version=python3.11.2&port=19016&cpu_quota=25&max_memory=96M'
  [[ $(sql 'select port from platforms where id=6') == 19016 ]]
  [[ $(systemctl show -p MemoryMax --value deploycp-app-python-test) == 100663296 ]]
  [[ $(systemctl show -p CPUQuotaPerSecUSec --value deploycp-app-python-test) == 250ms ]]
  page /profile
  submit /apps/6 "$app" -d 'name=pyedited&entry_point=app.py&port=19016&enabled=on&env_vars=LAB_CHECK=present'
  [[ $(sql 'select name from platforms where id=6') == pyedited ]]
  [[ $(stat -c %a /var/lib/deploycp/registry/dcp-6.env) == 600 ]]
  grep -q 'LAB_CHECK=present' "/proc/$(systemctl show --value -p MainPID deploycp-app-python-test)/environ"
  page /profile
  submit /apps/6 "$app" -d 'name=partial&port=19016'
  [[ $(sql 'select name from platforms where id=6') == partial ]]
  grep -q 'LAB_CHECK=present' "/proc/$(systemctl show --value -p MainPID deploycp-app-python-test)/environ"
  page /profile
  submit /apps/6 "$app" -d 'name=bad&entry_point=missing.py&port=19017&enabled=on'
  sleep 1
  [[ $(sql 'select name from platforms where id=6') == partial && $(sql 'select port from platforms where id=6') == 19016 ]]
  [[ $(curl -fsS -H 'Host: python.test' http://127.0.0.1/) == python ]]
  [[ $(curl -fsS -H 'Host: first.test' http://127.0.0.1/) == preserved ]]
  echo "PASS app upgrade, CPU, memory, port, environment and failed startup rollback"
}

check_managed_removal() {
  local ref site=/home/deploycp-sites archive=/home/deploycp-sites/.retired unit=/etc/systemd/system/deploycp-app-python-test.service
  ref="/platforms/$(printf website:6 | base64 | tr -d '=')"
  systemctl stop deploycp-app-python-test
  page /profile
  submit /apps/6 "/platforms/$(printf app:6 | base64 | tr -d '=')" -d 'name=bad&port=19016'
  [[ $(sql 'select name from platforms where id=6') == partial ]]
  if systemctl is-active --quiet deploycp-app-python-test; then return 1; fi
  systemctl start deploycp-app-python-test
  cp "$unit" /tmp/original-unit
  echo '# operator edit' >>"$unit"
  page /profile
  submit /apps/6/delete /platforms -d "confirm_domain=python.test&backups=keep"
  [[ $(sql 'select count(*) from platforms where id=6') == 1 && -d $site/python.test ]]
  grep -q 'operator edit' "$unit"
  cp /tmp/original-unit "$unit"
  systemctl daemon-reload
  page /profile
  submit /websites/6/manage/delete-app "$ref#runtime"
  [[ $(sql 'select type from platforms where id=6') == static && -f $site/python.test/htdocs/app.py ]]
  [[ ! -e $unit && ! -e /var/lib/deploycp/registry/dcp-6.env ]]
  sleep 0.4
  [[ $(curl -s -H 'Host: python.test' -o /dev/null -w '%{http_code}' http://127.0.0.1/app.py) == 503 ]]
  page /profile
  submit /websites/6/manage/create-app "$ref#runtime" -d port=19016
  sleep 0.5
  [[ $(curl -fsS -H 'Host: python.test' http://127.0.0.1/) == python ]]
  # A wrapper can outlive its cron.d entry after interrupted job removal.
  local wrapper
  [[ -d /var/lib/deploycp/cron ]] || mkdir -m 0755 /var/lib/deploycp/cron
  wrapper=$(mktemp /var/lib/deploycp/cron/deploycp-website-6-XXXXXXXX.sh)
  page /profile
  submit /apps/6/delete /platforms -d "confirm_domain=python.test&backups=keep"
  [[ -f $wrapper && -f $unit && -d $site/python.test ]]
  unlink "$wrapper"
  page /profile
  submit /apps/6/delete /platforms -d "confirm_domain=python.test&backups=keep"
  [[ $(sql 'select count(*) from platforms where id=6') == 0 && ! -e $site/python.test ]]
  [[ ! -e $unit && ! -e $archive/dcp-6 && ! -e /etc/nginx/sites-enabled/dcp-6.conf ]]
  [[ $(stat -c %a "$archive") == 700 ]]
  [[ ! -e /var/lib/deploycp/registry/dcp-6.json.retired && ! -e /var/lib/deploycp/registry/dcp-6.json.purge ]]
  # The host default Python version stays protected even without a site.
  runtime_action python remove python3.11.2 400
  runtime_action node add node18.20 200
  runtime_action node default node18.20 200
  runtime_action node remove node18.20 400
  runtime_action node default node18 200
  [[ $(readlink /usr/local/bin/node) == "/var/lib/deploycp/runtimes/node/node18/bin/node" ]]
  runtime_action node default system 200
  [[ ! -L /usr/local/bin/node ]]
  [[ $(curl -fsS -H 'Host: node.test' http://127.0.0.1/) == node ]]
  echo 'PASS guarded runtime defaults, reset and unchanged app runtime'
  runtime_action node remove node18.20 200
  [[ ! -e /var/lib/deploycp/runtimes/node/node18.20 ]]
  page /profile
  submit /websites/2/delete /platforms -d "confirm_domain=second.test&backups=keep"
  [[ ! -e /etc/php/8.2/fpm/pool.d/dcp-2.conf && ! -e $site/second.test && ! -e $archive/dcp-2 ]]
  ref="/platforms/$(printf website:1 | base64 | tr -d '=')"
  page /profile
  submit /websites/1/manage/ftp-users "$ref#ftp" -d 'username=protectftp&password=Virtual-Test-Only-567'
  page /profile
  submit /websites/1/delete /platforms -d "confirm_domain=first.test&backups=keep"
  [[ $(sql 'select count(*) from platforms where id=1') == 1 ]]
  [[ $(curl -fsS -H 'Host: first.test' http://127.0.0.1/) == preserved ]]
  local fid
  fid=$(sql "select id from ftp_users where username='protectftp'")
  page /profile
  submit "/websites/1/manage/ftp-users/$fid/delete" "$ref#ftp"
  page /profile
  submit /websites/1/delete /platforms -d "confirm_domain=first.test&backups=keep"
  [[ $(sql 'select count(*) from platforms where id=1') == 0 && ! -e $archive/dcp-1 ]]
  if getent passwd firstuser || getent group firstuser; then return 1; fi
  [[ $(curl -fsS -H 'Host: node.test' http://127.0.0.1/) == node ]]
  [[ $(curl --resolve third.test:443:127.0.0.1 -kfsS https://third.test/) == go-fixture ]]
  [[ $(sql 'PRAGMA quick_check') == ok ]]
  echo "PASS preserved changed unit and dependent site, detached and reattached app, retired app, PHP and SSH site with other sites intact"
}

sample_databases() {
  local enc
  mariadb <<'SQL'
CREATE DATABASE dcp_sample;
CREATE TABLE dcp_sample.payload (n int);
INSERT INTO dcp_sample.payload VALUES (345);
CREATE USER 'labbackup'@'127.0.0.1' IDENTIFIED BY 'Lab-Only-SQL-1345';
GRANT SELECT, SHOW VIEW, TRIGGER ON dcp_sample.* TO 'labbackup'@'127.0.0.1';
GRANT SELECT ON mysql.proc TO 'labbackup'@'127.0.0.1';
SQL
  runuser -u postgres -- psql -X -v ON_ERROR_STOP=1 -qc "CREATE USER labbackup PASSWORD 'Lab-Only-SQL-1345'"
  runuser -u postgres -- createdb --owner=labbackup dcp_sample
  PGPASSWORD=Lab-Only-SQL-1345 psql -h 127.0.0.1 -U labbackup -d dcp_sample -qc 'CREATE TABLE payload (n int); INSERT INTO payload VALUES (789)'
  enc=$(/lab/db-fixture)
  sql "INSERT INTO database_connections(label,engine,host,port,database,username,password_enc)
    VALUES ('Maria','mariadb','127.0.0.1',3306,'dcp_sample','labbackup','$enc'),
           ('PG','postgres','127.0.0.1',5432,'dcp_sample','labbackup','$enc');"
}

check_db_proxy() {
  local route id tool status
  local -a paths=()
  sample_databases
  sql "INSERT INTO platforms(id,name,type,root_path,enabled) VALUES(121,'labsite','static','/srv/labsite/htdocs',0);
       UPDATE database_connections SET website_id=121 WHERE database='dcp_sample';"
  page /profile
  submit /settings/security/database-access '/settings?tab=security#database-access' -d 'mariadb=admin&postgres=admin&redis=admin&auto_login=on'
  for tool in mariadb postgres; do
    id=$(sql "SELECT id FROM database_connections WHERE website_id=121 AND engine='$tool'")
    route="/websites/121/manage/database/$id/adminer/"
    if [[ $tool == postgres ]]; then route="/websites/121/manage/database/$id/postgres-adminer/"; fi
    paths+=("$route")
    status=$(curl -sS -b /tmp/jar -c /tmp/jar -o /tmp/tool -L --max-redirs 4 -w '%{http_code}' "$url$route")
    [[ $status == 200 ]] && grep -q 'payload' /tmp/tool || { echo "$tool missing table, HTTP $status"; return 1; }
    if grep -q 'Lab-Only-SQL-1345' /tmp/tool; then return 1; fi
    echo "PASS $tool proxy login and table listing"
  done
  page /profile
  submit /settings/security/database-access '/settings?tab=security#database-access' -d 'mariadb=disabled&postgres=disabled&redis=admin'
  for route in "${paths[@]}"; do
    [[ $(curl -sS -o /tmp/denied -b /tmp/jar -w '%{http_code}' "$url${route}?db=dcp_sample") == 403 ]]
  done
  page /profile
  echo 'PASS both database tools denied on existing session'
  local first
  first=$(systemctl show deploycp-dbui -p MainPID --value)
  [[ $first -gt 1 ]]
  for i in {1..40}; do
    if ! systemctl is-active --quiet deploycp-dbui; then break; fi
    sleep 1
  done
  [[ $(systemctl show deploycp-dbui -p ActiveState --value) == inactive ]]
  echo 'PASS idle database helper stopped'
  submit /settings/security/database-access '/settings?tab=security#database-access' -d 'mariadb=admin&postgres=admin&redis=admin&auto_login=on'
  page "${paths[0]}"
  grep -q 'payload' /tmp/page
  [[ $(systemctl show deploycp-dbui -p MainPID --value) != "$first" ]]
  echo 'PASS database helper restarted on demand with existing panel session'
  for i in {1..12}; do
    for route in "${paths[@]}"; do
      curl -fsS -L --max-redirs 4 -b /tmp/jar -c /tmp/jar -o /tmp/tool "$url$route"
      grep -q 'payload' /tmp/tool
    done
  done
  [[ $(stat -c %a /var/lib/deploycp/dbui-sessions) == 700 ]]
  [[ $(stat -c %U /var/lib/deploycp/dbui-sessions) == deploycp-dbui ]]
  [[ -n $(find /var/lib/deploycp/dbui-sessions -type f -name 'sess_*' -size +0c -print -quit) ]]
  if journalctl -u deploycp-dbui --no-pager | grep 'PHP Warning:.*session_' >/dev/null; then return 1; fi
  echo 'PASS repeated SQL tool connections and private persistent PHP sessions'
  sleep 33
  [[ $(systemctl show deploycp-dbui -p ActiveState --value) == inactive ]]
}

repository() {
  # The third device is a newly allocated 512 MiB test disk in the harness.
  [[ -b /dev/vdc && $(blockdev --getsize64 /dev/vdc) == 536870912 ]]
  if [[ $mode == backup ]]; then
    # Refuse any disk that already contains data.
    cmp -n 536870912 /dev/vdc /dev/zero
    mkfs.ext4 -q -L DCP_FIXTURE /dev/vdc
  fi
  [[ $(blkid -s LABEL -o value /dev/vdc) == DCP_FIXTURE ]]
  mount /dev/vdc /mnt
  apt-get -y --no-install-recommends install restic >/tmp/dcp-log 2>&1
  useradd -m -s /bin/bash archiveuser
  echo "archiveuser:$(openssl rand -hex 24)" | chpasswd
  install -d -o archiveuser -g archiveuser -m700 /home/archiveuser/.ssh /mnt/archive
  if [[ $mode == restore ]]; then
    # Only the synthetic SFTP endpoint moves with this labeled test disk.
    # Unlike a real external repository it shares the guest's account IDs.
    [[ -f /mnt/expected && -d /mnt/archive/keys && ! -L /mnt/archive ]]
    chown -Rh archiveuser:archiveuser /mnt/archive
    echo 'PASS remapped local fixture repository to destination SFTP account'
  fi
  install -m700 -d /root/.ssh /etc/deploycp/restic
  ssh-keygen -q -t ed25519 -N '' -f /root/.ssh/id_ed25519
  install -o archiveuser -g archiveuser -m600 /root/.ssh/id_ed25519.pub /home/archiveuser/.ssh/authorized_keys
  { printf '127.0.0.1 '; cat /etc/ssh/ssh_host_ed25519_key.pub; } >/root/.ssh/known_hosts
  export HOME=/root
  export RESTIC_REPOSITORY_FILE=/etc/deploycp/restic/repository RESTIC_PASSWORD_FILE=/etc/deploycp/restic/password
  (umask 077; echo sftp:archiveuser@127.0.0.1:/mnt/archive >"$RESTIC_REPOSITORY_FILE"
    echo Local-fixture-only-password >"$RESTIC_PASSWORD_FILE")
  repo="$core/scripts/linux/recovery-repository.sh"
  site=/home/deploycp-sites/sample/htdocs
  if [[ $mode == backup ]]; then
    restic init >/dev/null
    mkdir -p "$site"
    echo restored >"$site/index.html"
    echo "server { listen 127.0.0.1:18098; root $site; }" >/etc/nginx/sites-available/sample.conf
    ln -s /etc/nginx/sites-available/sample.conf /etc/nginx/sites-enabled/sample.conf
    nginx -t && systemctl reload nginx
    if [[ $drill == yes ]]; then dr_seed; else sample_databases; fi
    sed -i 's/^BACKUP_RESTIC_ENABLED=.*/BACKUP_RESTIC_ENABLED=true/;s/^BACKUP_INCLUDE_DATABASES=.*/BACKUP_INCLUDE_DATABASES=true/' "/etc/deploycp/config.env"
    sql "INSERT INTO settings(key,value) VALUES('dr_fixture','record-from-source')"
    file=$(bash "$core/scripts/linux/backup.sh")
    bash "$core/scripts/linux/check-backup.sh" "$file"
    head -c 4096 "$file" >/tmp/truncated-backup
    if bash "$core/scripts/linux/check-backup.sh" /tmp/truncated-backup >/dev/null 2>&1; then return 1; fi
    echo 'PASS rejected truncated archive'
    sql "INSERT INTO settings(key,value) VALUES('after_snapshot','not-in-copy')"
    sha256sum "$file" | cut -d' ' -f1 >/mnt/expected
    bash "$repo" verify >/dev/null
    echo 'PASS encrypted SFTP backup and full read check'
  else
    [[ $(sql "SELECT count(*) FROM settings WHERE key='dr_fixture'") == 0 ]]
    snapshot=$(bash "$repo" list | awk '/^[a-f0-9]+ /{print $1; exit}')
    file=$(bash "$repo" recover "$snapshot" /root/restore)
    [[ $(sha256sum "$file" | cut -d' ' -f1) == "$(cat /mnt/expected)" ]]
    bash "$core/scripts/linux/check-backup.sh" "$file"
    mkdir -m700 /root/staging
    tar --numeric-owner --acls --xattrs -C /root/staging -xzf "$file"
    # Restore only known test payloads on this independent new installation.
    systemctl stop deploycp
    mv "/var/lib/deploycp/db" "/var/lib/deploycp/db.original"
    mkdir -m700 "/var/lib/deploycp/db"
    install -m600 "/root/staging$db" "$db"
    touch "$db.operations.lock"
    (source "$core/scripts/linux/layout.sh"; source "$core/scripts/linux/separated-panel.sh"; prepare_panel_state)
    # Keep the destination's provisioned identities even if the names on the
    # source are already in use here. Retain the source session secret.
    local web dbui
    web=$(sed -n 's/^PANEL_RUN_AS=//p' "/etc/deploycp/config.env")
    dbui=$(sed -n 's/^ADMINER_RUN_AS=//p' "/etc/deploycp/config.env")
    [[ $web =~ ^deploycp-web-[a-f0-9]{8}$ && $dbui =~ ^deploycp-dbui-[a-f0-9]{8}$ ]]
    install -m600 "/root/staging/etc/deploycp/config.env" "/etc/deploycp/config.env"
    sed -i "s/^PANEL_RUN_AS=.*/PANEL_RUN_AS=$web/; s/^ADMINER_RUN_AS=.*/ADMINER_RUN_AS=$dbui/" "/etc/deploycp/config.env"
    mkdir -p "$site"
    cp "/root/staging$site/index.html" "$site/"
    cp /root/staging/etc/nginx/sites-available/sample.conf /etc/nginx/sites-available/
    ln -s /etc/nginx/sites-available/sample.conf /etc/nginx/sites-enabled/sample.conf
    if [[ $drill == yes ]]; then
      dr_restore
    else
      mariadb -e 'CREATE DATABASE dcp_sample'
      mariadb dcp_sample </root/staging/deploycp-databases/1.sql
      runuser -u postgres -- createdb dcp_sample
      runuser -u postgres -- psql -X -v ON_ERROR_STOP=1 -q -d dcp_sample </root/staging/deploycp-databases/2.sql
      [[ $(mariadb -N -e 'SELECT n FROM dcp_sample.payload') == 345 ]]
      [[ $(runuser -u postgres -- psql -XAtqc 'SELECT n FROM payload' -d dcp_sample) == 789 ]]
    fi
    [[ $(sql "SELECT value FROM settings WHERE key='dr_fixture'") == record-from-source ]]
    nginx -t && systemctl reload nginx
    systemctl start deploycp
    sleep 2
    check_listener
    auth
    [[ $(curl -fsS http://127.0.0.1:18098/) == restored ]]
    if [[ $drill == yes ]]; then dr_finish; fi
    echo 'PASS restored SQLite, panel login, Nginx, site, MariaDB and PostgreSQL'
  fi
  umount /mnt
}
case "$mode" in
  ubuntu-full|ubuntu-resume|ubuntu-reboot|ubuntu-upgrade) source /lab/vm/ubuntu-ftps.sh; exit 0 ;;
esac
drill=no
case $mode in
  readiness-burst)
    export DEPLOYCP_SITE_RATE=12
    mode=readiness-load
    ;;
  readiness-backup|readiness-restore|readiness-reboot|readiness-platform)
    drill=yes
    source /lab/vm/recovery.sh
    mode=${mode#readiness-}
    ;;
esac
profile=$mode; export DEPLOYCP_VERSION=v1.2.0
case $mode in
  separate-load|readiness-load|readiness-runtime|readiness-kernel|readiness-acme) profile=full ;;
  backup|restore|platform|reboot) profile=full ;;
  extended-full|sweep-full) profile=full ;;
  solo-*) profile=${mode#solo-} ;;
  idle-*) profile=${mode#idle-} ;;
  expand*|listener) profile=minimal ;;
  separate-boot|separate-expand|separate-minimal|separate-managers) profile=minimal ;;
  separate-signed) profile=full; export DEPLOYCP_VERSION=v1.2.0 ;;
  separate-full|separate-restore|separate-restore-reboot|separate-access|separate-php-package|separate-life|separate-provision|separate-firewall|separate-ops|separate-idle|separate-update|separate-rollback|separate-db|separate-functional) profile=full ;;
esac
if [[ $mode == separate-boot && -f /root/reboot-jar ]]; then
  [[ $(cat /root/boot-id) != "$(cat /proc/sys/kernel/random/boot_id)" ]]
  for attempt in {1..80}; do
    if systemctl is-active --quiet deploycp && systemctl is-active --quiet mariadb &&
       systemctl is-active --quiet postgresql@15-main && systemctl is-active --quiet proftpd &&
       systemctl is-active --quiet varnish && systemctl is-active --quiet redis-server &&
       curl -fsS "$url/robots.txt" >/dev/null 2>&1; then break; fi
    sleep 1
  done
  check_services full
  check_listener
  cp /root/reboot-jar /tmp/jar
  page /profile
  [[ $(mariadb -N -e 'SELECT n FROM specimen.content') == 42 ]]
  [[ $(sql 'PRAGMA integrity_check') == ok ]]
  echo 'PASS cold boot after expansion, retained admin session and MariaDB data'
  exit 0
fi
if [[ $mode == separate-restore-reboot ]]; then
  [[ -e /root/restore-boot-id && $(cat /root/restore-boot-id) != "$(cat /proc/sys/kernel/random/boot_id)" ]]
fi
if [[ $profile == full && -f /etc/deploycp/config.env ]]; then
  # When cloning a stopped Full guest, systemd starts the lab in parallel
  # with the controller, ingress and databases. Wait before asserting state.
  for attempt in {1..60}; do
    if systemctl is-active --quiet postgresql@15-main && systemctl is-active --quiet mariadb &&
       curl -fsS "$url/robots.txt" >/dev/null 2>&1; then break; fi
    sleep 1
  done
fi
if [[ $drill == yes && ( $mode == reboot || $mode == platform ) ]]; then
  [[ $(cat /root/dr-boot) != "$(cat /proc/sys/kernel/random/boot_id)" ]]
  check_services full
  check_listener
  auth
  dr_probe
  [[ -z $(systemctl --failed --no-legend --plain) ]]
  echo 'PASS cold boot on recovered server'
  if [[ $mode == platform ]]; then dr_platform; fi
  exit 0
fi
if [[ ! -e /etc/deploycp/config.env ]]; then
  if [[ $mode == restore ]]; then
    useradd -r -M -s /usr/sbin/nologin deploycp-web
    useradd -r -M -s /usr/sbin/nologin deploycp-dbui
  fi
  if [[ $mode == separate-signed ]]; then
    (
      cd /lab/now
      umask 077
      for key in key recovery; do
        openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:3072 -out "/root/fixture-$key" 2>/dev/null
      done
      openssl pkey -in /root/fixture-key -pubout -out /tmp/public.pem
      openssl pkey -in /root/fixture-recovery -pubout -out scripts/linux/recovery-public.pem
      mv scripts/linux/deploycp-channel.json /root/original-policy
      /lab/channel -sign /root/fixture-recovery -public /tmp/public.pem -generation 1 -repo example/lab \
        -minimum v1.2.0 -expires 2099-01-01T00:00:00Z >/root/lab-policy
      cp /root/lab-policy scripts/linux/deploycp-channel.json
      /lab/channel -sync
    )
  fi
  (cd /lab/now; APP_PORT=2024 DEPLOYCP_PROFILE="$profile" bash scripts/linux/install.sh) >/tmp/dcp-log 2>&1
fi
check_services "$profile"
if [[ $mode != solo-* && $mode != extended-full ]]; then check_listener; fi
auth
if [[ $mode == separate-full ]]; then check_ownership; fi
if [[ $mode == readiness-acme ]]; then source /lab/vm/acme.sh; fi
if [[ $mode == readiness-kernel ]]; then
  for cycle in {1..20}; do
    systemctl daemon-reload
    systemd-run --quiet --wait --collect --unit="deploycp-probe-$cycle" /usr/bin/true
    if (( cycle % 5 == 0 )); then
      systemctl restart deploycp
      for attempt in {1..30}; do
        if curl -fsS "$url/robots.txt" >/dev/null 2>&1; then break; fi
        sleep 1
      done
      page /profile
    fi
  done
  check_services full
  check_listener
  [[ $(cat /proc/sys/kernel/tainted) == 0 && -z $(systemctl --failed --no-legend --plain) ]]
  echo 'KERNEL 20 daemon reloads, 20 transient services, 4 controller restarts, untainted, no failed units'
fi
if [[ $mode == readiness-runtime ]]; then
  before=$(sha256sum /usr/bin/python3.11)
  page /profile
  submit_job runtime.install /settings/runtime-versions/python/add -d version=python3.11
  runuser -u deploycp-panel -- /var/lib/deploycp/runtimes/python/python3.11/bin/python3 -c 'import http.server,ssl,sqlite3,venv'
  [[ $before == "$(sha256sum /usr/bin/python3.11)" ]]
  echo 'PASS panel Python runtime install, imports and unchanged system interpreter'
fi
if [[ $mode == readiness-load ]]; then
  source /lab/vm/load.sh
  readiness_load
  exit 0
fi
if [[ $mode == separate-signed ]]; then DEPLOYCP_VERSION=v9.9.9 signed_update; fi
if [[ $mode == listener ]]; then listener_recovery; fi
if [[ $mode == separate-ops ]]; then check_separate_ops; fi
if [[ $mode == separate-managers ]]; then check_process_managers; fi
if [[ $mode == separate-restore-reboot ]]; then check_restore_reboot; fi
if [[ $mode == separate-firewall ]]; then check_separate_firewall; fi
if [[ $mode == separate-php-package ]]; then
  # Fresh disposable guest, before creating any sites. Simulate the CLI
  # being installed without its FPM counterpart.
  [[ $(sql 'select count(*) from platforms') == 0 ]]
  cp /lab/extra-packages/php8.2-fpm_*.deb /runtime-repo/
  (cd /runtime-repo && apt-ftparchive packages . >Packages)
  apt-get update >/dev/null
  if [[ -e /var/lib/deploycp/runtimes/php/8.2 ]];then mv "/var/lib/deploycp/runtimes/php/8.2" /root/imported-php; fi
  old=$(sha256sum /usr/bin/php)
  dpkg --remove php-fpm php8.2-fpm
  [[ ! -e /usr/sbin/php-fpm8.2 ]]
  apt-get -s --no-remove --no-upgrade --no-install-recommends -y install php8.2-cli php8.2-fpm | grep '^Inst php8.2-fpm '
  runtime_action php add 8.2 200
  systemctl is-active --quiet php8.2-fpm
  [[ $old == "$(sha256sum /usr/bin/php)" && -f /var/lib/deploycp/runtimes/php/8.2/.deploycp-origin ]]
  /usr/sbin/php-fpm8.2 -t
  page /profile
  echo "PASS installed missing PHP-FPM package without changing CLI or session"
fi
if [[ $mode == separate-life ]]; then
  check_packages
  check_separate_provision
  check_managed_edits
  check_managed_removal
  sum=$(sha256sum /etc/deploycp/config.env)
  count=$(sql 'SELECT count(*) FROM users')
  bash "$core/scripts/linux/uninstall.sh"
  [[ ! -e /etc/systemd/system/deploycp.service && ! -e /usr/local/bin/deploycp ]]
  [[ $(sql 'SELECT count(*) FROM users') == "$count" && $(sha256sum /etc/deploycp/config.env) == "$sum" ]]
  [[ $(sql 'PRAGMA integrity_check') == ok && -x "$core/bin/deploycp" ]]
  systemctl is-active --quiet nginx
  systemctl is-active --quiet mariadb
  echo 'PASS uninstall retained accounts, panel data, config and host services'
fi
if [[ $mode == separate-provision || $mode == separate-access || $mode == separate-restore ]]; then check_separate_provision; fi
if [[ $mode == separate-db ]]; then check_db_proxy; measure_idle; fi
if [[ $mode == separate-functional ]]; then check_split_actions; measure_idle; fi
if [[ $mode == expand* || $mode == separate-expand || $mode == separate-boot ]]; then
  expand standard "php mariadb"
  mariadb -e 'CREATE DATABASE specimen; CREATE TABLE specimen.content (n int); INSERT INTO specimen.content VALUES (42);'
  expand full 'postgres redis ftp varnish'
  [[ $(mariadb -N -e 'SELECT n FROM specimen.content') == 42 ]]
  grep -q deploycp.vcl /etc/varnish/default.vcl
  echo 'PASS Minimal > Standard > Full'
  if [[ $mode == separate-expand || $mode == separate-boot ]]; then check_varnish_shutdown; fi
  if [[ $mode == separate-boot ]]; then
    install -m600 /tmp/jar /root/reboot-jar
    cat /proc/sys/kernel/random/boot_id >/root/boot-id
    # Keep the first payload for inspection. The lab harness expands a
    # new copy from its read-only virtio drive on every boot.
    mv /lab /lab-first
  fi
fi
if [[ $mode == separate-load ]]; then load_fixture; fi
if [[ $mode == separate-rollback ]]; then
  cp -p "/etc/deploycp/config.env" /root/initial.env
  mkdir -p /etc/systemd/system/deploycp.service.d
  cat >/etc/systemd/system/deploycp.service.d/lab.conf <<'EOF'
[Service]
ExecStartPre=/usr/bin/test ${APP_VERSION} != v9.9.9-lab
Restart=no
EOF
  systemctl daemon-reload
  if DEPLOYCP_VERSION=v9.9.9 bash now/scripts/linux/update.sh >/tmp/dcp-log 2>&1; then exit 1; fi
  grep -q 'Restoring previous' /tmp/dcp-log
  cmp /root/initial.env "/etc/deploycp/config.env"
  [[ $(sql 'PRAGMA quick_check') == ok && ! -e $db.update-pending ]]
  check_services full
  check_ownership
  page /profile
  echo 'PASS separated rollback, database integrity, permissions and same session'
fi
if [[ $mode == separate-update ]]; then
  check_ownership
  DEPLOYCP_VERSION=v9.9.9 bash now/scripts/linux/update.sh >/tmp/dcp-log 2>&1
  check_ownership
  page /profile
  if [[ $mode == separate-update ]]; then
    archive=$(bash "$core/scripts/linux/backup.sh")
    tar -tzf "$archive" >/tmp/backup-files
    for unit in deploycp.service deploycp-ingress.service deploycp-dbui.service deploycp-host.socket deploycp-host@.service; do
      grep -Fxq "etc/systemd/system/$unit" /tmp/backup-files
    done
    tar -Oxzf "$archive" var/lib/deploycp/db/deploycp.sqlite > /tmp/check.sqlite
    [[ $(sqlite3 /tmp/check.sqlite 'PRAGMA quick_check') == ok ]]
    echo 'PASS split-unit backup and SQLite integrity'
  fi
  measure_idle
fi
if [[ $mode == backup || $mode == restore ]]; then repository; fi
if [[ $mode == idle-* || $mode == separate-idle || $mode == solo-* || $mode == extended-full || $mode == sweep-full ]]; then measure_idle; fi
