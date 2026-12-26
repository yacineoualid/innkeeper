# SPDX-License-Identifier: AGPL-3.0-only
"""How fast Rspamd is, and how well it knows spam once it has learned some.

    try.py FOLDER

FOLDER has two folders with a file for each message: "ham" and "spam", such as those
of SpamAssassin's public corpus (https://spamassassin.apache.org/old/publiccorpus/).
Run it as root after setup.sh.
"""
import collections, concurrent.futures as cf, glob, http.client, json, random, re, socket, subprocess, sys, time

SOCKET = "/run/rspamd/controller.sock"


class Unix(http.client.HTTPConnection):
    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX)
        self.sock.connect(SOCKET)


def post(path, body, **head):
    c = Unix("localhost", timeout=60)
    c.request("POST", path, body, head)
    text = c.getresponse().read()
    c.close()
    return json.loads(text) if text else {}


def scan(file):
    with open(file, "rb") as f: body = f.read()
    began = time.time()
    r = post("/checkv2", body, IP="198.18.53.80", Helo="mail.far.example", From="x@far.example", Rcpt="anna@example.com")
    return (time.time() - began) * 1000, r


def scans(files, at_once):
    with cf.ThreadPoolExecutor(at_once) as p: return list(p.map(scan, files))


def memory():
    total = 0
    for pid in subprocess.run(["pgrep", "-u", "_rspamd"], capture_output=True, text=True).stdout.split():
        with open(f"/proc/{pid}/smaps_rollup") as f: total += int(re.search(r"^Pss:\s+(\d+)", f.read(), re.M)[1])
    return f"{total / 1024:.0f} MiB"


random.seed(7)
ham, spam = (sorted(glob.glob(f"{sys.argv[1]}/{kind}/*")) for kind in ("ham", "spam"))
random.shuffle(ham); random.shuffle(spam)
print("memory:", memory())
for at_once in (1, 8):
    began = time.time(); times = sorted(t for t, _ in scans(ham[:400], at_once))
    print(f"400 messages, {at_once} at once: {time.time() - began:.1f} s, half of them within {times[200]:.0f} ms")
known = 0
for n in (200, 600):
    for files, kind in ((ham, "ham"), (spam, "spam")):
        for file in files[known:n]:
            with open(file, "rb") as f: post("/learn" + kind, f.read())
    known = n
    for files, kind in ((ham, "good"), (spam, "spam")):
        found = collections.Counter(k for _, r in scans(files[1000:1300], 8) for k in r.get("symbols", {}) if k.startswith("BAYES_"))
        print(f"after {n} of each, of 300 {kind} ones that it never saw: {found['BAYES_SPAM']} are called spam, {found['BAYES_HAM']} good")
print("memory:", memory())
