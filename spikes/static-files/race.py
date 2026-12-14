#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
#
# Helpers for the static-file spike (see README.md).
#
#   race.py swap PATH OTHER SECONDS
#       Swap two names as fast as the kernel allows, with renameat2 and
#       RENAME_EXCHANGE, so PATH is a harmless file one moment and a symlink
#       to another account's file (or a FIFO) the next. Run as the
#       attacking account. On SIGTERM it stops and puts PATH back as it
#       started.
#
#   race.py fetch PORT URLPATH MARKER REQUESTS THREADS [TIMEOUT]
#       Request URLPATH on 127.0.0.1:PORT many times over keep-alive
#       connections. Prints how many bodies contain MARKER, how many
#       requests were made and the count of each status; "timeout" counts
#       requests with no answer within TIMEOUT seconds (default 5).
import ctypes
import http.client
import os
import signal
import sys
import threading
import time

AT_FDCWD = -100
RENAME_EXCHANGE = 2


def swap(path, other, seconds):
    libc = ctypes.CDLL(None, use_errno=True)
    renameat2 = libc.renameat2
    renameat2.argtypes = [ctypes.c_int, ctypes.c_char_p, ctypes.c_int, ctypes.c_char_p, ctypes.c_uint]
    a, b = path.encode(), other.encode()
    start_mode = os.lstat(path).st_mode
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(0))
    end = time.monotonic() + seconds
    swaps = 0
    try:
        while time.monotonic() < end:
            for _ in range(1000):
                if renameat2(AT_FDCWD, a, AT_FDCWD, b, RENAME_EXCHANGE) != 0:
                    err = ctypes.get_errno()
                    sys.exit(f"renameat2: {os.strerror(err)}")
            swaps += 1000
    finally:
        if os.lstat(path).st_mode != start_mode:
            renameat2(AT_FDCWD, a, AT_FDCWD, b, RENAME_EXCHANGE)
    print(swaps)


def fetch(port, urlpath, marker, requests, threads, timeout):
    marker = marker.encode()
    lock = threading.Lock()
    leaks = 0
    statuses = {}

    def worker(n):
        nonlocal leaks
        conn = http.client.HTTPConnection("127.0.0.1", port, timeout=timeout)
        for _ in range(n):
            try:
                conn.request("GET", urlpath, headers={"Host": "a.test"})
                resp = conn.getresponse()
                body = resp.read()
                status = str(resp.status)
                if resp.will_close:
                    conn.close()
                    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=timeout)
            except TimeoutError:
                body, status = b"", "timeout"
                conn.close()
                conn = http.client.HTTPConnection("127.0.0.1", port, timeout=timeout)
            except (OSError, http.client.HTTPException):
                body, status = b"", "error"
                conn.close()
                conn = http.client.HTTPConnection("127.0.0.1", port, timeout=timeout)
            with lock:
                statuses[status] = statuses.get(status, 0) + 1
                if marker in body:
                    leaks += 1
        conn.close()

    per = requests // threads
    pool = [threading.Thread(target=worker, args=(per,)) for _ in range(threads)]
    for t in pool:
        t.start()
    for t in pool:
        t.join()
    codes = ",".join(f"{k}:{v}" for k, v in sorted(statuses.items()))
    print(f"{leaks} {per * threads} {codes}")


if __name__ == "__main__":
    if len(sys.argv) == 5 and sys.argv[1] == "swap":
        swap(sys.argv[2], sys.argv[3], float(sys.argv[4]))
    elif len(sys.argv) in (7, 8) and sys.argv[1] == "fetch":
        timeout = float(sys.argv[7]) if len(sys.argv) == 8 else 5.0
        fetch(int(sys.argv[2]), sys.argv[3], sys.argv[4], int(sys.argv[5]), int(sys.argv[6]), timeout)
    else:
        sys.exit("usage: race.py swap PATH OTHER SECONDS | fetch PORT URLPATH MARKER REQUESTS THREADS [TIMEOUT]")
