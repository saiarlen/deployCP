#!/usr/bin/env bash
# Trusted installer, policy changes and dashboard worker, entirely on loopback.
set -euo pipefail
[[ -f /.dockerenv && ${DEPLOYCP_DISPOSABLE_TEST:-} == 1 && $EUID == 0 && $(wc -l </proc/net/route) == 1 ]]
[[ ! -e /etc/deploycp && ! -e /opt/deploycp && $PWD == /lab ]]
case $(uname -m) in
  aarch64) arch=arm64 ;;
  x86_64) arch=amd64 ;;
  *) exit 2 ;;
esac
export feed=$(mktemp -d)
export PATH="$feed:$PATH"
unset DEPLOYCP_RELEASE_PUBLIC_KEY
gen() {
  openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:3072 -out "$feed/$1.key" 2>/dev/null
  openssl pkey -in "$feed/$1.key" -pubout -out "$feed/$1.pem"
}
for key in recovery first second third; do gen "$key"; done
cp "$feed/recovery.pem" scripts/linux/recovery-public.pem
mv scripts/linux/deploycp-channel.json "$feed/original-policy"
policy() (
  cd /lab
  ./channel -sign "$feed/recovery.key" -public "$feed/$2.pem" -generation "$1" \
    -repo "$3" -minimum "$4" -expires 2099-01-01T00:00:00Z > "$feed/policy-$1"
  cp "$feed/policy-$1" scripts/linux/deploycp-channel.json
  cp "$feed/policy-$1" "$feed/deploycp-channel.json"
  ./channel -sync
)
package() (
  cd /lab
  name="deploycp-$1-linux-$arch"
  tar -czf "$feed/$name.tar.gz" --transform="s|^|$name/|" \
    .env.example deploycp deploycp-ingress scripts/linux docs assets frontend
  cd "$feed"
  sha256sum "$name.tar.gz" > "$name.tar.gz.sha256"
  openssl dgst -sha256 -sign "$2.key" -out "$name.tar.gz.sha256.sig" "$name.tar.gz.sha256"
)
cat > "$feed/curl" <<'SH'
#!/bin/bash
set -eu
for arg in "$@"; do
  case $arg in https://github.com/*) src="$feed/${arg##*/}"; echo "$arg" >>"$feed/requests" ;; esac
done
if [[ -z ${src:-} ]]; then exec /usr/bin/curl "$@"; fi
while [[ $1 != -o ]]; do shift; done
cp "$src" "$2"
SH
chmod 755 "$feed/curl"
policy 1 first example/old v1.2.0
package v1.2.0 first
first="$feed/deploycp-v1.2.0-linux-$arch.tar.gz.sha256.sig"
mv "$first" "$feed/original"
printf invalid > "$first"
if DEPLOYCP_VERSION=v1.2.0 bash scripts/linux/install-remote.sh > "$feed/rejected" 2>&1; then exit 1; fi
[[ ! -e /etc/deploycp && ! -e /opt/deploycp ]]
mv "$feed/original" "$first"
export DEPLOYCP_TEST_REMOTE_INSTALL=1
source tests/install-linux.sh minimal
cd /
pin=/etc/deploycp/release-public.pem
active=/var/lib/deploycp/deploycp-channel.json
controller=$CORE_DIR/bin/deploycp
cmp "$feed/first.pem" "$pin"
cmp "$feed/policy-1" "$active"
update_panel() {
  bash "$CORE_DIR/scripts/linux/self-update.sh" "$feed/status" "$feed/log" "$(sed -n 's/^APP_VERSION=//p' "$ENV_FILE")" "$1"
}
refuse() {
  if update_panel "$1"; then echo "Expected refusal for $1"; exit 1; fi
  grep -qx 'STATE=failed' "$feed/status"
}
apply_update() {
  update_panel "$1" || { tail -16 "$feed/log"; exit 1; }
  grep -qx 'STATE=success' "$feed/status"
  grep -qx "APP_VERSION=$1" "$ENV_FILE"
  page /profile
}
package v1.2.1 first
mv "$pin" "$feed/pinned"
refuse v1.2.1
[[ ! -e $pin ]]
ln -s "$feed/first.pem" "$pin"
refuse v1.2.1
unlink "$pin"
cp "$feed/second.pem" "$pin"
refuse v1.2.1
cmp "$feed/second.pem" "$pin"
mv "$feed/pinned" "$pin"
mv "$active" "$feed/missing"
refuse v1.2.1
if "$controller" release-channel enroll /lab/scripts/linux; then exit 1; fi
mv "$feed/missing" "$active"
exec 6</etc/deploycp/.release-channel.lock
flock -n 6
refuse v1.2.1 6>&-
exec 6>&-
echo 'PASS missing policy and concurrent rotation refusal'
inode=$(stat -c %i "$pin")
apply_update v1.2.1
[[ $(stat -c %i "$pin") == "$inode" ]]
refuse v1.2.0
refuse v1.2.1
echo 'PASS signed bootstrap, normal update, invalid pins, downgrade and replay refusal'

