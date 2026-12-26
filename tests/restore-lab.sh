#!/bin/bash
# Run only in a disposable offline Debian container or restore VM.
# See docs/v1.2-validation.md for prerequisites.
set -euo pipefail
[[ $EUID == 0 && ${DEPLOYCP_RESTORE_LAB:-} == 1 ]]
guest=0
if grep -qw 'deploycp_restore_lab=1' /proc/cmdline; then
  guest=1
else
  [[ -f /.dockerenv ]]
fi
[[ $(wc -l < /proc/net/route) == 1 && ! -e /var/lib/deploycp ]]
export GOTOOLCHAIN=local GOPROXY=off
install -d -m755 /opt/deploycp/bin /home/deploycp-sites /var/lib/deploycp /etc/nginx/sites-enabled /run/deploycp
useradd -r -U -M -d /nonexistent -s /usr/sbin/nologin deploycp-panel
groupadd -g 1057 dcp57
useradd -u 1057 -g 1057 -M -d /home/deploycp-sites/lab.test -s /usr/sbin/nologin dcp57
install -d -m700 -o dcp57 -g dcp57 /home/deploycp-sites/lab.test{,/htdocs}
runuser -u dcp57 -- sh -c 'echo original > /home/deploycp-sites/lab.test/htdocs/index.html'
install -d -m700 -o deploycp-panel -g deploycp-panel /var/lib/deploycp/panel-backups
install -d -o mysql -g mysql /run/mysqld
pg_isready -q || pg_ctlcluster 15 main start
if ! mariadb-admin ping --silent; then
  mariadbd --user=mysql --bind-address=127.0.0.1 --skip-networking=0 &
  for i in {1..60}; do mariadb-admin ping --silent && break; sleep 1; done
  mariadb-admin ping --silent
fi
redis-server --bind 127.0.0.1 --port 16388 --save "" --appendonly no --requirepass fixture-pass --daemonize yes --dir /tmp
if (( guest )); then
  [[ ! -e /etc/deploycp ]]
  install -d -m700 /etc/deploycp
  install -d -o deploycp-panel -g deploycp-panel -m700 /var/lib/deploycp/db
  printf '%s\n' 'SQLITE_PATH=/var/lib/deploycp/db/inspection.sqlite' 'PLATFORM_MODE=auto' > /etc/deploycp/config.env
  if grep -qw deploycp_repair_lab=1 /proc/cmdline; then
    export DEPLOYCP_LAB_REPAIR=1
    printf '%s\n' SESSION_SECRET=restore-test-secret RUNTIME_ROOT=/var/lib/deploycp/runtimes DEFAULT_SITE_ROOT=/home/deploycp-sites >> /etc/deploycp/config.env
    install -d /var/lib/deploycp/runtimes
    if ! command -v sudo >/dev/null; then
      tar xf /dev/vdb sudo.deb
      dpkg -i ./sudo.deb
    fi
    tar xf /dev/vdb profiles.sh bootstrap.test
    install -m755 bootstrap.test /tmp/bootstrap.test
    install -d /var/log/deploycp/system
    source /lab/profiles.sh
    VARNISH_MAIN_VCL=/etc/varnish/default.vcl
    VARNISH_CONFIG_DIR=/etc/varnish/deploycp.d
    VARNISH_INCLUDE_VCL=$VARNISH_CONFIG_DIR/deploycp.vcl
    configure_new_varnish_shutdown apt
    ensure_varnish_integration
    printf '%s\n' '# DeployCP managed ProFTPD settings' 'RequireValidShell off' 'DefaultRoot ~' 'Umask 002 002' > /etc/proftpd/conf.d/deploycp.conf
    systemctl start nginx ssh proftpd cron
    systemctl restart varnish
    [[ $(systemctl show varnish -p KillMode --value) == mixed ]]
  fi
  chmod 600 /etc/deploycp/config.env
  install -m755 /lab/deploycp /opt/deploycp/bin/deploycp
  install -m755 /lab/services.test /tmp/services.test
  if [[ ${DEPLOYCP_LAB_REPAIR:-} == 1 ]]; then
    # This runs before there is a database. It must not create one.
    /opt/deploycp/bin/deploycp prepare-update
    [[ ! -e /var/lib/deploycp/db/inspection.sqlite ]]
    usermod -aG deploycp-site-users -s /usr/local/bin/deploycp-rshell dcp57
  fi
  cd /
  exec /lab/hostops.test -test.v -test.run '^TestRestoreLabHost$'
fi
go build -o /opt/deploycp/bin/deploycp .
go test -tags restorelab -c -o /tmp/services.test ./internal/services
go test -tags restorelab -count=1 -v -run '^TestRestoreLabHost$' ./internal/hostops
