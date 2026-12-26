#!/usr/bin/env bash
# Use only inside a new network-isolated Ubuntu test container.
set -euo pipefail
[[ -f /.dockerenv && ${DEPLOYCP_DISPOSABLE_TEST:-} == 1 && $EUID == 0 && $(wc -l </proc/net/route) == 1 ]]
grep -qx 'VERSION_ID="26.04"' /etc/os-release
[[ ! -d /etc/php && ! -d /var/lib/mysql && -s /tmp/wordpress.deb ]]
if command -v php; then exit 1; fi
export DEPLOYCP_REAL_APT=1 DEPLOYCP_VERSION=v1.2.4
source tests/install-linux.sh standard
[[ $(deploycp --version) == v1.2.4 ]]
grep -qx APP_VERSION=v1.2.4 "$ENV_FILE"
php -r 'echo "PHP ",PHP_VERSION,PHP_EOL; exit(PHP_MAJOR_VERSION == 8 && PHP_MINOR_VERSION == 5 ? 0 : 1);'
php-fpm8.5 -t
grep -Fxq 'deploycp-managed-debian-v1 php 8.5' "$DATA_DIR/runtimes/php/8.5/.deploycp-origin"
(
  source "$release/scripts/linux/profiles.sh"
  systemctl() { return 1; }
  if verify_apt_php 8.5 2>/dev/null; then exit 1; fi
)
echo 'PASS inactive FPM refusal'
(
  source "$release/scripts/linux/profiles.sh"
  # Verify that a working CLI cannot hide an FPM-only module failure.
  zip=(/etc/php/8.5/fpm/conf.d/*-zip.ini)
  mv "${zip[0]}" /tmp/fpm-zip.ini
  trap 'mv /tmp/fpm-zip.ini "${zip[0]}"' EXIT
  if verify_apt_php 8.5 2>/tmp/failed-fpm; then exit 1; fi
  grep -q 'Missing PHP extension zip in /usr/sbin/php-fpm8.5' /tmp/failed-fpm
)
echo 'PASS missing FPM extension refusal'
mariadb -Nse 'SELECT VERSION()'
source "$release/tests/testdata/runtime-actions.sh"
slots=$DATA_DIR/runtimes/php
page '/settings?tab=services'
python3 - <<'CHECK'
from pathlib import Path
import re
page = Path('/tmp/page').read_text()
assert page.count('data-runtime-card=') == 4 and page.count('APT repositories') == 2 and page.count('Official releases') == 2
assert 'runtime-show-older-toggle' not in page and 'placeholder="8.5"' not in page
def check(kind, action, enabled):
    form = page.split(f'action="/settings/runtime-versions/{kind}/{action}"', 1)[1].split('</form>', 1)[0]
    for tag in ['select', 'button']:
        attrs = re.search(f'<{tag} ([^>]*)>', form)[1]
        assert ('disabled' not in attrs) == (enabled and tag == 'select'), (kind, action, attrs)
    return form
for kind in ['go','node','php']:
    assert 'value="system"' not in check(kind, 'default', False)
assert 'go1.26.12' in check('go','add',True)
assert 'python3.14 for sites' in check('python','add',True)
for version in ['node22.24.0','node24.24.0','node26.15.1']:
    assert version in check('node','add',True)
assert 'value="8.4">8.4 · CLI + FPM · Build' in check('php','add',True)
assert 'python3.13.' in check('python','add',True)
assert 'Choose additions' in page and 'Refresh catalogs' in page
assert 'PHP CLI · 8.5.' in page and page.count('runtime-version-badge">8.5') == 1
assert '/php/remove' not in page and '/python/default' not in page
CHECK
runtime_action php remove 8.5 400
runtime_action php default "$(php -r 'echo PHP_VERSION;')" 400
runtime_action php add 8.5 400
runtime_action go default system 400
echo 'PASS APT and upstream choices, disabled actions and PHP alias protection'
before=$(readlink -f /usr/bin/php)
mv "$slots/8.5" /tmp/old-php
page '/settings?tab=services'
grep -q 'value="8.5">8.5 · CLI + FPM' /tmp/page
runtime_action php add 8.5 200
[[ $before == "$(readlink -f /usr/bin/php)" && "$slots/8.5/bin/php" -ef /usr/bin/php ]]
echo 'PASS PHP dropdown registers a missing CLI slot without changing the host default'
# A CLI-only slot must not be selectable, and an installed FPM must
# remain selectable when the CLI slot is absent on an older installation.
mv "$slots/8.5" "$slots/8.1"
page /platforms/new
grep -q 'value="8.5"' /tmp/page
if grep -q 'value="8.1"' /tmp/page; then exit 1; fi
mv "$slots/8.1" "$slots/8.5"
echo 'PASS site creation lists installed FPM versions independently of CLI entries'
# Match the Ubuntu Server rsyslog layout even in the minimal base image.
getent group syslog >/dev/null || groupadd -r syslog
chgrp syslog /var/log
chmod 0775 /var/log
submit /platforms "/platforms/$(printf website:1 | base64 | tr -d '=')" \
  -d 'create_kind=php&wordpress=on&application_domain=wp.test&php_version=8.5&site_username=labwp&site_password=Lab-Only-Wordpress-124'
site=/home/deploycp-sites/wp.test/htdocs
[[ -d $site && $(sql 'SELECT php_version FROM platforms LIMIT 1') == 8.5 ]]
[[ $(stat -c %U:%G:%a /var/log) == root:syslog:775 ]]
[[ $(stat -c %U:%G:%a "$DATA_DIR/site-logs") == root:root:700 ]]
grep -Fq "access_log $DATA_DIR/site-logs/dcp-1-" /etc/nginx/sites-enabled/dcp-1.conf
logrotate -d /etc/logrotate.d/deploycp-site-logs >/tmp/site-rotation 2>&1
if runuser -u labwp -- test -w "$DATA_DIR/site-logs"; then exit 1; fi
echo 'PASS group-writable system log directory preserved, private site log policy installed'
echo 'PASS PHP 8.5 offered by the panel and WordPress platform provisioned'
# Use the distribution WordPress core without installing Apache or a second PHP.
mkdir /tmp/wp
dpkg-deb -x /tmp/wordpress.deb /tmp/wp
cp -R /tmp/wp/usr/share/wordpress/. "$site/"
password=$(openssl rand -hex 24)
mariadb <<SQL
CREATE DATABASE wpfixture;
CREATE USER 'wptest'@'localhost' IDENTIFIED BY '$password';
GRANT ALL ON wpfixture.* TO 'wptest'@'localhost';
SQL
cat > "$site/wp-config.php" <<PHP
<?php
define('DB_NAME','wpfixture');
define('DB_USER','wptest');
define('DB_PASSWORD','$password');
define('DB_HOST','localhost');
define('WP_HTTP_BLOCK_EXTERNAL',true);
define('DISABLE_WP_CRON',true);
define('WP_CONTENT_DIR',__DIR__.'/wp-content');
\$table_prefix='wp_';
require __DIR__.'/wp-settings.php';
PHP
cat > "$site/probe.php" <<'PHP'
<?php
define('WP_INSTALLING',true);
require __DIR__.'/wp-load.php';
require ABSPATH.'wp-admin/includes/upgrade.php';
if (!is_blog_installed()) {
    wp_install('DeployCP PHP test','labblog','lab@example.invalid',false,'',bin2hex(random_bytes(24)));
    update_option('deploycp_probe','wordpress-ok');
}
foreach (['mysqli','pdo_mysql','curl','gd','mbstring','dom','zip','intl','bcmath'] as $module) {
    if (!extension_loaded($module)) { http_response_code(500); exit; }
}
echo get_option('deploycp_probe'),':',PHP_SAPI,':',PHP_MAJOR_VERSION,'.',PHP_MINOR_VERSION;
PHP
chmod 600 "$site/wp-config.php"
chown -Rh --reference="$site" "$site"
for i in {1..50}; do [[ -S /run/php/dcp-1.sock ]] && break; sleep .1; done
for i in 1 2; do
  curl --max-time 30 -fsS -H 'Host: wp.test' http://127.0.0.1/probe.php >/tmp/result
  grep -q 'wordpress-ok:fpm-fcgi:8.5' /tmp/result
done
[[ $(mariadb -Nse "SELECT option_value FROM wpfixture.wp_options WHERE option_name='deploycp_probe'") == wordpress-ok ]]
[[ $(curl -sS -o /dev/null -w '%{http_code}' -H 'Host: wp.test' http://127.0.0.1/wp-config.php) == 403 ]]
nginx -t
page /profile
echo 'PASS Nginx, real PHP-FPM pool, WordPress installation, persistent MariaDB data and wp-config protection'
(
  # A recovery without logs still needs the private directory for nginx -t.
  for logs in false true; do
    target="$DATA_DIR/backups/$logs"
    sed -i "s|^BACKUP_TARGET_DIR=.*|BACKUP_TARGET_DIR=$target|;s/^BACKUP_INCLUDE_PLATFORM_LOGS=.*/BACKUP_INCLUDE_PLATFORM_LOGS=$logs/" "$ENV_FILE"
    bash "$CORE_DIR/scripts/linux/backup.sh"
    archives=("$target"/deploycp-backup-*.tar.gz)
    bash "$CORE_DIR/scripts/linux/check-backup.sh" "${archives[0]}"
    mkdir "/tmp/recovered-$logs"
    tar -C "/tmp/recovered-$logs" -xzf "${archives[0]}" "${DATA_DIR#/}/site-logs" etc/logrotate.d/deploycp-site-logs
    recovered="/tmp/recovered-$logs$DATA_DIR/site-logs"
    [[ $(stat -c %U:%G:%a "$recovered") == root:root:700 ]]
    if [[ $logs == true ]]; then
      grep -q 'GET /probe.php' "$recovered"/dcp-1-*-access.log
    else
      [[ -z $(ls -A "$recovered") ]]
    fi
  done
  sed -i "s|^BACKUP_TARGET_DIR=.*|BACKUP_TARGET_DIR=$DATA_DIR/backups|;s/^BACKUP_INCLUDE_PLATFORM_LOGS=.*/BACKUP_INCLUDE_PLATFORM_LOGS=false/" "$ENV_FILE"
)
echo 'PASS server archive integrity and site log recovery with logs included and excluded'

# Local mirror for the worker's apt-get download calls. No external network,
# custom repository, replacement package index or relaxed signature policy.
root=$DATA_DIR/runtimes
echo "127.0.0.1 archive.ubuntu.com ports.ubuntu.com security.ubuntu.com" >>/etc/hosts
echo 'server { listen 80; server_name archive.ubuntu.com ports.ubuntu.com security.ubuntu.com; root /mirror; }' >/etc/nginx/conf.d/local-mirror.conf
nginx -t && nginx -s reload
sleep 1
[[ ! -e /usr/bin/node && ! -e /usr/bin/npm ]]
orig=$(sha256sum /usr/bin/php /usr/bin/python3)
page '/settings?tab=services'
job=$(curl -fsS -b /tmp/jar -H 'Prefer: respond-async' --data-urlencode "_csrf=$(field _csrf)" -d version=go1.26.12 "$url/settings/runtime-versions/go/add" | python3 -c 'import sys,json;print(int(json.load(sys.stdin)["job"]))')
for attempt in {1..240}; do
 [[ $(sql "SELECT state FROM operation_jobs WHERE id=$job") == complete ]] && break
 sleep .25
done
[[ $(sql "SELECT stage FROM operation_jobs WHERE id=$job AND state='complete'") == catalog ]]
curl -fsS -b /tmp/jar "$url/settings/jobs" | grep -q '"kind":"runtime.install"'
echo "PASS background Go install and history"
runtime_action go add go1.27.5 200
# Never replace a corrupt cached archive with a partial installation.
cache=(/var/cache/deploycp/runtimes/node-v22.24.0-linux-*.tar.gz)
mv "${cache[0]}" /tmp/saved-node
printf 'incomplete' >"${cache[0]}"
runtime_action node add node22.24.0 400
[[ ! -e $root/node/node22.24.0 ]]
mv /tmp/saved-node "${cache[0]}"
runtime_action node add node22.99.99 400
echo 'PASS damaged runtime archive and unknown exact version refused'
for v in node22.24.0 node24.24.0 node26.15.1; do
  runtime_action node add "$v" 200
  bin="$root/node/$v/bin"
  runuser -u deploycp-panel -- env PATH="$bin:/usr/bin:/bin" "$bin/npm" --version
  runuser -u deploycp-panel -- "$bin/node" -e 'console.log(process.version, typeof require("node:http").createServer)'
done
dpkg-query -W -f='${db:Status-Status}' libatomic1 | grep -qx installed
[[ ! -e /usr/bin/node && ! -e /usr/bin/npm ]]
runtime_action python add python3.14 200
runuser -u deploycp-panel -- "$root/go/go1.26.12/bin/go" version
runuser -u deploycp-panel -- "$root/python/python3.14/bin/python3" -c 'import http.server, ssl, sqlite3,sys;print(sys.version)'
runuser -u deploycp-panel -- "$root/node/node22.24.0/bin/node" -e 'console.log(process.version, typeof require("node:http").createServer)'
page '/settings?tab=services'
grep -q 'option value="node22.24.0"' /tmp/page
grep -q 'option value="go1.26.12"' /tmp/page
# Exercise the same creation, backup and retirement routes used by the UI.
check_runtime_site() {
  local id=$1 kind=$2 version=$3 user=lab$2 domain=lab$2.test ref site archive
  ref="/platforms/$(printf 'website:%s' "$id" | base64 | tr -d '=')"
  site="$SITES_DIR/$domain"
  page /profile
  submit /platforms "$ref" -d "create_kind=$kind&runtime_version=$version&application_domain=$domain&site_username=$user&site_password=Lab-Only-Account-124"
  [[ $(getent passwd "$user" | cut -d: -f6,7) == "$site:/usr/local/bin/deploycp-rshell" ]]
  runuser -u "$user" -- sh -c 'echo "$1" > "$2/htdocs/check.txt"' sh "$version" "$site"
  if runuser -u "$user" -- test -r "$SITES_DIR/wp.test/htdocs/wp-config.php"; then return 1; fi
  runtime_action "$kind" remove "$version" 400
  [[ -d $root/$kind/$version ]]
  page /profile
  submit "$ref/manage/ops/backup" "$ref#operations" -d scope=files
  archive=$(sql "SELECT file_path FROM platform_backups WHERE website_id=$id AND status='completed'")
  [[ $(tar -xOzf "$archive" htdocs/check.txt) == "$version" ]]
  # Run the unprivileged restore worker on an isolated copy of the document tree.
  # Docker does not necessarily allow bubblewrap's nested user namespaces.
  mkdir /site /site/htdocs
  touch /site/htdocs/old.txt
  chown -R "$user:$user" /site
  (cd /site && runuser -u "$user" -- env SITE_REF="{\"ID\":$id,\"Domain\":\"$domain\"}" "$CORE_DIR/bin/deploycp" site-restore < "$archive")
  [[ ! -e /site/htdocs/old.txt && $(cat /site/htdocs/check.txt) == "$version" ]]
  mv /site "/tmp/restored-$kind"
  page /profile
  submit "/websites/$id/delete" /platforms
  [[ ! -e $site && ! -e /etc/nginx/sites-enabled/dcp-$id.conf ]]
  [[ -f $SITES_DIR/.retired/dcp-$id/htdocs/check.txt && $(getent passwd "$user" | cut -d: -f7) == /usr/sbin/nologin ]]
  echo "PASS $kind site, restricted owner, in-use refusal, backup, file restore and retirement"
}
check_runtime_site 2 go go1.27.5
check_runtime_site 3 node node24.24.0
check_runtime_site 4 python python3.14
for k in go node;do
 v=go1.26.12
 if [[ $k == node ]];then v=node22.24.0;fi
 runtime_action "$k" default "$v" 200
 page '/settings?tab=services'
 grep -q 'option value="system"' /tmp/page
 runtime_action "$k" remove "$v" 400
 runtime_action "$k" default system 200
 runtime_action "$k" remove "$v" 200
done
runtime_action go remove go1.27.5 200
# If the selected binary disappears, the worker can still prove ownership
# of its default link and restore the underlying distribution command.
mv "$root/node/node26.15.1/bin/npm" /tmp/npm-missing
page /platforms/new
if grep -q 'value="node26.15.1"' /tmp/page; then exit 1; fi
grep -q 'value="node24.24.0"' /tmp/page
runtime_action node default node26.15.1 400
mv /tmp/npm-missing "$root/node/node26.15.1/bin/npm"
echo 'PASS incomplete managed Node excluded from site and default choices'
runtime_action node default node26.15.1 200
mv "$root/node/node26.15.1/bin/node" /tmp/command-missing
page '/settings?tab=services'
grep -q 'The selected command is missing' /tmp/page
grep -q 'option value="system"' /tmp/page
runtime_action node default system 200
[[ ! -L /usr/local/bin/node ]]
mv /tmp/command-missing "$root/node/node26.15.1/bin/node"
echo 'PASS restore a broken managed default'
# An independent installation with the same version must survive removal.
cp "$root/node/node26.15.1/bin/node" /usr/bin/node
runtime_action node remove node26.15.1 200
[[ $(/usr/bin/node --version) == v26.15.1 ]]
unlink /usr/bin/node
echo 'PASS independent host command with identical version preserved'
runtime_action node remove node24.24.0 200
runtime_action python remove python3.14 200
[[ $orig == "$(sha256sum /usr/bin/php /usr/bin/python3)" ]]
echo 'PASS Ubuntu Go, Python, Node and PHP versions, default commands, active default protection, removal and restored original binaries'
