#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Emails about failed backups (ADR-0028, decision 10), for the browser test of
# the server checks (docs/testing.md). Run it as root:
#
#   mail.sh relay
#       server.sh runs it before it installs Innkeeper: starts relay.py, a
#       small SMTP relay at mail.innkeeper.test, whose certificate authority
#       the server trusts, and gives the control plane a time zone in which it
#       is noon, as nobody is written to at night
#   mail.sh mail NAME UID ADDRESS SUBJECT TEXT...
#       the relay got one email with SUBJECT to ADDRESS, and it has each TEXT;
#       the relay's password is nowhere in the open. account.sh runs it, and
#       NAME and UID are for account.sh only
#   mail.sh mail-line NAME UID ADDRESS TEXT TEXT
#       an email to ADDRESS has a line with both texts, whatever its subject says: news of
#       the same five minutes is in one email, and what is new and wrong comes first
#
# The browser test has the relay's host, port, user and password, too.
set -euo pipefail
export LC_ALL=C.UTF-8 # sort, and messages, alike on every system

state=/var/lib/ik-server-checks/mail
host=mail.innkeeper.test
port=2587
user=panel
password=pw-of-the-relay-4711
failures=0

say() { printf 'mail.sh: %s\n' "$*" >&2; }
ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
usage() {
	sed -n '7,20p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "mail.sh: run me as root" >&2
	exit 2
}

start_relay() {
	local hour zone=Etc/UTC drop_in=/etc/systemd/system/innkeeper-core.service.d
	if [[ -f $state/pid ]] && kill -0 "$(cat "$state/pid")" 2>/dev/null; then
		say "the relay already runs"
		return
	fi
	mkdir -p "$state/emails"
	chmod 700 "$state"
	openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 30 -subj "/CN=Innkeeper server checks" \
		-addext keyUsage=critical,keyCertSign,cRLSign \
		-keyout "$state/ca.key" -out "$state/ca.pem" 2>/dev/null
	openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -subj "/CN=$host" \
		-keyout "$state/relay.key" -out "$state/relay.csr" 2>/dev/null
	openssl x509 -req -in "$state/relay.csr" -CA "$state/ca.pem" -CAkey "$state/ca.key" -CAcreateserial -days 30 \
		-extfile <(printf 'subjectAltName=DNS:%s\n' "$host") -out "$state/relay.pem" 2>/dev/null
	if command -v update-ca-certificates >/dev/null; then
		install -m 0644 "$state/ca.pem" /usr/local/share/ca-certificates/innkeeper-server-checks.crt
		update-ca-certificates >/dev/null 2>&1
	else
		install -m 0644 "$state/ca.pem" /etc/pki/ca-trust/source/anchors/innkeeper-server-checks.crt
		update-ca-trust
	fi
	grep -q " $host" /etc/hosts || echo "127.0.0.1 $host" >>/etc/hosts
	setsid python3 "$(dirname "$0")/relay.py" "$port" "$state/relay.pem" "$state/relay.key" "$user" "$password" "$state/emails" \
		>"$state/relay.log" 2>&1 </dev/null &
	echo $! >"$state/pid"

	# Etc/GMT-3 is three hours ahead of UTC.
	hour=$((12 - 10#$(date -u +%H)))
	if ((hour > 0)); then zone=Etc/GMT-$hour; elif ((hour < 0)); then zone=Etc/GMT+$((-hour)); fi
	mkdir -p "$drop_in"
	printf '[Service]\nEnvironment=TZ=%s\n' "$zone" >"$drop_in/server-checks.conf"
	say "a relay runs at $host:$port; for the control plane it will be noon ($zone)"
}

# check_mail ADDRESS SUBJECT TEXT... wants one email. What came up at the same
# moment is in it too: its subject says "and 1 more" then.
check_mail() {
	local address=$1 subject=$2 found=() text f has
	shift 2
	# Problems are looked for every 30 seconds, and an email is a job.
	for _ in $(seq 60); do
		found=()
		for f in "$state"/emails/*.txt; do
			[[ -f $f ]] || continue
			has=$(sed -n 's/^Subject: //p' "$f" | head -n 1)
			if [[ $has =~ ^(.*)\ and\ [0-9]+\ more$ ]]; then has=${BASH_REMATCH[1]}; fi
			if [[ $has == "$subject" ]] && grep -qxF "To: $address" "$f"; then found+=("$f"); fi
		done
		((${#found[@]} == 0)) || break
		sleep 1
	done
	if ((${#found[@]} != 1)); then
		fail "${#found[@]} emails to $address with the subject '$subject'; there are: $(grep -hE '^(To|Subject): ' "$state"/emails/*.txt | paste -sd' ')"
		return
	fi
	ok "$address got '$subject'"
	f=${found[0]}
	# One to a customer about a bill is from the host, and says so.
	[[ $* == *"From: "* ]] || set -- "From: Innkeeper <panel@innkeeper.test>" "$@"
	for text in "Auto-Submitted: auto-generated" "$@"; do
		if grep -qF -- "$text" "$f"; then ok "it has '$text'"; else fail "it has no '$text': $(<"$f")"; fi
	done
	if journalctl -q -b --no-pager 2>/dev/null | grep -qF -- "$password"; then fail "the relay's password is in the journal"; else ok "the relay's password is not in the journal"; fi
	f=$(cd / && runuser -u postgres -- pg_dump innkeeper | grep -cF -e "$password" -e "$(printf '%s' "$password" | base64)") || true
	if [[ $f == 0 ]]; then ok "nor in the database"; else fail "the relay's password is in the database, in $f lines"; fi
}

# check_line ADDRESS TEXT TEXT
check_line() {
	local f line
	for _ in $(seq 60); do
		for f in "$state"/emails/*.txt; do
			if [[ ! -f $f ]] || ! grep -qxF "To: $1" "$f"; then continue; fi
			line=$(grep -F -- "$2" "$f" | grep -F -- "$3" | head -n 1) || continue
			ok "$1 got '$(sed -n 's/^Subject: //p' "$f" | head -n 1)', with '$line'"
			return
		done
		sleep 1
	done
	fail "no email to $1 has a line with '$2' and '$3'; they are: $(grep -hE '^(To|Subject): |^- ' "$state"/emails/*.txt | paste -sd' ')"
}

case ${1:-} in
relay)
	(($# == 1)) || usage
	start_relay
	;;
mail)
	(($# >= 5)) || usage
	check_mail "${@:4}"
	;;
mail-line)
	(($# == 6)) || usage
	check_line "${@:4}"
	;;
*) usage ;;
esac

if ((failures > 0)); then
	printf '%d check(s) failed.\n' "$failures"
	exit 1
fi
