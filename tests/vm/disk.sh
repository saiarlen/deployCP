#!/usr/bin/env bash
# Only inside a throwaway builder with no bind mounts.
set -euo pipefail
[[ -f /.dockerenv && -f /mirror/Packages && $EUID == 0 && ! -e /diskroot && ! -e /guest.img ]]
cd /
printf '%s\n' virtio_console virtio_pci virtio_mmio virtio_blk >>/etc/initramfs-tools/modules
update-initramfs -u >/dev/null
mkdir -p /diskroot/{dev,sys,proc,run,tmp,mnt,root,media}
chmod 1777 /diskroot/tmp
chmod 700 /diskroot/root
cp -a --parents bin boot etc home lib opt sbin srv usr var mirror /diskroot/
cd /diskroot
rm -f etc/apt/sources.list.d/*.sources usr/sbin/policy-rc.d etc/ssh/ssh_host_* var/lib/dbus/machine-id
rm -rf var/lib/apt/lists/*
echo 'deb [trusted=yes] file:/mirror ./' >etc/apt/sources.list
echo '127.0.0.1 localhost deploycp-lab' >etc/hosts
echo 'deploycp-lab' >etc/hostname
: >etc/machine-id
echo '/dev/vda / ext4 defaults 0 1' >etc/fstab
mkdir -p etc/systemd/system/{multi-user.target.wants,ssh.service.d}
printf '[Service]\nExecStartPre=\nExecStartPre=/usr/bin/ssh-keygen -A\nExecStartPre=/usr/sbin/sshd -t\n' >etc/systemd/system/ssh.service.d/keys.conf
ln -s /dev/null etc/systemd/system/serial-getty@hvc0.service
cat >etc/systemd/system/deploycp-lab.service <<'UNIT'
[Unit]
Description=Disposable DeployCP installation test
ConditionKernelCommandLine=labmode
After=systemd-udev-trigger.service systemd-user-sessions.service ssh.service
[Service]
Type=oneshot
ExecStart=/bin/bash /lab-init
StandardOutput=tty
StandardError=tty
TTYPath=/dev/hvc0
TimeoutStartSec=infinity
[Install]
WantedBy=multi-user.target
UNIT
ln -s ../deploycp-lab.service etc/systemd/system/multi-user.target.wants/deploycp-lab.service
cat >lab-init <<'INIT'
set -eu
trap 'rc=$?; echo "LAB_EXIT=$rc"; systemctl --no-block poweroff' EXIT
mode=$(sed -n 's/.* labmode=\([^ ]*\).*/\1/p' /proc/cmdline)
export DEPLOYCP_LOAD_SECONDS=$(sed -n 's/.* labseconds=\([0-9]*\).*/\1/p' /proc/cmdline)
echo "LAB_START $mode $(systemd-detect-virt) $(uname -rm) $(systemctl --version | head -1)"
[[ $(ls /sys/class/net) == lo && $(blockdev --getro /dev/vdb) == 1 ]]
install -d -m755 /lab
cd /lab
tar xf /dev/vdb
touch .disposable-deploycp-test
bash systemd-vm.sh "$mode"
INIT
cd /
truncate -s 6G guest.img
mkfs.ext4 -q -F -d /diskroot guest.img
if gzip -t /boot/vmlinuz-* 2>/dev/null; then gzip -dc /boot/vmlinuz-* >/kernel; else cp /boot/vmlinuz-* /kernel; fi
chmod 755 /tmp/init
(zstdcat /boot/initrd.img-*; cd /tmp; echo init | cpio -o -H newc) | zstd -q -1 >/ramdisk
gzip -1c guest.img >/guest.img.gz
