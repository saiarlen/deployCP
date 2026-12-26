# Sourced by the offline test after installation and authentication.
load_database() {
  mariadb <<'SQL'
CREATE TABLE dcp_sample.counter (n bigint NOT NULL);
INSERT INTO dcp_sample.counter VALUES (0);
CREATE USER 'probe'@'127.0.0.1' IDENTIFIED BY 'lab-probe-only';
GRANT SELECT, UPDATE ON dcp_sample.counter TO 'probe'@'127.0.0.1';
SQL
  cat >/var/www/specimen/dbcheck.php <<'PHP'
<?php
mysqli_report(MYSQLI_REPORT_ERROR | MYSQLI_REPORT_STRICT);
$db = new mysqli("127.0.0.1", "probe", "lab-probe-only", "dcp_sample");
$db->query("UPDATE counter SET n=n+1");
if ($db->affected_rows === 1 && $db->query("SELECT n FROM counter")->fetch_row()[0] > 0) {
    echo "db-sentinel";
}
PHP
}

readiness_load() {
  local rounds=0 client file
  sample_databases
  prepare_sites
  [[ $(site_get dbcheck.php) == db-sentinel && $(site_get test.php) == php-fixture ]]
  [[ $(site_get node) == node-fixture && $(site_get go) == go-fixture && $(site_get python) == static-fixture ]]
  dd if=/dev/urandom of=/tmp/upload.bin bs=1M count=32 status=none
  page /profile
  echo "SOAK start seconds=$DEPLOYCP_LOAD_SECONDS"
  python3 -u /lab/sustained.py &
  client=$!
  # Verify fresh server archives while writes and authenticated requests continue.
  while kill -0 "$client" 2>/dev/null; do
    sleep 30
    kill -0 "$client" 2>/dev/null || break
    runuser -u postgres -- psql -X -v ON_ERROR_STOP=1 -qc 'UPDATE specimen SET n=n+1'
    [[ $(redis-cli incr rounds) == $((rounds+1)) ]]
    if (( rounds % 10 == 0 )); then
      sftp -q -b - -oUserKnownHostsFile=/tmp/hosts -oStrictHostKeyChecking=yes -i /tmp/testkey labuser@127.0.0.1 <<'SFTP'
put /tmp/upload.bin upload.bin
get upload.bin /tmp/received.bin
SFTP
      cmp /tmp/upload.bin /tmp/received.bin
      echo "SOAK verified 32 MiB SFTP round trip"
      file=$(bash "$core/scripts/linux/backup.sh")
      bash "$core/scripts/linux/check-backup.sh" "$file" >/dev/null
      echo "SOAK verified hot backup round=$rounds"
    fi
    if (( rounds == 1 )); then
      page /profile
      local begin end
      begin=$(date +%s%3N)
      submit_job runtime.install /settings/runtime-versions/node/add -d version=node18
      end=$(date +%s%3N)
      runuser -u deploycp-panel -- /var/lib/deploycp/runtimes/node/node18/bin/node --version
      echo "SOAK Node runtime install submit_to_observed_complete_ms=$((end-begin))"
    fi
    rounds=$((rounds+1))
  done
  wait "$client"
  [[ $rounds -gt 0 && $(runuser -u postgres -- psql -XAtqc 'SELECT n FROM specimen') == $((93+rounds)) ]]
  [[ $(mariadb -N -e 'SELECT n FROM dcp_sample.counter') == $((${DEPLOYCP_SITE_RATE:-4}*DEPLOYCP_LOAD_SECONDS+1)) ]]
  [[ -s /run/deploycp-cron-test && $(sql 'PRAGMA integrity_check') == ok ]]
  check_services full
  check_listener
  page /profile
  for unit in deploycp deploycp-ingress nginx php8.2-fpm mariadb postgresql@15-main redis-server sample-go sample-node sample-python; do
    [[ $(systemctl show "$unit" -p NRestarts --value) == 0 ]]
  done
  [[ $(awk '$1=="oom_kill" {print $2}' /proc/vmstat) == 0 ]]
  [[ -z $(systemctl --failed --no-legend --plain) ]]
  echo "PASS concurrent SQL and Redis rounds=$rounds, cron, SQLite, zero OOM kills and service restarts"
}
