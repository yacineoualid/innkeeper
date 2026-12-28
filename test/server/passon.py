#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
"""Lets a program in another network reach the panel, which listens on this server alone.

  passon.py out SOCKET PORT   takes connections at SOCKET, and passes them on to 127.0.0.1:PORT
  passon.py in SOCKET PORT    takes connections at 127.0.0.1:PORT, and passes them on to SOCKET

One runs in each network. What they share is the file system.
"""

import os
import socket
import sys
import threading


def pump(a, b):
    try:
        while data := a.recv(65536):
            b.sendall(data)
    except OSError:
        pass
    try:
        b.shutdown(socket.SHUT_WR)
    except OSError:
        pass


def main():
    way, path, port = sys.argv[1], sys.argv[2], int(sys.argv[3])
    here = ("127.0.0.1", port)
    if way == "out":
        if os.path.exists(path):
            os.unlink(path)
        listener = socket.socket(socket.AF_UNIX)
        listener.bind(path)
    else:
        listener = socket.socket()
        listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        listener.bind(here)
    listener.listen(16)
    while True:
        a, _ = listener.accept()
        b = socket.socket() if way == "out" else socket.socket(socket.AF_UNIX)
        try:
            b.connect(here if way == "out" else path)
        except OSError:
            a.close()
            continue
        for x, y in ((a, b), (b, a)):
            threading.Thread(target=pump, args=(x, y), daemon=True).start()


main()
