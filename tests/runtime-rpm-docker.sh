#!/usr/bin/env bash
# Real RPMs and FPM, simulated systemd. No host mounts or outside networking
# in the actual trial. Run from the repo with the Go module cache populated.
set -euo pipefail
case "$(docker info --format '{{.Architecture}}')" in
  arm64|aarch64) arch=arm64 ;;
  amd64|x86_64) arch=amd64 ;;
  *) exit 2 ;;
esac
tmp=$(mktemp -d)
image="deploycp-rpm:lab-$$-$RANDOM"
trial=
cleanup() {
  if [[ -n $trial ]]; then docker rm -f "$trial" >/dev/null || true; fi
  docker image rm "$image" >/dev/null 2>&1 || true
  rm -rf -- "$tmp"
}
trap cleanup EXIT
GOPROXY=off go mod vendor -o "$tmp/vendor"
cp -R internal scripts go.mod go.sum "$tmp/"
docker build -t "$image" - <<'DOCKER'
FROM golang:1.26-bookworm AS go
FROM almalinux:9
COPY --from=go /usr/local/go /usr/local/go
ENV PATH=/usr/local/go/bin:$PATH
RUN dnf -y --setopt=install_weak_deps=False install gcc gcc-c++ procps-ng shadow-utils tar gzip which findutils util-linux systemd && \
    dnf -y makecache && \
    dnf -y --downloadonly --setopt=install_weak_deps=False install python3.11 python3.11-pip python3.12 python3.12-pip php-cli php-fpm php-mysqlnd php-pgsql php-xml php-mbstring php-gd php-intl php-bcmath && \
    dnf -C -q repoquery --latest-limit 1 --qf '%{name} %{version}' php-cli php-fpm python3.12
DOCKER
trial=$(docker run --rm -d --network none -e GOPROXY=off -e GOTOOLCHAIN=local -e DEPLOYCP_RPM_LAB=1 "$image" sleep 900)
[[ $(docker inspect -f '{{.HostConfig.NetworkMode}} {{len .Mounts}}' "$trial") == 'none 0' ]]
source tests/testdata/runtime-archives.sh
cache_runtimes "$trial" "$arch"
docker cp "$tmp" "$trial:/lab"
docker exec -i -w /lab "$trial" bash -se <<'LAB'
cat /etc/redhat-release
echo 'keepcache=1' >> /etc/dnf/dnf.conf
mkdir -p /run/php-fpm
mv /usr/bin/systemctl /usr/bin/systemctl.orig
cat >/usr/bin/systemctl <<'SH'
#!/bin/bash
case "$1" in
  enable) /usr/sbin/php-fpm -D ;;
  reload) kill -USR2 "$(cat /run/php-fpm/php-fpm.pid)" ;;
  is-active) pgrep -x php-fpm >/dev/null ;;
  *) exit 1 ;;
esac
SH
chmod 755 /usr/bin/systemctl
orig=$(sha256sum /usr/bin/python3)
[[ ! -e /usr/bin/node && ! -e /usr/bin/npm && ! -e /usr/bin/php ]]
runuser -u nobody -- dnf -C -q repoquery --latest-limit 1 --qf '%{name} %{version}' php-fpm python3.12
go test -count=1 -v -run 'TestDisposableRPM|TestUpdatePhpSettingsRewritesNginxSocket' ./internal/services ./internal/hostops
[[ $(sha256sum /usr/bin/python3) == "$orig" && ! -e /usr/bin/node && ! -e /usr/bin/npm ]]
source scripts/linux/profiles.sh
register_rpm_php
register_rpm_php
grep -Fxq 'deploycp-managed-v2 php 8.0' /var/lib/deploycp/runtimes/php/8.0/.deploycp-origin
echo 'PASS untouched system Python, native FPM, repeat registration and managed RPM runtimes'
LAB
