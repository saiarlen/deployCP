#!/usr/bin/env bash
# Apple Silicon only. LAB must contain an offline base and a trusted release.
set -euo pipefail
export LC_ALL=C
: "${LAB:?set LAB to the private VM workspace}"
name=${1:?new run name}
mode=${2:?test mode}
[[ $name =~ ^[a-z0-9-]+$ && $mode =~ ^[a-z-]+$ && -d $LAB/bundle/now && -x $LAB/boot ]]
require_stopped() {
  [[ $1 =~ ^[a-z0-9-]+$ && -f $LAB/$1/complete ]] || {
    echo "Clone source must be a successfully stopped VM" >&2
    exit 1
  }
}
dir=$LAB/$name
umask 077
mkdir -m700 "$dir"
for file in vmlinuz initrd; do ln "$LAB/$file" "$dir/$file"; done
if [[ -n ${REBOOT_FROM:-} ]]; then
  require_stopped "$REBOOT_FROM"
  cp -c "$LAB/$REBOOT_FROM/guest.img" "$dir/guest.img"
else
  cp -c "$LAB/base.img" "$dir/guest.img"
fi
if [[ -n ${RECOVERY_FROM:-} ]]; then
  require_stopped "$RECOVERY_FROM"
  cp -c "$LAB/$RECOVERY_FROM/recovery.img" "$dir/recovery.img"
else
  mkfile -n 512m "$dir/recovery.img"
fi
export COPYFILE_DISABLE=1
payload=(now db-fixture http-fixture channel)
if [[ $mode == ubuntu-upgrade ]]; then
  [[ -x $LAB/bundle/previous/deploycp ]]
  payload+=(previous)
fi
if [[ $mode == readiness-acme ]]; then
  [[ -x $LAB/bundle/pebble ]]
  payload+=(pebble)
fi
tar --no-xattrs --exclude=.DS_Store -cf "$dir/bundle.tar" \
  -C "$LAB/bundle" "${payload[@]}" \
  -C "$PWD/tests" systemd-vm.sh vm -C "$PWD/tests/testdata" panel-auth.sh sustained.py
cd "$dir"
faults='Kernel panic|Internal error: Oops|Unable to handle kernel|BUG: (kernel|unable|soft lockup)|watchdog: BUG:|rcu: .*detected stalls'
"$LAB/boot" "$mode" "${3:-3}" "${4:-0}" >console.log 2>&1 &
guest=$!
# A panicked guest cannot complete the systemd poweroff path. Preserve the
# serial log and stop only the failed virtual machine launched by this run.
while kill -0 "$guest" 2>/dev/null; do
  if grep -aq 'Kernel panic' console.log; then
    kill "$guest" 2>/dev/null || true
    break
  fi
  sleep 2
done
status=0
wait "$guest" || status=$?
if grep -aE "$faults" console.log >kernel-faults.txt; then
  echo "Kernel fault detected. Inspect the private console log for $name." >&2
  exit 1
fi
(( status == 0 )) || exit "$status"
tr -d '\r' <console.log | grep -E '^(LAB_|PASS |ACME |KERNEL |SOAK |RECOVERY |Failed at line |Inactive |probe /|load duration=|combined RSS |MemTotal |SQLite integrity OK)' | tee result.txt
grep -Fxq 'LAB_EXIT=0' result.txt
echo "host_elapsed_seconds=$SECONDS" | tee -a result.txt
touch complete
