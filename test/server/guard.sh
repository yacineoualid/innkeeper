#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Fails to sign in to the server from another network, so that Guard bans it
# (ADR-0029, decisions 12 to 17), for the browser test of the server checks
# (docs/testing.md); account.sh runs it. firewall.sh outside-start makes the
# network. Run it as root:
#
#   guard.sh guard-fail NAME UID FROM TIMES
#       somebody at the address FROM fails to sign in over SSH that often
#   guard.sh guard-forge NAME UID
#       user names that look like the end of sshd's lines, and a project that
#       writes such lines itself: 203.0.113.9 and 203.0.113.10 did nothing
#   guard.sh guard-attacks NAME UID
#       a project against the firewall, the bans and the numbers, and what it
#       opens for everyone
#   guard.sh guard-trust NAME UID FROM
#       somebody who is not a project signs in over SSH from there
#   guard.sh guard-banned NAME UID ADDRESS yes|no SECONDS
#       the server keeps the address out, or not, within that time
#   guard.sh guard-ends NAME UID ADDRESS
#       its ban ends in 20 seconds
#   guard.sh guard-unban NAME UID ADDRESS
#       lifted on the server itself
#   guard.sh wordpress-guess NAME UID DOMAIN
#       ten wrong passwords for a WordPress reach it, and no more
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail
export LC_ALL=C.UTF-8 # sort, and messages, alike on every system

