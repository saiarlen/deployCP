# Sourced after the real installer and panel login in the offline Linux labs.
[[ -f /.dockerenv && ${DEPLOYCP_DISPOSABLE_TEST:-} == 1 && $(wc -l </proc/net/route) == 1 ]] || exit 2
check_platform_form() {
  page /platforms/new
  grep -q 'id="sa-submit-error"' /tmp/page
  local code
  # A real exclusive flock must refuse the request before provisioning starts.
  code=$(flock "$db.operations.lock" curl -sS -o /tmp/busy-result -w '%{http_code}' -b /tmp/jar \
    -H 'Accept: application/json' -H 'X-DeployCP-Async: platform' --data-urlencode "_csrf=$(field _csrf)" \
    -d 'create_kind=static&application_domain=busy.test' "$url/platforms")
  [[ $code == 409 && ! -e "$SITES_DIR/busy.test" ]]
  grep -q 'Another operation is running' /tmp/busy-result
  # Reuse the original CSRF token after lock release. An invalid platform
  # must reach form validation without redirecting or starting a deployment.
  code=$(curl -sS -o /tmp/validation-result -w '%{http_code}' -b /tmp/jar \
    -H 'Accept: application/json' -H 'X-DeployCP-Async: platform' --data-urlencode "_csrf=$(field _csrf)" \
    -d 'create_kind=static&application_domain=invalid/domain' "$url/platforms")
  [[ $code == 400 ]]
  grep -q '"error":' /tmp/validation-result
  echo 'PASS busy form rejected without side effects and CSRF token accepted on retry'
}

