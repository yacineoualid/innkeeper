#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Hears of what happens at Innkeeper, and writes it down. For bills, it asks for the rest.

  webhook.py 8080

WEBHOOK_SECRET  what Innkeeper showed when you made the webhook. It begins with whsec_
INNKEEPER_URL   the panel's address, such as https://panel.example.com
INNKEEPER_KEY   a key of a program with Bills and payments: See

Innkeeper calls only addresses with https. So let a web server, such as an App site of Innkeeper's,
pass on to this one. Or name a certificate: TLS_CERTIFICATE and TLS_KEY.

It needs Python 3.9 and nothing that does not come with it.
"""

import base64
import hashlib
import hmac
import http.server
import json
import os
import queue
import ssl
import sys
import threading
import time
import urllib.request


def is_from_innkeeper(headers, body):
    """Goes by https://www.standardwebhooks.com: what is signed is the ID, the time, and the body as it came."""
    try:
        event, at = headers["webhook-id"], headers["webhook-timestamp"]
        if abs(time.time() - int(at)) > 5 * 60:
            return False  # somebody sends what they have caught before
        key = base64.b64decode(os.environ["WEBHOOK_SECRET"].removeprefix("whsec_"))
        want = b"v1," + base64.b64encode(hmac.new(key, f"{event}.{at}.".encode() + body, hashlib.sha256).digest())
        # After a change of the secret, there are two signatures for a day.
        return any(hmac.compare_digest(want, given.encode()) for given in headers["webhook-signature"].split(" "))
    except (KeyError, TypeError, ValueError, AttributeError):
        return False


def call(path):
    """Asks Innkeeper for a path."""
    url = os.environ["INNKEEPER_URL"].rstrip("/") + "/api/v1" + path
    request = urllib.request.Request(url, headers={"Authorization": "Bearer " + os.environ["INNKEEPER_KEY"]})
    with urllib.request.urlopen(request, timeout=30) as answer:
        return json.load(answer)


todo, done = queue.Queue(), set()


def work():
    """Does what there is to do, one after the other."""
    while True:
        event = todo.get()
        try:
            text = f"{event['type']} {event['data']['id']}"
            if event["type"] in ("bill.issued", "bill.settled"):
                # An event has IDs only. And it may be old by now, so what counts is how the bill is.
                bill = call("/bills/" + event["data"]["id"])["details"]["invoice"]
                text += f": {bill['number']} of {bill['customerName']}, {'paid' if bill['owed']['units'] == '0' else 'open'}"
            print(text, flush=True)
        except Exception as e:  # the next one may work
            print(f"{event.get('type')}: {e}", file=sys.stderr, flush=True)


class Receiver(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    timeout = 20

    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(length) if length <= 100_000 else b""
        if not is_from_innkeeper(self.headers, body):
            return self.answer(401)
        event = json.loads(body)
        # The same one can come twice. A real program remembers this also after a restart.
        if event["id"] not in done:
            done.add(event["id"])
            todo.put(event)
        # At once, and before the work: Innkeeper waits for 15 seconds, and then sends it again.
        return self.answer(204)

    def answer(self, status):
        self.send_response(status)
        self.send_header("Content-Length", "0")
        self.send_header("Connection", "close")
        self.end_headers()
        self.close_connection = True

    def log_message(self, *args):
        pass


def main():
    if len(sys.argv) not in (2, 3):
        sys.exit(__doc__)
    address = sys.argv[2] if len(sys.argv) == 3 else "127.0.0.1"
    server = http.server.ThreadingHTTPServer((address, int(sys.argv[1])), Receiver)
    if "TLS_CERTIFICATE" in os.environ:
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.load_cert_chain(os.environ["TLS_CERTIFICATE"], os.environ["TLS_KEY"])
        server.socket = context.wrap_socket(server.socket, server_side=True, do_handshake_on_connect=False)
    threading.Thread(target=work, daemon=True).start()
    server.serve_forever()


main()
