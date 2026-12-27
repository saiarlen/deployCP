#!/usr/bin/env bash
# Shared by the fresh installer and the privileged, administrator-confirmed panel job.
set -Eeuo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin HOME=/root DEBIAN_FRONTEND=noninteractive
umask 022
user=deploycp-docker
home=/var/lib/deploycp-docker
pending=/etc/deploycp/docker-install.pending
stage=41
trap 'echo "Docker hosting setup stopped at stage $stage." >&2; exit "$stage"' ERR

platform() {
  case "$1" in
    ubuntu|debian)
      [[ $2 =~ ^[a-z][a-z0-9-]*$ ]] || exit "$stage"
      distro=$1
      suite=$2
      manager=apt
      fingerprint=9DC858229FC7DD38854AE2D88D81803C0EBFCD88
      ;;
    rhel|centos|rocky|almalinux|fedora)
      distro=$1
      case "$1" in rocky|almalinux) distro=centos ;; esac
      manager=dnf
      fingerprint=060A61C51B558A7F742B77AAC52FEB6B621E9F35
      ;;
    *) return 1 ;;
  esac
  base="https://download.docker.com/linux/$distro"
}

# Never replace a different key or repository, including an administrator edit.
publish() {
  local src=$1 dst=$2 tmp
  [[ ! -L $dst ]] || exit "$stage"
  if [[ -e $dst ]]; then
    [[ -f $dst && $(stat -c %u "$dst") == 0 ]] || exit "$stage"
    cmp -s "$src" "$dst"
    return
  fi
  tmp=$(mktemp "$dst.XXXXXXXX")
  install -m 0644 "$src" "$tmp"
  mv -T "$tmp" "$dst"
}

repository() {
  local key repo arch source
  stage=45
  # A duplicate APT entry with a different Signed-By breaks all package updates.
  for source in /etc/apt/sources.list /etc/apt/sources.list.d/*.{list,sources} /etc/yum.repos.d/*.repo; do
    [[ -f $source ]] || continue
    case $source in */deploycp-docker.list|*/deploycp-docker.repo) continue ;; esac
    if grep -Eq '^[^#]*download[.]docker[.]com/linux/' "$source"; then exit "$stage"; fi
  done
  stage=43
  if [[ $manager == apt ]]; then
    apt-get update
    apt-get install --no-remove -y ca-certificates curl gnupg
    arch=$(dpkg --print-architecture)
    [[ $arch =~ ^(amd64|arm64|armhf|ppc64el|s390x)$ ]] || exit "$stage"
    key=/etc/apt/keyrings/deploycp-docker.asc
    repo=/etc/apt/sources.list.d/deploycp-docker.list
    printf 'deb [arch=%s signed-by=%s] %s %s stable\n' "$arch" "$key" "$base" "$suite" >"$work/repo"
  else
    local deps=(ca-certificates)
    if ! command -v gpg >/dev/null; then deps+=(gnupg2); fi
    if ! command -v curl >/dev/null; then deps+=(curl); fi
    dnf install -y --setopt=gpgcheck=1 "${deps[@]}"
    key=/etc/pki/rpm-gpg/deploycp-docker.asc
    repo=/etc/yum.repos.d/deploycp-docker.repo
    cat >"$work/repo" <<EOF
