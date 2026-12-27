#!/usr/bin/env bash
# Exercise the shipped installer in a disposable filesystem with an allowlisted PATH.
# No package manager, network, Docker binary or service manager is used.
set -euo pipefail
lab=$(mktemp -d)
trap 'rm -rf -- "$lab"' EXIT
mkdir "$lab/bin"
for cmd in awk cat chmod cmp cp cut grep head ln mkdir mktemp mv readlink rm unlink; do
  ln -s "$(command -v "$cmd")" "$lab/bin/$cmd"
done
cat >"$lab/test" <<'SH'
PATH=$lab/bin
export PATH TMPDIR="$root"
log() { echo "$*" >>"$root/log"; }
flock() { :; }
mv() { [[ $1 == -T ]]; command mv "$2" "$3"; }
stat() {
  case $2 in %u) echo 0 ;; %u:%a:%h) echo 0:600:1 ;; %U) echo deploycp-docker ;; esac
}
dpkg() { echo amd64; }
curl() {
  log "$*"
  [[ $* == *"--proto =https"* && $* == *"https://download.docker.com/linux/$distro/gpg"* ]] || exit 1
  echo key >"${!#}"
}
gpg() {
  echo 'pub:'
  echo "fpr:::::::::${pin:-$fingerprint}:"
  if [[ $mode == extra ]]; then echo 'pub:'; fi
}
install() {
  if [[ $1 == -d ]]; then mkdir -p "${!#}"; else cp "$3" "$4"; fi
}
manager_stub() {
  log "$*"
  if [[ $mode == unavailable && ( $* == *Error-Mode* || $* == *makecache* ) ]]; then return 1; fi
  if [[ $* == *docker-ce-cli* && $* != *--simulate* ]]; then
    [[ -L $root/etc/systemd/system/docker.service && -L $root/etc/systemd/system/docker.socket ]] || exit 1
    if [[ $mode == interrupt ]]; then return 100; fi
    for file in docker dockerd dockerd-rootless-setuptool.sh; do
      : >"$root/usr/bin/$file"
      chmod +x "$root/usr/bin/$file"
    done
  fi
}
apt-get() { manager_stub apt "$@"; }
dnf() { manager_stub dnf "$@"; }
systemctl() {
  log "$*"
  case $1 in
    cat|is-active) [[ $mode == active ]] ;;
    mask) ln -sf /dev/null "$root/etc/systemd/system/docker.service"
          ln -sf /dev/null "$root/etc/systemd/system/docker.socket" ;;
  esac
}
getent() { echo "deploycp-docker:x:1200:1200::$home:$root/usr/sbin/nologin"; }
id() { case $1 in -gn) echo deploycp-docker ;; *) echo 1200 ;; esac; }
loginctl() { :; }
runuser() {
  log "$*"
  case "$*" in
    *"is-active"*) [[ $mode == ready ]] ;;
    *"info --format"*) echo "${info:-29.1 2 systemd name=rootless}" ;;
    *"compose version"*) [[ $mode != nocompose ]] ;;
  esac
}
SH
# Redirect every host path, including unit file writes and absolute executable checks.
sed -E -e 's@^export PATH=.*@export DEBIAN_FRONTEND=noninteractive@' \
  -e 's@\$EUID == 0@1 == 1@' \
  -e "s@/(run|etc|sys|usr|var|snap|opt)/@$lab/root/\\1/@g" \
  scripts/linux/docker-hosting.sh >>"$lab/test"
root=$lab/root
init() {
  rm -rf "$root"
  mkdir -p "$root"/{etc/{deploycp,systemd/system,apt/sources.list.d,yum.repos.d},run/systemd/system,sys/fs/cgroup,usr/bin,var/lib/deploycp-docker}
  : >"$root/sys/fs/cgroup/cgroup.controllers"
  printf 'ID=%s\nVERSION_CODENAME=%s\n' "$1" "${2:-}" >"$root/etc/os-release"
  for file in subuid subgid; do echo 'deploycp-docker:100000:65536' >"$root/etc/$file"; done
}
trial() {
  local rc=0
  : >"$root/log"
  env -i lab="$lab" root="$root" mode="${2:-}" info="${info:-}" pin="${pin:-}" /bin/bash "$lab/test" >"$lab/output" 2>&1 || rc=$?
  if [[ $rc != "$1" ]]; then cat "$lab/output"; echo "Expected $1, got $rc ($*)"; exit 1; fi
}
init ubuntu resolute
pin=BAD trial 44
trial 44 extra
[[ ! -e $root/etc/apt/sources.list.d/deploycp-docker.list ]] || exit 1
trial 46 unavailable
[[ ! -e $root/etc/apt/sources.list.d/deploycp-docker.list ]] || exit 1
trial 46 interrupt
[[ -f $root/etc/deploycp/docker-install.pending ]] || exit 1
trial 42 active
unlink "$root/etc/systemd/system/docker.service"
echo 'operator unit' >"$root/etc/systemd/system/docker.service"
trial 42
grep -qx 'operator unit' "$root/etc/systemd/system/docker.service"
unlink "$root/etc/systemd/system/docker.service"
trial 0
grep -q 'signed-by=.*deploycp-docker.asc.*linux/ubuntu resolute stable' "$root/etc/apt/sources.list.d/deploycp-docker.list"
grep -q 'apt install --no-remove.*docker-ce-rootless-extras.*docker-buildx-plugin.*docker-compose-plugin.*uidmap' "$root/log"
[[ ! -e $root/etc/deploycp/docker-install.pending ]] || exit 1
: >"$root/run/docker.sock"
trial 0 ready
if grep -Eq '^(apt|dnf|mask)|install --force' "$root/log"; then exit 1; fi
unit="$root/etc/systemd/system/deploycp-container@.service"
grep -qx 'InaccessiblePaths=-/home -/root' "$unit"
if grep -q '^ProtectHome=yes' "$unit"; then exit 1; fi
trial 48 nocompose
for info in '27.1 2 systemd name=rootless' '29.1 1 systemd name=rootless' '29.1 2 systemd name=other'; do trial 48; done
unset info
init debian trixie
echo 'URIs: https://download.docker.com/linux/debian' >"$root/etc/apt/sources.list.d/docker.sources"
trial 45
[[ ! -e $root/etc/apt/sources.list.d/deploycp-docker.list ]] || exit 1
init debian trixie
trial 0
init debian trixie
mkdir "$root/var/lib/docker"
trial 42
[[ ! -s $root/log ]] || exit 1
init ubuntu 'bad/suite'
trial 41
init other
trial 41
init rhel
trial 46 unavailable
[[ ! -e $root/etc/yum.repos.d/deploycp-docker.repo ]] || exit 1
for dist in almalinux rocky centos rhel fedora; do
  init "$dist"
  trial 0
  repo=$root/etc/yum.repos.d/deploycp-docker.repo
  case "$dist" in rocky|almalinux) dist=centos ;; esac
  grep -Fq "https://download.docker.com/linux/$dist/"'$releasever/$basearch/stable' "$repo"
  grep -qx 'gpgcheck=1' "$repo"
  grep -q 'dnf install -y --setopt=gpgcheck=1 docker-ce ' "$root/log"
done
init ubuntu noble
echo custom >"$root/etc/apt/sources.list.d/deploycp-docker.list"
trial 45
grep -qx custom "$root/etc/apt/sources.list.d/deploycp-docker.list"
echo 'PASS synthetic Docker package setup, signing, safe retries and rootless checks'
