#!/usr/bin/env bash
# Run in the empty host image with a generated, synthetic maintenance.conf.
set -euo pipefail
[[ $EUID == 0 && -f /.dockerenv && ${DEPLOYCP_DISPOSABLE_TEST:-} == 1 &&
   $(wc -l < /proc/net/route) == 1 && ! -e /home/deploycp-sites && -s maintenance.conf ]] || exit 2
root=/home/deploycp-sites/site.test/htdocs
install -d -m 0755 "$root"
printf 'site fixture' > "$root/index.html"
install -m 0644 maintenance.conf /etc/nginx/conf.d/maintenance.conf
nginx -t
nginx
trap 'nginx -s quit' EXIT
check() {
  local code
  code=$(curl -sS --max-time 4 --interface "$1" -H "Host: $2" -H 'X-Real-IP: 127.0.0.1' -o /tmp/page -w '%{http_code}' http://127.0.0.1/)
  [[ "$code" == "$3" ]] || { echo "Expected $3, got $code"; exit 1; }
  if [[ $3 == 200 ]]; then grep -Fxq 'site fixture' /tmp/page; fi
}
for domain in site.test alias.test; do
  check 127.0.0.1 "$domain" 200
  check 127.0.0.2 "$domain" 503
  check 127.0.0.3 "$domain" 403
done
echo 'PASS Nginx primary and alias, maintenance bypass, blocked clients and forged header refusal'

status_page() {
  local code
  code=$(curl -sS --max-time 4 --interface "${5:-127.0.0.1}" -H "Host: $1" -D /tmp/status-headers -o /tmp/status-body -w '%{http_code}' "http://127.0.0.1$2")
  [[ $code == "$3" ]] && grep -Fq "$4" /tmp/status-body || { echo "$1$2 returned $code, expected $3 with $4"; exit 1; }
  if [[ $4 == *'<h1>'* ]]; then
    grep -iq '^Cache-Control: no-store' /tmp/status-headers
    grep -iq '^Content-Type: text/html; charset=utf-8' /tmp/status-headers
    grep -iq '^X-Robots-Tag: noindex' /tmp/status-headers
  fi
}
install -d /home/deploycp-sites/{php,pending}.test/htdocs /var/lib/deploycp/acme/.well-known/acme-challenge
echo 'secret source' >/home/deploycp-sites/pending.test/htdocs/app.js
touch /home/deploycp-sites/php.test/htdocs/index.php
echo 'challenge' >/var/lib/deploycp/acme/.well-known/acme-challenge/test
status_page pending.test /app.js 503 '<h1>Awaiting deployment'
if grep -q 'secret source' /tmp/status-body; then exit 1; fi
status_page php.test /index.php 502 '<h1>Application unavailable'
status_page offline.test / 503 '<h1>Scheduled maintenance'
status_page offline.test /.well-known/acme-challenge/test 200 challenge
status_page bypass.test / 503 '<h1>Awaiting deployment'
status_page bypass.test / 503 '<h1>Scheduled maintenance' 127.0.0.2
status_page alias.test /style.css 503 'Back at 9 &lt;am&gt; &amp; &#36;host &#39; &#92;' 127.0.0.2
status_page gateway.test / 502 '<h1>Application unavailable'
# A separate loopback server stands in for the app. Do not reload the frontend.
cat >/tmp/backend.conf <<'BACKEND'
pid /tmp/backend.pid;
events {}
http { server {
 listen 127.0.0.1:19081;
 location / { return 200 'running'; }
 location = /own { return 502 'own error'; }
 location = /busy { return 503 'busy'; }
} }
BACKEND
nginx -c /tmp/backend.conf
status_page gateway.test / 200 running
status_page gateway.test /own 502 'own error'
status_page gateway.test /busy 503 busy
# Stop the synthetic backend worker while leaving its listening socket open.
backend=$(pgrep -P "$(cat /tmp/backend.pid)" -x nginx)
kill -STOP "$backend"
status_page gateway.test / 504 '<h1>Application unavailable'
kill -CONT "$backend"
status_page gateway.test / 200 running
nginx -c /tmp/backend.conf -s quit
sleep 0.3
status_page gateway.test / 502 '<h1>Application unavailable'
echo 'PASS pending, PHP-FPM and proxy failure, recovery, application errors, maintenance text, bypass and ACME'
