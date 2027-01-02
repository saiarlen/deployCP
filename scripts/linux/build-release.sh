#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
DIST_DIR="${ROOT_DIR}/dist"
VERSION="${VERSION:-$(git -C "$ROOT_DIR" rev-parse --short HEAD 2>/dev/null || echo dev)}"

check_source() (
  cd "$ROOT_DIR"
  go run ./cmd/release-channel
  go test ./...
  go vet ./...
  for file in scripts/linux/*.sh tests/*.sh; do bash -n "$file"; done
  bash tests/profiles.sh
  bash tests/docker-setup.sh
  python3 tests/backup-inventory.py
)

if [[ ${1:-} == check && $# == 1 ]]; then
  check_source
  exit 0
fi
[[ "$VERSION" =~ ^[a-zA-Z0-9][a-zA-Z0-9._+-]*$ ]] || { echo "Invalid release version" >&2; exit 2; }
target=${1-all}
case "$target" in all|amd64|arm64|armv7) ;; *) echo "Unknown release target" >&2; exit 2 ;; esac
if (( $# > 1 )); then
  # Only the release matrix runs source checks in a separate required job.
  if [[ $# != 2 || $2 != --ci-package || $target == all || -n ${DEPLOYCP_SIGNING_KEY_FILE:-} ]]; then
    echo "CI packaging requires one unsigned target" >&2
    exit 2
  fi
  export DEPLOYCP_TEST_RELEASE=1
fi
[[ ! -L "$DIST_DIR" ]] || { echo "Refusing a symlinked dist directory" >&2; exit 1; }
mkdir -p "$DIST_DIR"
stage=$(mktemp -d "$DIST_DIR/.build.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT

bash "$ROOT_DIR/tools/frontend/build.sh"
if [[ ${2:-} != --ci-package ]]; then
  check_source
fi

target_cc() {
  local goos="$1"
  local goarch="$2"
  local goarm="${3:-}"

  case "$goarch" in
    amd64)
      if [[ $(uname -s)-$(uname -m) == Linux-x86_64 ]]; then echo gcc; else echo x86_64-linux-gnu-gcc; fi ;;
    arm64) if [[ $(uname -s)-$(uname -m) == Linux-aarch64 ]]; then echo gcc; else echo aarch64-linux-gnu-gcc; fi ;;
    arm)
      if [[ "$goarm" == "7" ]]; then
        echo "arm-linux-gnueabihf-gcc"
      else
        echo "arm-linux-gnueabi-gcc"
      fi
      ;;
    *)
      echo "gcc"
      ;;
  esac
}

build_target() {
  local goos="$1"
  local goarch="$2"
  local goarm="${3:-}"
  local suffix="${goos}-${goarch}"
  local cc="${CC:-$(target_cc "$goos" "$goarch" "$goarm")}"
  if [[ -n "$goarm" ]]; then
    suffix="${suffix}v${goarm}"
  fi
  local name="deploycp-${VERSION}-${suffix}"
  local out_dir="$stage/$name" archive="$name.tar.gz" sum="$name.tar.gz.sha256"
  local file
  for file in "$archive" "$sum" "$sum.sig"; do
    if [[ -L $DIST_DIR/$file || -d $DIST_DIR/$file ]]; then
      echo "Unexpected release output path $file" >&2
      exit 1
    fi
  done
  if [[ -f $DIST_DIR/$sum.sig ]]; then
    echo "A signed release already exists. Choose a new version or move the old artifacts first." >&2
    exit 1
  fi
  mkdir "$out_dir"
  if ! command -v "$cc" >/dev/null 2>&1; then
    echo "missing C compiler for ${goos}/${goarch}${goarm:+ v${goarm}}: ${cc}" >&2
    echo "install the required cross toolchain or set CC explicitly" >&2
    exit 1
  fi
  (
    cd "$ROOT_DIR"
    export CGO_ENABLED=1
    export GOOS="$goos"
    export GOARCH="$goarch"
    export CC="$cc"
    if [[ -n "$goarm" ]]; then export GOARM="$goarm"; fi
    go build -trimpath -ldflags="-s -w -X deploycp/internal/version.Release=$VERSION" -o "${out_dir}/deploycp" .
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X deploycp/internal/version.Release=$VERSION" -o "${out_dir}/deploycp-ingress" ./cmd/ingress
  )
  cp "${ROOT_DIR}/.env.example" "$out_dir/"
  mkdir -p "${out_dir}/scripts/linux" "${out_dir}/assets" "${out_dir}/docs" "${out_dir}/frontend"
  for script in backup docker-hosting harden-host install install-state install-remote layout prepare-journals profiles reconcile recovery-repository check-backup runtime-manager self-update separated-panel ssh-protection sqlite-snapshot uninstall update verify-host; do
    cp "$ROOT_DIR/scripts/linux/$script.sh" "$out_dir/scripts/linux/"
  done
  cp "$ROOT_DIR"/scripts/linux/{recovery-public.pem,deploycp-channel.json} "$out_dir/scripts/linux/"
  # Keep the operator guides offline. Source-only reports and tests live at the release tag.
  local repo source_url
  repo=$(sed -n 's/^REPO="\(.*\)"$/\1/p' "$out_dir/scripts/linux/install-remote.sh")
  source_url="https://github.com/$repo/blob/$VERSION"
  sed -E "s@\\]\\((docs/(production-readiness|stabilization|v1\\.2-(systemd-readiness|validation))\\.md|tests/|\\.github/)@]($source_url/\\1@g" \
    "$ROOT_DIR/readme.md" > "$out_dir/readme.md"
  cp "$ROOT_DIR"/{LICENSE,CONTRIBUTING.md,SECURITY.md} "$out_dir/"
  cp "$ROOT_DIR"/docs/{index,install,platforms,runtimes,docker,operations,panel,security,recovery,troubleshooting,community}.html \
    "$ROOT_DIR"/docs/{app.js,search-index.js,styles.css} "$out_dir/docs/"
  mkdir -p "$out_dir/docs/media"
  cp "$ROOT_DIR"/docs/media/{dashboard,docker,overview,platforms,review,runtimes}.png \
    "$ROOT_DIR"/docs/media/{bolt.svg,icons.svg,network.svg,inter.woff2,Inter-LICENSE.txt,Lucide-LICENSE.txt} "$out_dir/docs/media/"
  cp -R "${ROOT_DIR}/assets/." "${out_dir}/assets/"
  for doc in panel-ui panel-security separated-panel upgrade-recovery docker-hosting operator-reference; do
    sed -E "s@\]\((stabilization|production-readiness|v1\.2-(systemd-readiness|validation))\.md@]($source_url/docs/\1.md@g" "$ROOT_DIR/docs/$doc.md" > "$out_dir/docs/$doc.md"
  done
  cp -R "${ROOT_DIR}/frontend/." "${out_dir}/frontend/"
  python3 "$ROOT_DIR/scripts/release-sbom.py" "$out_dir" "$VERSION" "${suffix#linux-}"
  (
    cd "$stage"
    COPYFILE_DISABLE=1 tar -czf "$archive" "$name"
    if [[ ${DEPLOYCP_TEST_RELEASE:-0} == 1 ]]; then
      bash "$ROOT_DIR/tests/release-binaries.sh" "$archive" "${suffix#linux-}"
    fi
    shasum -a 256 "$archive" > "$sum"
    if [[ -n "${DEPLOYCP_SIGNING_KEY_FILE:-}" ]]; then
      openssl dgst -sha256 -sign "$DEPLOYCP_SIGNING_KEY_FILE" -out "$sum.sig" "$sum"
    fi
    mv "$archive" "$sum" "$DIST_DIR/"
    if [[ -f "$sum.sig" ]]; then mv "$sum.sig" "$DIST_DIR/"; fi
  )
}

case "$target" in
  amd64) build_target linux amd64 ;;
  arm64) build_target linux arm64 ;;
  armv7) build_target linux arm 7 ;;
  all)
    build_target linux amd64
    build_target linux arm64
    build_target linux arm 7
    ;;
esac
