#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Sets the trial up (setup.sh), starts its small programs, and tries it (try.py).
cd "$(dirname "$0")" || exit
[ -s tables.pid ] && kill "$(cat tables.pid)" 2>/dev/null
postsuper -d ALL >/dev/null 2>&1; bash setup.sh >/dev/null || exit; : > sink.log; : > /var/log/postfix.log; : > /var/log/dovecot.log
setsid python3 -I tables.py >tables.log 2>&1 </dev/null & echo $! > tables.pid
[ -s sink.pid ] && kill "$(cat sink.pid)" 2>/dev/null
setsid python3 -I sink.py "$(hostname -I | cut -d" " -f1)" >sink.log 2>&1 </dev/null & echo $! > sink.pid
sleep 1; systemctl restart postfix dovecot; sleep 1; timeout 85 python3 -I try.py "$PWD"
