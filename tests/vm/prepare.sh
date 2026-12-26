#!/usr/bin/env bash
# Run from the checkout root with LAB pointing to a private, empty directory.
set -euo pipefail
: "${LAB:?set LAB to a new private absolute directory}"
[[ $LAB == /* && -d $LAB && ! -L $LAB && ! -e $LAB/base.img ]]
umask 077
case ${1:-debian} in
  debian) recipe=tests/vm/Dockerfile ;;
  ubuntu) recipe=tests/vm/Dockerfile.ubuntu ;;
  *) exit 2 ;;
esac
docker build -q - <"$recipe" >"$LAB/image-id"
id=$(docker run --network none --rm -d "$(cat "$LAB/image-id")" sleep infinity)
trap 'docker rm -f "$id" >/dev/null' EXIT
docker cp tests/vm/init "$id:/tmp/init"
docker exec -i "$id" bash <tests/vm/disk.sh
docker cp "$id:/kernel" "$LAB/vmlinuz"
docker cp "$id:/ramdisk" "$LAB/initrd"
docker cp "$id:/guest.img.gz" "$LAB/base.gz"
gzip -dc "$LAB/base.gz" >"$LAB/base.img"
if [[ $recipe == *.ubuntu ]]; then
  mv "$LAB/vmlinuz" "$LAB/kernel.efi"
  python3 tests/vm/ubuntu-kernel.py "$LAB/kernel.efi" "$LAB/vmlinuz"
fi
file "$LAB/vmlinuz" "$LAB/base.img"
