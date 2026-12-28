#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
"""A small SMTP relay that keeps the emails it gets, for mail.sh.

    relay.py PORT CERTIFICATE KEY USER PASSWORD DIRECTORY

It listens on 127.0.0.1, wants STARTTLS and then AUTH PLAIN, and writes each
email to DIRECTORY as a file of its own: its headers, an empty line, and its
text, all decoded. Beside it, with the ending .eml, is the email as it came.
"""

import base64
import email
import email.policy
import itertools
import os
import socketserver
import ssl
import sys

PORT, CERTIFICATE, KEY, USER, PASSWORD, DIRECTORY = sys.argv[1:7]
NUMBERS = itertools.count(1)


class Relay(socketserver.BaseRequestHandler):
    def say(self, text: str) -> None:
        self.request.sendall(text.encode() + b"\r\n")

    def handle(self) -> None:
        self.request.settimeout(30)
        lines = self.request.makefile("rb")
        secure = signed_in = False
        self.say("220 relay.py")
        while raw := lines.readline():
            line = raw.decode("utf-8", "replace").strip()
            word = line.split(" ")[0].upper()
            if word == "EHLO":
                offer = "AUTH PLAIN" if secure else "STARTTLS"
                self.say(f"250-relay.py\r\n250 {offer}")
            elif word == "STARTTLS" and not secure:
                self.say("220 go on")
                context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
                context.load_cert_chain(CERTIFICATE, KEY)
                self.request = context.wrap_socket(self.request, server_side=True)
                lines = self.request.makefile("rb")
                secure = True
            elif word == "AUTH" and secure:
                given = base64.b64decode(line.split(" ")[-1])
                signed_in = given == f"\0{USER}\0{PASSWORD}".encode()
                self.say("235 welcome" if signed_in else "535 5.7.8 Authentication failed")
            elif word == "QUIT":
                self.say("221 bye")
                return
            elif not signed_in:
                self.say("530 5.7.0 Sign in first")
            elif word in ("MAIL", "RCPT"):
                self.say("250 ok")
            elif word == "DATA":
                self.say("354 go on")
                body = b""
                for part in iter(lines.readline, b".\r\n"):
                    if not part:
                        return
                    body += part[1:] if part.startswith(b".") else part
                keep(body)
                self.say("250 taken")
            else:
                self.say("502 what?")


def keep(raw: bytes) -> None:
    message = email.message_from_bytes(raw, policy=email.policy.default)
    text = "".join(f"{name}: {value}\n" for name, value in message.items())
    # Of one with files: its text, and what the files are.
    text += "\n" + message.get_body(("plain",)).get_content()
    for part in message.iter_attachments():
        data = part.get_content()
        text += f"Attachment: {part.get_filename()}, {part.get_content_type()}, begins with {data[:5]!r}\n"
    name = os.path.join(DIRECTORY, f"{next(NUMBERS):03}")
    with open(name + ".eml", "wb") as f:
        f.write(raw)
    with open(name + ".part", "w", encoding="utf-8") as f:
        f.write(text)
    os.rename(name + ".part", name + ".txt")


class Server(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True


Server(("127.0.0.1", int(PORT)), Relay).serve_forever()
