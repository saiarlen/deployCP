# Simulate systemd Accept=yes in the network-isolated Docker harness.
import os
import pwd
import socket
import subprocess

if os.getenv("DEPLOYCP_DISPOSABLE_TEST") != "1" or not os.path.isfile("/.dockerenv"):
    raise SystemExit("Disposable Docker harness required")

path = "/run/deploycp/host.sock"
with socket.socket(socket.AF_UNIX) as server:
    server.bind(path)
    os.chmod(path, 0o600)
    os.chown(path, pwd.getpwnam("deploycp-panel").pw_uid, -1)
    server.listen()
    while True:
        conn, _ = server.accept()
        with conn:
            subprocess.run(["/opt/deploycp/bin/deploycp", "host-action"], stdin=conn, cwd="/")
