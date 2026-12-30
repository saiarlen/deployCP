#!/usr/bin/env bash
# Run only in a fresh, disposable, network-isolated Linux container. The real
# updater writes host paths. The service controller simulates systemd only.
set -euo pipefail
[[ -f /.dockerenv && "${DEPLOYCP_DISPOSABLE_TEST:-}" == 1 && $EUID == 0 && ! -e /usr/local/bin/deploycp ]] || exit 2
# Use the supplied controller and its compiled UI when available. The harness provides service
# identities and the test-only restart failure injection points.
export DEPLOYCP_VERSION=v1.2.3
if [[ -x ./prior-controller ]]; then
  if cmp -s ./prior-controller ./deploycp; then exit 1; fi
  prior_build=true
  mv ./deploycp ./candidate
  mv ./prior-controller ./deploycp
  DEPLOYCP_VERSION=$(./deploycp --version)
  prior_version=$DEPLOYCP_VERSION
  if [[ -d prior-frontend ]]; then
    mv frontend candidate-frontend
    mv prior-frontend frontend
    echo "Testing previous UI and controller $DEPLOYCP_VERSION"
  fi
fi
source tests/install-linux.sh minimal
# The older host has neither of the new policies. Install them only on commit.
mv /etc/cron.d/deploycp-catalog /tmp/fresh-catalog-schedule
mv /etc/logrotate.d/deploycp-site-logs /tmp/fresh-site-log-policy
cp /etc/logrotate.d/deploycp /tmp/original-log-policy
if [[ -x "$release/candidate" ]]; then
  mv "$release/candidate" "$release/deploycp"
  if [[ -d "$release/candidate-frontend" ]]; then
    mv "$release/frontend" /tmp/previous-frontend
    mv "$release/candidate-frontend" "$release/frontend"
  fi
  echo "Testing upgrade between different controller builds"
fi
export DEPLOYCP_VERSION=v1.4.2
sqlite3() { command sqlite3 -cmd '.timeout 10000' "$@"; }
scratch=$(mktemp -d)
old_tree=$(stat -c '%d:%i' "$CORE_DIR")
cp "$ENV_FILE" "$scratch/original"
cp bin/deploycp "$scratch/previous"
cp bin/deploycp-ingress "$scratch/previous-ingress"
echo 'customer content' > "$SITES_DIR/index.html"
echo '# unmanaged nginx' > /etc/nginx/sites-available/customer.conf
# Host actions invoke systemctl by absolute path. Use the same disposable
# service shim as the installer, with a real reload of the lab Nginx.
if [[ ! -e /usr/bin/systemctl ]]; then ln -s /tmp/install-tools/systemctl /usr/bin/systemctl; fi
touch /tmp/install-tools/native
systemctl start nginx
# A managed Node site from v1.2.7, independent of the current generator.
useradd -U -m -d "$SITES_DIR/older.test" -s /usr/sbin/nologin older
install -d -m 0700 /var/lib/deploycp/registry
printf '{"ID":19,"Domain":"older.test","Kind":"node","User":"older","UID":%d,"GID":%d}' \
  "$(id -u older)" "$(id -g older)" >/var/lib/deploycp/registry/dcp-19.json
vhost=/etc/nginx/sites-enabled/dcp-19.conf
cat >"$scratch/old-vhost" <<'CONF'
server {
 listen 80;
 server_name older.test;
@SPACE@
 root /home/deploycp-sites/older.test/htdocs;
 disable_symlinks on;
 index index.php index.html;
 location ^~ /.well-known/acme-challenge/ { root /var/lib/deploycp/acme; }
 location ~ /\. { deny all; }
 location / { return 503; }
}
CONF
# The old template includes one space on the empty TLS line.
sed -i 's/^@SPACE@$/ /' "$scratch/old-vhost"
install -m 0644 "$scratch/old-vhost" "$vhost"
systemctl stop deploycp
sqlite3 "$db" <<'SQL'
INSERT INTO users(username,email,password_hash) VALUES('fixture','fixture@example.invalid','preserve-hash');
INSERT INTO platforms(name,type,app_runtime,root_path,port,enabled) VALUES('client','proxy','go','/srv/custom/htdocs',3210,0);
INSERT INTO settings(key,value) VALUES('CLIENT','preserve-setting');
INSERT INTO database_connections(label,engine,host,port,database,username,password_enc,website_id)
 VALUES('db','postgres','localhost',5432,'db','client','preserve-ciphertext',1);
