# SPDX-License-Identifier: AGPL-3.0-only
"""Many visitors at once on one page: visitors.py ADDRESS HOST PATH HOW_MANY

Each gives up after 20 seconds. It prints what they got, and after how long."""
import collections
import socket
import ssl
import sys
import threading
import time

address, host, path, many = sys.argv[1], sys.argv[2], sys.argv[3], int(sys.argv[4])
context = ssl.create_default_context()
context.check_hostname, context.verify_mode = False, ssl.CERT_NONE  # a test server's own certificate
got, began = collections.defaultdict(list), time.monotonic()


def visit():
    try:
        s = context.wrap_socket(socket.create_connection((address, 443), 10), server_hostname=host)
        s.settimeout(20)
        s.sendall(f"GET {path} HTTP/1.1\r\nHost: {host}\r\nConnection: close\r\n\r\n".encode())
        what = s.recv(100).split(b" ")[1].decode()
    except Exception as e:  # noqa: BLE001
        what = type(e).__name__
    got[what].append(time.monotonic() - began)


threads = [threading.Thread(target=visit) for _ in range(many)]
for t in threads:
    t.start()
for t in threads:
    t.join()
for what, times in sorted(got.items()):
    print(f"{what}: {len(times)}, after {min(times):.1f} to {max(times):.1f} s")
