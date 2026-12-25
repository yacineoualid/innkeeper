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
#   share.sh share-limits NAME UID MB_A_SECOND OPERATIONS MBIT_A_SECOND
#       the disk's and the network's limits hold for the project, whose plan
#       leaves out mail to other servers, and for nobody else
#   share.sh share-databases NAME UID CPU_PERCENT CONNECTIONS MYSQL_USER PASSWORD PG_USER/DATABASE PASSWORD
#       long questions of the project use as much of the processor as it may, and
#       it has no more connections than it may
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
	sed -n '8,19p' "$0" >&2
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
share-limits)
	(($# == 6)) || usage
	speed=$(($4 * 1000000)) operations=$5 network=$6
	slice=/sys/fs/cgroup/user.slice/user-$uid.slice
	# as COMMAND...: as the project, in its slice.
	as() { systemd-run --quiet --collect --pipe --wait --slice="user-$uid.slice" --uid="$uid" --gid="$uid" --working-directory="/home/$name" "$@"; }

	# The agent applies them once the control plane has sent them.
	drop_in=/etc/systemd/system/user-$uid.slice.d/50-innkeeper.conf
	for _ in $(seq 90); do
		if grep -qx "IOWriteBandwidthMax=/home $speed" "$drop_in" && grep -qw "$uid" /etc/innkeeper/outbound.nft; then break; fi
		sleep 1
	done
	if grep -qx "IOReadIOPSMax=/home $operations" "$drop_in"; then ok "the project's slice has limits on the disk"; else fail "the project's slice: $(xargs <"$drop_in")"; fi
	systemd-run --quiet --collect --unit=ik-stay --slice="user-$uid.slice" --uid="$uid" --gid="$uid" sleep 120

	if grep -qw io /sys/fs/cgroup/cgroup.controllers; then
		got=$(cat "$slice/io.max" 2>&1 || true)
		if [[ $got == *"rbps=$speed wbps=$speed riops=$operations wiops=$operations" ]]; then ok "the disk's limits: $got"; else fail "the disk's limits: '$got'"; fi
		written=$(as dd if=/dev/zero of="/home/$name/ik-big" bs=1M count=$(($4 * 4)) oflag=direct 2>&1 | tail -n 1 || true)
		rm -f "/home/$name/ik-big"
		took=$(sed -n 's/.* \([0-9.]*\) s, .*/\1/p' <<<"$written")
		if [[ $(printf '%s\n3.5\n' "${took:-0}" | sort -g | head -n 1) == 3.5 ]]; then ok "a file that takes 4 seconds: $written"; else fail "a file that takes 4 seconds: $written"; fi
	else
		ok "this kernel does not divide the disk: not tried"
	fi

	# Another machine: a network of its own at the end of a cable.
	systemctl stop ik-world 2>/dev/null || true
	ip netns del ikworld 2>/dev/null || true
	ip netns add ikworld
	ip link add ikout type veth peer name ikin netns ikworld
	ip addr add 10.203.0.1/30 dev ikout
	ip link set ikout up
	ip -n ikworld addr add 10.203.0.2/30 dev ikin
	ip -n ikworld link set ikin up
	systemd-run --quiet --collect --unit=ik-world -p NetworkNamespacePath=/run/netns/ikworld python3 -I -c '
import socket, threading
def serve(port, answer):
    s = socket.create_server(("10.203.0.2", port))
    while True:
        threading.Thread(target=answer, args=(s.accept()[0],), daemon=True).start()
def hello(c):
    c.sendall(b"220 hello\r\n"); c.close()
def sink(c):
    while c.recv(1 << 20): pass
threading.Thread(target=serve, args=(25, hello), daemon=True).start()
serve(5001, sink)'
	sleep 1
	try='
import socket, time
try: print("mail", socket.create_connection(("10.203.0.2", 25), 3).recv(20).decode().strip())
except OSError as e: print("mail", type(e).__name__)
s, block, sent, start = socket.create_connection(("10.203.0.2", 5001), 5), b"x" * (1 << 16), 0, time.monotonic()
while time.monotonic() < start + 5: sent += s.send(block)
print("speed %d" % (sent * 8 / 1e6 / 5))
new, end = 0, time.monotonic() + 5
while time.monotonic() < end:
    u = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    try: u.sendto(b"x", ("10.203.0.2", 10000 + new % 50000)); new += 1
    except OSError: pass
    u.close()
print("new %d" % (new / 5))'
	got=$(as python3 -I -c "$try" 2>&1 | xargs || true)
	theirs=$(python3 -I -c "$try" 2>&1 | xargs || true)
	systemctl stop ik-world ik-stay 2>/dev/null || true
	ip netns del ikworld
	read -r _ mail _ sent _ new <<<"$got"
	if [[ $mail == ConnectionRefusedError ]]; then ok "another server's port 25 is closed for the project"; else fail "another server's port 25: '$got'"; fi
	# What comes at once is on top: a quarter of a second, and what waits in the kernel.
	if ((${sent:-0} > network / 2 && ${sent:-0} < network * 3 / 2)); then ok "it sends $sent Mbit/s of $network"; else fail "it sends '$sent' Mbit/s, may send $network"; fi
	if ((${new:-0} > 50 && ${new:-0} <= 145)); then ok "it opens $new new connections a second"; else fail "new connections: '$new' a second"; fi
	if [[ $theirs == "mail 220 hello speed "* ]]; then ok "nothing of this is for others: $theirs"; else fail "somebody else: '$theirs'"; fi
	if [[ $(systemctl is-enabled innkeeper-outbound.service 2>&1) == enabled ]]; then ok "the rules are there from boot"; else fail "no unit loads the rules at boot"; fi
	;;
share-databases)
	(($# == 9)) || usage
	percent=$4 most=$5
	mysql_ask() { mariadb --protocol=socket -u "$mysql_user" -p"$mysql_password" --batch --skip-column-names -e "$1"; }
	pg_ask() { PGPASSWORD=$pg_password psql -qAt -h 127.0.0.1 -p 5433 -U "$pg_user" -d "$pg_database" -c "$1"; }
	mysql_user=$6 mysql_password=$7 pg_user=${8%%/*} pg_database=${8#*/} pg_password=$9
	pg_unit=postgresql@16-sites.service
	systemctl is-active --quiet "$pg_unit" || pg_unit=postgresql-sites.service

	pg_root() { runuser -u postgres -- psql -qAt -p 5433 -d postgres -c "$1"; }
	# What is open for the project's users, and an end to it all.
	mariadb_count() { mariadb --batch --skip-column-names -e "SELECT COUNT(*) FROM information_schema.PROCESSLIST WHERE USER LIKE '$name\\_%'"; }
	mariadb_end() { mariadb --batch --skip-column-names -e "SELECT CONCAT('KILL ', ID, ';') FROM information_schema.PROCESSLIST WHERE USER LIKE '$name\\_%'" | mariadb --force 2>/dev/null || true; }
	pg_count() { pg_root "SELECT count(*) FROM pg_stat_activity WHERE usename LIKE '$name\_%' AND backend_type = 'client backend'"; }
	pg_end() { pg_root "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename LIKE '$name\_%'" >/dev/null; }

	# long ENGINE UNIT ASK END QUESTION: a project that asks three long questions.
	long() {
		local engine=$1 unit=$2 ask=$3 end=$4 question=$5 group i used0 used got
		if ! grep -qw cpu /sys/fs/cgroup/cgroup.controllers; then
			ok "$engine: this kernel does not divide the processor: not tried"
			return
		fi
		group=/sys/fs/cgroup$(systemctl show -P ControlGroup "$unit")/ik-$name
		for i in 1 2 3; do "$ask" "$question" >/dev/null 2>&1 & done
		for i in $(seq 40); do
			got=$(wc -l 2>/dev/null <"$group/cgroup.threads" || true)
			((${got:-0} < 3)) || break
			sleep 0.25
		done
		if ((${got:-0} >= 3)); then ok "$engine: $got long questions are in the project's group"; else fail "$engine: '$got' long questions in $group, want 3"; fi
		# systemd takes the limit away when it reads its units, and the agent gives it back.
		systemctl daemon-reload
		sleep 1.5
		got=$(cat "$group/cpu.max" 2>&1 || true)
		if [[ $got == "$((percent * 1000)) 100000" ]]; then ok "$engine: they may use $percent% of a core, also after a daemon-reload"; else fail "$engine: the limit is '$got'"; fi
		used0=$(awk '/^usage_usec/{print $2}' "$group/cpu.stat" || echo 0)
		sleep 5
		used=$(($(awk '/^usage_usec/{print $2}' "$group/cpu.stat" || echo 0) - used0))
		got=$((used / 50000))
		if ((got > percent * 7 / 10 && got < percent * 12 / 10)); then ok "$engine: they use $got%"; else fail "$engine: they use $got%, may use $percent%"; fi
		"$end"
		wait
		for i in $(seq 40); do
			[[ -d $group ]] || break
			sleep 0.25
		done
		if [[ ! -d $group ]]; then ok "$engine: nothing is left of the group"; else fail "$engine: the group is still there: $(xargs <"$group/cgroup.threads")"; fi
	}
	long MariaDB mariadb.service mysql_ask mariadb_end "SELECT BENCHMARK(4000000000, SHA2('x', 512))"
	# In the FROM itself, the series would go to a temporary file first, and the
	# question would wait for the disk instead of using its processor.
	long PostgreSQL "$pg_unit" pg_ask pg_end "SELECT count(*) FROM (SELECT generate_series(1, 10000000000)) g"

	# many ENGINE HOW_MANY COUNT END WHO: so many connections of each who ask. The
	# server refuses one user more than the project may have, and the agent closes
	# what several users have more together.
	many() {
		local engine=$1 count=$3 end=$4 i who got
		for ((i = 0; i < $2; i++)); do
			for who in "${@:5}"; do "$who" >/dev/null 2>&1 & done
		done
		sleep 4
		got=$("$count")
		"$end"
		wait
		if ((got == most)); then ok "$engine: $most connections, and no more, for $(($# - 4)) of its users"; else fail "$engine: $got connections for $(($# - 4)) of its users, may have $most"; fi
	}
	mysql_wait() { mysql_ask 'SELECT SLEEP(20)'; }
	mysql_more() { mariadb --protocol=socket -u "${name}_more" -p"$mysql_password" -e 'SELECT SLEEP(20)'; }
	pg_wait() { pg_ask 'SELECT pg_sleep(20)'; }
	many MariaDB $((most + 3)) mariadb_count mariadb_end mysql_wait
	mariadb -e "CREATE USER '${name}_more'@'localhost' IDENTIFIED BY '$mysql_password'"
	many MariaDB $((most - 1)) mariadb_count mariadb_end mysql_wait mysql_more
	mariadb -e "DROP USER '${name}_more'@'localhost'"
	many PostgreSQL $((most + 3)) pg_count pg_end pg_wait
	got=$(pg_ask 'SHOW temp_file_limit')
	if [[ $got == 1GB ]]; then ok "PostgreSQL: a question may use 1 GB for temporary files"; else fail "PostgreSQL: temporary files: '$got'"; fi
	;;
*) usage ;;
esac

((failures == 0)) || {
	echo "$failures check(s) failed."
	exit 1
}
