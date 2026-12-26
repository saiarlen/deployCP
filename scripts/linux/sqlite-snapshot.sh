# Sourced by backup.sh and update.sh. Never open a missing live database.
panel_database() {
  local db
  db="$(read_env_value "$ENV_FILE" SQLITE_PATH)"
  db="${db%$'\r'}"
  case "$db" in
    \"*\") db="${db:1:${#db}-2}" ;;
    \'*\') db="${db:1:${#db}-2}" ;;
  esac
  [[ "$db" == "$DATA_DIR/db/deploycp.sqlite" && ! -L $db ]] || {
    echo "Invalid v1.2 panel database path" >&2; return 1
  }
  if [[ ! -s "$db" || ! -f "$db" ]]; then
    echo "Panel database missing or empty: $db" >&2
    return 1
  fi
  realpath -e -- "$db"
}

# Only the installer reserves these names. Never create a missing lock
# while backing up, recovering an update or removing the control plane.
panel_state_file() {
  [[ -f $1 && ! -L $1 && $(stat -c %u:%G:%a:%h -- "$1") == 0:deploycp-panel:660:1 ]]
}

lock_operations() {
  local lock="$1.operations.lock"
  [[ $1 == "$DATA_DIR/db/deploycp.sqlite" && ! -L $DATA_DIR/db &&
     $(stat -c %u:%G:%a -- "$DATA_DIR/db") == 0:deploycp-panel:1770 ]] &&
    panel_state_file "$lock" || { echo "Invalid panel operation lock or database directory" >&2; return 1; }
  exec 9<"$lock"
  flock -w 10 9 || { echo "Another DeployCP operation is running, retry later" >&2; return 1; }
}

snapshot_sqlite() (
  local db="$1" destination="$2" attempt stage checked sqlite_bin result
  umask 077
  [[ $db == "$DATA_DIR/db/deploycp.sqlite" && ! -e $destination && ! -L $destination ]] &&
    panel_state_file "$db" || { echo "Unexpected database or snapshot destination" >&2; exit 1; }
  [[ $(id -u deploycp-panel) -gt 0 && $(id -gn deploycp-panel) == deploycp-panel &&
     $(id -g deploycp-panel) -gt 0 ]] || { echo "Invalid controller identity" >&2; exit 1; }
  sqlite_bin="$(type -P sqlite3)"
  [[ $sqlite_bin == /* && -x $sqlite_bin ]] || exit 1
  # Do not hand the controller the backup directory, update journal,
  # inherited release locks, environment or a root SQLite initialization file.
  local -a sqlite=(/usr/bin/setpriv --reuid=deploycp-panel --regid=deploycp-panel
    --clear-groups --no-new-privs --bounding-set=-all --inh-caps=-all --ambient-caps=-all
    -- /usr/bin/env -i PATH=/usr/bin:/bin HOME=/nonexistent LANG=C
    "$sqlite_bin" -batch -bail -init /dev/null -readonly)
  exec 8>&- 9>&-
  cd /
  stage="$(mktemp -d "$DATA_DIR/.sqlite-snapshot.XXXXXXXX")" || exit 1
  trap 'rm -rf -- "$stage"' EXIT
  chgrp deploycp-panel "$stage"
  for attempt in 1 2 3; do
    # As in the live database directory, SQLite can create journals but
    # cannot replace the root-owned output name.
    install -m0660 -g deploycp-panel /dev/null "$stage/live"
    chmod 1770 "$stage"
    if "${sqlite[@]}" -cmd '.timeout 10000' "$db" ".backup $stage/live"; then
      chmod 0700 "$stage"
      if panel_state_file "$stage/live" && [[ -s $stage/live ]]; then
        # Verify a distinct, read-only inode. A writer retaining an open
        # descriptor to the first file must not be able to alter this copy.
        checked="$(mktemp "$stage/checked.XXXXXXXX")"
        cp --reflink=auto -- "$stage/live" "$checked"
        chgrp deploycp-panel "$checked"
        chmod 0440 "$checked"
        chmod 0710 "$stage"
        if result="$("${sqlite[@]}" "file:$checked?immutable=1" 'PRAGMA quick_check;')" && [[ $result == ok ]]; then
          chmod 0700 "$stage"
          chmod 0660 "$checked"
          mv -T -- "$checked" "$destination" || exit 1
          exit 0
        fi
        chmod 0700 "$stage"
        rm -f -- "$checked"
      fi
    fi
    chmod 0700 "$stage"
    rm -f -- "$stage/live" "$stage/live-wal" "$stage/live-shm" "$stage/live-journal"
    if [[ $attempt -lt 3 ]]; then sleep 1; fi
  done
  echo "Failed to create and validate SQLite snapshot" >&2
  exit 1
)
