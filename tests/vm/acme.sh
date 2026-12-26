# Sourced only by the guarded disposable VM. This replaces the CA endpoint
# in the guest's Certbot configuration, never in DeployCP or the host OS.
[[ $mode == readiness-acme && $(ls /sys/class/net) == lo && -x /lab/pebble ]]
[[ ! -e /var/lib/deploycp/registry/acme && $(sql 'select count(*) from platforms') == 0 ]]
echo '127.0.0.1 first.test alt.first.test control.test local.test' >>/etc/hosts
openssl req -newkey rsa:2048 -nodes -x509 -days 1 -subj /CN=localhost \
  -addext 'subjectAltName=IP:127.0.0.1,DNS:localhost' \
  -keyout /root/issuer.key -out /usr/local/share/ca-certificates/lab-issuer.crt 2>/dev/null
update-ca-certificates >/dev/null
cat >/root/pebble.json <<'JSON'
{"pebble":{
  "listenAddress":"127.0.0.1:14000",
  "managementListenAddress":"127.0.0.1:15000",
  "certificate":"/usr/local/share/ca-certificates/lab-issuer.crt",
  "privateKey":"/root/issuer.key",
  "httpPort":80,"tlsPort":443,
  "profiles":{"default":{"description":"short-lived lab certificates","validityPeriod":420}}
}}
JSON
systemd-run -q --unit=lab-ca --setenv=PEBBLE_VA_NOSLEEP=1 --setenv=PEBBLE_AUTHZREUSE=0 \
  --setenv=PEBBLE_WFE_NONCEREJECT=0 /lab/pebble -config /root/pebble.json
for i in {1..25}; do
  if curl -fsS https://127.0.0.1:15000/roots/0 >/root/root.pem 2>/dev/null; then break; fi
  sleep 1
done
openssl x509 -in /root/root.pem -noout -subject
install -d /etc/letsencrypt
echo 'server = https://127.0.0.1:14000/dir' >/etc/letsencrypt/cli.ini
certbot --version
echo 'ACME Pebble ready, HTTP-01 validation enabled'
acme_diag() {
  echo "ACME failed at line $1"
  journalctl -b -u deploycp --no-pager | grep -Ei 'renewal|renew managed' | tail -3 || :
  journalctl -u lab-ca --no-pager | grep -Ei 'validating|issuing|error|order|challenge' | tail -7 || :
  grep -Ei 'error|fail|denied|unauthorized' /var/lib/deploycp/registry/acme-logs/letsencrypt.log 2>/dev/null | cut -c1-200 | tail -5 || :
}
trap 'acme_diag "$LINENO"' ERR
serial() {
  openssl s_client -connect 127.0.0.1:443 -servername "$1" -CAfile /root/root.pem \
    -verify_hostname "$1" -verify_return_error </dev/null 2>/dev/null | openssl x509 -noout -serial
}
site_valid() {
  local name
  for name in first.test alt.first.test; do
    [[ $(curl -fsS --cacert /root/root.pem "https://$name/") == preserved ]]
  done
  curl -fsS --cacert /root/root.pem https://control.test/login >/tmp/ssl-login
  grep -Fq '_csrf' /tmp/ssl-login
}
web="/platforms/$(printf website:1 | base64 | tr -d '=')"
page /profile
submit_job site.provision /platforms -d 'create_kind=static&application_domain=first.test&site_username=firstuser&site_password=Long-Test-Only-123'
runuser -u firstuser -- sh -c 'echo preserved > "$HOME/htdocs/index.html"'
page /profile
submit /websites/1/manage/domain "$web#domains" -d domain=alt.first.test
sleep 1
page /profile
submit_job certificate /websites/1/manage/ssl/letsencrypt
[[ $(sql "select count(*) from ssl_certificates where domain='first.test' and auto_renew=1 and status='active' and renewal_next_at is not null") == 1 ]]
page /profile
submit /settings/general '/settings?tab=general' -d panel_custom_domain=control.test
[[ $(sql "select value from settings where key='panel_custom_domain'") == control.test ]]
sleep 1
site_valid
original=$(serial first.test)
panel=$(serial control.test)
[[ $original == "$(serial alt.first.test)" && $original != "$panel" ]]
oldpath=$(sql "select cert_path from ssl_certificates where domain='first.test'")
[[ $(openssl x509 -in "$oldpath" -noout -serial) == "$original" ]]
if openssl x509 -in "$oldpath" -checkend 480 -noout >/dev/null; then
  echo 'Expected an imminent expiry for this isolated test'
  exit 1
fi
echo 'PASS ACME HTTP-01, real Certbot issuance, primary and alias SAN, panel TLS and trusted client requests'
page /profile
submit_job site.provision /platforms -d 'create_kind=static&application_domain=local.test'
page /profile
submit_job certificate /websites/2/manage/ssl/self-signed
unchanged=$(sql "select cert_path from ssl_certificates where domain='local.test' and auto_renew=0")
[[ -s $unchanged ]]
# A new name with no DNS entry must fail HTTP-01 without breaking the active
# site. Remove it again so the scheduled run must renew the original lineage.
page /profile
submit /websites/1/manage/domain "$web#domains" -d domain=unreachable.test
alias_id=$(sql "select id from website_domains where domain='unreachable.test'")
[[ $alias_id =~ ^[1-9][0-9]*$ ]]
page /profile
submit /websites/1/manage/ssl/letsencrypt "$web#ssl"
[[ $(sql "select state from operation_jobs where kind='certificate' order by id desc limit 1") == failed ]]
[[ $(sql "select cert_path from ssl_certificates where domain='first.test'") == "$oldpath" ]]
[[ $(serial first.test) == "$original" ]]
site_valid
page /profile
submit "/websites/1/manage/domain/$alias_id/delete" "$web#domains"
[[ $(sql "select count(*) from website_domains where domain='unreachable.test'") == 0 ]]
echo 'PASS unresolvable alias refused without disrupting existing HTTPS'
echo 'ACME waiting for controller renewal without invoking a manual renewal'
for i in {1..185}; do
  sleep 2
  newpath=$(sql "select cert_path from ssl_certificates where domain='first.test'")
  if [[ $oldpath != "$newpath" && $original != "$(serial first.test)" && $panel != "$(serial control.test)" ]]; then break; fi
done
site_valid
[[ -s $newpath && $newpath != "$oldpath" && ! -e $oldpath ]]
[[ $(serial first.test) != "$original" && $(serial first.test) == "$(serial alt.first.test)" ]]
[[ $(serial control.test) != "$panel" && $(serial first.test) == "$(openssl x509 -in "$newpath" -noout -serial)" ]]
[[ $(sql "select cert_path from ssl_certificates where domain='local.test' and auto_renew=0") == "$unchanged" && -s $unchanged ]]
nginx -t
echo "PASS unattended renewal with new serials served by Nginx, unchanged self-signed certificate, elapsed_s=$SECONDS"
