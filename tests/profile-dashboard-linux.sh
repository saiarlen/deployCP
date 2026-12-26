#!/usr/bin/env bash
set -euo pipefail
# Exercise the real HTTP controller, peer credentials and advisory lock.
# Only package requests and systemd activation are simulated.
[[ -f /.dockerenv && ${DEPLOYCP_DISPOSABLE_TEST:-} == 1 && $EUID == 0 && ! -e /usr/sbin/apt-get && ! -e /usr/sbin/systemctl ]] || exit 2
source tests/install-linux.sh minimal
mkdir -m 700 /tmp/dcp-profile
trap 'rm -f /usr/sbin/{systemctl,apt-get}; rm -rf /tmp/dcp-profile' EXIT
printf '%s\n' 'nginx.service enabled' > /tmp/dcp-profile/units
cat >/usr/sbin/systemctl <<'SH'
#!/usr/bin/env bash
if [[ "$1" == list-unit-files ]]; then cat /tmp/dcp-profile/units; exit 0; fi
echo "$*" >> /tmp/dcp-profile/actions
SH
cat >/usr/sbin/apt-get <<'SH'
#!/usr/bin/env bash
set -eu
echo "$*" >> /tmp/dcp-profile/packages
[[ "$1" == install ]] || exit 0
sleep 1
[[ ! -e /tmp/dcp-profile/fail ]] || exit 1
for pkg in "$@"; do
  case "$pkg" in
    php-fpm) unit=php8.2-fpm ;;
    mariadb-server) unit=mariadb ;;
    postgresql) unit=postgresql ;;
    redis-server) unit=redis-server ;;
    varnish) unit=varnish ;;
    proftpd-basic) unit=proftpd ;;
    *) continue ;;
  esac
  echo "$unit.service disabled" >>/tmp/dcp-profile/units
done
SH
chmod 755 /usr/sbin/{apt-get,systemctl}
python3 - <<'SOCKET' &
import os,pwd,socket,subprocess
path='/run/deploycp/host.sock'
uid=pwd.getpwnam('deploycp-panel').pw_uid
with socket.socket(socket.AF_UNIX) as server:
    server.bind(path)
    os.chmod(path,0o600)
    os.chown(path,uid,-1)
    server.listen()
    while True:
        conn,_=server.accept()
        with conn:
            subprocess.run(['/opt/deploycp/bin/deploycp','host-action'],stdin=conn,cwd='/')
SOCKET
for i in {1..50}; do [[ ! -S /run/deploycp/host.sock ]] || break; sleep .1; done
state() { sql "SELECT value FROM settings WHERE key='$1'"; }
wait_profile() {
  for i in {1..160}; do
    if [[ $(state profile_operation) == "$1" ]]; then return 0; fi
    sleep .1
  done
  tail -6 /var/log/deploycp/controller/profile-install.log
  return 1
}
request_profile() {
  page "/settings?tab=services&profile=$1"
  submit /settings/services/expand '/settings?tab=services#installation' -d "profile=$1" --data-urlencode "components=$2"
}
sql "INSERT OR REPLACE INTO settings(key,value) VALUES('profile_operation','running')"
page '/settings?tab=services&profile=standard'
[[ $(state profile_operation) == failed && $(field components) == 'php mariadb' ]]
request_profile standard php
[[ ! -e /tmp/dcp-profile/packages ]]
request_profile standard 'php mariadb'
if flock -n "$db.operations.lock" true; then exit 1; fi
wait_profile complete
page '/settings?tab=services&profile=standard'
[[ -z $(field components) && $(state installed_profile) == standard ]]
plan='postgres redis ftp varnish'
page '/settings?tab=services&profile=full'
[[ $(field components) == "$plan" ]]
touch /tmp/dcp-profile/fail
request_profile full "$plan"
wait_profile failed
[[ $(state installed_profile) == standard ]]
unlink /tmp/dcp-profile/fail
request_profile full "$plan"
wait_profile complete
page '/settings?tab=services&profile=full'
[[ -z $(field components) && $(state installed_profile) == full ]]
grep -Fxq 'TLSRequired on' /etc/proftpd/conf.d/deploycp-tls.conf
/usr/sbin/proftpd -t
[[ $(grep -c 'enable --now mariadb.service' /tmp/dcp-profile/actions) == 1 ]]
if grep -E '^(stop|restart|enable .*nginx)' /tmp/dcp-profile/actions; then exit 1; fi
[[ $(sql "SELECT COUNT(*) FROM operation_jobs WHERE kind='profile.expand' AND state='complete' AND stage='save'") == 2 ]]
[[ $(sql "SELECT COUNT(*) FROM operation_jobs WHERE kind='profile.expand' AND state='failed'") == 1 ]]
echo 'PASS socket-based profile expansion, stale plan, locking, failure, retry and installed services'

# A newly registered local database now depends on the expanded service.
sql "INSERT INTO database_connections(label,engine,host,port,database,username,password_enc)
     VALUES('Example','mariadb','127.0.0.1',3306,'example','example','unused')"
for action in stop disable; do
  submit "/services/mariadb/actions/$action" '/settings?tab=services'
  page '/settings?tab=services'
  grep -Fq "cannot $action mariadb while a local database connection depends on it" /tmp/page
done
[[ $(sql "SELECT COUNT(*) FROM audit_logs WHERE action='service.action.blocked' AND resource_id='mariadb'") == 2 ]]
echo 'PASS dashboard blocked and audited stop and disable for a local database dependency'
