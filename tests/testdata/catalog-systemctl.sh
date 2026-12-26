#!/bin/bash
# Only installed by the disposable catalog Docker fixture.
set -eu
base=/var/lib/deploycp/runtimes/php/8.4
case "$*" in
  daemon-reload) ;;
  "enable --now deploycp-php8.4-fpm") "$base/bin/php-fpm" -D -g /run/dcp124.pid -y "$base/etc/fpm.conf" ;;
  "reload deploycp-php8.4-fpm") kill -USR2 "$(cat /run/dcp124.pid)" ;;
  "reload php8.5-fpm") kill -USR2 "$(cat /run/php/php8.5-fpm.pid)" ;;
  "reload php-fpm") kill -USR2 "$(cat /run/php-fpm/php-fpm.pid)" ;;
  "reload nginx") nginx -s reload ;;
  "is-active --quiet deploycp-php8.4-fpm") kill -0 "$(cat /run/dcp124.pid)" ;;
  "disable --now deploycp-php8.4-fpm") kill -QUIT "$(cat /run/dcp124.pid)" ;;
  *) exit 1 ;;
esac
