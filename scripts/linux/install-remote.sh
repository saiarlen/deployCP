#!/usr/bin/env bash
set -euo pipefail

REPO="saiarlen/deployCP"
RECOVERY_SHA256="8fa12da3921ebaaced852637cfe80fe3ca24b554c58b9dfb89b1588611a99771"
VERSION="${DEPLOYCP_VERSION:-}"
ACTION="install"

# First-install trust anchor. Never obtain this key from the archive download.
embedded_public_key() {
  cat <<'PUBLIC_KEY'
-----BEGIN PUBLIC KEY-----
MIIBojANBgkqhkiG9w0BAQEFAAOCAY8AMIIBigKCAYEAvpigCpgaPKvOhldn/DZd
C8hZkU5VdH6SETwr0os9qX4Z3p/oLuLHWXoxqJY6uuAqSHuR0EKshhow6xUadnzj
dbYYExaX5cY8Me5KwmW6hKw2KeGenFEkR1GL8x7pEVAj+A/XD0iaK3V0bSxtdDp9
xWulrPYeN6izBPjkJVpQ2RRpXOI8tPEJlwUnukuVphPwFOJjzW7SCIobS239ueer
244lPQIsuIvkJDFQX9odk7VUWCtUy01jwBJT1jTfb16UPln29rDIdqHDasWfi5KL
MKUcj677IsZseaFUEmYQymdtCUBcikKxTwGp0vlwwUv3p8XWLnIE3cXY3qfqt4aW
1kYbeU7EPXEtnmrKRkplHWE31VjewBS4Ht3P4rgLx4NyFJpaygipgO4uwqfq7gV3
ockVKSVivS6iONViaTnhxe5kUug4J2i0ScQ9RrV/sxXrsk2LCah8c9ZzXwbEMxWl
Tsp579HltjVbnPGOjZI8KolchAMr4R36JoWEQOPqYejLAgMBAAE=
-----END PUBLIC KEY-----
PUBLIC_KEY
}

case "${1:-}" in
  --print-public-key) embedded_public_key; exit 0 ;;
  --resume) [[ $# == 1 ]] || exit 2; ACTION=resume ;;
  --update) ACTION=update ;;
  --profile)
    [[ $# == 2 ]] || { echo "Specify a profile" >&2; exit 2; }
    export DEPLOYCP_PROFILE="$2" ;;
  "") ;;
  *) echo "Use --resume, --update, --profile NAME or --print-public-key" >&2; exit 2 ;;
esac

if [[ "$(id -u)" -ne 0 ]]; then
  echo "run as root" >&2
  exit 1
fi

need_cmd() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "missing required command: $1" >&2
    exit 1
  fi
}

need_cmd curl
need_cmd tar
need_cmd uname
need_cmd mktemp
need_cmd openssl
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT
pin=/etc/deploycp/release-public.pem
public_key="${DEPLOYCP_RELEASE_PUBLIC_KEY:-$pin}"
if [[ -L /etc/deploycp || -e /etc/deploycp && ( ! -d /etc/deploycp || $(stat -c %u /etc/deploycp) != 0 || -n $(find /etc/deploycp -maxdepth 0 -perm /022 -print -quit) ) ]]; then
  echo "Unsafe DeployCP configuration directory" >&2
  exit 1
fi
if [[ $ACTION == resume ]]; then
  pending=/etc/deploycp/install.pending
  [[ -f $pending && ! -L $pending && $(stat -c %u:%a:%h "$pending") == 0:600:1 ]] ||
    { echo "No safe pending installation to resume" >&2; exit 1; }
  read -r original _ <"$pending"
  [[ $original =~ ^v[0-9]+[.][0-9]+[.][0-9]+$ && ${VERSION:-$original} == "$original" && $public_key == "$pin" ]] ||
    { echo "Resume requires the original release and signing key" >&2; exit 1; }
  VERSION=$original
