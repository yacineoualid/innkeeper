# SPDX-License-Identifier: AGPL-3.0-only
"""Speaks FTP to a server as no decent program does, for ftp.sh.

    ftpworld.py ROOT.pem HOST COMMAND ARGUMENTS...

It prints "ok", or what it found, a line each.
"""

import ftplib
import io
import re
import socket
import ssl
import sys
import time

root, host, command, *args = sys.argv[1:]
wrong = []


def expect(what, good):
    if not good:
        wrong.append(what)


def context(check=True):
    c = ssl.create_default_context(cafile=root)
    if not check:  # at an address that does not lead to the name
        c.check_hostname, c.verify_mode = False, ssl.CERT_NONE
    return c


def signed_in(login, password):
    f = ftplib.FTP_TLS(context=context(), timeout=30)
    f.connect(host, 21)
    f.login(login, password)
    f.prot_p()
    return f


def refused(what, do):
    """do has to be refused, with an answer and not with silence."""
    try:
        got = do()
    except (ftplib.error_perm, ftplib.error_temp):
        pass
    except (ftplib.Error, EOFError, OSError) as e:
        wrong.append(f"{what}: {e!r}")
    else:
        wrong.append(f"{what} was not refused: {str(got)[:200]!r}")


def text(f, name):
    out = io.BytesIO()
    f.retrbinary("RETR " + name, out.write)
    return out.getvalue().decode()


def python(login, password):
    """What programs do besides uploading and downloading."""
    f = signed_in(login, password)
    f.storbinary("STOR py.txt", io.BytesIO(b"one\r\ntwo\n"))
    # In ASCII mode, bytes stay as they are, too.
    f.sendcmd("TYPE A")
    with f.transfercmd("STOR ascii.bin") as d:
        d.sendall(bytes(range(256)))
        d.unwrap()
    f.voidresp()
    f.sendcmd("TYPE I")
    got = io.BytesIO()
    f.retrbinary("RETR ascii.bin", got.write)
    expect("a file that was uploaded as a text changed", got.getvalue() == bytes(range(256)))
    expect(f"size {f.size('py.txt')}", f.size("py.txt") == 9)
    f.storbinary("APPE py.txt", io.BytesIO(b"three\n"))
    expect("appending: " + text(f, "py.txt"), text(f, "py.txt") == "one\r\ntwo\nthree\n")
    f.mkd("folder")
    f.rename("py.txt", "folder/py.txt")
    f.sendcmd("SITE CHMOD 600 folder/py.txt")
    f.sendcmd("MFMT 20200102030405 folder/py.txt")
    facts = dict(f.mlsd("folder")).get("py.txt", {})
    expect(f"the list: {facts}", facts.get("size") == "15" and facts.get("modify", "").startswith("20200102030405"))
    lines = []
    f.retrlines("LIST folder", lines.append)
    expect(f"the list for old programs: {lines}", any(re.match(r"-rw-------.* 15 .* py\.txt$", x) for x in lines))
    f.cwd("folder")
    expect("the folder is " + f.pwd(), f.pwd() == "/folder")
    f.delete("py.txt")
    f.cwd("/")
    f.rmd("folder")
    f.delete("ascii.bin")
    f.quit()


def readonly(login, password):
    f = signed_in(login, password)
    expect("reading: " + text(f, "read.txt"), text(f, "read.txt") == "for the reader\n")
    refused("a new file", lambda: f.storbinary("STOR new.txt", io.BytesIO(b"x")))
    refused("another content", lambda: f.storbinary("STOR read.txt", io.BytesIO(b"x")))
    refused("more content", lambda: f.storbinary("APPE read.txt", io.BytesIO(b"x")))
    refused("a new folder", lambda: f.mkd("new"))
    refused("deleting", lambda: f.delete("read.txt"))
    refused("renaming", lambda: f.rename("read.txt", "other.txt"))
    refused("other rights", lambda: f.sendcmd("SITE CHMOD 777 read.txt"))
    refused("another time", lambda: f.sendcmd("MFMT 20200102030405 read.txt"))
    f.quit()


