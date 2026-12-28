#!/bin/sh
# Disposable, network-isolated Nginx image with the TestSiteIPAccess fixture.
set -eu
[ "$(id -u)" = 0 ] && [ -f /.dockerenv ] && [ "${DEPLOYCP_DISPOSABLE_TEST:-}" = 1 ] &&
  [ "$(wc -l </proc/net/route)" -eq 1 ] && [ ! -e /home/deploycp-sites ] && [ -s ip-access.conf ] || exit 2
if [ ! -e /tmp/ip-test-tls/privkey.pem ]; then
  mkdir -p /tmp/ip-test-tls
  openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=private.test -keyout /tmp/ip-test-tls/privkey.pem -out /tmp/ip-test-tls/fullchain.pem 2>/dev/null
fi
for host in private public auth maintenance wordpress; do
  root=/home/deploycp-sites/$host.test/htdocs
  mkdir -p "$root"
  echo "$host" >"$root/index.html"
done
echo 'tester:{PLAIN}fixture' >/tmp/ip-test-auth
mkdir -p /var/lib/deploycp/acme/.well-known/acme-challenge /run/deploycp-containers
echo challenge >/var/lib/deploycp/acme/.well-known/acme-challenge/test-_123
# One synthetic trusted edge on loopback supplies IPv6 client addresses.
# All other sources must ignore those headers.
sed '/^ real_ip_header/i\
 set_real_ip_from 127.0.0.8;
' ip-access.conf >/etc/nginx/conf.d/ip-access.conf
cat >/etc/nginx/conf.d/ip-backend.conf <<'END'
server {
 listen 127.0.0.1:18088;
 listen unix:/run/deploycp-containers/44.sock;
 return 200 'application';
}
END
nginx -t
nginx
trap 'nginx -s quit' EXIT
check(){
  ip=$1; host=$2; uri=$3; expected=$4; scheme=$5; shift 5
  code=$(curl -ksS --max-time 3 --interface "$ip" --resolve "$host:80:127.0.0.1" --resolve "$host:443:127.0.0.1" \
    -H 'X-Real-IP: 127.0.0.1' -H 'X-Forwarded-For: 127.0.0.1' -H "CF-Connecting-IP: ${visitor:-127.0.0.1}" \
    -o /tmp/response -w '%{http_code}' "$@" "$scheme://$host$uri")
  [ "$code" = "$expected" ] || { echo "$ip $host$uri returned $code, expected $expected"; exit 1; }
}
for host in private.test alias.private.test; do
  for scheme in http https; do
    check 127.0.0.1 "$host" / 200 "$scheme"
    grep -qx private /tmp/response
    check 127.0.0.5 "$host" / 200 "$scheme"
    check 127.0.0.2 "$host" / 403 "$scheme"
    check 127.0.0.2 "$host" /old 403 "$scheme"
    check 127.0.0.1 "$host" /old 301 "$scheme"
    check 127.0.0.2 "$host" /.well-known/acme-challenge/test-_123 200 "$scheme"
    grep -qx challenge /tmp/response
    check 127.0.0.2 "$host" /.well-known/acme-challenge/ 403 "$scheme"
  done
done
visitor=2001:db8::123 check 127.0.0.8 private.test / 200 http
visitor=2001:db9::123 check 127.0.0.8 private.test / 403 http
visitor=2001:db8::123 check 127.0.0.2 private.test / 403 http
check 127.0.0.2 public.test / 200 http
grep -qx public /tmp/response
check 127.0.0.2 auth.test / 403 http -u tester:fixture
check 127.0.0.1 auth.test / 401 http
check 127.0.0.1 auth.test / 200 http -u tester:fixture
check 127.0.0.4 auth.test / 200 http
check 127.0.0.2 maintenance.test / 403 http
check 127.0.0.1 maintenance.test / 503 http
check 127.0.0.2 wordpress.test /index.php 403 http
check 127.0.0.1 wordpress.test /wp-config.php 403 http
for host in app.test node.test python.test go.test; do
  check 127.0.0.2 "$host" /api 403 http -H 'Upgrade: websocket' -H 'Connection: Upgrade'
  check 127.0.0.1 "$host" /api 200 http
  grep -qx application /tmp/response
done
echo 'PASS Nginx site IP access, TLS, aliases, CIDR, ACME, authentication, maintenance, WordPress, proxy and Docker socket'
