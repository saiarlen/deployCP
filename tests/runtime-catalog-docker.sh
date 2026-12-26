#!/usr/bin/env bash
# Live upstream metadata, real runtime packages, real Nginx and FPM.
# The two containers have no host mounts. Only systemd is simulated.
set -euo pipefail
cd "$(dirname "$0")/.."
case $(docker info --format '{{.Architecture}}') in
  arm64|aarch64) arch=arm64 ;;
  amd64|x86_64) arch=amd64 ;;
  *) exit 2 ;;
esac
lab=$(mktemp -d)
trial=
cleanup() {
  if [[ -n $trial ]]; then docker rm -f "$trial" >/dev/null || true; fi
  rm -rf -- "$lab"
}
trap cleanup EXIT
GOOS=linux GOARCH=$arch CGO_ENABLED=0 go test -c -o "$lab/catalog.test" ./internal/hostops
for image in ubuntu:26.04 almalinux:9; do
  trial=$(docker run -d --rm -e DEPLOYCP_CATALOG_LAB=1 "$image" sleep 5400)
  [[ $(docker inspect -f '{{len .Mounts}}' "$trial") == 0 ]]
  docker cp "$lab/catalog.test" "$trial:/tmp/catalog.test"
  docker cp tests/testdata/catalog-systemctl.sh "$trial:/tmp/systemctl"
  docker exec -i "$trial" bash -se <<'LAB'
set -euo pipefail
mkdir -p /var/lib/deploycp/runtimes /run/php /run/php-fpm /etc/systemd/system /usr/local/bin /etc/nginx/sites-enabled
if [[ -f /etc/redhat-release ]]; then
  dnf -y --setopt=install_weak_deps=False install ca-certificates tar gzip systemd procps-ng shadow-utils util-linux nginx php-fpm php-cli
  dnf -y upgrade
  echo 'include /etc/nginx/sites-enabled/*.conf;' >/etc/nginx/conf.d/dep.conf
  if [[ ! -f /etc/nginx/fastcgi.conf ]]; then
    cp /etc/nginx/fastcgi_params /etc/nginx/fastcgi.conf
    echo 'fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;' >>/etc/nginx/fastcgi.conf
  fi
  /usr/sbin/php-fpm -D
else
  export DEBIAN_FRONTEND=noninteractive
  apt-get update --error-on=any
  apt-get -y upgrade
  apt-get install --no-install-recommends -y ca-certificates tar gzip procps util-linux systemd gpgv nginx curl php8.5-fpm php8.5-cli
  /usr/sbin/php-fpm8.5 -D
fi
nginx
mv /usr/bin/systemctl /usr/bin/systemctl.orig
install -m 0755 /tmp/systemctl /usr/bin/systemctl
useradd -M deploycpbuildtest
sha256sum /usr/bin/php >/tmp/before
/tmp/catalog.test -test.v -test.timeout=70m -test.run '^Test(LiveCatalog|SideBySide|FPMMigration|RemoveCatalog)Lab$'
sha256sum -c /tmp/before
LAB
  docker rm -f "$trial" >/dev/null
  trial=
done