fi
# A managed update must use the existing recovery root. Check the latest
# signed channel before choosing a download location or trusting a signer.
if [[ $ACTION == update ]]; then
  [[ ! -e /etc/deploycp/install.pending && ! -L /etc/deploycp/install.pending ]] ||
    { echo "Finish installation with --resume before updating" >&2; exit 1; }
  controller=/opt/deploycp/bin/deploycp
  [[ -f /etc/deploycp/config.env && -x $controller ]] || { echo "Installed v1.2 controller required" >&2; exit 1; }
  [[ $public_key == "$pin" ]] || { echo "Updates require the managed release key" >&2; exit 1; }
  channel_url=$("$controller" release-channel url)
  curl -q -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 10 --max-time 30 --max-filesize 8192 \
    "$channel_url" -o "$TMP_DIR/channel.json"
  REPO=$("$controller" release-channel accept "$TMP_DIR/channel.json")
  # Serialize verification through installation with signed channel imports.
  exec 7</etc/deploycp/.release-channel.lock
  flock -n 7 || { echo "Release channel busy" >&2; exit 1; }
fi
# Existing installations and explicit key paths must fail closed, including
# broken symlinks. Only a fresh install can bootstrap from this trusted script.
if [[ $ACTION == install && -z ${DEPLOYCP_RELEASE_PUBLIC_KEY:-} && ! -e $pin && ! -L $pin && ! -e /etc/deploycp/config.env ]]; then
  public_key="$TMP_DIR/release-public.pem"
  (umask 077; embedded_public_key > "$public_key")