def raw(tls=False):
    """A connection without a program behind it: its socket, what it says, and its greeting."""
    s = socket.create_connection((host, 990 if tls else 21), timeout=20)
    if tls:
        s = context().wrap_socket(s, server_hostname=host)
    r = s.makefile("rb")
    return s, r, r.readline().decode()


def ways_out(f, links, other):
    secrets = ("of the home", f"of {other}", "root:", "settings.json")
    # Every link that leads out, in every way to ask for it.
    for n in range(links):
        name = f"out{n}"
        refused(f"reading {name}", lambda: text(f, name))
        refused(f"going into {name}", lambda: f.cwd(name) + str(f.nlst()))
        f.cwd("/")
        refused(f"writing through {name}", lambda: f.storbinary(f"STOR {name}/x", io.BytesIO(b"x")))
        refused(f"other rights through {name}", lambda: f.sendcmd(f"SITE CHMOD 777 {name}"))
        lines = []
        try:
            f.retrlines(f"LIST {name}", lines.append)
        except ftplib.Error:
            pass
        expect(f"the list of {name} has {lines}", not any(s in x for x in lines for s in secrets))
    users = sorted(line.split(":")[0] for line in text(f, "passwd").splitlines())
    expect(f"/etc/passwd has {users}", len(users) == 3 and {"nobody", "root"} < set(users))
    # Paths that climb out end at the top.
    for path in ("../ftp-secret", "/../../ftp-secret", f"/../../{other}/ftp-secret", "/etc/passwd", "..\\..\\etc\\passwd", "~root/.bashrc", "/proc/self/environ", "/dev/null"):
        refused(f"reading {path}", lambda: text(f, path))
    f.cwd("..")
    expect("above the top is " + f.pwd(), f.pwd() == "/")
    # A name with a line break is not listed, and makes no line of its own.
    lines = []
    f.retrlines("LIST", lines.append)
    expect(f"a forged line: {lines}", not any("forged" in x for x in lines))
    expect(f"a forged name: {f.nlst()}", not any("forged" in x for x in f.nlst()))


def commands(f):
    # The server connects to nobody.
    refused("the active mode", lambda: f.sendcmd("PORT 127,0,0,1,31,144"))
    refused("the active mode with IPv6", lambda: f.sendcmd("EPRT |2|::1|8080|"))
    for c in ("SITE EXEC id", "SITE SYMLINK /etc/passwd x", "SITE CPFR /etc/passwd", "SITE MKDIR x", "SITE RMDIR x", "SMNT /", "CCC"):
        refused(c, lambda: f.sendcmd(c))


def open_data(login, password):
    """Data without encryption: the server may take the command, and sends nothing."""
    f = signed_in(login, password)
    lines = []
    try:
        f.prot_c()
        f.retrlines("LIST", lines.append)
    except (ftplib.Error, EOFError, OSError):
        pass
    else:
        wrong.append(f"a list came without encryption: {lines[:3]}")
    f.close()


def before_signing_in(login):
    # No password without encryption.
    s, r, _ = raw()
    s.sendall(b"USER " + login.encode() + b"\r\n")
    answer = r.readline().decode()
    expect(f"USER without encryption: {answer!r}", answer.startswith(("421", "5")))
    s.close()
    # What was sent before the encryption is not taken for a command after it.
    s, r, _ = raw()
    s.sendall(b"AUTH TLS\r\nFEAT\r\n")
    first = b""
    if r.readline().startswith(b"234"):
        try:
            t = context().wrap_socket(s, server_hostname=host)
            t.settimeout(3)
            first = t.recv(100)
        except OSError:  # which ssl.SSLError is, too
            pass
    expect(f"a command from before the encryption was answered: {first!r}", first == b"")
    s.close()
    for early in (b"PASV", b"LIST", b"STOR x", b"CWD /", b"SITE CHMOD 777 /"):
        s, r, _ = raw(tls=True)
        s.sendall(early + b"\r\n")
        answer = r.readline().decode()
        expect(f"{early!r} before a sign-in: {answer!r}", answer.startswith(("5", "421")))
        s.close()
    # A line without an end does not fill the memory.
    s, r, _ = raw(tls=True)
    try:
        for _ in range(64):
            s.sendall(b"A" * 65536)
        s.settimeout(10)
        rest = r.readline()
        expect(f"four megabytes without an end: {rest[:100]!r}", rest == b"" or rest.startswith((b"5", b"421")))
    except OSError:
        pass  # it hung up
    s.close()
    # Old encryption is refused.
    for version in (ssl.TLSVersion.TLSv1, ssl.TLSVersion.TLSv1_1):
        c = context()
        try:
            c.minimum_version = c.maximum_version = version
            c.set_ciphers("ALL:@SECLEVEL=0")
            c.wrap_socket(socket.create_connection((host, 990), timeout=10), server_hostname=host)
        except (OSError, ValueError):
            pass
        else:
            wrong.append(f"{version.name} is accepted")


