#!/usr/bin/env bash
# Offline inspection only. No live panel, target filesystem or database required.
set -euo pipefail
[[ $# == 1 && -f $1 && ! -L $1 ]] || { echo "Usage: check-backup.sh SERVER_ARCHIVE" >&2; exit 2; }
umask 077
exec 3< "$1"
runner=()
if (( EUID == 0 )); then
  runner=(setpriv --reuid=nobody --regid="$(id -g nobody)" --clear-groups --no-new-privs --bounding-set=-all)
fi
"${runner[@]}" env -i PATH=/usr/bin:/bin python3 -I - <<'PYTHON'
import gzip
import os
import pathlib
import re
import shutil
import sqlite3
import tarfile
import tempfile

db = "var/lib/deploycp/db/deploycp.sqlite"
env = "etc/deploycp/config.env"
manifest = "deploycp-recovery.info"
accounts = "deploycp-identities"
required = {db, env, manifest, accounts}

def require(ok, message):
    if not ok:
        raise SystemExit(message)

def inspect(root):
    path = root / "snapshot.sqlite"
    found = set()
    dumps = set()
    with os.fdopen(3, "rb") as raw, gzip.GzipFile(fileobj=raw) as stream:
        with tarfile.open(fileobj=stream, mode="r|") as archive:
            for member in archive:
                name = member.name
                # Never extract an archive-supplied pathname, link or device.
                if name in required:
                    require(name not in found and member.isfile(), "Duplicate or invalid recovery metadata")
                    found.add(name)
                    if name == db:
                        require(0 < member.size < shutil.disk_usage(root).free, "Insufficient space or empty database")
                        with path.open("xb") as out:
                            shutil.copyfileobj(archive.extractfile(member), out)
                    elif name == manifest:
                        require(member.size <= 4096, "Invalid recovery manifest")
                        meta = dict(line.split("=", 1) for line in archive.extractfile(member).read().decode().splitlines())
                    elif name == env:
                        require(member.size > 0, "Empty configuration")
                elif name.startswith("deploycp-databases/"):
                    require(re.fullmatch(r"deploycp-databases/[1-9][0-9]*[.](sql|redis[.]json)",name)
                            and name not in dumps and member.isfile() and member.size > 0, "Invalid database export")
                    dumps.add(name)
        while stream.read(1024 * 1024):
            pass
    require(required == found and meta.get("format") == "1", "Incomplete or unsupported archive")
    enabled = meta.get("local_sql_and_redis")
    require(enabled in ("true", "false"), "Missing export scope")
    expected = set()
    with sqlite3.connect(path.as_uri()+"?mode=ro&immutable=1", uri=True) as conn:
        conn.execute("PRAGMA trusted_schema=OFF")
        conn.execute("PRAGMA query_only=ON")
        require(conn.execute("PRAGMA integrity_check").fetchone() == ("ok",), "SQLite integrity check failed")
        if enabled == "true":
            for table, suffix in (("database_connections", "sql"), ("redis_connections", "redis.json")):
                for (key,) in conn.execute("SELECT id FROM " + table):
                    expected.add(f"deploycp-databases/{key}.{suffix}")
    require(dumps == expected, "Database export inventory mismatch")
    print(f"SQLite integrity OK. Verified {len(dumps)} database export entries. Export scope enabled = {enabled}.")

try:
    with tempfile.TemporaryDirectory() as tmp:
        inspect(pathlib.Path(tmp))
except (OSError, EOFError, ValueError, sqlite3.Error, tarfile.TarError):
    raise SystemExit("Unable to validate recovery archive")
PYTHON
