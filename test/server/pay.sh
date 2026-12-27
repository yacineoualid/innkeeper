#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks what paying by card (ADR-0049) leaves on the server, for the browser test of the
# server checks (docs/testing.md); account.sh runs it as root. The payment service is made up
# (test/stripe), and server.sh starts it.
#
#   pay.sh pay-kept NAME UID KEY LAST4   the service's key is nowhere to be read, no number of a
#                                        card is there, and the page for paying is kept apart
#                                        from the panel
#
# Never run it on a server that matters.
set -euo pipefail
export LC_ALL=C.UTF-8

failures=0
ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
# expect WHAT GOT WANT
expect() {
	if [[ $2 == "$3" ]]; then ok "$1: $2"; else fail "$1: got '${2:0:300}', want '$3'"; fi
}
usage() {
	sed -n '8,10p' "$0" >&2
	exit 2
}
[[ $EUID -eq 0 ]] || {
	echo "pay.sh: run me as root" >&2
	exit 2
}
(($# == 5)) || usage
[[ $1 == pay-kept && $4 =~ ^rk_[A-Za-z0-9_]+$ && $5 =~ ^[0-9]{4}$ ]] || usage
key=$4 last4=$5 panel=http://127.0.0.1:8443

# policy PATH: the rules that the browser gets for a page, one on each line
policy() { curl -fsS --noproxy '*' -o /dev/null -D - "$panel$1" | tr -d '\r' | sed -n 's/^content-security-policy: //ip' | sed 's/; */\n/g'; }

dump=$(mktemp)
trap 'rm -f "$dump"' EXIT
(cd / && runuser -u innkeeper -- pg_dump -d innkeeper --data-only) >"$dump"
expect "the key is not to be read in the database" "$(grep -cF "$key" "$dump" || true)" 0
expect "nor in the control plane's log" "$(journalctl -u innkeeper-core --no-pager -q | grep -cF "$key" || true)" 0
expect "the last digits of the card are there" "$(($(grep -cE "(^|[^0-9])$last4([^0-9]|\$)" "$dump") > 0))" 1
# A number of a card has 13 to 19 digits and a check digit, which many other numbers have by
# chance. The one with which the test paid is known.
expect "its number is not" "$(grep -cE '4242 ?4242 ?4242 ?4242' "$dump" || true)" 0

expect "the page for paying may call its one service, and nothing else of the panel" \
	"$(policy /pay/x | sed -n 's/^connect-src //p' | tr ' ' '\n' | grep -c '/rpc/innkeeper.billing.v1.PayService/$' || true)" 1
expect "it may not call the panel as a whole" "$(policy /pay/x | sed -n 's/^connect-src //p' | tr ' ' '\n' | grep -cx "'self'" || true)" 0
expect "the panel loads no program of others" "$(policy /console | grep -c 'stripe\|12111' || true)" 0

if ((failures > 0)); then
	echo "$failures check(s) failed" >&2
	exit 1
fi
