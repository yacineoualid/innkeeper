#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Looks at the server from outside (ADR-0029, decisions 9 to 11), for the
# browser test of the server checks (docs/testing.md); account.sh runs it. Run
# it as root:
#
#   firewall.sh outside-start NAME UID
#       a network beside the server's, as if on the Internet, with the
#       addresses 198.51.100.2 and .3, and a program on the server that listens
#       on port 4711 for everyone
#   firewall.sh outside-reach NAME UID OPEN CLOSED
#       from there, the TCP ports OPEN answer and the ports CLOSED do not, both
#       with commas between them
#   firewall.sh outside-wait NAME UID open|closed PORT SECONDS
#       the port is so within that time
#   firewall.sh firewall-agent NAME UID stop|start
#       the agent, to show that the server goes back without it
#   firewall.sh firewall-flush NAME UID
#       the firewall's rules are gone, as after a restart of nftables's own
#       service
#   firewall.sh firewall-other-off NAME UID
#       the system's own firewall is turned off, so that Innkeeper's comes on;
#       the agent starts again, as it looks only every ten minutes
#   firewall.sh firewall-off NAME UID
#       turned off on the server itself
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail
export LC_ALL=C.UTF-8 # sort, and messages, alike on every system

outside=ik-outside
server=198.51.100.1
failures=0

ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
usage() {
	sed -n '9,30p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "firewall.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage

# reach PORT: "open" or "closed", from outside.
reach() {
	if ip netns exec "$outside" timeout 2 bash -c "exec 3<>/dev/tcp/$server/$1" 2>/dev/null; then echo open; else echo closed; fi
}

case $action in
outside-start)
	ip netns add "$outside"
	ip link add ik-out0 type veth peer name ik-out1 netns "$outside"
	ip addr add "$server/29" dev ik-out0
	ip link set ik-out0 up
	ip -n "$outside" addr add 198.51.100.2/29 dev ik-out1
	ip -n "$outside" addr add 198.51.100.3/29 dev ik-out1
	ip -n "$outside" link set ik-out1 up
	ip -n "$outside" link set lo up
	systemd-run --quiet --collect --unit=ik-listener python3 -I -m http.server --bind 0.0.0.0 4711
	for _ in $(seq 20); do
		(exec 3<>/dev/tcp/127.0.0.1/4711) 2>/dev/null && break
		sleep 0.5
	done
	ok "a program listens on port 4711"
	;;
outside-reach)
	(($# == 5)) || usage
	for port in ${4//,/ }; do
		if [[ $(reach "$port") == open ]]; then ok "port $port is open"; else fail "port $port is closed"; fi
	done
	for port in ${5//,/ }; do
		if [[ $(reach "$port") == closed ]]; then ok "port $port is closed"; else fail "port $port is open"; fi
	done
	;;
outside-wait)
	(($# == 6)) || usage
	began=$SECONDS
	while [[ $(reach "$5") != "$4" ]]; do
		((SECONDS - began < $6)) || {
			fail "port $5 is not $4 after $6 s"
			break
		}
		sleep 1
	done
	((failures > 0)) || ok "port $5 is $4 after $((SECONDS - began)) s"
	;;
firewall-agent)
	(($# == 4)) || usage
	systemctl "$4" innkeeperd
	ok "the agent: $4"
	;;
firewall-flush)
	nft delete table inet innkeeper-firewall
	ok "the rules are gone"
	;;
firewall-other-off)
	if command -v ufw >/dev/null; then ufw disable >/dev/null; fi
	if [[ $(systemctl is-active firewalld.service) == active ]]; then systemctl disable --now firewalld.service; fi
	systemctl restart innkeeperd.service
	ok "the system's own firewall is off"
	;;
firewall-off)
	innkeeperd firewall off
	ok "turned off"
	;;
*) usage ;;
esac

if ((failures > 0)); then
	printf '%d check(s) failed\n' "$failures"
	exit 1
fi
