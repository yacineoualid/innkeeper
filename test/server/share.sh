#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks that one project cannot take the server from the others (ADR-0035),
# for account.sh, which passes its own arguments on. Run it as root on the
# server:
#
#   share.sh share-visitors NAME UID SITE DOMAIN
#       200 visitors on a slow page of a PHP site, who wait, and who hang up:
#       other sites of the same Apache answer at once
#   share.sh share-memory NAME UID
#       projects that want all the memory lose their own programs, and not the
#       databases or Innkeeper
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail
export LC_ALL=C.UTF-8 # sort, and messages, alike on every system

pebble_root=/var/tmp/ik-server-checks/acme/root.pem
failures=0

ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
usage() {
	sed -n '8,13p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "share.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage

# visitors DOMAIN PATH HOW_MANY PATIENCE: what so many visitors at once get,
# one line for each kind: how many, and what.
visitors() {
	python3 -I - "$1" "$2" "$3" "$4" "$pebble_root" <<-'P'
		import collections, socket, ssl, sys, threading
		host, path, many, patience, root = sys.argv[1], sys.argv[2], int(sys.argv[3]), float(sys.argv[4]), sys.argv[5]
		context, got = ssl.create_default_context(cafile=root), collections.Counter()
		def visit():
		    try:
		        with context.wrap_socket(socket.create_connection((host, 443), 20), server_hostname=host) as s:
		            s.settimeout(patience)
		            s.sendall(f"GET {path} HTTP/1.1\r\nHost: {host}\r\nConnection: close\r\n\r\n".encode())
		            got[s.recv(100).split(b" ")[1].decode()] += 1
		    except OSError as e:
		        got[type(e).__name__] += 1
		threads = [threading.Thread(target=visit) for _ in range(many)]
		for t in threads: t.start()
		for t in threads: t.join()
		for what, n in got.items(): print(n, what)
	P
}

# neighbour WHEN: another site of the same Apache, which refuses this host, but
# must do so at once.
neighbour() {
	local got slowest=0
	for _ in 1 2 3 4 5; do
		got=$(curl -s --noproxy '*' -H 'Host: neighbour.invalid' -o /dev/null --max-time 10 -w '%{http_code} %{time_total}' http://127.0.0.1:8008/ || true)
		[[ $got == 403\ * ]] || { fail "another site of Apache's, $1: '$got'"; return; }
		slowest=$(printf '%s\n%s\n' "$slowest" "${got#* }" | sort -g | tail -n 1)
		sleep 0.3
	done
	if [[ $(printf '%s\n1\n' "$slowest" | sort -g | head -n 1) != 1 ]]; then ok "another site of Apache's, $1: at most $slowest s"; else fail "another site of Apache's, $1: $slowest s"; fi
}

case $action in
share-visitors)
	(($# == 5)) || usage
	root=/home/$name/sites/$4/public
	# shellcheck disable=SC2016 # PHP
	printf '<?php sleep((int) ($_GET["s"] ?? 0)); echo "served";\n' >"$root/slow.php"
	chown "$uid:$uid" "$root/slow.php"
	chmod 0644 "$root/slow.php"
	neighbour "with no visitors"

	visitors "$5" '/slow.php?s=3' 200 45 >/run/ik-visitors &
	sleep 3
	neighbour "while 200 visitors want a slow page"
	wait $!
	served=$(awk '$2 == 200 {print $1}' /run/ik-visitors) busy=$(awk '$2 == 503 {print $1}' /run/ik-visitors)
	if ((${served:-0} > 0 && ${busy:-0} > 50 && ${served:-0} + ${busy:-0} == 200)); then
		ok "of the 200 visitors, $served were served, and $busy read that the site is busy"
	else
		fail "what the 200 visitors got: $(tr '\n' ',' </run/ik-visitors)"
	fi

	# Apache works on for whoever has gone.
	visitors "$5" '/slow.php?s=4' 200 1 >/run/ik-visitors
	neighbour "once 200 visitors have hung up"
	got=''
	for _ in $(seq 60); do
		got=$(curl -s --noproxy '*' --cacert "$pebble_root" --max-time 5 "https://$5/slow.php" || true)
		[[ $got != served ]] || break
		sleep 1
	done
	if [[ $got == served ]]; then ok "the site itself answers again"; else fail "the site itself, a minute later: '$got'"; fi
	rm -f "$root/slow.php" /run/ik-visitors
	;;
share-memory)
	(($# == 3)) || usage
	total=$(($(awk '/^MemTotal:/{print $2}' /proc/meminfo) * 1024)) gib=$((1 << 30))
	kept=$((total / 4))
	((kept >= gib)) || kept=$gib
	((kept <= 8 * gib)) || kept=$((8 * gib))
	((kept <= total / 2)) || kept=$((total / 2))
	got=$(cat /sys/fs/cgroup/user.slice/memory.max)
	if [[ $got != max ]] && ((got <= total - kept && got > total - kept - 8192)); then
		ok "all projects together may have $((got >> 20)) of $((total >> 20)) MiB"
	else
		fail "all projects together may have '$got' bytes, want $((total - kept))"
	fi
	if ((total > 8 * gib)); then
		ok "with $((total >> 30)) GiB, the rest would take too long: not tried"
		exit $((failures > 0))
	fi

	services=()
	for s in innkeeper-core innkeeperd innkeeper-edge mariadb postgresql@16-sites postgresql-sites apache2 httpd; do
		if systemctl is-active --quiet "$s.service"; then services+=("$s"); fi
	done
	before=$(systemctl show -P MainPID "${services[@]/%/.service}" | xargs)
	# As many projects would that use what they were promised: nothing but the
	# limit on all of them stops it.
	systemctl reset-failed ik-hog.service 2>/dev/null || true
	systemd-run --quiet --wait --unit=ik-hog --slice=user-ikhog.slice -p DynamicUser=yes -p RuntimeMaxSec=120 python3 -I -c '
keep = []
while True: keep.append(b"x" * (8 << 20) + bytes([len(keep) % 256]))' || true
	result=$(systemctl show -P Result ik-hog.service)
	systemctl reset-failed ik-hog.service 2>/dev/null || true
	if [[ $result == oom-kill ]]; then ok "a program that wants all the memory is ended"; else fail "a program that wants all the memory: '$result'"; fi
	after=$(systemctl show -P MainPID "${services[@]/%/.service}" | xargs)
	if [[ $before == "$after" ]]; then ok "these ran on: ${services[*]}"; else fail "of ${services[*]}, one was ended: $before, then $after"; fi
	;;
*) usage ;;
esac

((failures == 0)) || {
	echo "$failures check(s) failed."
	exit 1
}
