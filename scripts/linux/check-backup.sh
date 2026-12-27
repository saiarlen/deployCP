#!/usr/bin/env bash
# Offline inspection only. No live panel, target filesystem or database required.
set -euo pipefail
[[ $# == 1 && -f $1 && ! -L $1 ]] || { echo "Usage: check-backup.sh SERVER_ARCHIVE" >&2; exit 2; }
umask 077
exec 3< "$1"
runner=(env -i PATH=/usr/bin:/bin)
if (( EUID == 0 )); then
  runner=(setpriv --reuid=nobody --regid="$(id -g nobody)" --clear-groups --no-new-privs --bounding-set=-all "${runner[@]}")
fi
"${runner[@]}" python3 -I - <<'PYTHON'
import gzip
import json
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
    projects = {}
    exports = {}
    parts = set()
    volumes = {}
    registry = re.compile(r"var/lib/deploycp/registry/(dcp-[1-9][0-9]*)[.]json")
    docker = re.compile(r"var/lib/deploycp-docker/projects/(dcp-[1-9][0-9]*)/(key|recovery[.]json|backups/[0-9]{10,20}/(?:version|release[.]enc|stopped[.]json|images[.]tar|manifest[.]mac|source|volume-[a-z0-9][a-z0-9_-]{0,47}[.]tar))")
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
                elif registry.fullmatch(name):
                    project = registry.fullmatch(name)[1]
                    require(project not in projects and member.isfile() and member.size <= 1 << 20, "Invalid site registry entry")
                    record = json.load(archive.extractfile(member))
                    require(isinstance(record, dict), "Invalid site registry record")
                    projects[project] = record.get("ContainerProxy") is True
                elif docker.fullmatch(name):
                    project, part = docker.fullmatch(name).groups()
                    require((project, part) not in parts, "Duplicate Docker recovery entry")
                    if part.endswith("/source"):
                        require(member.isdir(), "Invalid Docker source directory")
                    else:
                        require(member.isfile() and member.size > 0, "Invalid Docker recovery file")
                    if part == "recovery.json":
                        require(member.size <= 4096, "Invalid Docker recovery metadata")
                        state = json.load(archive.extractfile(member))
                        require(isinstance(state, dict) and isinstance(state.get("Exported"), str)
                                and re.fullmatch(r"[0-9]{10,20}", state["Exported"]), "Invalid Docker export ID")
                        names = state.get("ExportVolumes")
                        require(isinstance(names, list) and len(names) <= 32
                                and all(isinstance(v, str) and re.fullmatch(r"[a-z0-9][a-z0-9_-]{0,47}", v) for v in names)
                                and len(set(names)) == len(names), "Invalid Docker volume inventory")
                        volumes[project] = names
                        exports[project] = state["Exported"]
                    parts.add((project, part))
                elif name.startswith("deploycp-databases/"):
                    require(re.fullmatch(r"deploycp-databases/[1-9][0-9]*[.](sql|redis[.]json)",name)
                            and name not in dumps and member.isfile() and member.size > 0, "Invalid database export")
                    dumps.add(name)
        while stream.read(1024 * 1024):
            pass
    require(required == found and meta.get("format") == "1", "Incomplete or unsupported archive")
    require(meta.get("site_content") in ("true", "false"), "Missing site export scope")
    if meta["site_content"] == "true":
        for project, active in projects.items():
            if not active:
                continue
            require(project in exports and (project, "key") in parts, "Missing Docker recovery metadata")
            prefix = "backups/" + exports[project] + "/"
            for volume in volumes[project]:
                require((project, prefix + "volume-" + volume + ".tar") in parts, "Missing Docker volume backup")
            for file in ("source", "version", "release.enc", "stopped.json", "images.tar", "manifest.mac"):
                require((project, prefix + file) in parts, "Incomplete Docker recovery export")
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
except (OSError, EOFError, ValueError, RecursionError, sqlite3.Error, tarfile.TarError):
    raise SystemExit("Unable to validate recovery archive")
PYTHON
