# Sourced only by the offline VM harness after validating the disposable guest.
[[ -e /lab/.disposable-deploycp-test && $(ls /sys/class/net) == lo ]]
grep -qx 'VERSION_ID="26.04"' /etc/os-release
grep -Fqx 'proftpd (enforce)' /sys/kernel/security/apparmor/profiles
override=/etc/apparmor.d/local/proftpd
pending=/etc/deploycp/install.pending
cd /lab/now
touch /tmp/dcp-log
trap 'echo "Failed at line $LINENO"; tail -20 /tmp/dcp-log | grep -viE "token|secret|password"; grep -iE "error|failed|refused" /tmp/dcp-log | head -8; journalctl -b _PID=1 -n 6 --no-pager; journalctl -k --no-pager | grep DENIED |tail -8 || true' ERR
export NEEDRESTART_MODE=l

if [[ $mode != ubuntu-reboot ]]; then
  [[ ! -e /etc/deploycp ]]
  # Ubuntu's openssh-server uses socket activation and the isolated guest
  # has no NIC. Trigger host key generation before validating sshd.
  ssh-keygen -A
  # The real listener comes from socket activation, even when sshd -T
  # reports 22. Keep an authenticated multiplexed connection throughout.
  systemctl stop ssh.service ssh.socket
  mkdir -p /etc/systemd/system/ssh.socket.d
  printf '[Socket]\nListenStream=\nListenStream=0.0.0.0:7722\n' >/etc/systemd/system/ssh.socket.d/zz-lab.conf
  systemctl daemon-reload
  systemctl start ssh.socket
  systemctl show ssh.socket -p Listen -p ActiveState -p ConditionResult
  ss -H -lnt
  install -d -m700 /root/.ssh
  ssh-keygen -q -t ed25519 -N '' -f /run/ssh-lab
  install -m600 /run/ssh-lab.pub /root/.ssh/authorized_keys
  ssh_args=(-o BatchMode=yes -o ConnectTimeout=5 -o StrictHostKeyChecking=accept-new -i /run/ssh-lab -p 7722)
  ssh "${ssh_args[@]}" -M -S /run/lab-session -fN root@127.0.0.1
  ssh_pid=$(systemctl show ssh.service -p MainPID --value)
  [[ $ssh_pid -gt 0 ]]
  systemctl show ssh.socket -p Listen
  echo "LAB_INSTALL $mode"
  (while sleep 15; do tail -1 /tmp/dcp-log |grep -viE 'token|secret|password' || true; done) &
  reporter=$!
  echo '# Existing operator setting' >>"$override"
  export DEPLOYCP_VERSION=v1.4.3 DEPLOYCP_PROFILE=full
  if [[ $mode == ubuntu-resume ]]; then
    # Simulate a failed profile load. The on-disk override must roll back.
    mkdir /lab/inject
    printf '#!/bin/sh\nexit 1\n' >/lab/inject/apparmor_parser
    chmod +x /lab/inject/apparmor_parser
    if PATH=/lab/inject:$PATH bash scripts/linux/install.sh >/tmp/dcp-log 2>&1; then exit 1; fi
    grep -q 'Failed to load ProFTPD AppArmor policy' /tmp/dcp-log
    grep -q ' services full ' "$pending"
    if grep -q 'deploycp/ftps' "$override"; then exit 1; fi
    # Simulate a start during the package phase, before publishing TLS.
    tls=/etc/proftpd/conf.d/deploycp-tls.conf
    mv "$tls" /tmp/tls.conf
    systemctl start proftpd
    [[ $(systemctl show -p ConditionResult --value proftpd) == no ]]
    if systemctl is-active --quiet proftpd; then exit 1; fi
    mv /tmp/tls.conf "$tls"
    echo 'PASS systemd prevented startup without managed TLS'
    if /usr/sbin/proftpd -t >/tmp/denied 2>&1; then exit 1; fi
    grep -q TLSRSACertificateFile /tmp/denied
    journalctl -k --no-pager | grep -F 'apparmor="DENIED"' | grep -F '/etc/deploycp/ftps/server.crt'
    echo 'PASS reproduced certificate denial with AppArmor enforcing'
    sha256sum /etc/deploycp/config.env /etc/deploycp/ftps/server.* >/tmp/preserve
    cp /var/lib/deploycp/setup-token /tmp/original
    bash "$core/scripts/linux/install.sh" --resume >/tmp/dcp-log 2>&1
    sha256sum -c /tmp/preserve
    cmp /tmp/original /var/lib/deploycp/db/setup-token
    echo 'PASS resumed Full install with original keys, settings and token'
  elif [[ $mode == ubuntu-upgrade ]]; then
    prior=$(/lab/previous/deploycp --version)
    [[ $prior == v1.3.2 || $prior == v1.2.1 ]]
    if [[ $prior == v1.2.1 ]]; then
      # Only the legacy installer needs the manual FTPS workaround.
      printf '%s\n' '/etc/deploycp/ftps/server.crt r,' '/etc/deploycp/ftps/server.key r,' >>"$override"
      apparmor_parser -Tr /etc/apparmor.d/proftpd
    fi
    (cd /lab/previous && DEPLOYCP_VERSION=$prior bash scripts/linux/install.sh) >/tmp/dcp-log 2>&1
    [[ $(deploycp --version) == "$prior" ]]
    sha256sum /etc/deploycp/ftps/server.* >/tmp/preserve
    auth
    # Match the existing host's custom firewall before upgrading.
    ufw allow 7722/tcp
    ufw insert 1 deny 22/tcp
    ufw status > /tmp/prior-fw
    bash scripts/linux/update.sh >/tmp/dcp-log 2>&1
    sha256sum -c /tmp/preserve
    page /profile
    ufw status | cmp - /tmp/prior-fw
    echo "PASS $prior upgrade with existing FTPS keys, firewall and login session"
    source /lab/vm/panel-ui.sh
  else
    bash scripts/linux/install.sh >/tmp/dcp-log 2>&1
  fi
  jail=/etc/fail2ban/jail.d/deploycp.local
  grep -Fxq 'port = 7722' "$jail"
  [[ $(fail2ban-client get sshd action nftables port) == 7722 ]]
  if [[ $mode == ubuntu-upgrade ]]; then
    # Exercise the administrator repair button with a stale managed port.
    sed -i 's/^port = 7722$/port = 22/' "$jail"
    fail2ban-client reload --restart sshd
    page '/settings?tab=firewall'
    grep -Fq 'Sync SSH ports' /tmp/page
    submit /settings/firewall/ssh-protection '/settings?tab=firewall' -d port=12345
    [[ $(fail2ban-client get sshd action nftables port) == 7722 ]]
    ufw status | cmp - /tmp/prior-fw
    echo 'PASS Settings detected the live port and ignored posted port values'
  else
    ufw status | grep -q '^7722/tcp'
  fi
  [[ $ssh_pid == "$(systemctl show ssh.service -p MainPID --value)" ]]
  ssh -S /run/lab-session -O check root@127.0.0.1
  ssh "${ssh_args[@]}" root@127.0.0.1 true
  ssh -S /run/lab-session -O exit root@127.0.0.1
  unlink /root/.ssh/authorized_keys
  echo 'PASS Fail2ban TCP 7722, uninterrupted SSH session and new login'
  kill "$reporter"
