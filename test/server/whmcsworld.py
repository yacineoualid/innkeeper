#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
"""The panel with a certificate, for whmcs.sh: here it listens on this server alone, without one.

  whmcsworld.py CERTIFICATE KEY PORT   takes HTTPS at 127.0.0.1:PORT, and asks 127.0.0.1:8443

The module for WHMCS goes nowhere without a certificate that it can check.
"""

import http.client
import http.server
import ssl
import sys


class Passed(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def passed(self):
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        there = http.client.HTTPConnection("127.0.0.1", 8443, timeout=60)
        there.request(self.command, self.path, body or None, {k: v for k, v in self.headers.items() if k.lower() not in ("connection", "host", "content-length")})
        answer = there.getresponse()
        content = answer.read()
        self.send_response(answer.status)
        self.send_header("Content-Type", answer.headers.get("Content-Type", "application/json"))
        self.send_header("Content-Length", str(len(content)))
        self.end_headers()
        self.wfile.write(content)

    do_GET = do_POST = do_PUT = passed

    def log_message(self, *_):
        pass


def main():
    server = http.server.ThreadingHTTPServer(("127.0.0.1", int(sys.argv[3])), Passed)
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain(sys.argv[1], sys.argv[2])
    server.socket = context.wrap_socket(server.socket, server_side=True)
    server.serve_forever()


main()
