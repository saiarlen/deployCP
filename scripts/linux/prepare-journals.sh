#!/usr/bin/env bash
# Run before the controller starts. On hosts using fs.protected_regular=2
# the directory owner must also own the WAL names for both the service and
# administrative CLI to open them with O_CREAT in a sticky directory.
set -euo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/layout.sh"
require_managed_install
dir="$DATA_DIR/db"
db="$dir/deploycp.sqlite"
[[ $EUID == 0 && -d "$dir" && ! -L $dir && $(stat -c %u:%G:%a "$dir") == 0:deploycp-panel:1770 ]]
check_file() {
  [[ -f "$1" && ! -L "$1" && $(stat -c %u:%G:%a:%h "$1") == 0:deploycp-panel:660:1 ]]
}
check_file "$db"
check_file "$db.operations.lock"
for file in "$db-wal" "$db-shm"; do
  if [[ ! -e $file && ! -L $file ]]; then
    # Create exclusively. Never truncate an existing journal on crash recovery.
    (set -C; umask 077; : > "$file")
    chgrp deploycp-panel "$file"
    chmod 0660 "$file"
  fi
  check_file "$file" || { echo "Unexpected SQLite journal ownership or permissions" >&2; exit 1; }
done
