# SPDX-License-Identifier: AGPL-3.0-only
"""Gives a project's long questions to a database server a share of the processor:
share.py mysql|pg UNIT [WEIGHT] [CPU_MAX]

MariaDB answers all in one process, with a thread for each connection, and says
which thread has whose question. PostgreSQL has a process for each. The kernel
can hold single threads of a process in a control group of their own, if that is
"threaded". So whatever runs for longer than LONG goes into its project's group,
and comes back when it is over."""
import os
import sys
import time

kind, unit = sys.argv[1], sys.argv[2]
weight = sys.argv[3] if len(sys.argv) > 3 else "100"
cpu_max = sys.argv[4] if len(sys.argv) > 4 else "max"
EVERY, LONG = 0.25, 0.25
base = "/sys/fs/cgroup" + os.popen(f"systemctl show -P ControlGroup {unit}").read().strip()
group = base + "/ik-ika"


def put(path, value):
    with open(path, "w") as f:
        f.write(value)


if not os.path.isdir(group):
    os.mkdir(group)
    put(group + "/cgroup.type", "threaded")
    put(base + "/cgroup.subtree_control", "+cpu")
put(group + "/cpu.weight", weight)
put(group + "/cpu.max", "max" if cpu_max == "max" else f"{int(cpu_max) * 1000} 100000")

if kind == "mysql":
    import pymysql

    SOCKET = next(s for s in ("/run/mysqld/mysqld.sock", "/var/lib/mysql/mysql.sock") if os.path.exists(s))
    c = pymysql.connect(unix_socket=SOCKET, user="root", autocommit=True)
    ASK = "SELECT TID FROM information_schema.PROCESSLIST WHERE USER = 'ika' AND COMMAND = 'Query' AND TIME_MS > %d" % (LONG * 1000)
else:
    import psycopg2

    c = psycopg2.connect(host="/var/run/postgresql", user="postgres")
    c.autocommit = True
    ASK = "SELECT pid FROM pg_stat_activity WHERE usename = 'ika' AND state = 'active' AND clock_timestamp() - query_start > interval '%d ms'" % (LONG * 1000)
cur = c.cursor()
held, asked, worst = set(), 0, 0.0
print("ready", flush=True)
while True:
    t = time.monotonic()
    cur.execute(ASK)
    now = {int(r[0]) for r in cur.fetchall()}
    for tid in now - held:
        try:
            put(group + "/cgroup.threads", str(tid))
        except OSError as e:
            print("cannot move", tid, e, flush=True)
    for tid in held - now:
        try:
            put(base + "/cgroup.threads", str(tid))
        except OSError:
            pass  # it is gone
    held = now
    asked += 1
    worst = max(worst, time.monotonic() - t)
    if asked % 40 == 0:
        print(f"held {len(held)}, a look takes {worst * 1000:.1f} ms at most", flush=True)
        worst = 0.0
    time.sleep(EVERY)
