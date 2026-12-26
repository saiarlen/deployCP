"""Generate a CycloneDX inventory from the controller, ingress and bundled Adminer."""
import hashlib
import json
from pathlib import Path
import subprocess
import sys

release = Path(sys.argv[1])
version = sys.argv[2]
target = sys.argv[3] if len(sys.argv) > 3 else None
libraries = []
seen = set()
for name in ("deploycp", "deploycp-ingress"):
    binary = release / name
    build = json.loads(subprocess.check_output(["go", "version", "-m", "-json", str(binary)]))
    if target:
        settings = {item["Key"]: item.get("Value", "") for item in build["Settings"]}
        arch = settings.get("GOARCH")
        if arch == "arm":
            arch += "v" + settings.get("GOARM", "").split(",")[0]
        expected_cgo = "1" if name == "deploycp" else "0"
        expected_path = "deploycp" if name == "deploycp" else "deploycp/cmd/ingress"
        if (settings.get("GOOS"), arch, settings.get("CGO_ENABLED"), build["Path"]) != (
            "linux", target, expected_cgo, expected_path,
        ):
            raise SystemExit(f"{name} does not match Linux {target} release settings")
    libraries.append({
        "type": "application", "name": name, "version": version,
        "hashes": [{"alg": "SHA-256", "content": hashlib.sha256(binary.read_bytes()).hexdigest()}],
    })
    for module in build.get("Deps", []) + [{"Path": "Go standard library", "Version": build["GoVersion"]}]:
        dep = module.get("Replace", module)
        key = (dep["Path"], dep["Version"])
        if key not in seen:
            seen.add(key)
            libraries.append({"type": "library", "name": key[0], "version": key[1]})
adminer = release / "assets" / "adminer" / "adminer.php"
libraries.append({
    "type": "application", "name": "Adminer", "version": "5.4.2",
    "hashes": [{"alg": "SHA-256", "content": hashlib.sha256(adminer.read_bytes()).hexdigest()}],
})
vendor = release / "frontend" / "assets" / "vendor"
if vendor.is_dir():
    packages = json.loads((vendor / "packages.json").read_text())["dependencies"]
    for name, pinned in packages.items():
        libraries.append({"type":"library", "name":name, "version":pinned,"purl":f"pkg:npm/{name}@{pinned}"})
report = {
    "bomFormat": "CycloneDX", "specVersion": "1.5", "version": 1,
    "metadata": {"component": {"type": "application", "name": "DeployCP", "version": version}},
    "components": libraries,
}
(release / "sbom.cdx.json").write_text(json.dumps(report, indent=2) + "\n")