check_status_page() {
  local domain=$1 title=$2 status
  for _ in {1..40}; do
    # The previous workers can still serve the catch-all during graceful reload.
    status=$(curl -s --max-time 3 -o /tmp/public-site -D /tmp/public-headers -w '%{http_code}' -H "Host: $domain" http://127.0.0.1/) || status=000
    if [[ $status == 503 ]] && grep -Fq "<h1>$title</h1>" /tmp/public-site; then
      grep -iq '^Cache-Control: no-store' /tmp/public-headers
      return
    fi
    sleep .1
  done
  echo "$domain expected 503 $title, got $status"
  return 1
}

check_maintenance_message() {
  local id=$1 ref=$2 domain=$3
  page "$ref"
  grep -q 'name="maintenance_message"' /tmp/page
  submit "/websites/$id" "$ref" -d 'enabled=true' --data-urlencode 'maintenance_message=Back at 9 <UTC> & $host'
  page "$ref"
  grep -Fq 'Back at 9 &lt;UTC&gt; &amp; $host' /tmp/page
  submit "/websites/$id/toggle" "$ref" -d enabled=false
  check_status_page "$domain" 'Scheduled maintenance'
  grep -Fq 'Back at 9 &lt;UTC&gt; &amp; &#36;host' /tmp/public-site
  page "$ref"
  submit "/websites/$id/toggle" "$ref" -d enabled=true
  check_status_page "$domain" 'Awaiting deployment'
  page "$ref"
  submit "/websites/$id" "$ref" -d 'enabled=true&maintenance_message='
  page "$ref"
  if grep -Fq 'Back at 9' /tmp/page; then return 1; fi
  echo "PASS $domain maintenance message save, toggle, escape and reset"
}

check_platform_runtime() {
  local id=$1 kind=$2 version=$3 user=lab$2 domain=lab$2.test ref site archive backup_id
  ref="/platforms/$(printf 'website:%s' "$id" | base64 | tr -d '=')"
  site="$SITES_DIR/$domain"
  page /platforms/new
  curl -fsS -o /tmp/created -b /tmp/jar -c /tmp/jar -H 'Accept: application/json' -H 'X-DeployCP-Async: platform' \
    --data-urlencode "_csrf=$(field _csrf)" -d "create_kind=$kind&runtime_version=$version&application_domain=$domain&site_username=$user&site_password=Lab-Only-Account-126" "$url/platforms"
  grep -Fq "\"redirect\":\"$ref\"" /tmp/created
  [[ $(getent passwd "$user" | cut -d: -f6,7) == "$site:/usr/local/bin/deploycp-rshell" ]]
  check_status_page "$domain" 'Awaiting deployment'
  check_maintenance_message "$id" "$ref" "$domain"
  page "$ref"
  grep -Fq "data-copy-value=\"ssh -p 7722 $user@" /tmp/page
  grep -Fq ">ssh -p 7722 $user@" /tmp/page
  runuser -u "$user" -- sh -c 'echo "$1" > "$2/htdocs/check.txt"' sh "$version" "$site"
  if runuser -u "$user" -- sh -c 'exec 3< "$1"' sh "$SITES_DIR/wp.test/htdocs/wp-config.php" 2>/dev/null; then return 1; fi
  if [[ ${DEPLOYCP_TEST_NAMESPACES:-} == 1 ]]; then
    # Managed selections must win over stale, site-writable legacy exports.
    runuser -u "$user" -- mkdir -p "$site/.deploycp"
    runuser -u "$user" -- sh -c 'echo "export DEPLOYCP_RUNTIME_VERSION=stale" > "$1/.deploycp/runtime.env"' sh "$site"
    check_restricted_login "$user" "$site" "$kind" "$version"
    if [[ $kind == node ]]; then
      # A valid path alone is insufficient after a package was replaced in place.
      (
        local entry="/var/lib/deploycp/runtimes/node/$version/bin/node"
        mv "$entry" "$entry.saved"
        trap 'mv -f "$entry.saved" "$entry"' EXIT
        printf '#!/bin/sh\necho v0.0.0\n' >"$entry"
        chmod 755 "$entry"
        if deploycp verify-host >/tmp/wrong-node 2>&1; then exit 1; fi
        grep -Fq 'Cannot start the selected node version' /tmp/wrong-node
      )
      deploycp verify-host >/tmp/repaired-node 2>&1
      grep -Fq '[OK] restricted_ssh:' /tmp/repaired-node
      echo 'PASS wrong in-place Node version refused and restored selection verified'
    fi
    if [[ $kind == python ]]; then
      runtime_action python add python3.13.18 200
      for pin in python3.13.18 "$version"; do
        page "$ref"
        submit "/websites/$id/manage/platform-runtime" "$ref#runtime" -d "runtime_version=$pin"
        check_restricted_login "$user" "$site" python "$pin"
      done
      runtime_action python remove python3.13.18 200
    fi
    if [[ $kind == go ]]; then
      local primary editor
      primary=$(sql "SELECT site_user_id FROM platforms WHERE id=$id")
      page /profile
      submit "/websites/$id/manage/site-user/$primary/password" "$ref#ssh" -d 'password=Lab-Changed-Only-126'
      page "$ref"
      grep -q 'Password updated' /tmp/page
      if grep -q 'Lab-Changed-Only-126' /tmp/page; then return 1; fi
      submit "/websites/$id/manage/site-user" "$ref#ssh" -d 'username=labedit&password=Lab-Collaborator-126'
      editor=$(sql "SELECT id FROM site_users WHERE website_id=$id AND username='labedit'")
      [[ -n $editor ]]
      check_restricted_login labedit "$site" "$kind" "$version"
      deploycp verify-host >/tmp/verified-host 2>&1
      grep -Fq '[OK] restricted_ssh:' /tmp/verified-host
      [[ -z $(find "$site" -name '.deploycp-scp-smoke-*' -print -quit) ]]
      echo 'PASS host verification with active SSH collaborator and SCP cleanup'
      runuser -u labedit -- sh -c 'echo "$1" > "$2/htdocs/check.txt"' sh "$version" "$site"
      if runuser -u labedit -- touch "$site/forbidden" 2>/dev/null; then return 1; fi
      usermod -L labedit
      page /profile
      submit "/websites/$id/manage/site-user/$editor/password" "$ref#ssh" -d 'password=Lab-Refused-126'
      page "$ref"
      grep -Fq 'SSH operation refused' /tmp/page
      usermod -U labedit
      submit "/websites/$id/manage/site-user/$editor/password" "$ref#ssh" -d 'password=Lab-Changed-126'
      page "$ref"
      grep -q 'Password updated' /tmp/page
      if grep -q 'Lab-Changed-126' /tmp/page; then return 1; fi
    fi
  fi
  runtime_action "$kind" remove "$version" 400
  grep -Fq "in use by 1 platform(s) (lab$kind-test)" /tmp/runtime-result
  [[ -d $DATA_DIR/runtimes/$kind/$version ]]
  page /profile
  submit "$ref/manage/ops/backup" "$ref#backups" -d scope=files
  archive=$(sql "SELECT file_path FROM platform_backups WHERE website_id=$id AND status='completed'")
  [[ -s $archive ]]
  tar -tzf "$archive" >/tmp/site-backup-contents
  if grep -Eq '^([.]/)?[.]deploycp-user-state(/|$)' /tmp/site-backup-contents; then return 1; fi
  [[ $(tar -xOzf "$archive" htdocs/check.txt) == "$version" ]]
  if [[ ${DEPLOYCP_TEST_NAMESPACES:-} == 1 ]]; then
    backup_id=$(sql "SELECT id FROM platform_backups WHERE website_id=$id AND status='completed'")
    runuser -u "$user" -- sh -c 'echo changed > "$1/htdocs/check.txt"' sh "$site"
    page /profile
    submit "$ref/manage/ops/restore" "$ref#backups" -d "scope=files&backup_id=$backup_id"
    [[ $(cat "$site/htdocs/check.txt") == "$version" ]]
    [[ $(sql "SELECT COUNT(*) FROM platform_backups WHERE website_id=$id AND status='completed'") == 2 ]]
    if [[ $kind == go ]]; then
      runuser -u labedit -- sh -c 'echo "$1" > "$2/htdocs/check.txt"' sh "$version" "$site"
      page /profile
      submit "/websites/$id/manage/site-user/$editor/delete" "$ref#ssh"
      [[ $(sql "SELECT count(*) FROM site_users WHERE id=$editor") == 0 ]]
      echo 'PASS SSH password privacy, collaborator access through restore and retirement'
    fi
    echo "PASS $kind panel restore before service attachment"
  else
    # Standard Docker blocks nested user namespaces. Check the isolated worker.
    mkdir /site /site/htdocs
    touch /site/htdocs/old.txt
    chown -R "$user:$user" /site
    (cd /site && runuser -u "$user" -- env SITE_REF="{\"ID\":$id,\"Domain\":\"$domain\"}" "$CORE_DIR/bin/deploycp" site-restore < "$archive")
    [[ ! -e /site/htdocs/old.txt && $(cat /site/htdocs/check.txt) == "$version" ]]
    mv /site "/tmp/restored-$kind"
  fi
  page /profile
  submit "/websites/$id/delete" /platforms -d "confirm_domain=$domain&backups=keep"
  [[ ! -e $site && ! -e /etc/nginx/sites-enabled/dcp-$id.conf ]]
  [[ ! -e $SITES_DIR/.retired/dcp-$id && -s $archive ]]
  if getent passwd "$user" || getent group "$user"; then return 1; fi
  echo "PASS $kind creation, SSH command, in-use refusal, backup, file restore and retirement"
}

# Only run in the offline lab when nested user namespaces are available.
check_restricted_login() (
  set -euo pipefail
  local user=$1 home=$2 kind=$3 version=$4 dest="$1@127.0.0.1" work
  work=$(mktemp -d /run/lab-ssh.XXXXXXXX)
  trap 'if [[ -s $work/pid ]]; then kill "$(cat "$work/pid")"; fi; rm -rf -- "$work"' EXIT
  ssh-keygen -q -t ed25519 -N '' -f "$work/key"
  chmod 711 "$work"
  printf '[127.0.0.1]:7722 %s\n' "$(cat /etc/ssh/ssh_host_ed25519_key.pub)" > "$work/known"
  /usr/sbin/sshd -o ListenAddress=127.0.0.1 -o "AuthorizedKeysFile=$work/key.pub" \
    -o "AllowUsers=$user" -o PasswordAuthentication=no -o "PidFile=$work/pid" -E /tmp/lab-sshd.log
  local opts=(-o BatchMode=yes -o IdentitiesOnly=yes -o Port=7722 -o "UserKnownHostsFile=$work/known"
    -o StrictHostKeyChecking=yes -o HostKeyAlgorithms=ssh-ed25519 -i "$work/key")
  timeout 60 ssh -tt "${opts[@]}" "$dest" > /tmp/lab-shell.out 2>/tmp/lab-shell.err <<'SSH'
id -un
pwd
grep '^CapEff:' /proc/self/status
printf 'pin=%s/%s\n' "$DEPLOYCP_RUNTIME" "$DEPLOYCP_RUNTIME_VERSION"
case "$DEPLOYCP_RUNTIME" in
  php) command -v php; php -r 'echo "php=",PHP_MAJOR_VERSION,".",PHP_MINOR_VERSION,PHP_EOL; exit(extension_loaded("mbstring") && extension_loaded("mysqli") ? 0 : 1);' && echo cli-ok ;;
  go) command -v go; go version && go env GOROOT && printf 'package main\nfunc main() {println("go-run-ok")}\n' > /tmp/hello.go && go run /tmp/hello.go && echo cli-ok ;;
  node) command -v node; node --version && command -v npm && npm --version && node -e "require('node:http')" && echo cli-ok ;;
  python)
    command -v python3
    python3 -V && python3 -m venv /tmp/test-venv && /tmp/test-venv/bin/python -m pip --version &&
      python -c 'import sys,ssl,sqlite3; print("alias="+sys.version.split()[0])' &&
      python -m venv "$XDG_DATA_HOME/lab-venv" && echo cli-ok ;;
