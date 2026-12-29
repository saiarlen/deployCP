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
image="deploycp-alma-php:lab-$$-$RANDOM"
trial=
cleanup() {
  if [[ -n $trial ]]; then docker rm -f "$trial" >/dev/null || true; fi
  docker image rm "$image" >/dev/null 2>&1 || true
}
trap cleanup EXIT
# EPEL supplies Certbot and Fail2ban in this disposable image only.
docker build -t "$image" - <<'DOCKER'
FROM almalinux:9
RUN dnf -y install epel-release && dnf -y --setopt=install_weak_deps=False install openssh-server systemd shadow-utils procps-ng which tar gzip findutils && dnf -y makecache
RUN echo 'keepcache=1' >>/etc/dnf/dnf.conf && echo 'install_weak_deps=False' >>/etc/dnf/dnf.conf && dnf -y --downloadonly install nginx certbot curl-minimal tar sqlite sqlite-libs ca-certificates openssl procps-ng cronie openssh-clients sudo bubblewrap util-linux git firewalld fail2ban logrotate acl php-cli php-fpm php-mysqlnd php-pgsql php-xml php-mbstring php-gd php-intl php-bcmath libatomic python3.12 python3.12-pip && dnf -y makecache && rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-EPEL-9
DOCKER
trial=$(docker run -d --rm --network none --hostname localhost --memory=3g \
  -e DEPLOYCP_TEST_NAMESPACES="${DEPLOYCP_TEST_NAMESPACES:-0}" -e DEPLOYCP_DISPOSABLE_TEST=1 "$image" sleep 900)
[[ $(docker inspect -f '{{.HostConfig.NetworkMode}} {{len .Mounts}}' "$trial") == 'none 0' ]]
source tests/testdata/runtime-archives.sh
cache_runtimes "$trial" "$arch"
docker cp "$archive" "$trial:/tmp/package.tar.gz"
docker exec "$trial" bash -ec 'mkdir /lab; tar -C /lab --strip-components=1 -xzf /tmp/package.tar.gz'
docker cp tests "$trial:/lab/"
docker exec -i -w /lab "$trial" bash -se <<'LAB'
set -euo pipefail
[[ -f /.dockerenv && ${DEPLOYCP_DISPOSABLE_TEST:-} == 1 && $EUID == 0 && $(wc -l </proc/net/route) == 1 ]]
grep -q '^AlmaLinux release 9' /etc/redhat-release
[[ ! -e /usr/bin/php && ! -e /usr/bin/node ]]
# Docker can reuse a layer whose repository metadata has since expired.
# The disconnected trial must use the indexes and RPMs cached together above.
echo 'cacheonly=True' >>/etc/dnf/dnf.conf
ssh-keygen -A
mkdir -p /run/sshd
export DEPLOYCP_REAL_DNF=1 DEPLOYCP_VERSION=v1.4.0
source tests/install-linux.sh custom
php-fpm -t
test -S /run/php-fpm/www.sock
grep -Fxq 'deploycp-managed-v2 php 8.0' /var/lib/deploycp/runtimes/php/8.0/.deploycp-origin
source "$release/tests/testdata/runtime-actions.sh"
source "$release/tests/testdata/platform-checks.sh"
check_platform_form
sed -i '1iPort 7722' /etc/ssh/sshd_config
sshd -t
page '/settings?tab=services'
grep -q 'DNF repositories' /tmp/page
grep -q 'option value="python3.12"' /tmp/page
grep -q 'option value="node26.15.1"' /tmp/page
grep -q 'runtime-version-badge">8.0' /tmp/page
echo "PASS installed DNF catalog and PHP defaults"
runtime_action node add node26.15.1 200
rpm -q libatomic
runtime_action node add node24.24.0 200
runtime_action go add go1.27.5 200
runtime_action python add python3.12 200
runtime_action node default node24.24.0 200
runtime_action node remove node24.24.0 400
runtime_action node default system 200
runtime_action node remove node24.24.0 200
echo "PASS AlmaLinux panel install and runtime management"
# The native unit is unversioned. Additional systemd properties may follow SubState.
grep -Eq '^show --property=([^, ]+,)*SubState(,[^, ]+)* -- php-fpm\.service$' /tmp/services
page /platforms/new
grep -q 'value="8.0"' /tmp/page
submit /platforms "/platforms/$(printf website:1 | base64 | tr -d '=')" -d 'create_kind=php&application_domain=wp.test&php_version=8.0&site_username=labwp&site_password=Lab-Only-Wordpress-126'
site=/home/deploycp-sites/wp.test/htdocs
test -d "$site"
echo '<?php echo "PHP ", PHP_VERSION;' >"$site/probe.php"
chown --reference="$site" "$site/probe.php"
for i in {1..50}; do [[ -S /run/php-fpm/dcp-1.sock ]] && break; sleep .1; done
nginx -t
# A successful reload can precede the new Nginx workers accepting requests.
# Require the PHP response, not just a socket or a successful config test.
curl --retry 5 --retry-all-errors --retry-delay 1 --max-time 5 -fsS -H 'Host: wp.test' http://127.0.0.1/probe.php > /tmp/php-probe
grep -F 'PHP 8.0.' /tmp/php-probe
if nginx -t 2>&1 | grep -q 'conflicting server name'; then exit 1; fi
echo "PASS new PHP platform via Nginx on AlmaLinux"
if [[ ${DEPLOYCP_TEST_NAMESPACES:-} == 1 ]]; then
  check_restricted_login labwp /home/deploycp-sites/wp.test php 8.0
fi
check_platform_runtime 2 go go1.27.5
check_platform_runtime 3 node node26.15.1
check_platform_runtime 4 python python3.12
runtime_action go remove go1.27.5 200
runtime_action node remove node26.15.1 200
runtime_action python remove python3.12 200
LAB
