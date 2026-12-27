#!/usr/bin/env bash
# Run only in a new offline Docker test container. No host paths mounted.
set -euo pipefail
[[ -f /.dockerenv && $EUID == 0 && ${DEPLOYCP_DISPOSABLE_TEST:-} == 1 && $(wc -l </proc/net/route) == 1 ]]
jail=/etc/fail2ban/jail.d/deploycp.local
[[ ! -e $jail && ! -L $jail ]]
mkdir -p /tmp/ssh-fixture /run
export PATH=/tmp/ssh-fixture:$PATH
cat >/tmp/ssh-fixture/systemctl <<'SH'
#!/usr/bin/env bash
case "$*" in
  'show ssh.socket -p ActiveState --value') echo active ;;
  'show ssh.socket -p Listen --value') echo "[::]:$PORT (Stream)" ;;
  'is-active --quiet fail2ban'|'enable --now fail2ban') ;;
  *) echo "$*" >>/tmp/unexpected; exit 1 ;;
esac
SH
cat >/tmp/ssh-fixture/fail2ban-client <<'SH'
#!/usr/bin/env bash
case "$*" in
  ping)
    echo ping >>/tmp/pings
    [[ $(wc -l </tmp/pings) -ge 2 ]] ;;
  'status sshd') ;;
  'get sshd banip') echo "${BANNED:-}" ;;
  '-t') [[ ${FAIL:-} != test ]] ;;
  'get sshd actions') printf 'Actions:\nnftables\n' ;;
  'get sshd action nftables port') cat /tmp/runtime ;;
  'reload --restart sshd')
    echo reload >>/tmp/reloads
    if [[ ${FAIL:-} == stale && ! -f /tmp/stale-once ]]; then touch /tmp/stale-once; echo ssh >/tmp/runtime
    else sed -n 's/^port = //p' /etc/fail2ban/jail.d/deploycp.local >/tmp/runtime; fi ;;
  *) echo "$*" >>/tmp/unexpected; exit 1 ;;
esac
SH
printf '#!/bin/sh\necho connected\n' >/tmp/ssh-fixture/ss
chmod 755 /tmp/ssh-fixture/*
protect() { bash scripts/linux/ssh-protection.sh "$@"; }
refuse() {
  if protect sync >/tmp/refusal 2>&1; then exit 1; fi
  cmp /tmp/original "$jail"
}
export PORT=22
protect install
[[ $(wc -l </tmp/pings) == 2 ]]
sed -i '/^port = /d' "$jail" # Existing v1.2.1 stock file
export PORT=7722
if protect verify; then exit 1; fi
protect upgrade
protect verify
grep -qx 'port = 7722' "$jail"
[[ $(cat /tmp/runtime) == 7722 ]]
inode=$(stat -c %i "$jail")
protect sync
[[ $(stat -c %i "$jail") == "$inode" ]]
cp "$jail" /tmp/original
export PORT=2222
BANNED=192.0.2.1 refuse
grep -q 'overlaps' /tmp/refusal
cp /tmp/reloads /tmp/before
FAIL=test refuse
cmp /tmp/before /tmp/reloads
FAIL=stale refuse
[[ $(cat /tmp/runtime) == 7722 ]]
protect sync
grep -qx 'port = 2222' "$jail"
echo '# operator settings' >> "$jail"
cp "$jail" /tmp/original
refuse
grep -q 'Custom SSH jail' /tmp/refusal
[[ ! -e /tmp/unexpected ]]
echo 'PASS legacy migration, idempotence, active ban safety, rollback and custom jail preservation'
