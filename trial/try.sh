#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# On a new server as root: the server checks' own programs, without Innkeeper.
set -u
. /etc/os-release; echo "$PRETTY_NAME, SELinux $(getenforce 2>/dev/null || echo none)"
cd /root/ik/test/server; since=$(date +%s)
run() { echo "== $*"; timeout 100 "$@"; echo "-- exit $?"; }
command -v openssl python3 mkfs.xfs mkfs.ext4 nft ip setpriv
systemctl disable --now firewalld 2>/dev/null
run ./mail.sh relay
run ./thief.sh bucket-start e2esite 100000
ps -eZ 2>/dev/null | grep versitygw
run ./alerts.sh watchdog-start e2esite 100000
curl -s --noproxy '*' -o /dev/null http://127.0.0.1:7998/ping/4711; cat /var/lib/ik-server-checks/alerts/calls
run ./alerts.sh alert-disk e2esite 100000
run ./firewall.sh outside-start e2esite 100000
run ./firewall.sh outside-reach e2esite 100000 22,4711 8444
run ./guard.sh guard-fail e2esite 100000 198.51.100.2 5
run ./guard.sh guard-trust e2esite 100000 198.51.100.3
ls -laZ /var/lib/ikguest/.ssh 2>/dev/null
journalctl --since "@$since" -o cat --no-pager -u ssh -u sshd | tail -15
echo "== what SELinux refused"
ausearch -m avc -ts recent 2>/dev/null | grep -v "^----\|^time" | cut -c1-300; true