fi
[[ ! -e $pending && $(deploycp --version) == v1.4.3 ]]
grep -Fxq '# Existing operator setting' "$override"
for file in /etc/deploycp/ftps/server.{crt,key} /var/lib/deploycp/registry/ftp.passwd; do
  [[ $(grep -Fxc "$file r," "$override") == 1 ]]
done
grep -Fqx 'proftpd (enforce)' /sys/kernel/security/apparmor/profiles
for unit in deploycp deploycp-ingress proftpd nginx redis-server postgresql mariadb php8.5-fpm varnish fail2ban cron; do
  for _ in {1..45}; do
    if systemctl is-active --quiet "$unit"; then break; fi
    sleep 1
  done
  systemctl is-active --quiet "$unit" || { echo "Inactive $unit"; journalctl -u "$unit" -n 5; exit 1; }
done
proftpd -t
python3 - <<'PY'
import ftplib, ssl
ctx = ssl.create_default_context(cafile='/etc/deploycp/ftps/server.crt')
ctx.check_hostname = False
with ftplib.FTP_TLS(context=ctx, timeout=5) as conn:
    conn.connect('127.0.0.1')
    try:
        conn.sendcmd("USER fixture")
        raise AssertionError("plaintext accepted")
    except ftplib.error_perm as err:
        assert "TLS" in str(err)
    conn.auth()
    assert conn.sock.version() in ("TLSv1.2", "TLSv1.3")