fi
if [[ $public_key != /* || -L $public_key || ! -f $public_key || ! -r $public_key || $(stat -c %u "$public_key") != 0 || -n $(find "$public_key" -maxdepth 0 -perm /022 -print -quit) ]]; then
  echo "A trusted root-owned signing public key is required before downloading a release." >&2
  exit 1
fi
(umask 077; openssl pkey -pubin -in "$public_key" -pubout -out "$TMP_DIR/verified-public.pem")
public_key="$TMP_DIR/verified-public.pem"

checksum_tool() {
  if command -v sha256sum >/dev/null 2>&1; then
    echo "sha256sum"
    return
  fi
  if command -v shasum >/dev/null 2>&1; then
    echo "shasum -a 256"
    return
  fi
  if command -v openssl >/dev/null 2>&1; then
    echo "openssl dgst -sha256"
    return
  fi
  echo ""
}

detect_arch() {
  case "$(uname -m)" in
    x86_64|amd64) echo "linux-amd64" ;;
    aarch64|arm64) echo "linux-arm64" ;;
    armv7l|armv7|armhf) echo "linux-armv7" ;;
    *)
      echo "unsupported architecture: $(uname -m)" >&2
      exit 1
      ;;
  esac
}

resolve_version() {
  if [[ -n "$VERSION" ]]; then
    echo "$VERSION"
    return
  fi

  local latest
  latest="$(curl -q -fsSL --proto '=https' --proto-redir '=https' "https://api.github.com/repos/${REPO}/releases/latest" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n1)"
  if [[ -z "$latest" ]]; then
    echo "unable to resolve latest release tag from GitHub for ${REPO}" >&2
    exit 1
  fi
  echo "$latest"
}

[[ "$REPO" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]] || { echo "Invalid repository" >&2; exit 2; }
ARCH_SUFFIX="$(detect_arch)"
VERSION="$(resolve_version)"
[[ "$VERSION" =~ ^[a-zA-Z0-9][a-zA-Z0-9._+-]*$ ]] || { echo "Invalid release version" >&2; exit 2; }
if [[ $ACTION == update ]]; then
  installed=$(sed -n 's/^APP_VERSION=//p' /etc/deploycp/config.env)
  approved=$("$controller" release-channel target "$installed" "$VERSION")
  [[ $approved == "$REPO" ]] || { echo "Channel changed during update, retry" >&2; exit 1; }
fi
export DEPLOYCP_VERSION="$VERSION"
export DEPLOYCP_REPO="$REPO"
ASSET="deploycp-${VERSION}-${ARCH_SUFFIX}.tar.gz"
DOWNLOAD_URL="https://github.com/${REPO}/releases/download/${VERSION}/${ASSET}"
CHECKSUM_URL="${DOWNLOAD_URL}.sha256"

echo "Downloading ${ASSET} from ${DOWNLOAD_URL}"
curl -q -fL --proto '=https' --proto-redir '=https' "$DOWNLOAD_URL" -o "${TMP_DIR}/${ASSET}"
echo "Downloading checksum from ${CHECKSUM_URL}"
curl -q -fL --proto '=https' --proto-redir '=https' "$CHECKSUM_URL" -o "${TMP_DIR}/${ASSET}.sha256"

CHECKSUM_CMD="$(checksum_tool)"
if [[ -z "$CHECKSUM_CMD" ]]; then
  echo "missing checksum tool: need sha256sum, shasum, or openssl" >&2
  exit 1
fi

echo "Verifying ${ASSET}"
(
  cd "$TMP_DIR"
  expected_hash="$(awk 'NF {print $1; exit}' "${ASSET}.sha256")"
  if [[ ! "$expected_hash" =~ ^[a-fA-F0-9]{64}$ ]]; then
    echo "invalid checksum file for ${ASSET}" >&2
    exit 1
  fi
  printf '%s  %s\n' "$expected_hash" "$ASSET" > "${ASSET}.sha256.normalized"
  # Pin the key independently of GitHub. The signed checksum binds the
  # artifact name (including architecture and release) as well as its bytes.
  curl -q -fsSL --proto '=https' --proto-redir '=https' "$CHECKSUM_URL.sig" -o "$ASSET.sha256.sig"
  openssl dgst -sha256 -verify "$public_key" -signature "$ASSET.sha256.sig" "$ASSET.sha256.normalized"
  case "$CHECKSUM_CMD" in
    "sha256sum")
      sha256sum -c "${ASSET}.sha256.normalized"
      ;;
    "shasum -a 256")
      shasum -a 256 -c "${ASSET}.sha256.normalized"
      ;;
    "openssl dgst -sha256")
      expected="$expected_hash"
      actual="$(openssl dgst -sha256 "${ASSET}" | awk '{print $NF}')"
      if [[ "$expected" != "$actual" ]]; then
        echo "checksum verification failed for ${ASSET}" >&2
        exit 1
      fi
      ;;
  esac
)

tar -xzf "${TMP_DIR}/${ASSET}" -C "$TMP_DIR"

PKG_DIR="${TMP_DIR}/deploycp-${VERSION}-${ARCH_SUFFIX}"
if [[ ! -d "$PKG_DIR" ]]; then
  echo "unexpected package layout: ${PKG_DIR} not found" >&2
  exit 1
fi

cd "$PKG_DIR"
case "$ACTION" in
  install|resume)
    actual_root=$(openssl dgst -sha256 -r ./scripts/linux/recovery-public.pem | awk '{print $1}')
    [[ $actual_root == "$RECOVERY_SHA256" ]] || { echo "Recovery root mismatch" >&2; exit 1; }
    args=()
    if [[ $ACTION == resume ]]; then args+=(--resume); fi
    DEPLOYCP_RELEASE_PUBLIC_KEY="$public_key" bash ./scripts/linux/install.sh "${args[@]}"
    ;;
  update)
    cmp -s ./scripts/linux/recovery-public.pem /var/lib/deploycp/recovery-public.pem &&
      cmp -s ./scripts/linux/deploycp-channel.json /var/lib/deploycp/deploycp-channel.json ||
      { echo "Package trust files differ from approved channel" >&2; exit 1; }
    bash ./scripts/linux/update.sh 7>&-
    ;;
  *)
    echo "unsupported action: ${ACTION}" >&2
    exit 1
    ;;
esac
