# SPDX-License-Identifier: AGPL-3.0-only
"""The rest of the internet's DNS, for dns.sh: a registry for the ending iktest, a
provider that domains come from, and a resolver that everybody asks.

    dnsworld.py resolver|others FILE RESOLVER REGISTRY PROVIDER UPSTREAM

Each of the three has an address of its own. The resolver runs on the server, and
the others in another network. FILE is read again for each question:

    ending NAME                     the registry has this ending, too, and not the real one
    lead DOMAIN NAMESERVER...       the registry has these name servers
    signed DOMAIN TAG ALG TYPE HASH and this DS record
    at NAME ADDRESS                 the address of a name, such as a name server's
    old NAME TYPE DATA...           a record at the old provider; a name such as *.DOMAIN is for
                                    all names below it that have none
    back ADDRESS NAME               the name of an address

    listed ADDRESS LIST ANSWER      a list of senders of spam has this address

The resolver follows the registry, and asks UPSTREAM about all other endings but the
lists: Spamhaus has the addresses of these tests as some from which no mail should come.
It also answers for names below sslip.io itself, as the real one does.
"""
import ipaddress, re, socket, struct, sys, threading

WHO, FILE, RESOLVER, REGISTRY, PROVIDER, UPSTREAM = sys.argv[1:]
END = "iktest"
LISTS = "zen.spamhaus.org", "bl.spamcop.net", "psbl.surriel.com"
A, NS, CNAME, SOA, PTR, MX, TXT, AAAA, DS = 1, 2, 5, 6, 12, 15, 16, 28, 43
TYPES = {"A": A, "CNAME": CNAME, "MX": MX, "TXT": TXT, "AAAA": AAAA}


def world():
    lead, at, old, ds = {}, {f"ns.registry.{END}": REGISTRY, f"ns1.old.{END}": PROVIDER, f"ns2.old.{END}": PROVIDER}, [], {}
    for line in open(FILE):
        w = line.split()
        if not w:
            continue
        if w[0] == "lead": lead[w[1]] = w[2:]
        elif w[0] == "at": at[w[1]] = w[2]
        elif w[0] == "signed": ds.setdefault(w[1], []).append(w[2:])
        elif w[0] == "old": old.append((w[1], TYPES[w[2]], " ".join(w[3:])))
    return lead, at, old, ds


def ending(name):
    """The ending of a name, if the registry here has it."""
    ends = [END] + [w[1] for w in map(str.split, open(FILE)) if w and w[0] == "ending"]
    return next((e for e in ends if under(name, e)), None)


def pack(name):
    return b"".join(bytes([len(p)]) + p.encode() for p in name.split(".") if p) + b"\0"


def rdata(typ, data):
    if typ == A: return ipaddress.IPv4Address(data).packed
    if typ == AAAA: return ipaddress.IPv6Address(data).packed
    if typ in (NS, CNAME, PTR): return pack(data)
    if typ == MX:
        n, to = data.split()
        return struct.pack("!H", int(n)) + pack(to)
    if typ == TXT: return b"".join(bytes([len(p)]) + p.encode() for p in re.findall(".{1,255}", data))
    if typ == DS: return struct.pack("!HBB", int(data[0]), int(data[1]), int(data[2])) + bytes.fromhex(data[3])
    if typ == SOA: return pack(data) + pack("x." + data) + struct.pack("!5I", 1, 60, 60, 60, 60)


def rr(name, typ, data):
    b = rdata(typ, data)
    return pack(name) + struct.pack("!HHIH", typ, 1, 60, len(b)) + b


def question(q):
    i, parts = 12, []
    while q[i]:
        parts.append(q[i + 1:i + 1 + q[i]].decode().lower())
        i += q[i] + 1
    return ".".join(parts), struct.unpack("!H", q[i + 1:i + 3])[0], q[12:i + 5]


def reply(q, answers=(), authority=(), rcode=0, authoritative=True, additional=()):
    flags = 0x8000 | (0x0400 if authoritative else 0) | (q[2] & 1) << 8 | 0x80 | rcode
    return q[:2] + struct.pack("!HHHHH", flags, 1, len(answers), len(authority), len(additional)) + question(q)[2] + b"".join([*answers, *authority, *additional])


def under(name, domain):
    return name == domain or name.endswith("." + domain)


def registry(q):
    name, typ, _ = question(q)
    lead, at, _, ds = world()
    domain = next((d for d in lead if under(name, d)), None)
    end = ending(name) or END
    if domain:
        if typ == DS and name == domain:
            return reply(q, [rr(domain, DS, d) for d in ds.get(domain, [])], [] if domain in ds else [rr(end, SOA, "ns.registry." + END)])
        glue = [rr(n, A, at[n]) for n in lead[domain] if n in at]
        return reply(q, authority=[rr(domain, NS, n) for n in lead[domain]], authoritative=False, additional=glue)
    if name == end and typ == NS: return reply(q, [rr(end, NS, "ns.registry." + END)])
    if name == end and typ == SOA: return reply(q, [rr(end, SOA, "ns.registry." + END)])
    if name in at: return reply(q, [rr(name, A, at[name])] if typ == A else [], [] if typ == A else [rr(end, SOA, "ns.registry." + END)])
    return reply(q, authority=[rr(end, SOA, "ns.registry." + END)], rcode=0 if name == end else 3)


