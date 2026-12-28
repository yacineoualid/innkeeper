# SPDX-License-Identifier: AGPL-3.0-only
"""The rest of the internet's mail, for post.sh: another provider's mail server, others
who write, and a mail program.

    postworld.py listen ADDRESS NAME FOLDER
        a mail server at port 25 that keeps each message in FOLDER. It knows nobody
        whose name begins with "nobody"
    postworld.py write FROM SERVER FROM-ADDRESS TO... <MESSAGE
        somebody at the address FROM (or - for any) brings SERVER a message; prints
        "taken" or what SERVER says instead
    postworld.py report FROM-ADDRESS DOMAIN OWN OTHER
        prints a large provider's report about DOMAIN: the server OWN sent in its name,
        and proved that it may, and OTHER did not
    postworld.py program HOST CA USER PASSWORD ACTION...
        a mail program signs in, over encrypted connections that it checks with the
        certificate authority in the file CA (or - for none), and does each ACTION:
          count FOLDER          prints how many messages there are
          read FOLDER TEXT      prints the newest message that has TEXT
          pop                   prints how many messages there are over POP3
          put FOLDER            keeps a message from standard input there
          move FOLDER TO        moves all messages
          delete FOLDER         deletes all messages
          make FOLDER           makes a folder, and has it shown
          drop FOLDER           deletes a folder with all that is in it
          mark FOLDER           marks all messages as read, and with the label Later
          marks FOLDER          prints what the messages are marked with
          shown                 prints the folders that are shown
          number FOLDER         prints the numbers by which programs know the folder and
                                its messages again
          send PORT FROM TO     sends the message from standard input
    postworld.py webmail SERVER HOST CA USER PASSWORD...
        somebody signs in to the webmail at HOST, once with each password; prints "in" and
        how many messages the first page has, or the status of the answer
    postworld.py rules USER PASSWORD <SCRIPT
        gives a mailbox these rules, as webmail does; prints what the server says
    postworld.py signed DOMAIN KEYFILE <MESSAGE
        prints the message with a signature (DKIM) of the domain, made with this private key
        and the name "s"
    postworld.py checked KEY <MESSAGE
        checks the message's signature (DKIM) with the text of its DNS record, as the
        next mail server does; prints the domain that signed it
"""
import base64, gzip, hashlib, http.client, imaplib, json, os, poplib, re, smtplib, socket, socketserver, ssl, subprocess, sys, tempfile, time, urllib.parse
from email.message import EmailMessage
from email.utils import formatdate, make_msgid


def listen(address, name, folder):
    class Server(socketserver.StreamRequestHandler):
        def handle(self):
            def say(text):
                self.wfile.write((text + "\r\n").encode())

            say(f"220 {name} ESMTP")
            sender, to = "", []
            while line := self.rfile.readline():
                line = line.decode("utf-8", "replace").rstrip("\r\n")
                word = line[:4].upper()
                if word == "EHLO": say(f"250-{name}\r\n250 8BITMIME")
                elif word == "MAIL": sender, to = re.search("<(.*?)>", line)[1], []; say("250 2.1.0 Ok")
                elif word == "RCPT":
                    who = re.search("<(.*?)>", line)[1]
                    if who.startswith("nobody"): say("550 5.1.1 There is nobody of this name"); continue
                    to.append(who); say("250 2.1.5 Ok")
                elif word == "DATA":
                    say("354 Go on"); body = b""
                    while (part := self.rfile.readline()) not in (b".\r\n", b""):
                        body += part[1:] if part.startswith(b".") else part
                    at = os.path.join(folder, str(time.time_ns()))
                    with open(at + ".new", "w") as f:
                        json.dump({"from": sender, "to": to, "by": self.client_address[0], "message": body.decode("utf-8", "replace")}, f)
                    os.rename(at + ".new", at + ".json"); say("250 2.0.0 Taken")
                elif word == "QUIT": say("221 2.0.0 Bye"); return
                else: say("250 2.0.0 Ok")

    socketserver.ThreadingTCPServer.allow_reuse_address = True
    with socketserver.ThreadingTCPServer((address, 25), Server) as s:
        print("ready", flush=True)
        s.serve_forever()


def said(e):
    if isinstance(e, smtplib.SMTPRecipientsRefused): code, text = next(iter(e.recipients.values()))
    elif isinstance(e, smtplib.SMTPResponseException): code, text = e.smtp_code, e.smtp_error
    else: return f"{type(e).__name__}: {e}"
    return f"{code} {text.decode(errors='replace') if isinstance(text, bytes) else text}".replace("\n", " ")


def write(at, server, sender, *to):
    s = smtplib.SMTP(server, 25, local_hostname="far.iktest", timeout=60, source_address=None if at == "-" else (at, 0))
    try:
        s.sendmail(sender, to, sys.stdin.buffer.read())
        print("taken")
    except smtplib.SMTPException as e:
        print(said(e))
    s.close()


