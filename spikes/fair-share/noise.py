# SPDX-License-Identifier: AGPL-3.0-only
"""A neighbour that takes all it can get: noise.py mysql|pg CONNECTIONS read|write
Ends when its slice is stopped."""
import os
import sys
import time

kind, n, what = sys.argv[1], int(sys.argv[2]), sys.argv[3]
SOCKET = next((s for s in ("/run/mysqld/mysqld.sock", "/var/lib/mysql/mysql.sock") if os.path.exists(s)), "")
HEAVY = "SELECT COUNT(*) FROM t a JOIN t b ON a.v < b.v"
CHURN = "UPDATE t SET v = v + 1"


def connect():
    if kind == "mysql":
        import pymysql

        return pymysql.connect(unix_socket=SOCKET, user="ika", password="x", database="ika", autocommit=True)
    import psycopg2

    c = psycopg2.connect(host="127.0.0.1", user="ika", password="x", dbname="ika")
    c.autocommit = True
    return c


for i in range(n):
    if os.fork() == 0:
        while True:
            try:
                c = connect()
                cur = c.cursor()
                while True:
                    cur.execute(HEAVY if what == "read" else CHURN)
                    if what == "read":
                        cur.fetchall()
            except Exception:  # noqa: BLE001
                time.sleep(0.05)
time.sleep(3600)
