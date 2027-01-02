#!/usr/bin/env bash
# Real ingress, controller, SQLite, host helper and Nginx on disposable Linux.
set -Eeuo pipefail
trap 'echo "IP access test failed at line $LINENO"' ERR
export DEPLOYCP_VERSION=v1.4.3
source tests/install-linux.sh minimal
[[ -f /.dockerenv && ${DEPLOYCP_DISPOSABLE_TEST:-} == 1 && $(wc -l </proc/net/route) == 1 ]]
ln -s /tmp/install-tools/systemctl /usr/bin/systemctl
touch /tmp/install-tools/native
systemctl start nginx
source "$release/tests/testdata/runtime-actions.sh"
web="/platforms/$(printf website:1 | base64 | tr -d '=')"
root=/websites/1/manage/security
page /platforms/new
curl -fsS -o /tmp/created -b /tmp/jar -c /tmp/jar -H 'Accept: application/json' -H 'X-DeployCP-Async: platform' \
  --data-urlencode "_csrf=$(field _csrf)" -d 'create_kind=static&application_domain=ip.test&site_username=ipfixture&site_password=Lab-Only-Account-126' "$url/platforms"
grep -Fq "\"redirect\":\"$web\"" /tmp/created
runuser -u ipfixture -- sh -c 'echo fixture > /home/deploycp-sites/ip.test/htdocs/check.txt'
check(){
  local code
  for _ in {1..30}; do
    code=$(curl -sS --interface "$1" -H 'Host: ip.test' -o /tmp/probe -w '%{http_code}' http://127.0.0.1/check.txt 2>/dev/null) || code=000
    if [[ $code == "$2" ]]; then return; fi
    sleep .1
  done
  echo "Expected $2 from $1, got $code"; return 1
}
access(){
  page "$web"
  submit "$root/ip-access" "$web#security" -d "mode=$1&ip_revision=${3:-$(field ip_revision)}" --data-urlencode "addresses=$2"
}
check 127.0.0.2 200
page "$web"
submit "$root/ip-block" "$web#security" -d ip=127.0.0.1
check 127.0.0.1 403
page "$web"
stale=$(field ip_revision)
grep -Fq 'value="block" selected' /tmp/page
access allow $'127.0.0.1\n2001:db8::/48'
check 127.0.0.1 200
check 127.0.0.2 403
[[ $(sql 'SELECT count(*) FROM ip_blocks WHERE allow_only=1') == 2 ]]
access public '' "$stale"
access allow ''
access allow $'127.0.0.2\n127.0.0.2/32'
page "$web"
submit "$root/ip-block" "$web#security" -d ip=127.0.0.2
check 127.0.0.2 403
grep -q 'geo $dcp_private_1' /etc/nginx/sites-enabled/dcp-1.conf
# Force a validation failure in this isolated Nginx and check both rollbacks.
echo 'invalid_test_directive;' >/etc/nginx/conf.d/fail.conf
access public ''
unlink /etc/nginx/conf.d/fail.conf
nginx -t
[[ $(sql 'SELECT count(*) FROM ip_blocks WHERE allow_only=1') == 2 ]]
grep -q 'geo $dcp_private_1' /etc/nginx/sites-enabled/dcp-1.conf
check 127.0.0.2 403
access block '127.0.0.1'
check 127.0.0.1 403
check 127.0.0.2 200
access public ''
check 127.0.0.1 200
[[ $(sql 'SELECT count(*) FROM ip_blocks') == 0 ]]
page /profile
echo 'PASS legacy IP blocks, allowlist, invalid and stale edits, Nginx rollback, block and public access'