outside=ik-outside
server=198.51.100.1
pebble_root=/var/tmp/ik-server-checks/acme/root.pem
state=/var/lib/ik-server-checks/guard
failures=0

ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
usage() {
	sed -n '10,26p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "guard.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage

# from ADDRESS USER [KEY]: an attempt to sign in from the other network. IPv4
# alone; a key that nobody knows, unless one is given.
from() {
	local address=$1 user=$2 key=${3:-$state/stranger}
	ip netns exec "$outside" ssh -n -F /dev/null -b "$address" -i "$key" -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=5 \
		-o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -l "$user" "$server" true
}

# failed ADDRESS: how often sshd said since the check began that a connection
# from there ended without signing in.
failed() {
	journalctl --quiet --no-pager --output=cat --since "@$began" _UID=0 _SYSTEMD_UNIT=ssh.service + _UID=0 _SYSTEMD_UNIT=sshd.service |
		grep -cE "^(Connection (closed|reset) by|Disconnected from|Disconnecting) (authenticating|invalid) user .* ${1//./\\.} port [0-9]+(: Too many authentication failures)?( \[preauth\])?\$" || true
}

keys() {
	install -d -m 700 "$state"
	[[ -f $state/stranger ]] || ssh-keygen -q -t ed25519 -N '' -C stranger -f "$state/stranger"
	[[ -f $state/admin ]] || ssh-keygen -q -t ed25519 -N '' -C admin -f "$state/admin"
}

began=$(date +%s)
case $action in
guard-fail)
	(($# == 5)) || usage
	keys
	# OpenSSH 9.8 and newer keep an address out for some seconds themselves.
	while (($(failed "$4") < $5)); do
		(($(date +%s) - began < 180)) || {
			fail "$4 failed only $(failed "$4") times"
			break
		}
		if from "$4" "somebody$RANDOM" 2>/dev/null; then fail "$4 signed in"; fi
		sleep 0.5
	done
	((failures > 0)) || ok "$4 failed to sign in $(failed "$4") times"
	;;
guard-forge)
	keys
	# From the server's own address, which is never banned, whatever the name.
	for i in 1 2 3 4 5 6; do
		ssh -n -F /dev/null -i "$state/stranger" -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
			-l "x$i 203.0.113.9 port 2$i [preauth]" 127.0.0.1 true 2>/dev/null || true
	done
	n=$(journalctl --quiet --no-pager --output=cat --since "@$began" _UID=0 | grep -c 'user x[0-9] 203\.0\.113\.9 port' || true)
	if ((n >= 3)); then ok "sshd wrote $n lines with user names that look like an address"; else fail "sshd wrote only $n lines with such user names"; fi
	# A project has the system's log. The journal notes whose lines these are.
	for i in 1 2 3 4 5 6 7 8 9 10; do
		setpriv --reuid="$uid" --regid="$uid" --clear-groups logger -t sshd -p auth.info "Connection closed by invalid user x 203.0.113.10 port 4$i [preauth]"
	done
	n=$(journalctl --quiet --no-pager --output=cat --since "@$began" "_UID=$uid" | grep -c '203\.0\.113\.10' || true)
	if ((n >= 10)); then ok "$name wrote $n lines like sshd's"; else fail "$name wrote only $n lines like sshd's"; fi
	;;
guard-attacks)
	keys
	as() { setpriv --reuid="$uid" --regid="$uid" --clear-groups env -i PATH=/usr/sbin:/usr/bin:/sbin:/bin HOME="/home/$name" timeout 15 "$@"; }
	n=0
	# refused WHAT COMMAND...: root can do or read the same, so there is
	# something to refuse.
	refused() {
		local what=$1
		shift
		if as "$@" >/dev/null 2>&1; then fail "$name can $what"; else n=$((n + 1)); fi
	}
	for table in innkeeper-firewall innkeeper-guard; do
		nft list table inet "$table" >/dev/null || fail "there is no table $table: the check proves nothing"
		refused "read the table $table" nft list table inet "$table"
		refused "delete the table $table" nft delete table inet "$table"
	done
	refused "empty all rules" nft flush ruleset
	refused "add itself a rule" nft add rule inet innkeeper-firewall input accept
	refused "turn the firewall off" innkeeperd firewall off
	refused "stop the firewall" systemctl --no-ask-password stop innkeeper-firewall.service
	refused "end a trial of the firewall" systemctl --no-ask-password stop innkeeper-firewall-undo.timer
	refused "start a trial's end" systemd-run --no-ask-password --unit=innkeeper-firewall-undo true
	for file in /etc/innkeeper/firewall.nft /etc/innkeeper/firewall.off /run/innkeeper-firewall-trial.nft /run/innkeeper-guard.nft; do
		refused "write $file" sh -c "echo x >> $file"
	done
	refused "read who is banned" cat /run/innkeeper-guard.nft
	refused "lift a ban" innkeeper-core guard unban 198.51.100.2
	# Whoever came through the edge's door could say that a stranger failed to
	# sign in, and get them banned.
	curl --silent --fail --output /dev/null --unix-socket /run/innkeeper-core/edge.sock --header 'X-Forwarded-For: 198.51.100.77' http://edge/healthz || fail "the edge's door does not open for root: the check proves nothing"
	refused "speak for the edge" curl --silent --fail --unix-socket /run/innkeeper-core/edge.sock --header 'X-Forwarded-For: 198.51.100.77' http://edge/healthz
	refused "read what the edge counted" curl --silent --fail --unix-socket /run/innkeeper-edge/control.sock http://edge/traffic
	follower=$(pgrep -u 0 -f '^journalctl --follow .*sshd.service' | head -n 1) || true
	[[ -n $follower ]] || fail "the agent does not follow the journal"
	refused "keep the agent from following sshd" kill "${follower:-1}"
	if [[ $(as journalctl --quiet --no-pager -n 5 _SYSTEMD_UNIT=ssh.service + _SYSTEMD_UNIT=sshd.service 2>/dev/null | wc -l) == 0 ]]; then n=$((n + 1)); else fail "$name reads what sshd says of others"; fi
	# Its own namespace has rules of its own, and no say over the server's.
	as unshare --user --map-root-user --net nft flush ruleset >/dev/null 2>&1 || true
	for table in innkeeper-firewall innkeeper-guard; do
		nft list chain inet "$table" input >/dev/null 2>&1 || fail "the table $table is gone"
	done
	ok "$n attempts of $name against the firewall, the bans and the numbers"
	# What it opens for everyone, nobody outside reaches.
	systemd-run --quiet --collect --unit=ik-open --slice="user-$uid.slice" --uid="$uid" --gid="$uid" --property=RuntimeMaxSec=60 \
		python3 -I -c 'import socket, time
for port in (4712, 21999):
    s = socket.create_server(("0.0.0.0", port)); globals()["s%d" % port] = s
