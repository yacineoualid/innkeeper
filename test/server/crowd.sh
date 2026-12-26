#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks a server full of projects (ADR-0043), for web/e2e/tests/crowd.spec.ts, which makes
# them. The projects are crowd001 and so on, each with one site, "web", at
# crowd001.innkeeper.test. Every fifth is a static site, the others are PHP. Run it as root
# on the server, after `server.sh install-named`:
#
#   crowd.sh crowd-names COUNT
#       the names of so many sites lead to this server
#   crowd.sh crowd-pages COUNT
#       gives the PHP sites a page that works as a small site's page does, and waits until
#       all of them answer with a certificate
#   crowd.sh crowd-rounds COUNT BAD
#       visitors of all sites, first in peace; then while the last BAD of the projects behave
#       badly, five kinds of them, first one kind after the other, then all at once. The
#       pages of the others must stay fast. Writes a table to /var/tmp/ik-crowd.md
#   crowd.sh crowd-services COUNT
#       the server's own programs start again beside so many projects, and the sites still
#       answer. Some program may read a list of all projects, such as a line of /etc/group,
#       and have room for a short one
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail
export LC_ALL=C.UTF-8 # sort, and messages, alike on every system

pebble_root=/var/tmp/ik-server-checks/acme/root.pem
table=/var/tmp/ik-crowd.md
failures=0

ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
usage() {
	sed -n '9,23p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "crowd.sh: run me as root" >&2
	exit 2
}
(($# >= 2)) || usage
action=$1 count=$2
[[ $count =~ ^[0-9]+$ ]] || usage

crowd_names() {
	local ipv4 line
	ipv4=$(sed -n 's/^ *public_ipv4: *//p' "$(dirname "$0")/setup.yaml")
	ip -4 addr show dev lo | grep -q " $ipv4/" || ip addr add "$ipv4/32" dev lo
	# A line of /etc/hosts has a limit.
	seq -f 'crowd%03g.innkeeper.test' 1 "$count" | xargs -n 20 | while read -r line; do
		echo "$ipv4 $line" >>/etc/hosts
	done
	ok "$(grep -o 'crowd[0-9]*\.innkeeper' /etc/hosts | wc -l) names lead here"
}

# visit FROM TO SECONDS A_SECOND: visitors of the sites with these numbers, chosen by
# chance, so many a second in all. Prints how many pages there were; the times, in
# microseconds, within which half of them came, 95 of 100, and all; and how many failed.
visit() {
	python3 -I - "$@" "$pebble_root" <<-'P'
		import collections, http.client, random, ssl, sys, threading, time
		first, last, seconds, rate = int(sys.argv[1]), int(sys.argv[2]), float(sys.argv[3]), float(sys.argv[4])
		context = ssl.create_default_context(cafile=sys.argv[5])
		took, bad, lock, end, many = [], collections.Counter(), threading.Lock(), time.monotonic() + seconds, 16
		def visitor(n):
		    connections, chance = {}, random.Random(n)
		    due = time.monotonic() + chance.random() * many / rate
		    while True:
		        time.sleep(max(0, due - time.monotonic()))
		        if time.monotonic() >= end: return
		        due += many / rate
		        host, t = f"crowd{chance.randint(first, last):03d}.innkeeper.test", time.monotonic()
		        for again in range(2):
		            try:
		                kept = host in connections
		                c = connections.setdefault(host, http.client.HTTPSConnection(host, timeout=20, context=context))
		                c.request("GET", "/")
		                r = c.getresponse()
		                r.read()
		                what = r.status
		            except Exception as e:
		                connections.pop(host, None)
		                what = type(e).__name__
		                # The edge may have closed what was kept.
		                if kept and isinstance(e, (http.client.RemoteDisconnected, ConnectionError)): continue
		            break
		        with lock:
		            took.append(time.monotonic() - t)
		            if what != 200: bad[f"{host.split('.')[0]}: {what} after {took[-1]:.1f} s"] += 1
		threads = [threading.Thread(target=visitor, args=(n,)) for n in range(many)]
		for t in threads: t.start()
		for t in threads: t.join()
		took.sort()
		within = lambda share: int(took[min(len(took) - 1, int(len(took) * share))] * 1e6)
		print(len(took), within(0.5), within(0.95), within(1), sum(bad.values()), "; ".join(bad))
	P
}
ms() { printf '%d.%d ms' $(($1 / 1000)) $(($1 % 1000 / 100)); }

# pebble_again: Pebble, the certificate authority of these checks, starts anew. With many
# orders at once, two of its pages may wait for each other for ever, and then all others wait
# for them (v2.10.3: order.GetStatus and wfe.Authz take the same two locks the other way
# round). It is another authority then, so the earlier one's root stays beside the new.
pebble_again() {
	local here old
	here=$(cd "$(dirname "$0")" && pwd)
	old=$(<"$pebble_root")
	kill -KILL "$(cat "${pebble_root%/*}/pebble.pid")" 2>/dev/null || true
	sleep 1
	# The edge has an account at the earlier one, and would go on with it.
	systemctl stop innkeeper-edge.service
	rm -rf /var/lib/innkeeper/edge/caddy/acme/localhost-14000-dir
	systemctl start innkeeper-edge.service
	"$here/server.sh" pebble "$here/../../dist/tools" >/dev/null
	printf '%s\n' "$old" >>"$pebble_root"
	echo "no site got a certificate for a minute: Pebble was stuck, and starts anew"
}

crowd_pages() {
	local i name folder uid until waiting status before moved
	for i in $(seq -f '%03g' 1 "$count"); do
		name=crowd$i folder=/home/crowd$i/sites/web/public
		((10#$i % 5 != 0)) || continue
		[[ -d $folder ]] || {
			fail "$name has no site"
			return
		}
		uid=$(id -u "$name")
		# Fifteen milliseconds of work, and a file saved.
		# shellcheck disable=SC2016 # PHP
		printf '%s' '<?php $t = hrtime(true); $s = ""; while (hrtime(true) - $t < 15e6) { $s = hash("sha256", $s . "x"); } file_put_contents(__DIR__ . "/../last.txt", $s); echo "page ", strlen($s);' >"$folder/index.php"
		chown "$uid:$uid" "$folder/index.php"
		chmod 0644 "$folder/index.php"
		[[ ! -f $folder/index.html ]] || mv "$folder/index.html" "$folder/../first.html"
	done
	# The edge asks for one certificate a second, as authorities want it.
	until=$((SECONDS + 60 + count * 5)) before=$count moved=$SECONDS
	waiting=$(seq -f 'crowd%03g.innkeeper.test' 1 "$count")
	while [[ -n $waiting ]]; do
		# shellcheck disable=SC2016 # the inner shell fills it in
		waiting=$(xargs -P 8 -I{} sh -c 'curl -sS -o /dev/null --noproxy "*" --cacert "$1" --max-time 20 -w "%{http_code}\n" "https://$2/" 2>/dev/null | grep -q "^200$" || echo "$2"' x "$pebble_root" {} <<<"$waiting")
		if ((SECONDS > until)); then
			status=$(wc -l <<<"$waiting")
			fail "$status sites do not answer: $(xargs <<<"${waiting:0:300}")"
			return
		fi
		status=$(grep -c . <<<"$waiting" || true)
		if ((status != before)); then
			before=$status moved=$SECONDS
		elif ((SECONDS - moved > 60)); then
			pebble_again
			moved=$SECONDS
		fi
	done
	ok "all $count sites answer, $SECONDS seconds later"
}

# What they do, in Python.
declare -A programs
programs[busy]='
import os
for _ in range(5): os.fork()
while True: pass'
programs[memory]='
import os
while True:
    if os.fork() == 0:
        keep = []
        while True: keep.append(b"x" * (8 << 20) + bytes([len(keep) % 256]))
    os.wait()'
programs[disk]='
import os
block = os.urandom(1 << 20)
while True:
    f = os.open("ik-noise.bin", os.O_CREAT | os.O_WRONLY | os.O_TRUNC)
    for _ in range(64): os.write(f, block)
    os.fsync(f)
    os.close(f)'
programs[forks]='
import os, signal
signal.signal(signal.SIGCHLD, signal.SIG_IGN)
while True:
    try:
        if os.fork() == 0:
            os.fork()
            os._exit(0)
    except OSError: pass'
programs[visitors]='
import http.client, os, pwd, ssl, threading
host, context = pwd.getpwuid(os.getuid()).pw_name + ".innkeeper.test", ssl._create_unverified_context()
def one():
    while True:
        try:
            c = http.client.HTTPSConnection(host, timeout=20, context=context)
            while True:
                c.request("GET", "/index.php")
                c.getresponse().read()
        except Exception: pass
for _ in range(60): threading.Thread(target=one).start()'
kinds=(busy memory disk forks visitors)

# noise KIND NUMBER...: these projects do that, until quiet.
noise() {
	local kind=$1 n name uid
	shift
	for n in "$@"; do
		name=$(printf 'crowd%03d' "$n")
		uid=$(id -u "$name")
		systemd-run --quiet --collect --unit="ik-noise-$name" --slice="user-$uid.slice" --uid="$uid" --gid="$uid" --working-directory="/home/$name" \
			-p OOMPolicy=continue -p KillSignal=SIGKILL -p RuntimeMaxSec=600 -p LimitNOFILE=4096 python3 -I -c "${programs[$kind]}"
	done
}
quiet() { systemctl stop 'ik-noise-crowd*' 2>/dev/null || true; }

crowd_rounds() {
	local bad=$1 good pages half most slowest failed what k n i all=() rest
	good=$((count - bad))
	round() { # WHAT MOST: 20 seconds of visitors to the good ones
		read -r pages half most slowest failed what < <(visit 1 "$good" 20 20)
		printf '| %s | %s | %s | %s | %s |\n' "$1" "$(ms "$half")" "$(ms "$most")" "$(ms "$slowest")" "$failed" >>"$table"
		rest="half of $pages pages within $(ms "$half"), 95 of 100 within $(ms "$most"), all within $(ms "$slowest")"
		if ((failed > 0)); then
			fail "$1: $failed pages failed: $what; $rest"
		elif [[ -n ${2:-} ]] && ((half > $2)); then
			fail "$1: $rest; want half within $(ms "$2")"
		else
			ok "$1: $rest"
		fi
	}
	printf '| %s projects on %s processors, 20 pages a second | Half within | 95 of 100 within | All within | Failed |\n|---|---|---|---|---|\n' "$count" "$(nproc)" >"$table"
	visit 1 "$count" 30 20 >/dev/null # PHP starts at the first visit
	round "All behave"
	# At most twice their usual time, and ten milliseconds, as beside one neighbour. Beside
	# all of them it is that on 8 processors, which is what P2 promises, and twice that on fewer.
	local most_beside=$((half * 2 + 10000)) most_all
	most_all=$most_beside
	(($(nproc) >= 8)) || most_all=$((most_beside * 2))
	i=0
	for k in "${kinds[@]}"; do
		all[i]=$(seq $((good + 1 + i)) ${#kinds[@]} "$count" | xargs)
		# shellcheck disable=SC2086 # numbers
		noise "$k" ${all[i]}
		sleep 5
		# shellcheck disable=SC2086 # numbers
		n=$(wc -w <<<"${all[i]}")
		round "$n with $k" "$most_beside"
		quiet
		sleep 3
		i=$((i + 1))
	done
	i=0
	for k in "${kinds[@]}"; do
		# shellcheck disable=SC2086 # numbers
		noise "$k" ${all[i]}
		i=$((i + 1))
	done
	sleep 10
	round "All $bad at once" "$most_all"
	uptime
	free -m
	round "All $bad, after a while" "$most_all"
	quiet
	sleep 10
	round "Afterwards" "$most_beside"
	cat "$table"
}

crowd_services() {
	local s i bad services=() pids=()
	for s in rspamd innkeeper-spam-store innkeeper-spam-dns innkeeper-mail postfix dovecot innkeeper-filter pdns mariadb apache2 httpd \
		innkeeper-edge innkeeperd innkeeper-core ssh sshd; do
		if systemctl is-active -q "$s.service"; then services+=("$s"); fi
	done
	bad=$(systemctl list-units --failed --plain --no-legend 'innkeeper*' 'rspamd*' 'postfix*' 'dovecot*' | awk '{print $1}' | xargs)
	if [[ -z $bad ]]; then ok "none of the server's programs has failed"; else fail "failed: $bad"; fi
	for s in "${services[@]}"; do systemctl restart "$s.service" || true; done
	sleep 5
	for s in "${services[@]}"; do pids+=("$(systemctl show -P MainPID "$s.service")"); done
	sleep 10
	for i in "${!services[@]}"; do
		s=${services[i]}
		if ! systemctl is-active -q "$s.service" || [[ $(systemctl show -P MainPID "$s.service") != "${pids[i]}" ]]; then
			fail "$s does not start again: $(journalctl -q -u "$s.service" -n 3 --no-pager -o cat | xargs -d '\n')"
		fi
	done
	((failures > 0)) || ok "with $count projects, these start again: ${services[*]}"
	if curl -fsS --max-time 10 --unix-socket /run/rspamd/innkeeper.sock http://rspamd/stat >/dev/null; then ok "the spam filter answers"; else fail "the spam filter does not answer"; fi
	s="$(stat -c '%U:%G %a' /run/rspamd/innkeeper.sock 2>&1)"
	if [[ $s == *":innkeeper-mail 660" ]]; then ok "its socket: $s"; else fail "its socket: $s"; fi
	for i in 1 $((count / 2)) "$count"; do
		s=$(printf 'crowd%03d.innkeeper.test' "$i")
		if curl -fsS --noproxy '*' --cacert "$pebble_root" --retry 10 --retry-delay 1 --retry-all-errors --max-time 20 -o /dev/null "https://$s/"; then ok "$s answers"; else fail "$s does not answer"; fi
	done
}

case $action in
crowd-names) crowd_names ;;
crowd-pages) crowd_pages ;;
crowd-rounds)
	(($# == 3)) || usage
	[[ $3 =~ ^[1-9][0-9]*$ ]] || usage
	(($3 >= 5 && $3 < count)) || usage
	crowd_rounds "$3"
	;;
crowd-services) crowd_services ;;
*) usage ;;
esac

if ((failures > 0)); then
	echo "$failures check(s) failed" >&2
	exit 1
fi
