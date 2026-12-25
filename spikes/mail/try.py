# SPDX-License-Identifier: AGPL-3.0-only
import smtplib, imaplib, ssl, socket, subprocess, sys, time, os, threading
os.chdir(sys.argv[1]); AT = socket.gethostbyname("mail.host.test"); C = ssl.create_default_context(cafile="cert.pem")
def send(to, frm="stranger@far.test", body="hello", port=25, n=1, host=AT):
    s = smtplib.SMTP(host, port, timeout=20); s.ehlo("far.test"); out = []
    for i in range(n):
        try: s.sendmail(frm, to, f"From: <{frm}>\r\nTo: <{to}>\r\nSubject: t{i}\r\nMessage-ID: <{time.time_ns()}@far.test>\r\n\r\n{body}\r\n"); out.append("accepted")
        except (smtplib.SMTPRecipientsRefused, smtplib.SMTPSenderRefused, smtplib.SMTPDataError, smtplib.SMTPResponseException) as e: out.append(str(e)[:150]); s.rset()
    s.quit(); return out[0] if n == 1 else out
def imap(user="anna@a.test", pw="trial-password-1"):
    m = imaplib.IMAP4_SSL("mail.host.test", 993, ssl_context=C); m.login(user, pw); return m
def boxes(): return subprocess.run("cd /var/lib/ikmail && find . -type f -path '*/new/*' -o -type f -path '*/cur/*' | sed 's,/Maildir.*,,' | sort | uniq -c", shell=True, capture_output=True, text=True).stdout.strip().replace("\n", " |")
def rss(names):
    t = 0; k = {}
    for p in os.listdir("/proc"):
        if p.isdigit():
            try:
                c = open(f"/proc/{p}/comm").read().strip(); v = [int(l.split()[1]) for l in open(f"/proc/{p}/smaps_rollup") if l.startswith("Pss:")][0]
                g = open(f"/proc/{p}/cgroup").read()
            except (OSError, IndexError): continue
            for n in names:
                if n in g: t += v; k[c] = k.get(c, [0, 0]); k[c][0] += 1; k[c][1] += v
    return f"{t/1024:.0f} MiB", {a: f"{b[0]}×{b[1]/b[0]/1024:.1f}" for a, b in sorted(k.items(), key=lambda x: -x[1][1])}
print("idle:", rss(["postfix", "dovecot"]))
for to in ("anna@a.test", "Anna+shop@a.test", "nobody@a.test", "info@a.test", "nobody@b.test", "x@elsewhere.test", "out@a.test", "both@a.test"): print(f"{to:18}", send(to))
time.sleep(1.5); print("in the boxes:", boxes())
print("what went out:", [l for l in open("sink.log") if l.startswith(("MAIL", "RCPT"))])
back = next((l.split("<")[1].split(">")[0] for l in open("sink.log") if "SRS0" in l and l.startswith("MAIL")), ""); print("a bounce of what was forwarded:", back, send(back, frm="") if back else ""); print("with a false seal:", send(back.replace("SRS0=", "SRS0=a")) if back else "")
print("as alice:", subprocess.run(["runuser", "-u", "alice", "--", "python3", "-I", "-c", "import smtplib; s=smtplib.SMTP('127.0.0.1',25); print(s.sendmail('wordpress@a.test','x@out.test','Subject: from php\\r\\n\\r\\nhi'))"], capture_output=True, text=True))
print("policy saw:", open("tables.log").read().strip().split("\n")[-1])
for u, p in (("anna@a.test", "trial-password-1"), ("anna@a.test", "trial-password-2"), ("ANNA@a.test", "trial-password-1"), ("anna@a.test", "wrong")):
    t = time.time()
    try: m = imap(u, p); r = m.select("INBOX")[1][0]; m.logout()
    except Exception as e: r = str(e)[:60]
    print("sign in", u, p[-7:], r, f"{(time.time()-t)*1000:.0f} ms")
print("bob reads:", subprocess.run(["runuser", "-u", "bob", "--", "ls", "/var/lib/ikmail/alice"], capture_output=True, text=True).stderr.strip())
print("full:", [send("full@a.test", body="x" * 9000) for _ in range(4)]); time.sleep(1); print(subprocess.run("tail -n 5 /var/log/dovecot.log | cut -c1-200", shell=True, capture_output=True, text=True).stdout)
s = smtplib.SMTP_SSL("mail.host.test", 465, context=C); s.login("anna@a.test", "trial-password-2"); print("submission:", s.sendmail("anna@a.test", "x@out.test", "Subject: mine\r\n\r\nhi"))
try: s.sendmail("bert@b.test", "x@out.test", "Subject: not mine\r\n\r\nhi")
except Exception as e: print("in another's name:", str(e)[:120])
had = int((boxes().split("bert")[0].split("|")[-1].split() or ["0"])[0]) if "bert" in boxes() else 0; time.sleep(1); t = time.time(); th = [threading.Thread(target=send, args=("bert@b.test",), kwargs=dict(n=100)) for _ in range(5)]; [x.start() for x in th]; [x.join() for x in th]; a = time.time() - t
while boxes().split("bert")[0].split("|")[-1].split()[0] != str(had + 500) and time.time() - t < 40: time.sleep(0.2)
print(f"500 messages: taken in {a:.1f} s, in the box after {time.time()-t:.1f} s")
ms = []
for i in range(100): m = imap(); m.select("INBOX"); m.send(b"a IDLE\r\n"); m.readline(); ms.append(m)
print("100 programs that wait:", rss(["postfix", "dovecot"])); print("who:", subprocess.run("ps -eo user,comm | grep imap | sort | uniq -c", shell=True, capture_output=True, text=True).stdout)
time.sleep(8); print("8 seconds later:", rss(["postfix", "dovecot"]))