policy 2 second example/old v1.2.3
sed 's|example/old|attacker/x|' "$feed/policy-2" > "$feed/deploycp-channel.json"
refuse v1.2.3
cmp "$feed/first.pem" "$pin"
cmp "$active" "$feed/policy-1"
cp "$feed/policy-2" "$feed/deploycp-channel.json"
package v1.2.3 first
refuse v1.2.3
cmp "$feed/second.pem" "$pin"
cmp "$active" "$feed/policy-2"
refuse v1.2.2
cp "$feed/policy-1" "$feed/deploycp-channel.json"
refuse v1.2.3
cp "$feed/policy-2" "$feed/deploycp-channel.json"
package v1.2.3 second
touch /tmp/fail
refuse v1.2.3
[[ ! -e /tmp/fail ]]
grep -qx APP_VERSION=v1.2.1 "$ENV_FILE"
cmp "$feed/second.pem" "$pin"
apply_update v1.2.3
echo 'PASS offline recovery rotation, tampering, retired key, policy replay, floor and rollback'

: > "$feed/requests"
policy 3 second example/new v1.2.4
cp "$feed/policy-2" /lab/scripts/linux/deploycp-channel.json
package v1.2.4 second
refuse v1.2.4
grep -q 'Package trust files differ' "$feed/log"
cp "$feed/policy-3" /lab/scripts/linux/deploycp-channel.json
package v1.2.4 second
apply_update v1.2.4
grep -qx 'https://github.com/example/old/releases/latest/download/deploycp-channel.json' "$feed/requests"
grep -q '^https://github.com/example/new/releases/download/v1.2.4/' "$feed/requests"
grep -qx 'DEPLOYCP_REPO=example/new' "$ENV_FILE"
echo 'PASS automatic repository migration via original GitHub release'

# The old repository is gone and the release key is lost. A separately
# delivered document can recover both without the previous private key.
unlink "$feed/second.key"
policy 5 third other/project v1.2.5
package v1.2.5 third
mv "$feed/deploycp-channel.json" "$feed/offline"
refuse v1.2.5
cmp "$feed/policy-3" "$active"
"$controller" release-channel import "$feed/offline"
cmp "$feed/third.pem" "$pin"
if "$controller" release-channel import "$feed/policy-3"; then exit 1; fi
# Simulate power loss between the durable policy and PEM writes.
cp "$feed/second.pem" "$pin"
"$controller" release-channel import "$feed/offline"
cmp "$feed/third.pem" "$pin"
cp "$feed/offline" "$feed/deploycp-channel.json"
: > "$feed/requests"
DEPLOYCP_REPO=untrusted/override apply_update v1.2.5
if grep -v '^https://github.com/other/project/' "$feed/requests"; then exit 1; fi
cmp "$feed/recovery.pem" /var/lib/deploycp/recovery-public.pem
[[ $(sql 'pragma integrity_check') == ok ]]
echo 'PASS simultaneous lost key and repository, skipped generations, offline import, interrupted pin repair and session continuity'

# Simulate systemd socket activation for one real root host-action worker.
policy 6 first final/project v1.2.6
install -m644 "$feed/policy-6" /tmp/dashboard-channel.json
install -m755 /lab/check-channel /tmp/check-channel
python3 - <<'PY'
import os, socket, subprocess
path = '/run/deploycp/host.sock'
with socket.socket(socket.AF_UNIX) as listener:
    listener.bind(path)
    os.chmod(path, 0o660)
    import grp
    os.chown(path, 0, grp.getgrnam("deploycp-panel").gr_gid)
    listener.listen()
    listener.settimeout(10)
    client = subprocess.Popen(['runuser', '-u', 'deploycp-panel', '--', 'env',
                               'DEPLOYCP_DISPOSABLE_TEST=1', '/tmp/check-channel',
                               '-test.run=^TestInstalledChannelRefresh$'])
    try:
        conn, _ = listener.accept()
        with conn:
            subprocess.run(['/opt/deploycp/bin/deploycp', 'host-action'],
                           stdin=conn, check=True, timeout=10)
        assert client.wait(timeout=10) == 0
    finally:
        os.unlink(path)
        if client.poll() is None:
            client.terminate()
            client.wait()
PY
cmp "$active" "$feed/policy-6"
cmp "$pin" "$feed/first.pem"
echo 'PASS dashboard policy discovery, root worker activation and approved GitHub destination'