time.sleep(60)'
	for port in 4712 21999; do
		for _ in $(seq 20); do
			(exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null && break
			sleep 0.5
		done
		(exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null || fail "$name does not listen on port $port: the check proves nothing"
		if ip netns exec "$outside" timeout 2 bash -c "exec 3<>/dev/tcp/$server/$port" 2>/dev/null; then fail "port $port of $name can be reached from outside"; else ok "port $port of $name is closed to the outside"; fi
	done
	systemctl stop ik-open.service
	;;
guard-trust)
	(($# == 4)) || usage
	keys
	id ikguest >/dev/null 2>&1 || useradd --system --create-home --home-dir /var/lib/ikguest --shell /bin/sh ikguest
	install -d -m 700 -o ikguest /var/lib/ikguest/.ssh
	install -m 600 -o ikguest "$state/admin.pub" /var/lib/ikguest/.ssh/authorized_keys
	! command -v restorecon >/dev/null || restorecon -R /var/lib/ikguest
	# Once sshd lets the address in again.
	while ! from "$4" ikguest "$state/admin"; do
		(($(date +%s) - began < 90)) || {
			fail "nobody can sign in from $4"
			break
		}
		sleep 3
	done
	((failures > 0)) || ok "somebody signed in from $4"
	;;
guard-banned)
	(($# == 6)) || usage
	is() { if nft get element inet innkeeper-guard banned4 "{ $1 }" >/dev/null 2>&1; then echo yes; else echo no; fi; }
	while [[ $(is "$4") != "$5" ]]; do
		(($(date +%s) - began < $6)) || {
			fail "after $6 s, $4 is banned: $(is "$4")"
			nft list table inet innkeeper-guard 2>&1 | head -n 40 || true
			break
		}
		sleep 1
	done
	((failures > 0)) || ok "$4 is banned: $5, after $(($(date +%s) - began)) s"
	;;
guard-ends)
	(($# == 4)) || usage
	[[ $4 =~ ^[0-9.]+$ ]] || usage
	cd /
	n=$(sudo -u innkeeper psql -d innkeeper -qAtc "UPDATE bans SET ends_at = now() + interval '20 seconds' WHERE network = '$4' AND ends_at > now() AND lifted_at IS NULL RETURNING 1")
	if [[ $n == 1 ]]; then ok "the ban of $4 ends in 20 seconds"; else fail "$4 is not banned"; fi
	;;
guard-unban)
	(($# == 4)) || usage
	cd /
	out=$(sudo -u innkeeper innkeeper-core guard unban "$4" 2>&1) || true
	if [[ $out == *"$4 is not banned any longer."* ]]; then ok "$out"; else fail "unban: $out"; fi
	;;
wordpress-guess)
	(($# == 4)) || usage
	url=https://$4
	ask() {
		curl --silent --output /dev/null --write-out '%{http_code}\n' --max-time 30 --noproxy '*' --cacert "$pebble_root" --resolve "${url#https://}:443:127.0.0.1" "$@"
	}
	got=$(for i in $(seq 13); do ask -d "log=admin&pwd=wrong$i&testcookie=1" -b 'wordpress_test_cookie=WP%20Cookie%20check' "$url/wp-login.php"; done | sort | uniq -c | xargs)
	if [[ $got == "10 200 3 429" ]]; then ok "13 wrong passwords: ten reached WordPress"; else fail "13 wrong passwords: $got"; fi
	for path in /wp-login.php /; do
		got=$(ask "$url$path") || true
		if [[ $got == 200 ]]; then ok "$path is there all the same"; else fail "$path answers $got"; fi
	done
	got=$(for _ in $(seq 65); do ask -H 'Content-Type: text/xml' -d '<methodCall><methodName>system.listMethods</methodName></methodCall>' "$url/xmlrpc.php"; done | grep -c 429 || true)
	if [[ $got == 5 ]]; then ok "xmlrpc.php took 60 of 65 calls"; else fail "xmlrpc.php refused $got of 65 calls"; fi
	;;
*) usage ;;
esac

if ((failures > 0)); then
	printf '%d check(s) failed\n' "$failures"
	exit 1
fi
