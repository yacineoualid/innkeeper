#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
"""Asks the edge and the control plane every 10 ms, each time on a new
connection, and writes for how long they did not answer: watch.py SECONDS."""
import http.client
import sys
import threading
import time

end = time.time() + float(sys.argv[1])
out = {}


def ask(name, port, path):
    away, down, n, slowest = [], None, 0, 0.0
    while time.time() < end:
        t = time.time()
        ok = False
        try:
            c = http.client.HTTPConnection("127.0.0.1", port, timeout=5)
            c.request("GET", path, headers={"Host": "nobody.example"})
            r = c.getresponse()
            r.read()
            c.close()
            ok = r.status < 500
        except (OSError, http.client.HTTPException):
            pass
        n += 1
        slowest = max(slowest, time.time() - t)
        if ok and down is not None:
            away.append(f"{t - down:.2f} s")
            down = None
        if not ok and down is None:
            down = t
        time.sleep(0.01)
    if down is not None:
        away.append("still away")
    out[name] = f"{n} asked, slowest {slowest:.2f} s, away: {', '.join(away) or 'never'}"


threads = [threading.Thread(target=ask, args=a) for a in (("edge", 80, "/"), ("control plane", 8443, "/healthz"))]
for t in threads:
    t.start()
for t in threads:
    t.join()
for name, text in out.items():
    print(f"{name}: {text}")
