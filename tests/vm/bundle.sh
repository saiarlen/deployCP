#!/usr/bin/env bash
# Build only the guest test clients. Install the actual package supplied by the operator.
set -euo pipefail
: "${LAB:?set LAB to the private VM workspace}"
archive=${1:?pass the trusted ARM64 DeployCP v1.2.0 release archive}
[[ $LAB == /* && -d $LAB && ! -L $LAB && ! -e $LAB/bundle && -f $archive ]]
[[ $(uname -sm) == "Darwin arm64" ]]
umask 077
mkdir -p "$LAB/bundle/now"
shasum -a 256 "$archive" >"$LAB/package.sha256"
tar -C "$LAB/bundle/now" --strip-components 1 -xzf "$archive"
for file in deploycp deploycp-ingress scripts/linux/install.sh; do
  [[ -f $LAB/bundle/now/$file ]]
done
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o "$LAB/bundle/channel" ./cmd/release-channel
for fixture in db-fixture http-fixture; do
  CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o "$LAB/bundle/$fixture" "tests/testdata/$fixture.go"
done
swiftc -module-cache-path "$LAB/swift-cache" tests/vm/boot.swift -o "$LAB/boot"
codesign -s - --entitlements tests/vm/lab.plist "$LAB/boot"
cat "$LAB/package.sha256"