[deploycp-docker]
name=Docker CE Stable
baseurl=$base/\$releasever/\$basearch/stable
enabled=1
sslverify=1
gpgcheck=1
gpgkey=file://$key
EOF
  fi
  stage=44
  curl --disable --proto '=https' --fail --silent --show-error --max-time 45 --retry 2 "$base/gpg" -o "$work/key"
  gpg --no-options --homedir "$work" --batch --show-keys --with-colons "$work/key" |
    awk -F: -v pin="$fingerprint" '
      $1=="pub" {keys++; primary=1}
      $1=="fpr" && primary {matched=($10==pin); primary=0}
      END {exit !(keys==1 && matched)}'
  stage=45
  if [[ ! -d ${key%/*} ]]; then install -d -m 0755 "${key%/*}"; fi
  publish "$work/key" "$key"
  if [[ ! -e $repo && ! -L $repo ]]; then new_repo=$repo; fi
  publish "$work/repo" "$repo"
}

# Only resume our own interrupted transaction. Never mask an existing engine.
guard_install() {
  local unit path
  stage=42
  if [[ -e $pending || -L $pending ]]; then
    [[ -f $pending && ! -L $pending && $(stat -c %u:%a:%h "$pending") == 0:600:1 && $(cat "$pending") == "$base" ]] || exit "$stage"
    for unit in docker.service docker.socket; do
      path="/etc/systemd/system/$unit"
      if [[ $(readlink "$path" || true) != /dev/null ]]; then
        [[ ! -e $path && ! -L $path && ! -x /usr/bin/dockerd ]] || exit "$stage"
        if systemctl cat "$unit" >/dev/null 2>&1; then exit "$stage"; fi
      fi
    done
  else
    for path in /usr/local/bin/docker /usr/local/bin/dockerd /var/lib/docker /etc/docker /var/lib/containerd /etc/containerd /snap/docker; do
      [[ ! -e $path && ! -L $path ]] || exit "$stage"
    done
    for unit in docker dockerd containerd runc; do
      if command -v "$unit" >/dev/null; then return 1; fi
    done
    for unit in docker.service docker.socket containerd.service; do
      [[ ! -e /etc/systemd/system/$unit && ! -L /etc/systemd/system/$unit && ! -L /run/systemd/system/$unit ]] || exit "$stage"
      if systemctl cat "$unit" >/dev/null 2>&1 || systemctl is-active --quiet "$unit"; then return 1; fi
    done
  fi
  [[ ! -e /run/docker.sock && ! -L /run/docker.sock ]] || exit "$stage"
  for unit in docker.service docker.socket; do
    if systemctl is-active --quiet "$unit"; then return 1; fi
  done
}

packages() {
  local list=(docker-ce docker-ce-cli containerd.io docker-ce-rootless-extras docker-buildx-plugin docker-compose-plugin)
  local install_cmd tmp
  guard_install
  repository
  stage=46
  if [[ $manager == apt ]]; then
    list+=(uidmap dbus-user-session slirp4netns)
    apt-get update -o APT::Update::Error-Mode=any
    apt-get --simulate --no-remove install "${list[@]}" >/dev/null
    install_cmd=(apt-get install --no-remove -y)
  else
    list+=(shadow-utils fuse-overlayfs policycoreutils)
    dnf --disablerepo='*' --enablerepo=deploycp-docker --setopt=deploycp-docker.skip_if_unavailable=False makecache
    install_cmd=(dnf install -y --setopt=gpgcheck=1)
  fi
  guard_install
  stage=46
  if [[ ! -e $pending ]]; then
    tmp=$(mktemp "$pending.XXXXXXXX")
    printf '%s\n' "$base" >"$tmp"
    mv -T "$tmp" "$pending"
  fi
  new_repo=
  systemctl mask docker.service docker.socket
  for unit in docker.service docker.socket; do
    [[ $(readlink "/etc/systemd/system/$unit") == /dev/null ]] || exit "$stage"
  done
  "${install_cmd[@]}" "${list[@]}"
  [[ -x /usr/bin/dockerd-rootless-setuptool.sh && -x /usr/bin/docker && -x /usr/bin/dockerd ]] || exit "$stage"
  unlink "$pending"
}

# Host setup
[[ $EUID == 0 && -e /sys/fs/cgroup/cgroup.controllers && -d /run/systemd/system ]] || exit "$stage"
exec 9>/run/deploycp-docker-install.lock
flock -n 9
work=$(mktemp -d)
new_repo=
cleanup() {
  # A failed repository refresh must not leave the host package manager broken.
  if [[ -n $new_repo && -f $new_repo && ! -L $new_repo ]] && cmp -s "$work/repo" "$new_repo"; then
    unlink "$new_repo"
  fi
  rm -rf -- "$work"
}
trap cleanup EXIT
source /etc/os-release
platform "$ID" "${VERSION_CODENAME:-}"
if [[ -e $pending || -L $pending || ! -x /usr/bin/dockerd-rootless-setuptool.sh || ! -x /usr/bin/docker || ! -x /usr/bin/dockerd ]]; then
  packages
fi

stage=47
if ! getent passwd "$user" >/dev/null; then
  [[ ! -e $home && ! -L $home ]] || exit "$stage"
  useradd -m -U -d "$home" -s /usr/sbin/nologin "$user"
fi
[[ $(getent passwd "$user"|cut -d: -f6,7) == "$home:/usr/sbin/nologin" && ! -L $home && $(stat -c %U "$home") == "$user" ]] || exit "$stage"
uid=$(id -u "$user")
[[ $uid -ge 1000 && $(id -gn "$user") == "$user" && $(id -G "$user") == "$(id -g "$user")" ]] || exit "$stage"
chmod 0700 "$home"
for file in /etc/subuid /etc/subgid; do
  awk -F: -v u="$user" '$1==u && $3>=65536 {ok=1} END {exit !ok}' "$file"
done
stage=48
# Delegate controllers only to the private engine account.
dropin="/etc/systemd/system/user@$uid.service.d"
[[ ! -L $dropin ]] || exit "$stage"
install -d -o root -g root -m 0755 "$dropin"
file="$dropin/50-deploycp.conf"
[[ ! -L $file && ( ! -e $file || $(head -n1 "$file") == '# Managed by DeployCP' ) ]] || exit "$stage"
printf '%s\n' '# Managed by DeployCP' '[Service]' 'Delegate=cpu cpuset io memory pids' >"$file"
systemctl daemon-reload
loginctl enable-linger "$user"
systemctl start "user@$uid.service"
export XDG_RUNTIME_DIR="/run/user/$uid"
asuser=(runuser -u "$user" -- env -i "HOME=$home" USER="$user" PATH="$PATH" XDG_RUNTIME_DIR="$XDG_RUNTIME_DIR" DBUS_SESSION_BUS_ADDRESS="unix:path=$XDG_RUNTIME_DIR/bus")
# Check plugins as the unprivileged account. Do not restart a running engine.
client=("${asuser[@]}" /usr/bin/docker --host "unix://$XDG_RUNTIME_DIR/docker.sock")
"${client[@]}" compose version --short >/dev/null
"${client[@]}" buildx version >/dev/null
if ! "${asuser[@]}" systemctl --user is-active --quiet docker; then
  # On a fresh system the rootless setup tool cannot load the host
  # netfilter module. Keep its own iptables checks enabled.
  if iptables --version 2>/dev/null | grep -q nf_tables && [[ ! -d /sys/module/nf_tables ]]; then
    modprobe nf_tables
  fi
  "${asuser[@]}" /usr/bin/dockerd-rootless-setuptool.sh install --force
fi
"${asuser[@]}" systemctl --user enable --now docker
info=$("${client[@]}" info --format '{{.ServerVersion}} {{.CgroupVersion}} {{.CgroupDriver}} {{json .SecurityOptions}}')
read -r version cgroup driver options <<<"$info"
[[ $version =~ ^([0-9]+)\. && ${BASH_REMATCH[1]} -ge 28 && $cgroup == 2 && $driver == systemd && $options == *name=rootless* ]] || exit "$stage"
stage=49
group=www-data
if [[ -e /etc/redhat-release ]]; then group=nginx; fi
getent group "$group" >/dev/null
for ext in socket service; do
  unit="/etc/systemd/system/deploycp-container@.$ext"
  [[ ! -L $unit ]] && { [[ ! -e $unit ]] || grep -qx '# Managed by DeployCP' "$unit"; } || exit "$stage"
done
# Give Nginx access to the managed socket and site logs. A dedicated
# gateway domain avoids granting httpd access to arbitrary host services.
gateway_context=
if [[ -e /sys/fs/selinux/enforce ]]; then
  cat >"$work/deploycp_route.cil" <<'CIL'
(type deploycp_route_t)
(roletype system_r deploycp_route_t)
(typeattributeset domain (deploycp_route_t))
(allow httpd_t deploycp_route_t (unix_stream_socket (connectto)))
(allow init_t deploycp_route_t (process (transition signal sigkill sigstop)))
(allow init_t deploycp_route_t (process2 (nnp_transition)))
(allow init_t deploycp_route_t (unix_stream_socket (create bind listen getattr setattr getopt setopt read write accept shutdown)))
(allow deploycp_route_t init_t (fd (use)))
(allow deploycp_route_t init_t (process (sigchld)))
(allow deploycp_route_t bin_t (file (read open getattr map execute entrypoint)))
(allow deploycp_route_t lib_t (file (read open getattr map execute)))
(allow deploycp_route_t ld_so_t (file (read open getattr map execute)))
(allow deploycp_route_t ld_so_cache_t (file (read open getattr map)))
(allow deploycp_route_t var_lib_t (dir (search)))
(allow deploycp_route_t var_lib_t (file (open read getattr)))
(allow deploycp_route_t proc_net_t (file (open read getattr)))
(allow deploycp_route_t user_tmp_t (dir (search)))
(allow deploycp_route_t user_tmp_t (sock_file (write)))
(allow deploycp_route_t container_runtime_t (unix_stream_socket (connectto)))
(allow deploycp_route_t self (unix_stream_socket (create bind listen getattr setattr getopt setopt read write accept shutdown connect ioctl)))
(allow deploycp_route_t self (tcp_socket (create connect read write getattr getopt setopt shutdown ioctl)))
(allow deploycp_route_t ephemeral_port_t (tcp_socket (name_connect)))
(allow deploycp_route_t sysfs_t (file (open read getattr)))
(allow deploycp_route_t proc_t (file (open read getattr)))
(allow deploycp_route_t cgroup_t (dir (search)))
(allow deploycp_route_t cgroup_t (file (open read getattr)))
(filecon "/var/run/deploycp-containers(/.*)?" any (system_u object_r httpd_var_run_t ((s0) (s0))))
(filecon "/var/log/deploycp/system/sites(/.*)?" any (system_u object_r httpd_log_t ((s0) (s0))))
(filecon "/var/lib/deploycp/site-logs(/.*)?" any (system_u object_r httpd_log_t ((s0) (s0))))
(allow deploycp_route_t proc_net_t (lnk_file (read)))
(allow deploycp_route_t proc_net_t (dir (search)))
CIL
  semodule -i "$work/deploycp_route.cil"
  gateway_context='SELinuxContext=system_u:system_r:deploycp_route_t:s0'
  restorecon /opt/deploycp/bin/deploycp
  for dir in /var/log/deploycp/system/sites /var/lib/deploycp/site-logs; do
    [[ ! -L $dir ]] || exit "$stage"
    if [[ ! -e $dir ]]; then mkdir -m 0700 "$dir"; fi
    [[ -d $dir && $(stat -c %u:%a "$dir") == 0:700 ]] || exit "$stage"
    restorecon -R "$dir"
  done
  if [[ -d /run/deploycp-containers ]]; then restorecon -R /run/deploycp-containers; fi
fi
cat >"$work/socket" <<EOF
# Managed by DeployCP
[Socket]
ListenStream=/run/deploycp-containers/%i.sock
SocketMode=0660
SocketGroup=$group
RemoveOnStop=yes
[Install]
WantedBy=sockets.target
EOF
cat >"$work/service" <<EOF
# Managed by DeployCP
[Service]
$gateway_context
User=$user
Environment=HOME=$home DOCKER_HOST=unix:///run/user/$uid/docker.sock
ExecStart=/opt/deploycp/bin/deploycp docker-route %i
NoNewPrivileges=yes
PrivateTmp=yes
ProtectSystem=strict
# ProtectHome also hides /run/user, including the private engine socket.
InaccessiblePaths=-/home -/root
CapabilityBoundingSet=
EOF
for ext in socket service; do
  install -m 0644 "$work/$ext" "/etc/systemd/system/deploycp-container@.$ext"
done
systemctl daemon-reload
echo "Rootless Docker $version is ready."

