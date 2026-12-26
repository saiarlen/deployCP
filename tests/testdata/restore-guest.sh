#!/bin/bash
# For an isolated VM with a trusted read-only second disk created by the tester.
set -euo pipefail
grep -qw deploycp_restore_lab=1 /proc/cmdline
[[ $EUID == 0 && ${DEPLOYCP_RESTORE_LAB:-} == 1 && $(cat /sys/block/vdb/ro) == 1 ]]
[[ $(wc -l < /proc/net/route) == 1 ]]
mkdir -m700 /lab
cd /lab
tar -xf /dev/vdb deploycp hostops.test services.test restore-lab.sh
exec bash restore-lab.sh