PY
if [[ $mode != ubuntu-upgrade ]]; then
  curl --retry 8 --retry-connrefused -fsS http://127.0.0.1:2024/setup >/dev/null
fi
deploycp verify-host >/tmp/check
grep -Fq 'fail2ban_ssh: Fail2ban protects SSH on TCP 7722' /tmp/check
echo 'PASS verify-host confirmed live Fail2ban SSH coverage'
echo 'PASS Ubuntu Full profile, enforcing AppArmor, TLS handshake, plaintext rejection and setup page'

if [[ $mode == ubuntu-reboot ]]; then
  # Exercise the actual TLS proxy and controller with a disposable administrator.
  # The guest has only loopback. Keep the key and all enrollment data inside it.
  umask 077
  openssl req -x509 -nodes -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 \
    -keyout /run/panel.key -out /run/panel.crt -days 1 -subj '/CN=panel.test' \
    -addext 'subjectAltName=DNS:panel.test' 2>/dev/null
  cat >/etc/nginx/conf.d/panel-test.conf <<'NGINX'
server {
  listen 127.0.0.1:443 ssl;
  server_name panel.test;
  ssl_certificate /run/panel.crt;
  ssl_certificate_key /run/panel.key;
  location / {
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_pass http://unix:/run/deploycp/ingress/nginx.sock;
  }
}
NGINX
  nginx -t
  systemctl reload nginx
  url=https://panel.test
  ref=$url/login
  curl() { command curl --resolve panel.test:443:127.0.0.1 --cacert /run/panel.crt -e "$ref" "$@"; }
  # systemctl returns before the new workers start accepting the test hostname.
  curl -fs --retry 8 --retry-all-errors --retry-delay 1 "$url/robots.txt" >/dev/null ||
    curl -fsS "$url/robots.txt" >/dev/null
  auth
  page '/settings?tab=security'
  ref=$url/settings
  submit /settings/security/factor-policy '/settings?tab=security#sign-in-policy' -d policy=admins
  [[ $(curl -sS -b /tmp/jar -o /dev/null -w '%{redirect_url}' "$url/settings") == "$url/profile#two-factor" ]]
  page /profile
  grep -Fq 'Two-factor authentication required' /tmp/page
  ref=$url/profile
  submit /profile/factor/start '' -d 'password=Long-Test-Only-1983!'
  grep -iq '^referrer-policy: same-origin' /tmp/headers
  mv /tmp/body /tmp/page
  code=$(python3 - <<'PY'
import base64, hmac, re, time
secret = re.search(r'<code[^>]*>([A-Z2-7]+)</code>', open('/tmp/page').read())[1]
mac = hmac.digest(base64.b32decode(secret), (int(time.time()) // 30).to_bytes(8, 'big'), 'sha1')
offset = mac[-1] & 15
print(f"{(int.from_bytes(mac[offset:offset+4], 'big') & 0x7fffffff) % 1000000:06d}")
PY
  )
  ref=$url/profile/factor/start
  submit /profile/factor/confirm '' --data-urlencode "ticket=$(field ticket | python3 -c 'import html,sys; print(html.unescape(sys.stdin.read().strip()))')" -d "code=$code"
  grep -Fq 'Save your recovery codes' /tmp/body
  page /settings
  page /platforms
  echo 'PASS required HTTPS authenticator enrollment, recovery codes and restored panel navigation'
  source /lab/vm/panel-ui.sh
  unlink /etc/nginx/conf.d/panel-test.conf
  systemctl reload nginx
fi
