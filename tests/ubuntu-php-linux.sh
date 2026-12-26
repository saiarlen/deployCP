#!/usr/bin/env bash
# Use only inside a new network-isolated Ubuntu test container.
set -euo pipefail
[[ -f /.dockerenv && ${DEPLOYCP_DISPOSABLE_TEST:-} == 1 && $EUID == 0 && $(wc -l </proc/net/route) == 1 ]]
grep -qx 'VERSION_ID="26.04"' /etc/os-release
[[ ! -d /etc/php && ! -d /var/lib/mysql && -s /tmp/wordpress.deb ]]
if command -v php; then exit 1; fi
export DEPLOYCP_REAL_APT=1 DEPLOYCP_VERSION=v1.2.1
source tests/install-linux.sh standard
[[ $(deploycp --version) == v1.2.1 ]]
grep -qx APP_VERSION=v1.2.1 "$ENV_FILE"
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
python3 "$release/tests/testdata/host-socket.py" &
worker=$!
trap 'kill "$worker" 2>/dev/null || true' EXIT
for _ in {1..50}; do [[ ! -S /run/deploycp/host.sock ]] || break; sleep .1; done
# A CLI-only slot must not be selectable, and an installed FPM must
# remain selectable when the CLI slot is absent on an older installation.
slots=$DATA_DIR/runtimes/php
mv "$slots/8.5" "$slots/8.1"
page /platforms/new
grep -q 'value="8.5"' /tmp/page
if grep -q 'value="8.1"' /tmp/page; then exit 1; fi
mv "$slots/8.1" "$slots/8.5"
echo 'PASS site creation lists installed FPM versions independently of CLI entries'
submit /platforms "/platforms/$(printf website:1 | base64 | tr -d '=')" \
  -d 'create_kind=php&wordpress=on&application_domain=wp.test&php_version=8.5'
site=/home/deploycp-sites/wp.test/htdocs
[[ -d $site && $(sql 'SELECT php_version FROM platforms LIMIT 1') == 8.5 ]]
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