def provider(q):
    name, typ, _ = question(q)
    _, _, old, _ = world()
    here = [r for r in old if r[0] == name] or [(name, t, d) for n, t, d in old if n[:2] == "*." and name.endswith(n[1:])]
    if not here:
        return reply(q, rcode=3 if any(under(name, r[0]) for r in old) else 5)
    return reply(q, [rr(n, t, d) for n, t, d in here if t in (typ, CNAME)])


def ask(server, q, tcp=False):
    kind = socket.SOCK_STREAM if tcp else socket.SOCK_DGRAM
    with socket.socket(socket.AF_INET, kind) as s:
        s.settimeout(4)
        s.connect((server, 53))
        s.sendall(struct.pack("!H", len(q)) + q if tcp else q)
        if not tcp:
            a = s.recv(65535)
            return ask(server, q, True) if a[2] & 2 else a
        n, a = struct.unpack("!H", s.recv(2, socket.MSG_WAITALL))[0], b""
        while len(a) < n: a += s.recv(n - len(a))
        return a


def leads_to(a):
    """The name that the only record of an answer leads to, if it is a CNAME."""
    def read(i):
        parts, end = [], None
        while a[i]:
            if a[i] >= 0xC0: end, i = end or i + 2, struct.unpack("!H", a[i : i + 2])[0] & 0x3FFF; continue
            parts.append(a[i + 1 : i + 1 + a[i]].decode()); i += 1 + a[i]
        return ".".join(parts).lower(), end or i + 1

    if struct.unpack("!H", a[6:8])[0] != 1: return None
    _, i = read(12 + len(question(a)[2]))
    return read(i + 10)[0] if struct.unpack("!H", a[i : i + 2])[0] == CNAME else None


def resolver(q):
    name, typ, _ = question(q)
    if not ending(name):
        for w in map(str.split, open(FILE)):
            if w and w[0] == "back" and name == ipaddress.ip_address(w[1]).reverse_pointer:
                return reply(q, [rr(name, PTR, w[2])] if typ == PTR else [])
            if w and w[0] == "listed" and under(name, w[2]):
                # A list of senders of spam, which has one address.
                on = name == ".".join(reversed(w[1].split("."))) + "." + w[2]
                return reply(q, [rr(name, A, w[3])] if on and typ == A else [], rcode=0 if on or name == w[2] else 3)
        for l in LISTS:
            if under(name, l): return reply(q, rcode=0 if name == l else 3)
        leads = re.search(r"(?:^|[.-])(\d+)-(\d+)-(\d+)-(\d+)\.sslip\.io$", name)
        if leads: return reply(q, [rr(name, A, ".".join(leads.groups()))] if typ == A else [])
        at = world()[1]
        if name in at: return reply(q, [rr(name, A, at[name])] if typ == A else [])
        return ask(UPSTREAM, q)
    lead, at, old, _ = world()
    # A name server can have the name of a brand, whose domain is at the old provider.
    also = {n: data for n, t, data in old if t == A}
    domain = next((d for d in lead if under(name, d)), None)
    if not domain or typ == DS and name == domain:
        return registry(q)
    for server in lead[domain]:
        try:
            a = ask(at.get(server) or also.get(server) or PROVIDER, q)
        except OSError:
            continue
        if a[3] & 15 in (0, 3):
            # As resolvers do, it follows a name that leads elsewhere, if we know that one.
            to = leads_to(a) if typ == A else None
            if to in at: return reply(q, [rr(name, CNAME, to), rr(to, A, at[to])])
            return a[:2] + bytes([a[2] & ~4, a[3] | 0x80]) + a[4:]
    return reply(q, rcode=2, authoritative=False)


def serve(address, answer):
    def one(q):
        try:
            return answer(q)
        except Exception as e:  # a question that it cannot read, or a dead server
            print(f"{address}: {type(e).__name__}: {e}", file=sys.stderr, flush=True)
            return reply(q, rcode=2, authoritative=False)

    def udp():
        s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        s.bind((address, 53))
        while True:
            q, who = s.recvfrom(4096)
            threading.Thread(target=lambda q=q, who=who: s.sendto(one(q), who), daemon=True).start()

    def tcp():
        s = socket.create_server((address, 53))
        while True:
            c, _ = s.accept()
            def talk(c=c):
                with c:
                    n = struct.unpack("!H", c.recv(2, socket.MSG_WAITALL))[0]
                    a = one(c.recv(n, socket.MSG_WAITALL))
                    c.sendall(struct.pack("!H", len(a)) + a)
            threading.Thread(target=talk, daemon=True).start()

    for f in (udp, tcp): threading.Thread(target=f, daemon=True).start()


for address, answer in ((RESOLVER, resolver),) if WHO == "resolver" else ((REGISTRY, registry), (PROVIDER, provider)):
    serve(address, answer)
print("ready", flush=True)
threading.Event().wait()
