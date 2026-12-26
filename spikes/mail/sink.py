# SPDX-License-Identifier: AGPL-3.0-only
"""Trial: another server's mail server at port 2525, which writes down what it gets."""
import socketserver, sys
class H(socketserver.StreamRequestHandler):
    def handle(s):
        def say(t): s.wfile.write((t + "\r\n").encode())
        say("220 out.test"); env = []
        while l := s.rfile.readline().decode(errors="replace").rstrip("\r\n"):
            c = l.upper()
            if c.startswith("DATA"):
                say("354 go"); n = 0
                for b in s.rfile:
                    if b == b".\r\n": break
                    n += len(b); env.append(b.decode(errors="replace").rstrip()) if len(env) < 60 else None
                print("\n".join(env), "\n--", flush=True); env = []; say("250 ok")
            elif c.startswith("QUIT"): say("221 bye"); return
            else: env.append(l); say("250 ok")
socketserver.ThreadingTCPServer.allow_reuse_address = True
socketserver.ThreadingTCPServer((sys.argv[1], 2525), H).serve_forever()
