# SPDX-License-Identifier: AGPL-3.0-only
"""measure.py pdns|knot: how a name server that run.sh set up does with many
zones: 10,000 of them, one more, a change, signed zones, and a restart."""
import http.client
import json
import os
import socket
import subprocess
import sys
import time

import zones

which, many = sys.argv[1], int(os.environ.get("ZONES", "10000"))
unit = {"pdns": "pdns", "knot": "knot"}[which]
serial = int(time.time())


class Unix(http.client.HTTPConnection):
    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX)
        self.sock.connect("/run/pdns/api.sock")


api = Unix("pdns", timeout=60)


def ask(method, path, body=None):
    api.request(method, "/api/v1/servers/localhost" + path, json.dumps(body) if body is not None else None, {"X-API-Key": "k", "Content-Type": "application/json"})
    r = api.getresponse()
    b = r.read()
    if r.status >= 300:
        sys.exit(f"{method} {path}: {r.status} {b[:300]}")
    return json.loads(b) if b else None


def sets(zone, address="192.0.2.10", only=None):
    return [{"name": n, "type": t, "ttl": 3600, "changetype": "REPLACE", "records": [{"content": v, "disabled": False} for v in vs]}
            for n, t, vs in zones.rrsets(zone, serial, address) if only is None or t in only and n == zone]


def dig(name, kind="A", *more):
    return subprocess.run(["dig", "+short", "+time=1", "+tries=1", "@127.0.0.1", name, kind, *more], capture_output=True, text=True).stdout.strip()


def wait(name, want, seconds=60):
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        if dig(name) == want:
            return True
    return False


def knotc(*a):
    r = subprocess.run(["knotc", *a], capture_output=True, text=True)
    if r.returncode:
        sys.exit(f"knotc {a}: {r.stdout} {r.stderr}")


def write(zone, address="192.0.2.10"):
    f = f"/var/lib/knot/zones/{zone}zone"
    with open(f + ".new", "w") as out:
        out.write(zones.text(zone, serial, address))
    os.replace(f + ".new", f)


def make(names, signed=False):
    if which == "pdns":
        for z in names:
            ask("POST", "/zones?rrsets=false", {"name": z, "kind": "Primary", "nameservers": [], "dnssec": signed, "soa_edit_api": "", "soa_edit": "INCREMENT-WEEKS", "rrsets": sets(z)})
        return
    for z in names:
        write(z)
    with open("/etc/knot/zones.conf", "a") as out:
        for z in names:
            out.write(f"  - domain: {z}\n" + ("    dnssec-signing: on\n" if signed else ""))
    knotc("reload")


def change(zone, address):
    global serial
    serial += 1
    if which == "pdns":
        ask("PATCH", f"/zones/{zone}", {"rrsets": sets(zone, address, ("A", "SOA"))})
    else:
        write(zone, address)
        knotc("zone-reload", zone)


def memory():
    return int(subprocess.run(["systemctl", "show", "-P", "MemoryCurrent", unit], capture_output=True, text=True).stdout or 0) >> 20


def middle(took):
    took.sort()
    return f"{took[len(took) // 2] * 1000:.0f} ms, at most {took[-1] * 1000:.0f}"


def row(what, value):
    print(f"{what:<46} {value}", flush=True)


def resident():
    pid = subprocess.run(["systemctl", "show", "-P", "MainPID", unit], capture_output=True, text=True).stdout.strip()
    with open(f"/proc/{pid}/status") as f:
        return int(next(line for line in f if line.startswith("VmRSS")).split()[1]) >> 10


row("empty", f"{resident()} MiB")
t = time.monotonic()
make([f"shop{i}.example." for i in range(many)])
assert wait(f"shop{many - 1}.example.", "192.0.2.10"), "the last zone does not answer"
row(f"{many} zones", f"made in {time.monotonic() - t:.1f} s, {resident()} MiB")
took = []
for i in range(5):
    t = time.monotonic()
    make([f"one{i}.example."])
    assert wait(f"one{i}.example.", "192.0.2.10")
    took.append(time.monotonic() - t)
row("one more zone answers after", middle(took))
took = []
for i in range(30):
    z, a = f"shop{i * 37}.example.", f"192.0.2.{100 + i}"
    dig(z)
    t = time.monotonic()
    change(z, a)
    assert wait(z, a, 10), "the change does not show"
    took.append(time.monotonic() - t)
row("a change answers after", middle(took))
t = time.monotonic()
make([f"signed{i}.example." for i in range(200)], signed=True)
while "RRSIG" not in subprocess.run(["dig", "+dnssec", "+time=1", "@127.0.0.1", "signed199.example", "A"], capture_output=True, text=True).stdout:
    time.sleep(0.05)
row("200 signed zones", f"made in {time.monotonic() - t:.1f} s, {resident()} MiB")
t = time.monotonic()
subprocess.run(["systemctl", "restart", unit], check=True)
assert wait(f"shop{many - 1}.example.", "192.0.2.10", 120)
row("a restart", f"answers again after {time.monotonic() - t:.1f} s, {resident()} MiB")
