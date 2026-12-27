"""Exercise the offline archive checker with generated metadata and inert files."""
import io
import pathlib
import sqlite3
import subprocess
import tarfile
import tempfile

with tempfile.TemporaryDirectory() as tmp:
    root = pathlib.Path(tmp)
    db = root / "fixture.sqlite"
    conn = sqlite3.connect(db)
    conn.execute("CREATE TABLE fixture (id INTEGER PRIMARY KEY)")
    conn.close()
    project = "var/lib/deploycp-docker/projects/dcp-7/"
    backup = project + "backups/12345678901/"
    archive = root / "backup.tar.gz"

    def check(files, expected=0):
        with tarfile.open(archive, "w:gz") as tar:
            for name, data in files.items():
                item = tarfile.TarInfo(name)
                if data is None:
                    item.type = tarfile.DIRTYPE
                    tar.addfile(item)
                else:
                    item.size = len(data)
                    tar.addfile(item, io.BytesIO(data))
        result = subprocess.run(["bash", "scripts/linux/check-backup.sh", archive], capture_output=True)
        if result.returncode != expected or (expected and b"Docker" not in result.stderr):
            raise SystemExit(f"Unexpected archive result {result.returncode} {result.stderr!r}")

    entries = {
        "var/lib/deploycp/db/deploycp.sqlite": db.read_bytes(),
        "etc/deploycp/config.env": b"fixture",
        "deploycp-identities": b"",
        "deploycp-recovery.info": b"format=1\nlocal_sql_and_redis=false\nsite_content=true\n",
    }
    check(entries)
    entries["var/lib/deploycp/registry/dcp-7.json"] = b'{"ContainerProxy":true}'
    check(entries, 1)
    check({**entries, "deploycp-recovery.info": entries["deploycp-recovery.info"].replace(b"true", b"false")})
    entries[project + "key"] = b"fixture" * 6
    entries[project + "recovery.json"] = b'{"Exported":"12345678901","ExportVolumes":[]}'
    entries[backup + "source"] = None
    for part in ("version", "release.enc", "images.tar", "manifest.mac", "stopped.json"):
        entries[backup + part] = b"fixture"
    check(entries)
    entries[project + "recovery.json"] = b'{"Exported":"12345678901","ExportVolumes":["db_data"]}'
    check(entries, 1)
    check({**entries, backup + "volume-db_data.tar": b""}, 1)
    check({**entries, backup + "volume-cache.tar": b"wrong"}, 1)
    entries[backup + "volume-db_data.tar"] = b"fixture"
    check(entries)
    del entries[backup + "images.tar"]
    check(entries, 1)
    print("PASS offline server archive scope and Docker recovery inventory")
