# Supply the same verified upstream releases to each offline Docker lab.
# Only the allowlisted filenames enter the container.
cache_runtimes() (
  set -euo pipefail
  local container=$1 arch=$2 file digest url cpu tmp pycpu
  tmp=$(mktemp -d)
  trap 'rm -rf -- "$tmp"' EXIT
  case $arch in amd64) cpu=x64; pycpu=x86_64 ;; arm64) cpu=arm64; pycpu=aarch64 ;; *) exit 2 ;; esac
  docker exec "$container" mkdir -p /var/cache/deploycp/runtimes
  while read -r digest file; do
    case "$file" in
      node-v*-linux-"$cpu".tar.gz)
        version=${file#node-}
        url="https://nodejs.org/dist/${version%%-*}/$file" ;;
      go*.linux-"$arch".tar.gz) url="https://dl.google.com/go/$file" ;;
      cpython-3.13.18+*-"$pycpu"-unknown-linux-gnu-install_only.tar.gz)
        [[ ${DEPLOYCP_TEST_NAMESPACES:-} == 1 ]] || continue
        version=${file#*+}
        url="https://github.com/astral-sh/python-build-standalone/releases/download/${version%%-*}/${file/+/%2B}" ;;
      *) continue ;;
    esac
    if [[ -n ${DEPLOYCP_RUNTIME_ARCHIVES:-} ]]; then
      cp "$DEPLOYCP_RUNTIME_ARCHIVES/$file" "$tmp/$file"
    else
      curl -fsSL --proto '=https' --proto-redir '=https' --retry 2 "$url" -o "$tmp/$file"
    fi
    docker cp "$tmp/$file" "$container:/var/cache/deploycp/runtimes/$file"
    docker exec "$container" chown root:root "/var/cache/deploycp/runtimes/$file"
    printf '%s  %s\n' "$digest" "$file" | docker exec -i -w /var/cache/deploycp/runtimes "$container" sha256sum -c -
  done <internal/hostops/runtimes.sha256
)