def program(host, ca, user, password, *actions):
    c = ssl.create_default_context(cafile=None if ca == "-" else ca)
    if ca == "-": c.check_hostname, c.verify_mode = False, ssl.CERT_NONE
    actions = list(actions)
    imap = None

    def folder(name, readonly=False):
        nonlocal imap
        if not imap:
            imap = imaplib.IMAP4_SSL(host, 993, ssl_context=c); imap.login(user, password)
        ok, n = imap.select(f'"{name}"', readonly)
        if ok != "OK": sys.exit(f"{name}: {n}")
        return int(n[0])

    try:
        while actions:
            do = actions.pop(0)
            if do == "count": print(folder(actions.pop(0), True))
            elif do == "read":
                name, text = actions.pop(0), actions.pop(0); folder(name, True)
                for n in reversed(imap.search(None, "ALL")[1][0].split()):
                    m = imap.fetch(n, "(BODY.PEEK[])")[1][0][1].decode("utf-8", "replace")
                    if text in m: print(m); break
            elif do == "put":
                name = actions.pop(0); folder("INBOX")
                print(imap.append(f'"{name}"', None, None, sys.stdin.buffer.read().replace(b"\r\n", b"\n").replace(b"\n", b"\r\n"))[0])
            elif do == "move":
                name, to = actions.pop(0), actions.pop(0)
                if folder(name): print(imap.uid("MOVE", "1:*", f'"{to}"')[0])
            elif do == "delete":
                if folder(actions.pop(0)): imap.store("1:*", "+FLAGS", r"\Deleted"); imap.expunge()
            elif do == "make":
                name = actions.pop(0); folder("INBOX"); imap.create(f'"{name}"'); imap.subscribe(f'"{name}"')
            elif do == "drop":
                name = actions.pop(0); folder("INBOX"); print(imap.delete(f'"{name}"')[0]); imap.unsubscribe(f'"{name}"')
            elif do == "mark":
                if folder(actions.pop(0)): imap.store("1:*", "+FLAGS", r"(\Seen Later)")
            elif do == "marks":
                if folder(actions.pop(0), True): print(*sorted({f for m in imap.fetch("1:*", "(FLAGS)")[1] for f in re.search(rb"FLAGS \((.*?)\)", m)[1].decode().replace("\\", "").split() if f != "Recent"}))
            elif do == "shown": folder("INBOX"); print(*sorted(m.decode().split(' "/" ')[1].strip('"') for m in imap.lsub()[1]))
            elif do == "number":
                n = folder(actions.pop(0), True)
                print(imap.response("UIDVALIDITY")[1][0].decode(), imap.uid("SEARCH", None, "ALL")[1][0].decode() if n else "")
            elif do == "pop":
                p = poplib.POP3_SSL(host, 995, context=c); p.user(user); p.pass_(password); print(p.stat()[0]); p.quit()
            elif do == "send":
                port, sender, to = int(actions.pop(0)), actions.pop(0), actions.pop(0)
                s = smtplib.SMTP_SSL(host, port, context=c, timeout=60) if port == 465 else smtplib.SMTP(host, port, timeout=60)
                if port != 465: s.starttls(context=c)
                s.login(user, password); s.sendmail(sender, to.split(","), sys.stdin.buffer.read()); print("taken"); s.quit()
        if imap: imap.logout()
    except (imaplib.IMAP4.error, poplib.error_proto, smtplib.SMTPException) as e:
        print("refused:", said(e))


# Signatures are as RFC 6376 has them, for rsa-sha256 and relaxed/relaxed only.
def relax(l):
    return l.split(b":", 1)[0].strip().lower() + b":" + re.sub(rb"[ \t\n]+", b" ", l.split(b":", 1)[1]).strip()


def parts():
    """The message on standard input: all of it, its header's lines, and the hash of its text."""
    raw = sys.stdin.buffer.read().replace(b"\r\n", b"\n")
    head, body = raw.split(b"\n\n", 1)
    text = b"".join(re.sub(rb"[ \t]+", b" ", l).rstrip(b" ") + b"\r\n" for l in body.rstrip(b"\n").split(b"\n")) if body.strip(b"\n") else b""
    return raw, re.split(rb"\n(?![ \t])", head), base64.b64encode(hashlib.sha256(text).digest()).decode()


def signed(domain, key):
    raw, lines, bh = parts()
    names = ":".join(l.split(b":", 1)[0].decode() for l in lines)
    mine = f"DKIM-Signature: v=1; a=rsa-sha256; c=relaxed/relaxed; d={domain}; s=s; h={names}; bh={bh}; b=".encode()
    over = b"".join(relax(l) + b"\r\n" for l in lines) + relax(mine)
    made = subprocess.run(["openssl", "dgst", "-sha256", "-sign", key], input=over, capture_output=True, check=True).stdout
    sys.stdout.buffer.write(mine + base64.b64encode(made) + b"\n" + raw)


