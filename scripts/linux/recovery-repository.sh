#!/usr/bin/env bash
# Optional encrypted second copy. Configuration lives outside panel backups.
set -euo pipefail
umask 077
config="${DEPLOYCP_RESTIC_CONFIG:-/etc/deploycp/restic}"
[[ "$config" == /* && -d "$config" && ! -L "$config" ]] || { echo 'Missing restic configuration directory' >&2; exit 1; }
command -v restic >/dev/null || { echo 'Install restic to use encrypted backups' >&2; exit 1; }
private_path() {
  local path="$1" mode
  mode="$(stat -c %a -- "$path")"
  [[ ! -L "$path" && "$(stat -c %u -- "$path")" == "$EUID" && $((8#$mode & 077)) == 0 ]] || {
    echo "Expected private owner-only permissions on $path" >&2
    exit 1
  }
}
private_path "$config"
for file in repository password; do
  [[ -s "$config/$file" && -f "$config/$file" ]] || { echo "Missing $file file" >&2; exit 1; }
  private_path "$config/$file"
done
unset RESTIC_REPOSITORY RESTIC_PASSWORD RESTIC_PASSWORD_COMMAND
export RESTIC_REPOSITORY_FILE="$config/repository" RESTIC_PASSWORD_FILE="$config/password"
if [[ -f "$config/credentials" ]]; then
  private_path "$config/credentials"
  export AWS_SHARED_CREDENTIALS_FILE="$config/credentials"
fi

case "${1:-}" in
  save)
    [[ $# == 2 && -f "$2" && ! -L "$2" ]] || exit 2
    private_path "$2"
    # Require an existing repository. Never initialize an unexpected target.
    restic backup --stdin --stdin-filename deploycp.tar.gz --tag deploycp-server < "$2" >&2
    ;;
  list) restic snapshots --tag deploycp-server ;;
  verify) restic check --read-data ;;
  recover)
    [[ $# == 3 && "$2" =~ ^[a-f0-9]{8,64}$ && "$3" == /* ]] || exit 2
    # Destination must be new. Never restore into the live tree.
    mkdir -m 0700 -- "$3"
    file="$3/deploycp.tar.gz"
    restic dump "$2" /deploycp.tar.gz > "$file.partial"
    tar -tzf "$file.partial" >/dev/null
    mv -- "$file.partial" "$file"
    echo "$file"
    ;;
  *) echo 'Usage: recovery-repository.sh list | verify | recover SNAPSHOT_ID NEW_ABSOLUTE_DIRECTORY' >&2; exit 2 ;;
esac
