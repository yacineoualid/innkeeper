# SPDX-License-Identifier: AGPL-3.0-only
"""What a neighbour notices: probe.py mysql|pg|disk SECONDS [write]

Each round does what a PHP page does: it connects, asks one short question, and
leaves. It prints how long the rounds took, in milliseconds."""
import os
import sys
import time

kind, seconds = sys.argv[1], float(sys.argv[2])
write = len(sys.argv) > 3
if kind == "mysql":
    import pymysql
elif kind == "pg":
    import psycopg2

ASK = "SELECT COUNT(*), SUM(v) FROM t WHERE id BETWEEN 1000 AND 6000"
SAY = "UPDATE t SET v = v + 1 WHERE id = 7"


def round_():
    if kind == "disk":
        with open("probe.tmp", "wb") as f:
            f.write(b"x" * 16384)
            f.flush()
            os.fsync(f.fileno())
        return
    if kind == "mysql":
        c = pymysql.connect(unix_socket=SOCKET, user="ikb", password="x", database="ikb", autocommit=True)
    else:
        c = psycopg2.connect(host="127.0.0.1", user="ikb", password="x", dbname="ikb")
        c.autocommit = True
    cur = c.cursor()
    cur.execute(SAY if write else ASK)
    if not write:
        cur.fetchall()
    c.close()


SOCKET = next((s for s in ("/run/mysqld/mysqld.sock", "/var/lib/mysql/mysql.sock") if os.path.exists(s)), "")
took, errors, end = [], 0, time.monotonic() + seconds
while time.monotonic() < end:
    t = time.monotonic()
    try:
        round_()
        took.append((time.monotonic() - t) * 1000)
    except Exception as e:  # noqa: BLE001
        errors += 1
        if errors == 1:
            print("   first error:", str(e)[:150], file=sys.stderr)
        time.sleep(0.05)
    time.sleep(0.01)
took.sort()
if took:
    at = lambda q: took[min(int(len(took) * q), len(took) - 1)]
    print(f"p50 {at(0.5):8.1f}  p95 {at(0.95):8.1f}  max {took[-1]:8.1f} ms  rounds {len(took)}  errors {errors}")
else:
    print(f"no round came through, {errors} errors")
