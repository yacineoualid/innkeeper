#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
"""Takes a web app's port from another account, for process.sh.

    squat.py PORT SECONDS

Twelve processes each try to bind the port a thousand times a second, so
that another takes it as soon as one that holds it is ended (ADR-0025,
decision 3). Whoever connects gets "SQUATTER".
"""

import os
import socket
import sys
import time

ANSWER = b"HTTP/1.1 200 OK\r\nContent-Length: 8\r\nConnection: close\r\n\r\nSQUATTER"


def hold(port: int, end: float) -> None:
    while time.time() < end:
        s = socket.socket()
        s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        try:
            s.bind(("127.0.0.1", port))
            s.listen(50)
        except OSError:
            s.close()
            time.sleep(0.001)
            continue
        s.settimeout(0.5)
        while time.time() < end:
            try:
                c, _ = s.accept()
                c.settimeout(0.5)
                c.recv(4096)
                c.sendall(ANSWER)
                c.close()
            except OSError:
                pass


def main() -> None:
    port, end = int(sys.argv[1]), time.time() + float(sys.argv[2])
    for _ in range(12):
        if os.fork() == 0:
            hold(port, end)
            os._exit(0)
    while time.time() < end:
        time.sleep(0.2)


main()
