#!/usr/bin/env bash
# Remove the control plane only. Site services, databases and restricted
# transfer commands may still rely on the service accounts and release files.
set -euo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/layout.sh"
[[ $EUID == 0 ]] || { echo "Run as root" >&2; exit 1; }
require_managed_install
source "$CORE_DIR/scripts/linux/sqlite-snapshot.sh"
db="$DATA_DIR/db/deploycp.sqlite"
[[ -s $db && ! -L $db && ! -e $db.update-pending ]] || { echo "Check the panel database and update state first" >&2; exit 1; }
lock_operations "$db"

units=(deploycp.service deploycp-ingress.service deploycp-dbui.service deploycp-host.socket deploycp-host@.service)
for unit in "${units[@]}"; do
  file=/etc/systemd/system/$unit
  [[ -f $file && ! -L $file && $(stat -c %u "$file") == 0 ]] || { echo "Review unexpected unit $unit" >&2; exit 1; }
  case "$unit" in
    deploycp-ingress.service) expected="ExecStart=$CORE_DIR/bin/deploycp-ingress" ;;
    deploycp-host.socket) expected=ListenStream=/run/deploycp/host.sock ;;
    deploycp-dbui.service) expected="ExecStartPre=+$CORE_DIR/bin/deploycp prepare-adminer-files" ;;
    *) expected="ExecStart=$CORE_DIR/bin/deploycp " ;;
  esac
  grep -Fq "$expected" "$file" || { echo "Review unexpected unit $unit" >&2; exit 1; }
done

if [[ -f $DATA_DIR/registry/panel-ip.json ]]; then
  "$CORE_DIR/bin/deploycp" panel-ip-disable
fi
systemctl stop deploycp.service deploycp-ingress.service deploycp-dbui.service deploycp-host.socket
systemctl disable deploycp.service
for unit in "${units[@]}"; do
  unlink "/etc/systemd/system/$unit"
done
systemctl daemon-reload
if grep -Fq "Managed by DeployCP CLI wrapper" /usr/local/bin/deploycp 2>/dev/null; then
  unlink /usr/local/bin/deploycp
fi
if grep -Fq "$CORE_DIR/scripts/linux/backup.sh" /etc/cron.d/deploycp-backup 2>/dev/null; then
  unlink /etc/cron.d/deploycp-backup
fi
if [[ -f /etc/cron.d/deploycp-catalog && ! -L /etc/cron.d/deploycp-catalog ]] &&
   [[ $(cat /etc/cron.d/deploycp-catalog) == "41 4 * * * root $CORE_DIR/bin/deploycp refresh-runtime-catalogs" ]]; then
  unlink /etc/cron.d/deploycp-catalog
fi
echo "Removed panel services and scheduled panel backups. Site services and tenant accounts remain."
echo "Retained $CORE_DIR, $CONFIG_DIR, $DATA_DIR, $SITES_DIR and $LOG_DIR."
