#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks what Innkeeper does with a WHMCS that is to be left (ADR-0070), for the exit check of P3
# (docs/testing.md); account.sh runs it as root. None of WHMCS is in here: test/whmcs makes a host
# up, and answers as their documentation for developers says.
#
#   oldbilling.sh old-serve NAME UID DAY CLIENTS DOMAIN EMAIL
#                                      its interface for programs answers in a network of its own, at
#                                      https://billing.iktest:9444. The service of EMAIL has the
#                                      account NAME and DOMAIN
#   oldbilling.sh old-mover NAME UID DAY ACCOUNTS
#                                      so does that of the host who moves with everything (source.sh source-host)
#   oldbilling.sh old-registered NAME UID DOMAIN ENDS...
#                                      the host has these domains at the made-up registrar, until such days
#   oldbilling.sh old-card NAME UID CLIENT
#                                      the client with that number there has saved a card, which is in the
#                                      host's account at Stripe (test/stripe)
#   oldbilling.sh old-forgotten NAME UID
#                                      its dump was read, and is gone, and so is whoever read it.
#                                      Nothing secret of it, and not the key for the interface, is in
#                                      the database or in the journal. The interface goes, too
#
# Never run it on a server that matters.
set -euo pipefail
export LC_ALL=C.UTF-8

here=$(dirname "$(readlink -f "$0")")
network=ikold
state=/var/tmp/ik-server-checks/oldbilling
authority=/var/lib/ik-server-checks/mail # of mail.sh, which the server trusts since its installation
failures=0
ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
usage() {
	sed -n '8,23p' "$0" >&2
	exit 2
}
[[ $EUID -eq 0 ]] || {
	echo "oldbilling.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
action=$1 name=$2
[[ $name =~ ^[a-z][a-z0-9]*$ && $3 =~ ^[0-9]+$ ]] || usage

case $action in
old-serve | old-mover)
	if [[ $action == old-serve ]]; then
		(($# == 7)) || usage
		host=(serve 10.88.8.2:9444 "$state/cert.pem" "$state/key.pem" "$4" "$5" "$name" "$6" "$7")
	else
		(($# == 5)) || usage
		host=(serve-mover 10.88.8.2:9444 "$state/cert.pem" "$state/key.pem" "$4" "$5")
	fi
	mkdir -p "$state"
	chmod 700 "$state"
	ip netns add "$network"
	ip link add ikold0 type veth peer name world netns "$network"
	ip addr add 10.88.8.1/30 dev ikold0
	ip link set ikold0 up
	ip -n "$network" addr add 10.88.8.2/30 dev world
	ip -n "$network" link set world up
	ip -n "$network" link set lo up
	if ! grep -q ' billing.iktest$' /etc/hosts; then
		echo "10.88.8.2 billing.iktest" >>/etc/hosts
		sleep 6 # a Go program looks every five seconds whether that file changed
	fi
	openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -subj /CN=billing.iktest -keyout "$state/key.pem" -out "$state/request.pem" 2>/dev/null
	openssl x509 -req -in "$state/request.pem" -CA "$authority/ca.pem" -CAkey "$authority/ca.key" -CAcreateserial -days 30 \
		-extfile <(printf 'subjectAltName=DNS:billing.iktest\n') -out "$state/cert.pem" 2>/dev/null
	setsid ip netns exec "$network" "$here/../../dist/tools/whmcs" "${host[@]}" >"$state/log" 2>&1 </dev/null &
	echo $! >"$state/pid"
	for _ in {1..40}; do
		(exec 3<>/dev/tcp/10.88.8.2/9444) 2>/dev/null && break
		sleep 0.5
	done
	got=$(curl -s --noproxy '*' --max-time 10 --cacert "$authority/ca.pem" -d 'action=GetClientsDetails&clientid=1&responsetype=json&identifier=asks&secret=guess' https://billing.iktest:9444/includes/api.php || true)
	if [[ $got == *'"Authentication Failed"'* ]]; then ok "the made-up WHMCS answers"; else fail "the made-up WHMCS says '$got': $(tail -3 "$state/log")"; fi
	;;
old-registered)
	(($# >= 5 && $# % 2 == 1)) || usage
	known=0
	for ((i = 4; i < $#; i += 2)); do
		until=${*:i+1:1}
		days=$((($(date -ud "$until" +%s) - $(date -ud "$(date -u +%F)" +%s)) / 86400))
		got=$(curl -s --noproxy '*' --max-time 10 -o /dev/null -w '%{http_code}' -d "name=${*:i:1}" -d "days=$days" http://127.0.0.1:12121/made-up/there || true)
		if [[ $got == 200 ]]; then known=$((known + 1)); else fail "${*:i:1} until $until: the made-up registrar says $got"; fi
	done
	ok "$known domains are at the registrar"
	;;
old-card)
	(($# == 4)) || usage
	[[ $4 =~ ^[0-9]+$ ]] || usage
	read -r customer card < <(curl -fsS --noproxy '*' --max-time 10 -d number=4242424242424242 http://127.0.0.1:12111/made-up/existing) || true
	got=$(curl -s --noproxy '*' --max-time 10 --cacert "$authority/ca.pem" -o /dev/null -w '%{http_code}' -d "client=$4" -d "customer=${customer:-}" -d "card=${card:-}" https://billing.iktest:9444/made-up/card || true)
	if [[ ${customer:-} == cus_* && $got == 200 ]]; then ok "client $4 has a card at Stripe"; else fail "the made-up Stripe says '${customer:-nothing} ${card:-}', and WHMCS $got"; fi
	;;
old-forgotten)
	(($# == 3)) || usage
	left=$(find /var/lib/innkeeper/core/arrivals -type f 2>/dev/null | wc -l)
	if [[ $left == 0 ]]; then ok "no dump lies there"; else fail "$left dumps lie there still"; fi
	if pgrep -f 'innkeeper-core read-old-billing' >/dev/null; then fail "a dump is still read"; else ok "nobody reads one"; fi
	everything=$(
		(cd / && runuser -u innkeeper -- pg_dump -d innkeeper --data-only)
		(cd / && runuser -u innkeeper -- psql -d innkeeper -X -qAt -c "SELECT encode(book, 'base64') FROM old_billings") | base64 -di | gunzip
		journalctl -u 'innkeeper-core*' --since -1h -o cat
	)
	if [[ $everything == *'"Renewing":'* ]]; then ok "what was read is there"; else fail "nothing was read"; fi
	# The keys, hashes and passwords that every made-up host has, what a ticket says, and the key for the
	# interface.
	# shellcheck disable=SC2016 # the hash begins with a dollar sign
	for secret in sk_live_nobodyshouldseethis '$2y$10$abcdefghijklmnopq' b3VyIHNlY3JldCBwYXNzd29yZCBoZXJl bm90IGEgcmVhbCBwYXNzd29yZA c2VydmljZSBwYXNzd29yZCBoZXJl 'The password is' only-for-clients; do
		if [[ $everything == *"$secret"* ]]; then fail "$secret is there"; else ok "no '$secret' anywhere"; fi
	done
	if [[ -f $state/pid ]]; then
		kill "$(cat "$state/pid")" || true
		ip netns del "$network"
		sed -i '/ billing.iktest$/d' /etc/hosts
	fi
	;;
*) usage ;;
esac
((failures == 0)) || exit 1
