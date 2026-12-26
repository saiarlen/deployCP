#!/usr/bin/env bash
# Only in an empty disposable Linux build container without networking or mounts.
set -euo pipefail
[[ -f /.dockerenv && "${DEPLOYCP_DISPOSABLE_OWNER_TEST:-}" == 1 && $EUID == 0 &&
   ! -e /home/dcpfixture && ! -e /tmp/dcp-origin && ! -e /root/panel-env ]]
groupadd deploycp-site-users
groupadd deploycp-w42
groupadd unrelated
useradd -m -G deploycp-w42,unrelated -s /usr/sbin/nologin dcpfixture
install -m 0600 /dev/null /root/panel-env
runuser -u dcpfixture -- bash -ec '
  cd /tmp
  git init -q -b main dcp-origin
  cd dcp-origin
  echo test >fixture
  git add fixture
  git -c user.name=Fixture -c user.email=fixture@example.invalid commit -qm init
'
go test -count=1 -run '^TestSiteProcessLinux$' ./internal/services
for f in htdocs/owned htdocs/.git/config .deploycp/python-venv/version; do
  [[ $(stat -c %U "/home/dcpfixture/$f") == dcpfixture ]]
done
echo "PASS site-owned clone, fetch, hook and package setup"
