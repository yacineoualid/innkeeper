# SPDX-License-Identifier: AGPL-3.0-only
"""Trial: Postfix's tables (socketmap) and its questions about who sends (policy), from one small program."""
import json, os, re, socket, socketserver, sys, threading, hashlib, hmac, base64, time
D = "/var/spool/postfix/ik"; os.makedirs(D, exist_ok=True)
W = json.load(open("world.json"))   # {"domains": {"a.test": {"project": "alice", "boxes": ["anna"], "forward": {"info": ["anna@a.test","x@out.test"]}, "rest": "anna@a.test"}}, "uids": {"100000": "alice"}}
KEY, HOST = b"secret", "mail.host.test"
def srs(sender):
    local, _, dom = sender.partition("@")
    day = chr(65 + int(time.time() // 86400) % 26)
    mac = base64.b32encode(hmac.new(KEY, f"{day}{dom}{local}".encode(), hashlib.sha256).digest())[:6].decode().lower()
    return f"SRS0={mac}={day}={dom}={local}@{HOST}"
def split(a):
    local, _, dom = a.lower().rpartition("@"); return local.split("+")[0], dom
def table(name, key):
    if name == "domains": return "OK" if key.lower() in W["domains"] or key == HOST else None
    if name == "boxes":
        l, d = split(key); return "OK" if l in W["domains"].get(d, {}).get("boxes", []) else None
    if name == "aliases":
        l, d = split(key); w = W["domains"].get(d)
        if d == HOST and l.startswith("srs0="):
            _, mac, day, dom, local = key.rpartition("@")[0].split("=", 4)
            return f"{local}@{dom}" if srs(f"{local}@{dom}").split("=")[1] == mac.lower() else None
        if not w: return None
        if l in w.get("forward", {}): return ",".join(w["forward"][l])
        if l in w["boxes"]: return f"{l}@{d}"
        return w.get("rest")
    if name == "route":     # what is not from here and goes out is forwarded
        l, d = split(key); return None if "@" not in key or d in W["domains"] or d == HOST else "forward:[127.0.0.1]:10027"
    if name == "senders":   # envelope senders of what is forwarded
        l, d = split(key); return None if "@" not in key or not d or d in W["domains"] or d == HOST else srs(key)
class Map(socketserver.BaseRequestHandler):
    def handle(s):
        b = b""
        while True:
            while b":" not in b:
                c = s.request.recv(4096)
                if not c: return
                b += c
            n, _, rest = b.partition(b":"); n = int(n)
            while len(rest) < n + 1: rest += s.request.recv(4096)
            q, b = rest[:n].decode(), rest[n + 1:]
            name, _, key = q.partition(" ")
            v = table(name, key); a = f"OK {v}" if v else "NOTFOUND "
            s.request.sendall(f"{len(a)}:{a},".encode())
def owner(port):
    for f in ("/proc/net/tcp", "/proc/net/tcp6"):
        for l in open(f).readlines()[1:]:
            p = l.split()
            if int(p[1].split(":")[1], 16) == port and p[3] == "01": return p[7]
class Policy(socketserver.StreamRequestHandler):
    def handle(s):
        a = {}
        for l in s.rfile:
            l = l.decode().rstrip("\n")
            if l: k, _, v = l.partition("="); a[k] = v; continue
            who = W["uids"].get(owner(int(a.get("client_port") or 0)) or "") if a.get("client_address") in ("127.0.0.1", "::1") else None
            act = f"PREPEND X-Trial-Project: {who}" if who else "DUNNO"
            print(a.get("client_address"), a.get("client_port"), a.get("sender"), who, flush=True)
            s.wfile.write(f"action={act}\n\n".encode()); a = {}
class S(socketserver.ThreadingUnixStreamServer): daemon_threads = True
for n, h in (("tables", Map), ("policy", Policy)):
    p = f"{D}/{n}"
    if os.path.exists(p): os.unlink(p)
    srv = S(p, h); os.chmod(p, 0o666); threading.Thread(target=srv.serve_forever, daemon=True).start()
print("ready", flush=True); threading.Event().wait()
