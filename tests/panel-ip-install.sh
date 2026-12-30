#!/usr/bin/env bash
# Exercise the final installer output without modifying a host or contacting a CA.
set -eu
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
mkdir -p "$tmp/bin" "$tmp/scripts/linux"
setup_path="$tmp/token"
printf '%048d\n' 1 >"$setup_path"
cat >"$tmp/bin/deploycp" <<'EOF'
#!/bin/bash
case "$1" in
 panel-ip-init) echo "$2 $3" >>"$CORE_DIR/calls"; [[ ! -e $CORE_DIR/reject ]] ;;
 setup-token) echo "unexpected logged token";exit 9;;
 *) exit 2;;
esac
EOF
chmod +x "$tmp/bin/deploycp"
echo "echo 7722" >"$tmp/scripts/linux/ssh-protection.sh"
export CORE_DIR="$tmp" ENV_FILE=unused SERVICE_NAME=deploycp
unset DEPLOYCP_PANEL_IP DEPLOYCP_PANEL_ALLOW SSH_CONNECTION
read_env_value(){ if [[ $2 == APP_PORT ]];then echo 2024;else echo v1.4.2;fi; }
profile_has(){ return 1; }
detected_external_ipv4(){ echo 203.0.113.20; }
sed -n '/^print_summary_row() {/,/^}/p; /^is_public_ipv4() {/,/^}/p; /^# Resolve display values/,$p' scripts/linux/install.sh >"$tmp/summary"
summary(){
 (set -u;source "$tmp/summary") >"$tmp/out" 2>&1
 ! grep -Eq 'unexpected logged token|[a-f0-9]{48}' "$tmp/out" || exit 1
 grep -q 'sudo deploycp setup-token' "$tmp/out"
 grep -q 'ssh -N -p 7722' "$tmp/out"
}
summary
[[ ! -f $tmp/calls ]]
SSH_CONNECTION='198.51.100.7 40000 203.0.113.10 7722'
summary
grep -Fxq '203.0.113.10 198.51.100.7' "$tmp/calls"
grep -Fq 'https://203.0.113.10:8103/setup' "$tmp/out"
SSH_CONNECTION='198.51.100.7 40000 10.1.2.3 7722'
summary
grep -Fq 'https://203.0.113.20:8103/setup' "$tmp/out"
touch "$tmp/reject"
summary
! grep -q 'https://' "$tmp/out" || exit 1
grep -q 'http://127.0.0.1:2024/setup' "$tmp/out"
DEPLOYCP_PANEL_IP=off
summary
[[ $(wc -l <"$tmp/calls") -eq 3 ]]
echo "PASS installer URL, source, NAT, tunnel and token redaction"

# Even if a stale detector misses the session port, the setup step must
# never claim the current SSH port or authorize a port from the environment.
unset DEPLOYCP_PANEL_IP
SSH_CONNECTION='198.51.100.7 40000 203.0.113.10 8103'
(set -u;source "$tmp/summary") >"$tmp/out" 2>&1
grep -q 'ssh -N -p 8103' "$tmp/out"
[[ $(wc -l <"$tmp/calls") -eq 3 ]]

sed -n '/^ensure_firewall_access() {/,/^}/p' scripts/linux/install.sh >"$tmp/firewall"
source "$tmp/firewall"
install_error(){ echo "$*" >&2;exit 1; }
UFW_BINARY=fixture_ufw
fixture_ufw(){
  echo "$*" >>"$tmp/rules"
  if [[ $1 == status ]];then echo "Status: $status";fi
}
status=inactive
if (ensure_firewall_access) 2>"$tmp/error";then exit 1;fi
grep -q 'SSH session port' "$tmp/error"
[[ ! -e $tmp/rules ]]
SSH_CONNECTION='198.51.100.7 40000 203.0.113.10 7722'
ensure_firewall_access
printf 'status\nallow 7722/tcp\nallow 80/tcp\nallow 443/tcp\n--force enable\n' | cmp - "$tmp/rules"
: >"$tmp/rules"
status=active
ensure_firewall_access
printf 'status\nallow 80/tcp\nallow 443/tcp\n' | cmp - "$tmp/rules"
echo "PASS SSH conflict refusal and active firewall preservation"
