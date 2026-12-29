# SPDX-License-Identifier: AGPL-3.0-only
"""Visitors of a site on the old server while it is switched over (ADR-0064), for source.sh.

    visitors.py ADDRESS DOMAIN LOG MAILBOX OWNER

Five times a second, one places an order with a number at https://DOMAIN/order.php, whose
server is at ADDRESS. LOG gets a line for each: the number, the time, the status, and what
the page says: "there", "here", or "moving" for the page that a paused site shows. When the
first one reads that, somebody writes to MAILBOX, a folder of Dovecot's whose files are
OWNER's. It ends when LOG.stop is there, or after 20 minutes.
"""
import http.client, os, ssl, sys, time

address, domain, log, mailbox, owner = sys.argv[1:]
trust = ssl.create_default_context()
trust.check_hostname, trust.verify_mode = False, ssl.CERT_NONE  # it is a made-up certificate


class Old(http.client.HTTPSConnection):
    """The address is the old server's, whatever the DNS says."""
    def __init__(self): super().__init__(address, timeout=60, context=trust)
    def connect(self):
        http.client.HTTPConnection.connect(self)
        self.sock = trust.wrap_socket(self.sock, server_hostname=domain)


def order(n):
    c = Old()
    try:
        c.request("GET", f"/order.php?n={n}", headers={"Host": domain, "User-Agent": "Visitor"})
        r = c.getresponse()
        text = r.read().decode("utf-8", "replace")
        word = "moving" if "innkeeper: this site is moving" in text else text.strip()[:60].replace("\n", " ") or "nothing"
        return r.status, word
    except OSError as e:
        return 0, f"{type(e).__name__}"
    finally:
        c.close()


def write():
    name = f"{int(time.time())}.M1P1.minutes"
    text = f"From: <late@far.iktest>\nTo: <info@{domain}>\nSubject: In these minutes\n\nWritten while the site was moving.\n"
    p = os.path.join(mailbox, "new", f"{name},S={len(text)}")
    with open(p, "w") as f: f.write(text)
    os.chown(p, int(owner), int(owner))


wrote, end = False, time.time() + 20 * 60
with open(log, "w", buffering=1) as f:
    n = 0
    while time.time() < end and not os.path.exists(log + ".stop"):
        n += 1
        status, word = order(n)
        f.write(f"{n} {time.time():.1f} {status} {word}\n")
        if word == "moving" and not wrote:
            wrote = True
            write()
        time.sleep(0.2)
