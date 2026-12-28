#!/usr/bin/env bash
# Run from the checkout with a locally built native Linux archive.
set -euo pipefail
archive=${1:?pass the trusted v1.4.0 Linux archive for the Docker host architecture}
[[ -f $archive ]]
case "$(docker info --format '{{.Architecture}}')" in
  arm64|aarch64) arch=arm64 ;;
  amd64|x86_64) arch=amd64 ;;
  *) exit 2 ;;
esac
[[ $(basename "$archive") == "deploycp-v1.4.0-linux-$arch.tar.gz" ]]
image="deploycp-ubuntu-php:lab-$$-$RANDOM"
trial=
cleanup() {
  if [[ -n $trial ]]; then docker rm -f "$trial" >/dev/null || true; fi
  docker image rm "$image" >/dev/null 2>&1 || true
}
trap cleanup EXIT
# Only distribution packages enter the image. APT verifies downloads against
# Ubuntu's indexes. Keep those indexes and packages for the offline trial.
docker build -t "$image" - <<'DOCKER'
FROM ubuntu:26.04
ENV DEBIAN_FRONTEND=noninteractive
RUN mv /etc/apt/apt.conf.d/docker-clean /tmp/docker-clean && \
    apt-get update --error-on=any && \
    apt-get install -y --no-install-recommends systemd-sysv openssh-server ca-certificates curl python3 && \
    apt-get install --download-only -y nginx certbot curl tar sqlite3 ca-certificates openssl procps cron sudo \
      bubblewrap util-linux git openssh-client ufw fail2ban logrotate acl mariadb-server mariadb-client postgresql-client \
      php-fpm php-cli php-mysql php-pgsql php-sqlite3 php-curl php-gd php-mbstring php-xml php-zip php-intl php-bcmath && \
    cd /tmp && apt-get download wordpress && mv wordpress_*.deb wordpress.deb && \
    echo 'Acquire::Retries "0";' > /etc/apt/apt.conf.d/98lab && mkdir -p /run/sshd && test ! -d /etc/php
# Cache only Ubuntu payloads. The worker will still use the original APT
# indexes and verify hashes when retrieving them from the loopback mirror.
RUN set -eu; mkdir -p /mirror/ubuntu; cd /mirror/ubuntu; \
    ln -s ubuntu /mirror/ubuntu-ports; \
    apt-cache show --no-all-versions libatomic1 libstdc++6 libgcc-s1 \
      python3.14-minimal libpython3.14-minimal libpython3.14-stdlib python3.14-venv \
      python3-pip-whl python3-setuptools-whl python3-distutils python3-lib2to3 | \
      awk '/^Package: / {p=$2} /^Filename: / {print p,$2}' >/tmp/runtime-packages; \
    apt-get download $(cut -d' ' -f1 /tmp/runtime-packages); \
    while read -r pkg dest; do mkdir -p "$(dirname "$dest")"; mv "${pkg}"_*.deb "$dest"; done </tmp/runtime-packages; \
    pkg="libatomic1=$(dpkg-query -W -f='${Version}' libgcc-s1)"; \
    dest=$(apt-cache show "$pkg" | awk '/^Filename: / {print $2;exit}'); \
    if [ -n "$dest" ] && [ ! -f "$dest" ]; then apt-get download "$pkg"; mkdir -p "$(dirname "$dest")"; mv libatomic1_*.deb "$dest"; fi
DOCKER
trial=$(docker run -d --rm --network none --hostname localhost --memory=3g \
  -e DEPLOYCP_TEST_NAMESPACES="${DEPLOYCP_TEST_NAMESPACES:-0}" -e DEPLOYCP_DISPOSABLE_TEST=1 "$image" sleep 900)
[[ $(docker inspect -f '{{.HostConfig.NetworkMode}} {{len .Mounts}}' "$trial") == 'none 0' ]]
source tests/testdata/runtime-archives.sh
cache_runtimes "$trial" "$arch"
docker cp "$archive" "$trial:/tmp/package.tar.gz"
docker exec "$trial" bash -ec 'mkdir /lab; tar -C /lab --strip-components=1 -xzf /tmp/package.tar.gz'
docker cp tests "$trial:/lab/"
docker exec -w /lab "$trial" bash tests/ubuntu-php-linux.sh
