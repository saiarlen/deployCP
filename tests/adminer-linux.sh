#!/usr/bin/env bash
# Only for fresh Debian Docker test images with no external network or mounts.
set -euo pipefail
[[ -f /.dockerenv && "${DEPLOYCP_DISPOSABLE_DB_TEST:-}" == 1 && $EUID == 0 ]] || exit 2
[[ $(wc -l </proc/net/route) == 1 && ! -e /opt/deploycp && ! -e /var/lib/deploycp && ! -e /etc/deploycp ]]
export DEPLOYCP_DISPOSABLE_TEST=1 GOTOOLCHAIN=local GOPROXY=off
go build -o deploycp .
CGO_ENABLED=0 go build -o deploycp-ingress ./cmd/ingress
service mariadb start
service postgresql start
# Exercise the v1.2 installer layout, identities and shared operations lock.
# Keep the simulated package manager and systemctl local to the installer.
(source tests/install-linux.sh full)
id deploycp-dbui
mariadb <<'SQL'
CREATE DATABASE dcp_fixture;
CREATE USER 'dcp_fixture'@'127.0.0.1' IDENTIFIED BY 'fixture-password';
GRANT SELECT ON dcp_fixture.* TO 'dcp_fixture'@'127.0.0.1';
CREATE TABLE dcp_fixture.dcp_sentinel (id int);
INSERT INTO dcp_fixture.dcp_sentinel VALUES (4321);
SQL
runuser -u postgres -- psql -v ON_ERROR_STOP=1 <<'SQL'
CREATE USER dcp_fixture PASSWORD 'fixture-password';
CREATE DATABASE dcp_fixture OWNER dcp_fixture;
SQL
PGPASSWORD=fixture-password psql -h 127.0.0.1 -U dcp_fixture -v ON_ERROR_STOP=1 -c 'CREATE TABLE dcp_sentinel (id int); INSERT INTO dcp_sentinel VALUES (5678)'
go test -count=1 ./internal/services -run '^TestIsolatedAdminerLinux$' -v
pid="$(pgrep -u deploycp-dbui -f '127.0.0.1:18081')"
[[ "$(awk '/^Uid:/{print $2}' "/proc/$pid/status")" == "$(id -u deploycp-dbui)" ]]
[[ "$(awk '/^Groups:/{print NF}' "/proc/$pid/status")" == 1 ]]
echo "PASS dedicated Adminer uid and no supplemental groups"

# Validate scheduled logical backups by loading them into separate databases.
mariadb -e "GRANT SELECT ON mysql.proc TO 'dcp_fixture'@'127.0.0.1'; GRANT TRIGGER, SHOW VIEW ON dcp_fixture.* TO 'dcp_fixture'@'127.0.0.1';"
export DEPLOYCP_DUMP_FIXTURE="$(mktemp -d)"
sed -i 's/^BACKUP_INCLUDE_DATABASES=false$/BACKUP_INCLUDE_DATABASES=true/' /etc/deploycp/config.env
grep -qx BACKUP_INCLUDE_DATABASES=true /etc/deploycp/config.env
go test -count=1 ./internal/bootstrap -run '^TestScheduledDatabaseBackups$' -v
bash scripts/linux/check-backup.sh /var/lib/deploycp/backups/deploycp-backup-*.tar.gz
mariadb -e "CREATE DATABASE dcp_restored"
mariadb dcp_restored < "$DEPLOYCP_DUMP_FIXTURE/1.sql"
[[ "$(mariadb -N dcp_restored -e 'SELECT id FROM dcp_sentinel')" == 4321 ]]
runuser -u postgres -- createdb --owner=dcp_fixture dcp_restored
PGPASSWORD=fixture-password psql -X -h 127.0.0.1 -U dcp_fixture -d dcp_restored -v ON_ERROR_STOP=1 < "$DEPLOYCP_DUMP_FIXTURE/2.sql"
[[ "$(PGPASSWORD=fixture-password psql -XAt -h 127.0.0.1 -U dcp_fixture -d dcp_restored -v ON_ERROR_STOP=1 -c 'SELECT id FROM dcp_sentinel')" == 5678 ]]
echo "PASS scheduled SQL backup and restore into independent databases"