def checked(record):
    _, lines, bh = parts()
    mine = next((l for l in lines if l.lower().startswith(b"dkim-signature:")), None)
    if mine is None: sys.exit("no signature")
    tags = dict((k.strip(), re.sub(r"\s+", "", v)) for k, v in (t.split("=", 1) for t in mine.split(b":", 1)[1].decode().split(";") if "=" in t))
    if bh != tags["bh"]: sys.exit("the message was changed")
    left, over = list(lines), b""
    for name in tags["h"].split(":"):
        i = next((i for i in reversed(range(len(left))) if left[i].split(b":", 1)[0].strip().lower() == name.lower().encode()), None)
        if i is not None: over += relax(left.pop(i)) + b"\r\n"
    over += relax(re.sub(rb"(\bb=)[^;]*", rb"\1", mine))
    key = re.search(r"p=([A-Za-z0-9+/=]+)", record.replace(" ", "").replace('"', ""))[1]
    with tempfile.TemporaryDirectory() as d:
        for name, what in (("key", b"-----BEGIN PUBLIC KEY-----\n" + "\n".join(re.findall(".{1,64}", key)).encode() + b"\n-----END PUBLIC KEY-----\n"), ("sig", base64.b64decode(tags["b"])), ("over", over)):
            with open(f"{d}/{name}", "wb") as f: f.write(what)
        out = subprocess.run(["openssl", "dgst", "-sha256", "-verify", f"{d}/key", "-signature", f"{d}/sig", f"{d}/over"], capture_output=True, text=True)
    if out.returncode: sys.exit("the signature is wrong: " + (out.stdout + out.stderr).strip())
    print(tags["d"])


def report(sender, domain, own, other):
    """Print what a large provider writes about a domain's mail of yesterday."""
    now = int(time.time())
    row = "<record><row><source_ip>{}</source_ip><count>{}</count><policy_evaluated><disposition>none</disposition><dkim>{}</dkim><spf>{}</spf></policy_evaluated></row></record>"
    text = (
        f'<?xml version="1.0"?><feedback><report_metadata><org_name>far</org_name><report_id>{now}</report_id>'
        f"<date_range><begin>{now - 86400}</begin><end>{now}</end></date_range></report_metadata>"
        f"<policy_published><domain>{domain}</domain><p>none</p></policy_published>"
        + row.format(own, 12, "pass", "pass") + row.format(other, 34, "fail", "fail") + "</feedback>"
    )
    m = EmailMessage()
    m["From"], m["To"], m["Subject"] = sender, "mail-reports@" + domain, "Report domain: " + domain
    m["Date"], m["Message-ID"] = formatdate(), make_msgid(domain="far.iktest")
    m.set_content("This is a report.")
    m.add_attachment(gzip.compress(text.encode()), maintype="application", subtype="gzip", filename=f"far!{domain}!1!2.xml.gz")
    sys.stdout.write(m.as_string())


def webmail(server, host, ca, user, *passwords):
    context = ssl.create_default_context(cafile=ca)

    class Connection(http.client.HTTPSConnection):
        def connect(self):  # to the server, whatever the DNS says
            self.sock = context.wrap_socket(socket.create_connection((server, 443), timeout=30), server_hostname=host)

    cookies = {}

    def ask(method, path, form=None, **more):
        c = Connection(host)
        head = {**more, "Cookie": "; ".join(f"{k}={v}" for k, v in cookies.items()), "Content-Type": "application/x-www-form-urlencoded"}
        c.request(method, path, urllib.parse.urlencode(form) if form else None, head)
        a = c.getresponse(); text = a.read().decode("utf-8", "replace")
        for h in a.headers.get_all("Set-Cookie") or []:
            k, v = h.split(";", 1)[0].split("=", 1)
            cookies.pop(k, None) if v == "-del-" else cookies.update({k: v})
        return a, text

    for password in passwords:
        cookies.clear()
        a, page = ask("GET", "/")
        token = re.search(r'name="_token" value="([^"]+)"', page)
        if not token: print(f"no page to sign in: {a.status}"); continue
        a, _ = ask("POST", "/?_task=login", {"_token": token[1], "_task": "login", "_action": "login", "_timezone": "UTC", "_url": "", "_user": user, "_pass": password})
        if a.status != 302: print(a.status); continue
        a, page = ask("GET", "/?_task=mail&_mbox=INBOX")
        _, rows = ask("GET", "/?_task=mail&_action=list&_mbox=INBOX&_remote=1", **{"X-Roundcube-Request": re.search(r'"request_token":"([^"]+)"', page)[1]})
        print("in", rows.count("add_message_row") if 'id="messagelist"' in page else "without a list")


def rules(user, password):
    s = socket.create_connection(("127.0.0.1", 4190), timeout=30); f = s.makefile("rwb")

    def answer():
        while True:
            line = f.readline().decode().strip()
            if line.startswith(("OK", "NO", "BYE")): return line

    def do(text): f.write(text.encode()); f.flush(); return answer()

    answer()
    script = sys.stdin.read()
    for step in ('AUTHENTICATE "PLAIN" "' + base64.b64encode(f"\0{user}\0{password}".encode()).decode() + '"', 'PUTSCRIPT "webmail" {%d+}\r\n%s' % (len(script.encode()), script), 'SETACTIVE "webmail"'):
        said = do(step + "\r\n")
        if not said.startswith("OK"): break
    print(said)


{"listen": listen, "webmail": webmail, "rules": rules, "report": report, "write": write, "program": program, "signed": signed, "checked": checked}[sys.argv[1]](*sys.argv[2:])
