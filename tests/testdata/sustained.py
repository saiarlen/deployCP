"""Run only inside the offline systemd fixture guest."""
import concurrent.futures
import http.client
import http.cookiejar
import json
import os
import pathlib
import ssl
import statistics
import subprocess
import time
import urllib.request

assert pathlib.Path("/lab/.disposable-deploycp-test").is_file()
cmdline = pathlib.Path("/proc/cmdline").read_text().split()
readiness = any(m in cmdline for m in ("labmode=readiness-load", "labmode=readiness-burst"))
assert readiness or "labmode=separate-load" in cmdline
assert [p.name for p in pathlib.Path("/sys/class/net").iterdir()] == ["lo"]
jar = http.cookiejar.MozillaCookieJar("/tmp/jar")
jar.load(ignore_discard=True)
req = urllib.request.Request("http://127.0.0.1:2024/profile")
jar.add_cookie_header(req)
headers = {"Cookie": req.get_header("Cookie")}
assert headers["Cookie"]
tls = ssl.create_default_context(cafile="/etc/ssl/specimen.crt")
targets = [("/profile", b"_csrf"), ("/dashboard/live", None),
           ("/go", b"go-fixture"), ("/node", b"node-fixture"),
           ("/python", b"static-fixture"), ("/test.php", b"php-fixture"),
           ("/wpcheck.php", b"wp-sentinel"), ("/index.html", b"static-fixture")]

if readiness:
    targets[6] = ("/dbcheck.php", b"db-sentinel")

def identities():
    return [int(subprocess.check_output(["systemctl", "show", "-p", "MainPID",
            "--value", unit])) for unit in ("deploycp", "deploycp-ingress")]

pids = identities()
assert min(pids) > 1
duration = int(os.environ.get("DEPLOYCP_LOAD_SECONDS", "300"))
if duration < 300:
    raise ValueError("load checks require at least 300 seconds")
print(f"load duration={duration}s controller={pids[0]} ingress={pids[1]}", flush=True)
site_rate = 12 if "labmode=readiness-burst" in cmdline else 4
start = time.monotonic()

def probe(item):
    index, (path, expected) = item
    latencies = []
    failures = 0
    throttled = 0
    # Keep one client below the shipped 300 panel requests/minute.
    rate = 2 if index < 2 else site_rate
    for i in range(duration * rate):
        delay = start + i / rate - time.monotonic()
        if delay > 0:
            time.sleep(delay)
        if time.monotonic() - start > duration:
            break
        t = time.monotonic()
        con = (http.client.HTTPConnection("127.0.0.1", 2024, timeout=5) if index < 2
               else http.client.HTTPSConnection("localhost", 19443, context=tls, timeout=5))
        try:
            con.request("GET", path, headers=headers if index < 2 else {})
            res = con.getresponse()
            body = res.read()
            throttled += res.status == 429
            valid = expected in body if expected else isinstance(json.loads(body), dict)
            if res.status != 200 or not valid:
                failures += 1
        except (OSError, http.client.HTTPException, ValueError):
            failures += 1
        finally:
            con.close()
        latencies.append(1000 * (time.monotonic() - t))
    if throttled:
        print(f"throttled {path} {throttled}")
    quantiles = statistics.quantiles(latencies, n=100)
    return path, len(latencies), failures, quantiles[94], quantiles[98], max(latencies)

rss = []
available = []
wal = []
with concurrent.futures.ThreadPoolExecutor(len(targets)) as pool:
    jobs = [pool.submit(probe, item) for item in enumerate(targets)]
    while not all(job.done() for job in jobs):
        rss.append(sum(int(line.split()[1]) for pid in pids for line in
                       pathlib.Path(f"/proc/{pid}/smaps_rollup").read_text().splitlines()
                       if line.startswith("Rss:")) * 0.001024)
        available.append(next(int(line.split()[1]) for line in
                         pathlib.Path("/proc/meminfo").read_text().splitlines()
                         if line.startswith("MemAvailable:")))
        try:
            wal.append(pathlib.Path("/var/lib/deploycp/db/deploycp.sqlite-wal").stat().st_size)
        except FileNotFoundError:
            wal.append(0)
        if len(rss) % 12 == 0:
            print("load seconds", round(time.monotonic() - start), "RSS MB", round(rss[-1], 2), flush=True)
        time.sleep(5)
results = [job.result() for job in jobs]
for path, count, errors, p95, p99, worst in results:
    print(f"probe {path} count={count} errors={errors} p95_ms={p95:.2f} "
          f"p99_ms={p99:.2f} max_ms={worst:.2f}")
print(f"SOAK elapsed_s={time.monotonic() - start:.1f} min_available_kib={min(available)} "
      f"peak_wal_bytes={max(wal)} first_rss_mb={rss[0]:.2f} last_rss_mb={rss[-1]:.2f}")
print(f"combined RSS MB mean={statistics.mean(rss):.2f} max={max(rss):.2f}")
assert identities() == pids
assert all(n >= duration * (2 if i < 2 else site_rate) * 0.98 and errors == 0
           for i, (_, n, errors, *_) in enumerate(results))
print("PASS sustained traffic with stable process IDs")
