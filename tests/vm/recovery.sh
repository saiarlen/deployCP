# Only sourced by the guarded systemd lab. Fixed payloads for two known sites.
# Never use these fixture-specific mappings to restore an arbitrary archive.
dr_home=/home/deploycp-sites/first.test
dr_ref="/platforms/$(printf website:1 | base64 | tr -d '=')"
dr_base=/websites/1/manage
dr_redis() { REDISCLI_AUTH=First-1345 redis-cli -p 16392 -n 2 "$@"; }
dr_maria() { MYSQL_PWD=First-1345 mariadb -h127.0.0.1 -u samplemy -N samplemy "$@"; }
dr_pg() { PGPASSWORD=First-1345 psql -h 127.0.0.1 -U samplepg -d samplepg -XAtq -v ON_ERROR_STOP=1 "$@"; }

dr_seed() {
  local app engine account
  page /profile
  submit_job site.provision /platforms -d 'create_kind=static&application_domain=first.test&site_username=firstuser&site_password=Long-Test-Only-123'
  runuser -u firstuser -- sh -c "echo preserved > $dr_home/htdocs/index.html"
  setfacl -m u:www-data:r-- "$dr_home/htdocs/index.html"
  page /profile
  submit_job certificate "$dr_base/ssl/self-signed"
  page /profile
  submit "$dr_base/ftp-users" "$dr_ref#ssh" -d 'username=labvirtual&password=Virtual-Only-123'
  page /profile
  submit "$dr_base/cron-jobs" "$dr_ref#cron-jobs" --data-urlencode 'schedule=* * * * *' --data-urlencode 'command=id -un > cron-owner'
  for engine in mariadb postgres; do
    account=samplemy
    if [[ $engine == postgres ]]; then account=samplepg; fi
    page /profile
    submit "$dr_base/database" "$dr_ref#databases" -d "engine=$engine&database=$account&username=$account&password=First-1345"
  done
  dr_maria -e 'CREATE TABLE payload(n int); INSERT INTO payload VALUES (345)'
  dr_pg -c 'CREATE TABLE payload(n int); INSERT INTO payload VALUES (789)'
  page /profile
  submit "$dr_base/redis" "$dr_ref#databases" -d 'port=16392&password=First-1345&db=2'
  [[ $(dr_redis set retained data) == OK && $(dr_redis set transient value EX 3600) == OK ]]
  app="/platforms/$(printf website:2 | base64 | tr -d '=')"
  page /profile
  submit /platforms "$app" -d 'create_kind=binary&application_domain=third.test'
  install -m755 -o dcp2 /lab/http-fixture /home/deploycp-sites/third.test/htdocs/server
  page /profile
  submit /websites/2/manage/create-app "$app#settings" -d 'port=19003&binary_path=/home/deploycp-sites/third.test/htdocs/server'
  sleep 1
  dr_probe
  sha256sum /etc/deploycp/ftps/server.{key,crt} "$dr_home/htdocs/index.html" \
    /home/deploycp-sites/third.test/htdocs/server /etc/nginx/sites-enabled/dcp-{1,2}.conf \
    /var/lib/deploycp/registry/{dcp-1.json,dcp-2.json,ftp.passwd} >/mnt/hashes
  cat /etc/machine-id >/mnt/source-id
  echo 'RECOVERY source seeded'
}

