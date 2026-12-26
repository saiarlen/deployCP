#!/usr/bin/env bash
# Build the optional CA fixture without sending the checkout to Docker.
set -euo pipefail
: "${LAB:?prepare the VM bundle first}"
[[ $LAB == /* && -d $LAB/bundle && ! -e $LAB/bundle/pebble ]]
id=$(docker run -d --rm golang:1.26-bookworm sleep infinity)
trap 'docker rm -f "$id" >/dev/null' EXIT
docker exec "$id" env CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go install github.com/letsencrypt/pebble/v2/cmd/pebble@v2.8.0
docker cp "$id:/go/bin/pebble" "$LAB/bundle/pebble"