SQL
check_data() {
  [[ "$(sqlite3 "$db" 'PRAGMA integrity_check')" == ok ]]
  [[ "$(sqlite3 "$db" "SELECT password_hash FROM users WHERE username='fixture'")" == preserve-hash ]]
  [[ "$(sqlite3 "$db" 'SELECT port,enabled,root_path FROM platforms WHERE id=1')" == '3210|0|/srv/custom/htdocs' ]]
  [[ "$(sqlite3 "$db" "SELECT value FROM settings WHERE key='CLIENT'")" == preserve-setting ]]
  [[ "$(sqlite3 "$db" 'SELECT password_enc FROM database_connections WHERE website_id=1')" == preserve-ciphertext ]]
  grep -qx 'customer content' "$SITES_DIR/index.html"
  grep -qx '# unmanaged nginx' /etc/nginx/sites-available/customer.conf
  [[ "$(stat -c %a "$ENV_FILE")" == 600 ]]
  systemctl is-active --quiet deploycp
}
update() { bash "$release/scripts/linux/update.sh" "$@"; }
check_previous() {
  check_data
  [[ $(stat -c '%d:%i' "$CORE_DIR") == "$old_tree" && ! -e /opt/.deploycp-update ]]
  cmp "$scratch/previous" "$CORE_DIR/bin/deploycp"
  cmp "$scratch/previous" /usr/local/libexec/deploycp-transfer
  cmp "$scratch/previous-ingress" "$CORE_DIR/bin/deploycp-ingress"
  cmp "$scratch/original" "$ENV_FILE"
  cmp "$scratch/old-vhost" "$vhost"
  [[ "$(sqlite3 "$db" "SELECT count(*) FROM sqlite_master WHERE name='deploycp_schema'")" == 1 ]]
}
systemctl start deploycp
check_previous
# Model a pre-channel installation with only its original pinned key.
mv /var/lib/deploycp/recovery-public.pem "$scratch/root"
mv /var/lib/deploycp/deploycp-channel.json "$scratch/policy"
mv "$CORE_DIR/scripts/linux/deploycp-channel.json" "$scratch/old-policy"
# Disk preflight must fail before stopping the original services.
cat >/tmp/install-tools/df <<'SH'
#!/usr/bin/env bash
echo "fixture 100 100 0 100% /"
SH
chmod +x /tmp/install-tools/df
if update; then exit 1; fi
unlink /tmp/install-tools/df
cmp "$scratch/root" /var/lib/deploycp/recovery-public.pem
cmp "$scratch/policy" /var/lib/deploycp/deploycp-channel.json
echo "PASS enrollment with existing release pin survives failed update"
check_previous
echo 'PASS insufficient disk space refusal before release exchange'
for fault in fail interrupt; do
  touch "/tmp/$fault"
  if update; then echo "injected $fault was ignored" >&2; exit 1; fi
  [[ ! -f "/tmp/$fault" ]]
  if [[ "$fault" == interrupt ]]; then
    [[ -e "$db.update-pending" ]]
    # A damaged recovery set must never be copied over a live database.
    journal=(/var/lib/deploycp/updates/*/snapshot)
    cp -p "${journal[0]}" "$scratch/saved"
    printf 'bad' > "${journal[0]}"
    if update --recover-only; then exit 1; fi
    [[ -e "$db.update-pending" && -f "${journal[0]}" ]]
    cp -p "$scratch/saved" "${journal[0]}"
    update --recover-only
    [[ ! -e "$db.update-pending" ]]
  fi
  check_previous
  echo "PASS $fault rollback"
done
# The service manager can report active before the panel answers HTTP.
# Force a rollback and fail just the updater's readiness probe.
cat >/tmp/install-tools/curl <<'SH'
#!/usr/bin/env bash
if [[ "$*" == *"--max-time 3 http://127.0.0.1:2024/robots.txt"* ]]; then exit 7; fi
exec /usr/bin/curl "$@"
SH
chmod +x /tmp/install-tools/curl
touch /tmp/fail
if update >"$scratch/readiness.log" 2>&1; then exit 1; fi
grep -Fq 'DeployCP HTTP readiness check failed' "$scratch/readiness.log"
[[ ! -e /tmp/fail && -e "$db.update-pending" ]]
unlink /tmp/install-tools/curl
systemctl is-active --quiet deploycp
running_pair=$(cat /tmp/controller.pid /tmp/ingress.pid)
update --recover-only
[[ $(cat /tmp/controller.pid /tmp/ingress.pid) == "$running_pair" ]]
[[ ! -e "$db.update-pending" ]]
check_previous
page /profile
[[ ! -e /etc/cron.d/deploycp-catalog ]]
[[ ! -e /etc/logrotate.d/deploycp-site-logs ]]
echo 'PASS rollback remains pending until HTTP is ready'
update
# The exchange removed the directory inherited from the old installation.
# Re-enter the new release before check_data starts the systemctl shim.
cd "$CORE_DIR"
check_data
[[ $(stat -c '%d:%i' "$CORE_DIR") != "$old_tree" && ! -e /opt/.deploycp-update ]]
diff <(grep -v '^APP_VERSION=' "$scratch/original") <(grep -v '^APP_VERSION=' "$ENV_FILE")
[[ "$(sqlite3 "$db" 'SELECT MAX(version) FROM deploycp_schema')" -ge 9 ]]
sqlite3 "$db" 'SELECT allow_only FROM ip_blocks LIMIT 0'
sqlite3 "$db" 'SELECT build_preset, build_subdir FROM platform_deploy_configs LIMIT 0'
grep -q '<h1>Awaiting deployment</h1>' "$vhost"
grep -q 'client_max_body_size 5M;' "$vhost"
[[ $(sqlite3 "$db" 'SELECT coalesce(length(maintenance_message),0) FROM platforms WHERE id=1') == 0 ]]
echo 'PASS legacy vhost rollback and upgrade with empty maintenance message'
[[ "$(sqlite3 "$db" 'SELECT cpu_quota FROM platforms WHERE id=1')" == 0 ]]
if [[ ${prior_build:-false} == true ]]; then
  # Compatible sessions survive the upgrade. A fresh login needs a new
  # cookie jar because signed-in users are redirected away from /login.
  if [[ $prior_version == v1.3.2 ]]; then
    page /profile
    echo 'PASS v1.3.2 session survives upgrade'
  fi
  mv /tmp/jar "$scratch/prior-session"
  auth
else
  page /profile
fi
cmp "$CORE_DIR/bin/deploycp" /usr/local/libexec/deploycp-transfer
grep -qx APP_VERSION=v1.4.2 "$ENV_FILE"
for file in vendor/panel.js vendor/panel.css vendor/auth.js vendor/auth.css vendor/auth-icons.js platform.js files.js logs.js log-search.js; do
  curl -fsS "http://127.0.0.1:2024/assets/$file" | cmp - "$release/frontend/assets/$file"
done
[[ ! -e "$CORE_DIR/frontend/assets/vendor/jquery.min.js" ]]
echo 'PASS updated panel assets, old jQuery bundle absent'
for action in prepare-update bootstrap-host verify-host; do
  if "$release/deploycp" "$action" >/tmp/unpacked-maintenance 2>&1; then exit 1; fi
  grep -Fq 'use the installed /opt/deploycp/bin/deploycp' /tmp/unpacked-maintenance
done
grep -Fq '"managed":true' /etc/deploycp/restricted-shell.json
echo 'PASS unpacked CLI cannot downgrade the managed SSH bridge'
grep -q refresh-runtime-catalogs /etc/cron.d/deploycp-catalog
cmp /tmp/original-log-policy /etc/logrotate.d/deploycp
cmp /tmp/fresh-site-log-policy /etc/logrotate.d/deploycp-site-logs
echo 'PASS upgrade, login and version'
bin/deploycp inventory > "$scratch/inventory"
grep -q "references=1 platform=1" "$scratch/inventory"
bin/deploycp reconcile-managed --preview --platform 1 | grep -q client
if flock "$db.operations.lock" bin/deploycp reconcile-managed --platform 1; then exit 1; fi
echo 'PASS preview and external lock'
# The deliberately invalid password above must prevent a misleading complete archive.
if bash "$release/scripts/linux/backup.sh" >"$scratch/invalid.log" 2>&1; then exit 1; fi
grep -q 'connection 1 dump failed' "$scratch/invalid.log"
sed -i 's/^BACKUP_INCLUDE_DATABASES=true$/BACKUP_INCLUDE_DATABASES=false/' "$ENV_FILE"
# Keep a transaction open so the committed row must be recovered from the WAL.
[[ $(sqlite3 "$db" "PRAGMA journal_mode") == wal ]]
exec 4> >(sqlite3 "$db")
writer=$!
printf '%s\n' "INSERT INTO settings(key,value) VALUES('WAL','wal-snapshot'); BEGIN IMMEDIATE; UPDATE settings SET value='uncommitted' WHERE key='WAL';" >&4
for i in {1..50}; do [[ -s "$db-wal" ]] && break; sleep .1; done
[[ -s "$db-wal" ]]
archive="$(bash "$release/scripts/linux/backup.sh")"
echo 'ROLLBACK;' >&4
exec 4>&-
wait "$writer"
tar -xOf "$archive" "${db#/}" > "$scratch/restored.sqlite"
[[ "$(sqlite3 "$scratch/restored.sqlite" "SELECT value FROM settings WHERE key='WAL'")" == wal-snapshot ]]
[[ "$(sqlite3 "$scratch/restored.sqlite" 'PRAGMA integrity_check')" == ok ]]
[[ "$(stat -c %a "$archive")" == 600 ]]
tar -tzf "$archive" > "$scratch/contents"
if grep -E '(\.sqlite-(wal|shm|journal)|\.operations.lock)$' "$scratch/contents"; then exit 1; fi
for file in /etc/deploycp/release-public.pem /var/lib/deploycp/{recovery-public.pem,deploycp-channel.json}; do
  tar -xOf "$archive" "${file#/}" | cmp - "$file"
done
echo 'PASS live WAL backup and recovery trust files'
systemctl stop deploycp
mv "$db" "$db.moved"
if bash "$release/scripts/linux/backup.sh"; then exit 1; fi
[[ ! -e "$db" ]]
mv "$db.moved" "$db"
systemctl start deploycp
grep -q '^failed ' "$LOG_DIR/system/backup.status"
echo 'PASS missing database refusal'
# Prepare a failed snapshot without modifying the panel database.
ln -s /bin/false "/tmp/install-tools/sqlite3"
# Simulate a newer target so the release policy reaches the snapshot step.
next_version="${DEPLOYCP_VERSION%.*}.$((${DEPLOYCP_VERSION##*.} + 1))"
if DEPLOYCP_VERSION="$next_version" update >"$scratch/snapshot.log" 2>&1; then exit 1; fi
grep -i snapshot "$scratch/snapshot.log"
mv "/tmp/install-tools/sqlite3" "$scratch/failed-snapshot"
check_data
echo 'PASS failed snapshot leaves service and data intact'