dr_probe() {
  local cert ttl
  cert=$(sql "SELECT cert_path FROM ssl_certificates WHERE domain='first.test'")
  [[ $(curl --cacert "$cert" --resolve first.test:443:127.0.0.1 -fsS https://first.test/) == preserved ]]
  [[ $(curl -fsS -H 'Host: third.test' http://127.0.0.1/) == go-fixture ]]
  [[ $(ps -o user= -p "$(systemctl show -p MainPID --value deploycp-app-third-test)") == dcp2 ]]
  [[ $(ftps_get labvirtual:Virtual-Only-123 index.html) == preserved ]]
  getfacl -cp "$dr_home/htdocs/index.html" | grep -Fxq 'user:www-data:r--'
  runuser -u firstuser -- test -w "$dr_home/htdocs/index.html"
  if runuser -u dcp2 -- test -w "$dr_home/htdocs/index.html"; then return 1; fi
  [[ $(dr_maria -e 'SELECT n FROM payload') == 345 && $(dr_pg -c 'SELECT n FROM payload') == 789 ]]
  dr_maria -e 'BEGIN; UPDATE payload SET n=1; ROLLBACK'
  dr_pg -c 'BEGIN; UPDATE payload SET n=1; ROLLBACK'
  [[ $(dr_redis get retained) == data && $(dr_redis ttl retained) == -1 && $(dr_redis get transient) == value ]]
  ttl=$(dr_redis ttl transient)
  (( ttl > 0 && ttl <= 3600 ))
  [[ $(sql 'PRAGMA integrity_check') == ok ]]
  echo "PASS managed HTTPS, FTPS, Go service, site ownership and ACL, SQL read/write, Redis TTL=$ttl"
}

dr_restore() {
  local root=/root/staging name uid gid home shell path
  [[ $(cat /etc/machine-id) != "$(cat /mnt/source-id)" ]]
  [[ $(wc -l <"$root/deploycp-identities") == 2 ]]
  while IFS=: read -r name uid gid home shell; do
    [[ $uid =~ ^[1-9][0-9]{3,}$ && $gid =~ ^[1-9][0-9]{3,}$ ]]
    [[ $name:$home:$shell == firstuser:$dr_home:/usr/local/bin/deploycp-rshell ||
       $name:$home:$shell == dcp2:/home/deploycp-sites/third.test:/usr/sbin/nologin ]]
    [[ ! -e $home && $(stat -c %u:%g "$root$home/htdocs") == "$uid:$gid" ]]
    groupadd -g "$gid" "$name"
    useradd -M -u "$uid" -g "$name" -d "$home" -s "$shell" "$name"
    if [[ $name == firstuser ]]; then
      usermod -aG deploycp-site-users firstuser
      echo firstuser:Replacement-Only-4678 | chpasswd
    fi
    cp -a "$root$home" "$home"
  done <"$root/deploycp-identities"

  install -d -o root -g root -m700 /var/log/deploycp/system/sites
  for path in /var/lib/deploycp/{registry,ssl,cron} /etc/deploycp/ftps; do
    cp -a "$root$path" "$(dirname "$path")/"
  done
  for path in /etc/nginx/sites-enabled/dcp-{1,2}.conf /etc/systemd/system/{deploycp-app-third-test,deploycp-redis-1}.service \
    /etc/proftpd/conf.d/deploycp-{tls,virtual}.conf /etc/cron.d/deploycp-website-1-1; do
    [[ -f $root$path && ! -L $root$path ]]
    cp -a "$root$path" "$path"
  done
  sha256sum -c /mnt/hashes >/dev/null
  mariadb <<'SQL'
CREATE DATABASE samplemy;
CREATE USER 'samplemy'@'127.0.0.1' IDENTIFIED BY 'First-1345', 'samplemy'@'localhost' IDENTIFIED BY 'First-1345';
GRANT ALL ON samplemy.* TO 'samplemy'@'127.0.0.1', 'samplemy'@'localhost';
SQL
  dr_maria <"$root/deploycp-databases/1.sql"
  runuser -u postgres -- psql -X -v ON_ERROR_STOP=1 -qc "CREATE ROLE samplepg LOGIN PASSWORD 'First-1345'"
  runuser -u postgres -- createdb --owner=samplepg samplepg
  dr_pg <"$root/deploycp-databases/2.sql" >/dev/null
  systemctl daemon-reload
  systemctl enable --now deploycp-redis-1 deploycp-app-third-test
  [[ $(dr_redis dbsize) == 0 ]]
  REDISCLI_AUTH=First-1345 python3 - <<'PY'
import base64, json, subprocess
with open('/root/staging/deploycp-databases/1.redis.json') as archive:
    keys = json.load(archive)
assert sorted(entry["key"] for entry in keys) == ["retained", "transient"]
for entry in keys:
    result = subprocess.run(["redis-cli", "-p", "16392", "-n", "2", "-x", "RESTORE",
                             entry["key"], str(entry["ttl_millis"])],
                            input=base64.b64decode(entry["payload"], validate=True),
                            check=True, stdout=subprocess.PIPE)
    assert result.stdout.strip() == b"OK"
PY
  [[ $(dr_redis save) == OK ]]
  proftpd -t
  systemctl restart proftpd
  echo 'RECOVERY restored roles, managed homes, registry, keys, application units and Redis'
}

dr_finish() {
  local before file
  dr_probe
  [[ $(sql "SELECT count(*) FROM settings WHERE key='after_snapshot'") == 0 ]]
  echo "RECOVERY service_ready_seconds=$SECONDS"
  before=$(stat -c %Y "$dr_home/cron-owner" 2>/dev/null || echo 0)
  for attempt in {1..75}; do
    if [[ -f $dr_home/cron-owner && $(stat -c %Y "$dr_home/cron-owner") -gt $before ]]; then break; fi
    sleep 1
  done
  [[ $(cat "$dr_home/cron-owner") == firstuser && $(stat -c %Y "$dr_home/cron-owner") -gt $before ]]
  file=$(bash "$core/scripts/linux/backup.sh")
  bash "$core/scripts/linux/check-backup.sh" "$file"
  bash "$repo" verify >/dev/null
  cat /proc/sys/kernel/random/boot_id >/root/dr-boot
  echo "PASS cron ownership and new verified backup from restored credentials elapsed_seconds=$SECONDS"
}

dr_platform() {
  local id restore="$dr_ref/manage/ops/restore" status
  page /profile
  submit_job site.backup "$dr_ref/manage/ops/backup"
  id=$(sql "SELECT max(id) FROM platform_backups WHERE website_id=1 AND status='completed'")
  [[ $id =~ ^[1-9][0-9]*$ ]]
  runuser -u firstuser -- sh -c "echo changed > $dr_home/htdocs/index.html"
  dr_maria -e 'UPDATE payload SET n=99'
  dr_pg -c 'UPDATE payload SET n=88'
  [[ $(dr_redis set retained changed) == OK && $(dr_redis set later yes) == OK ]]
  page /profile
  status=$(curl -sS -b /tmp/jar -o /dev/null -w '%{http_code}' --data-urlencode "_csrf=$(field _csrf)" \
      -d "scope=full&backup_id=$id" "$url$restore")
  [[ $status == 400 && $(dr_maria -e 'SELECT n FROM payload') == 99 && $(dr_pg -c 'SELECT n FROM payload') == 88 ]]
  page /profile
  submit_job site.restore "$restore" -d "scope=data&backup_id=$id&confirm_data=replace"
  [[ $(cat "$dr_home/htdocs/index.html") == changed && $(dr_redis exists later) == 0 ]]
  [[ $(dr_pg -c 'SELECT n FROM payload') == 789 && $(dr_maria -e 'SELECT n FROM payload') == 345 ]]
  [[ $(dr_redis get retained) == data && $(dr_redis ttl transient) -gt 0 ]]
  dr_pg -c 'UPDATE payload SET n=1000'
  page /profile
  submit_job site.restore "$restore" -d "scope=full&backup_id=$id&confirm_data=replace"
  [[ $(dr_pg -c 'SELECT n FROM payload') == 789 && $(cat "$dr_home/htdocs/index.html") == preserved ]]
  [[ $(stat -c %U "$dr_home/htdocs/index.html") == firstuser ]]
  [[ $(sql "SELECT count(*) FROM platform_backups WHERE website_id=1 AND kind='pre-restore' AND status='completed'") -ge 2 ]]
  echo 'PASS unconfirmed replacement refused, data-only and combined platform recovery with safety copies'
}