def attacks(login, password, login2, links, other):
    f = signed_in(login, password)
    ways_out(f, int(links), other)
    commands(f)
    open_data(login, password)
    # Another login does not come with this one's password, nor with its connection.
    f2 = signed_in(login, password)
    try:
        f2.sendcmd("USER " + login2)
        f2.sendcmd("PASS " + password)
    except (ftplib.Error, EOFError, OSError):
        pass
    else:
        wrong.append(f"{login2} is let in with the password of {login}")
    before_signing_in(login)
    uninvited()
    # One address has ten connections without a sign-in at most, and who works goes on meanwhile.
    many = []
    for _ in range(30):
        try:
            many.append(raw())
        except OSError:
            pass
    greeted = sum(hello.startswith("220") for _, _, hello in many)
    expect(f"{greeted} connections of one address wait for a sign-in", 5 <= greeted <= 10)
    for s, _, _ in many:
        s.close()
    expect("the first connection is dead", f.sendcmd("NOOP").startswith("200"))


def thief(login, password):
    """Somebody at another address wants what is transferred."""
    f = signed_in(login, password)
    f.storbinary("STOR prey.txt", io.BytesIO(b"prey" * 1000))
    _, port = f.makepasv()
    f.putcmd("RETR prey.txt")
    got = b""
    try:
        s = socket.create_connection((host, port), timeout=5, source_address=("127.0.0.2", 0))
        got = context().wrap_socket(s, server_hostname=host).recv(100)
    except OSError:
        pass
    expect(f"another address got {got!r}", got == b"")
    f.close()
    f = signed_in(login, password)
    f.delete("prey.txt")
    f.quit()


def uninvited():
    """The ports for data stay open, and nobody gets in there who is not expected."""
    found = 0
    for port in range(30000, 30100):
        try:
            s = socket.create_connection((host, port), timeout=5)
        except OSError:
            continue
        found += 1
        try:
            s.sendall(b"hello\r\n")
            got = s.recv(100)
        except OSError:
            got = b""
        expect(f"port {port} answers {got!r}", got == b"")
        s.close()
    expect("no port for data is open", found > 0)


def hold(login, password, seconds):
    f = signed_in(login, password)
    for _ in range(int(seconds)):
        f.sendcmd("NOOP")
        time.sleep(1)


def guess(address, name, times):
    """From firewall.sh's outside, where the server is 198.51.100.1."""
    failed = 0
    for n in range(int(times)):
        f = ftplib.FTP_TLS(context=context(False), timeout=20)
        try:
            f.connect("198.51.100.1", 21, source_address=(address, 0))
            f.login(name, f"wrong-password-{n}")
        except ftplib.error_perm as e:
            failed += str(e).startswith("530")
        except (OSError, EOFError):
            break  # banned
        else:
            wrong.append("it signed in")
        f.close()
    expect(f"only {failed} guesses were answered", failed >= 25)


{"python": python, "readonly": readonly, "attacks": attacks, "thief": thief, "hold": hold, "guess": guess}[command](*args)
print("\n".join(wrong) or "ok")
