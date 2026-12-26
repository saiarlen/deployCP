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