esac
test -S "$DEPLOYCP_RUNTIME_CONTROL_SOCKET" && test "$(type -t systemctl)" = function && echo broker
systemctl status sshd 2>&1 | grep -q 'only start, stop, restart' && echo denied
test ! -e /etc/shadow && test ! -e /etc/deploycp && test ! -e /home/deploycp-sites/.retired && { test "$USER" = labwp || test ! -e /home/deploycp-sites/wp.test; } && echo isolated
exit 0
SSH
  sed -i 's/\r*$//' /tmp/lab-shell.out
  grep -Fxq "$user" /tmp/lab-shell.out
  grep -Fxq "$home" /tmp/lab-shell.out
  grep -Eq '^CapEff:[[:space:]]+0+$' /tmp/lab-shell.out
  grep -Fxq "pin=$kind/$version" /tmp/lab-shell.out
  grep -Fxq cli-ok /tmp/lab-shell.out
  local bin="/var/lib/deploycp/runtimes/$kind/$version/bin"
  case $kind in
    go) grep -Fxq "$bin/go" /tmp/lab-shell.out; grep -Fq "go version $version " /tmp/lab-shell.out; grep -Fxq go-run-ok /tmp/lab-shell.out ;;
    php) grep -Fxq "$bin/php" /tmp/lab-shell.out; grep -Fxq "php=$version" /tmp/lab-shell.out ;;
    node) grep -Fxq "$bin/node" /tmp/lab-shell.out; grep -Fxq "$bin/npm" /tmp/lab-shell.out; grep -Fxq "v${version#node}" /tmp/lab-shell.out ;;
    python)
      grep -Fxq /run/deploycp-bin/python3 /tmp/lab-shell.out
      local expected
      expected=$("$bin/python3" -c 'import platform;print(platform.python_version())')
      grep -Fxq "Python $expected" /tmp/lab-shell.out
      grep -Fxq "alias=$expected" /tmp/lab-shell.out
      # The virtual environment must not depend on the expired SSH namespace.
      local venv="$home/.deploycp-user-state/$user/data/lab-venv"
      runuser -u "$user" -- "$venv/bin/python" -m pip --version
      runuser -u "$user" -- rm -rf -- "$venv" ;;
    *) exit 1 ;;
  esac
  grep -Fxq isolated /tmp/lab-shell.out
  grep -Fxq broker /tmp/lab-shell.out
  grep -Fxq denied /tmp/lab-shell.out
  printf 'put %s/known htdocs/transfer.txt\nget htdocs/transfer.txt %s/read\nrm htdocs/transfer.txt\n' "$work" "$work" |
    timeout 15 sftp -q -b - "${opts[@]}" "$dest"
  cmp "$work/known" "$work/read"
  echo "PASS restricted login and SFTP on port 7722 for $user using $kind $version"
)
