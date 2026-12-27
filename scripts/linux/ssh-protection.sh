#!/usr/bin/env bash
# Shared by the installer, updater and the fixed, argument-free host operation.
set -euo pipefail
export LC_ALL=C

# Socket activation overrides sshd_config. Otherwise prefer the actual master
# process (never forwarded ports owned by sshd sessions), then effective config.
detect_ssh_ports() {
  local unit state listeners pid config
  for unit in ssh.socket sshd.socket; do
    state=$(systemctl show "$unit" -p ActiveState --value 2>/dev/null || true)
    [[ $state == active ]] || continue
    listeners=$(systemctl show "$unit" -p Listen --value) || return 1
    awk '{for(i=2;i<=NF;i++) if($i=="(Stream)") {p=$(i-1); sub(/^.*:/,"",p); print p}}' <<<"$listeners"
    return
  done
  for unit in ssh.service sshd.service; do
    pid=$(systemctl show "$unit" -p MainPID --value 2>/dev/null || true)
    [[ $pid =~ ^[1-9][0-9]*$ ]] || continue
    listeners=$(ss -H -lntp) || return 1
    awk -v pid="$pid" 'index($0,"pid="pid",") {sub(/^.*:/,"",$4); print $4}' <<<"$listeners"
    return
  done
  config=$(sshd -T) || return 1
  awk '$1=="port" {print $2}' <<<"$config"
}

ssh_ports() {
  detect_ssh_ports | awk '
    !/^[1-9][0-9]*$/ || $1>65535 {bad=1; next}
    {print $1; count++}
    END {if (!count || bad) exit 1}
  ' | sort -nu | paste -sd, -
}

# Only migrate the exact stock v1.2 jail or one we previously generated.
jail_config() {
  cat <<'JAIL'
[DEFAULT]
ignoreip = 127.0.0.1/8 ::1
bantime = 1h
findtime = 10m
maxretry = 6

[sshd]
enabled = true
backend = systemd
JAIL
  if [[ -n $1 ]]; then printf 'port = %s\n' "$1"; fi
}

# A freshly enabled service can be active before its command socket accepts
# requests. Wait for the daemon before reloading only the managed jail.
wait_for_fail2ban() {
  local attempt
  for attempt in {1..50}; do
    if fail2ban-client ping >/dev/null 2>&1; then return 0; fi
    sleep 0.2
  done
  echo "Fail2ban did not become ready." >&2
  return 1
}

jail_matches() {
  local actions action port
  actions=$(fail2ban-client get sshd actions) || return 1
  while read -r action; do
    [[ $action =~ ^[A-Za-z0-9_.-]+$ ]] || continue
    port=$(fail2ban-client get sshd action "$action" port 2>/dev/null) || continue
    if [[ $port == "$ports" ]]; then return 0; fi
  done <<<"$actions"
  return 1
}

sync_ssh_jail() (
  local mode=$1 dir=/etc/fail2ban/jail.d file=/etc/fail2ban/jail.d/deploycp.local
  local tmp old='' bans ip connected reload_attempted=no
  [[ $EUID == 0 && ! -L /etc/fail2ban && ! -L $dir ]] || exit 1
  exec 5>>/run/deploycp-ssh-protection.lock
  flock -n 5 || exit 1
  if [[ $mode == install ]]; then mkdir -p "$dir"; fi
  [[ -d $dir && $(stat -c %u "$dir") == 0 && -z $(find "$dir" -maxdepth 0 -perm /022 -print -quit) ]] || exit 1
  if [[ -e $file || -L $file ]]; then
    [[ -f $file && ! -L $file && $(stat -c %u:%h "$file") == 0:1 && -z $(find "$file" -perm /022 -print -quit) ]] || exit 1
    old=$(sed -nE 's/^port = ([0-9]+(,[0-9]+)*)$/\1/p' "$file")
    if ! jail_config "$old" | cmp -s - "$file"; then
      echo "Custom SSH jail left unchanged. Review $file." >&2
      exit 1
    fi
  elif [[ $mode != install ]]; then
    exit 1
  fi
  if [[ $mode != install ]]; then
    systemctl is-active --quiet fail2ban
    if [[ $old == "$ports" ]] && jail_matches; then return 0; fi
  fi
  # A ban applied to the old port might cover an established admin on the new
  # one. Never clear bans, whitelist an address or risk cutting that session.
  if fail2ban-client status sshd &>/dev/null; then
    bans=$(fail2ban-client get sshd banip)
    for ip in $bans; do
      [[ $ip =~ ^[0-9a-fA-F.:/]+$ ]] || exit 1
      connected=$(ss -Hnt state established dst "$ip")
      [[ -z $connected ]] || { echo "Active connection overlaps an SSH ban. Retry after it expires." >&2; exit 1; }
    done
  elif [[ $mode != install ]]; then
    exit 1
  fi
  tmp=$(mktemp -d "$dir/.deploycp-ssh.XXXXXXXX")
  trap 'rm -rf -- "$tmp"' EXIT
  if [[ -e $file ]]; then cp -p "$file" "$tmp/old"; fi
  jail_config "$ports" >"$tmp/new"
  chmod 0644 "$tmp/new"
  mv -T "$tmp/new" "$file"
  if fail2ban-client -t >/dev/null &&
     { [[ $mode != install ]] || { systemctl enable --now fail2ban && wait_for_fail2ban; }; }; then
    reload_attempted=yes
    if fail2ban-client reload --restart sshd >/dev/null && jail_matches; then
      return 0
    fi
  fi
  if [[ -e $tmp/old ]]; then mv -T "$tmp/old" "$file"; else unlink "$file"; fi
  # A rejected configuration has never reached the running jail. Leave it alone.
  if [[ $reload_attempted == yes ]]; then
    fail2ban-client reload --restart sshd >/dev/null || echo "Review Fail2ban service state." >&2
  fi
  echo "Could not verify SSH protection. Restored the previous configuration." >&2
  exit 1
)

ports=$(ssh_ports) || { echo 'Cannot determine SSH ports safely.' >&2; exit 1; }
case ${1:-} in
  ports) ;;
  verify) jail_matches ;;
  install|upgrade|sync) sync_ssh_jail "$1" ;;
  *) exit 2 ;;
esac
printf '%s\n' "$ports"
