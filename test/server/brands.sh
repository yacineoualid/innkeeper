#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks a second brand beside the installation's own (ADR-0067), for the exit check of P3
# (docs/testing.md); account.sh runs it as root. HOST is the address of the brand's panel, FIRST
# that of the installation's own, and NAME and THEIRS what customers read there.
#
#   brands.sh brand-pages NAME UID HOST THEIRS FIRST OURS
#       every page for customers and visitors at HOST has the name THEIRS, its own colours and a
#       certificate, and nothing of FIRST or OURS; those at FIRST have nothing of THEIRS or HOST
#   brands.sh brand-pictures NAME UID HOST WORDS
#       the logo and the icon at HOST are PNG, and the WORDS that were in the uploaded file are not
#       in them
#   brands.sh brand-emails NAME UID ADDRESS SENDER HOST FIRST OURS NUMBER
#       at least NUMBER emails went to ADDRESS; each is from SENDER, and none has FIRST or OURS
#       anywhere, not even in its headers. Those with a link lead to HOST
#   brands.sh brand-attacks NAME UID HOST FIRST ADMIN ADDRESS
#       a session of one address is worth nothing at the other; a request cannot say at which it
#       is; ADMIN, who is on the staff, is nobody at HOST, and the customer ADDRESS nobody at
#       FIRST; a passkey is asked for in the name of HOST; no certificate for a name below it
#   brands.sh brand-stopped NAME UID SITE HOST FIRST
#       the page of the suspended SITE leads to HOST for reports, and has nothing of FIRST
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1 when any fails.
# Never run it on a server that matters.
set -euo pipefail
export LC_ALL=C.UTF-8

pebble_root=/var/tmp/ik-server-checks/acme/root.pem
emails=/var/lib/ik-server-checks/mail/emails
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
	sed -n '9,26p' "$0" >&2
	exit 2
}
[[ $EUID -eq 0 ]] || {
	echo "brands.sh: run me as root" >&2
	exit 2
}
(($# >= 4)) || usage
[[ $2 =~ ^[a-z][a-z0-9]*$ && $3 =~ ^[0-9]+$ ]] || usage
action=$1
shift 3

# hosts NAME...: all of them look like names of hosts
hosts() {
	local h
	for h in "$@"; do [[ $h =~ ^[a-z0-9.-]+$ ]] || usage; done
}
sql() { (cd / && runuser -u innkeeper -- psql -d innkeeper -X -qAt -v ON_ERROR_STOP=1 "$@"); }

# visit HOST PATH ARGS...: what a visitor gets, over the edge and with a certificate that holds
visit() {
	local host=$1 path=$2
	shift 2
	curl -sS --noproxy '*' --cacert "$pebble_root" --max-time 30 --resolve "$host:443:127.0.0.1" "$@" "https://$host$path"
}

# call HOST METHOD JSON ARGS...: the status, a blank and the answer of the panel
call() {
	local host=$1 method=$2 json=$3
	shift 3
	visit "$host" "/rpc/$method" -w '\n%{http_code}' -H 'Content-Type: application/json' -H 'Connect-Protocol-Version: 1' --data-binary "$json" "$@" |
		{ mapfile -t all; printf '%s %s\n' "${all[-1]}" "${all[*]:0:${#all[@]}-1}"; }
}

# has WHERE TEXT WORDS: whether the WORDS are there, in letters of any size
has() { grep -qiF -- "$3" <<<"$2" && fail "$1 has '$3': $(grep -iF -m 1 -- "$3" <<<"$2" | cut -c1-200)"; }

# session ADDRESS: signs somebody in who has that address, and prints the cookie's value. It is
# made here, as nobody can take a passkey along.
session() {
	local raw=$1 token hash n
	raw=$(mktemp)
	head -c 32 /dev/urandom >"$raw"
	token=$(basenc --base64url -w 0 "$raw" | tr -d '=')
	hash=$(sha256sum "$raw" | cut -d' ' -f1)
	unlink "$raw"
	n=$(sql -v address="$1" -v hash="$hash" <<-'SQL'
		INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, verified_at, expires_at, user_agent, ip_address)
		SELECT decode(:'hash', 'hex'), id, now(), now(), now(), now() + interval '10 minutes', 'brands.sh', '127.0.0.1'
		FROM users WHERE email = :'address' RETURNING 1
	SQL
	)
	[[ $n == 1 ]] || {
		echo "brands.sh: $1 has ${n:-no} account" >&2
		return 1
	}
	printf '%s' "$token"
}

case $action in
brand-pages)
	(($# == 4)) || usage
	hosts "$1" "$3"
	host=$1 theirs=$2 first=$3 ours=$4
	for path in / /sign-in /store /store/help /store/news /withdraw /cancel /report /pay/x /panel /status/; do
		got=$(visit "$host" "$path" -L -w '\n%{http_code} %{url_effective}') || {
			fail "$host$path does not answer"
			continue
		}
		last=${got##*$'\n'}
		[[ $last == "200 https://$host/"* ]] || fail "$host$path: $last"
		if grep -qF -- "$theirs" <<<"$got"; then ok "$host$path has the name $theirs"; else fail "$host$path has no '$theirs': ${got:0:300}"; fi
		has "$host$path" "$got" "$first" || true
		has "$host$path" "$got" "$ours" || true
		got=$(visit "$first" "$path" -L)
		has "$first$path" "$got" "$theirs" || true
		has "$first$path" "$got" "$host" || true
	done
	sheet() { visit "$1" / | grep -oE '/brand/color/[0-9A-F]{6}\.css' | head -n 1 || true; }
	a=$(sheet "$host") b=$(sheet "$first")
	if [[ -n $a && $a != "$b" ]] && visit "$host" "$a" | grep -q -- '--'; then ok "$host has colours of its own: $a"; else fail "$host has the colours '$a', and $first '$b'"; fi
	# The rules for what a page may load are the same at both.
	policy() { visit "$1" /store -o /dev/null -D - | tr -d '\r' | sed -n 's/^content-security-policy: //ip' | sed "s/'sha256-[^']*'/HASH/g; s/$1/HOST/g"; }
	expect "$host lets a page load what $first does" "$(policy "$host")" "$(policy "$first")"
	;;
brand-pictures)
	(($# == 2)) || usage
	hosts "$1"
	host=$1 words=$2 n=0 file=$(mktemp)
	while read -r path; do
		n=$((n + 1))
		visit "$host" "$path" -o "$file"
		expect "$path begins as PNG does" "$(head -c 8 "$file" | od -An -tx1 | tr -d ' \n')" 89504e470d0a1a0a
		if grep -qaF -- "$words" "$file"; then fail "$path has '$words' from the uploaded file"; else ok "$path has nothing of what else was in the file"; fi
	done < <(visit "$host" / | grep -oE '/brand/picture/[a-f0-9-]+\.png' | sort -u)
	unlink "$file"
	if ((n > 0)); then ok "$host shows $n pictures of its own"; else fail "$host shows no pictures of its own"; fi
	;;
brand-emails)
	(($# == 6)) || usage
	hosts "$3" "$4"
	[[ $6 =~ ^[0-9]+$ ]] || usage
	address=$1 sender=$2 host=$3 first=$4 ours=$5 want=$6 n=0 links=0
	mapfile -t all < <(grep -lxF "To: $address" "$emails"/*.txt)
	for f in "${all[@]}"; do
		n=$((n + 1))
		subject=$(sed -n 's/^Subject: //p' "$f" | head -n 1)
		expect "'$subject' is from" "$(sed -n 's/^From: //p' "$f" | head -n 1)" "$sender"
		# The text, and what went over the wire, with all headers and files.
		has "'$subject'" "$(<"$f")" "$first" || true
		has "'$subject'" "$(<"$f")" "$ours" || true
		has "'$subject', as it was sent," "$(<"${f%.txt}.eml")" "$first" || true
		if grep -qF "https://$host/" "$f"; then links=$((links + 1)); fi
	done
	if ((n >= want)); then ok "$n emails to $address, $links of them with links to $host"; else fail "$n emails to $address, want $want"; fi
	((links > 0)) || fail "no email to $address has a link to $host"
	;;
brand-attacks)
	(($# == 4)) || usage
	hosts "$1" "$2"
	host=$1 first=$2 admin=$3 customer=$4
	whoami=innkeeper.identity.v1.AuthService/GetCurrentUser
	staff=$(session "$admin") theirs=$(session "$customer")
	cookie=__Host-ik_session
	me() { call "$1" "$whoami" '{}' -H "Cookie: $cookie=$2" "${@:3}"; }
	expect "$admin is signed in at $first" "$(me "$first" "$staff" | cut -d' ' -f1)" 200
	expect "and with the same cookie nobody at $host" "$(me "$host" "$staff" | cut -d' ' -f1)" 401
	expect "$customer is signed in at $host" "$(me "$host" "$theirs" | cut -d' ' -f1)" 200
	expect "and with the same cookie nobody at $first" "$(me "$first" "$theirs" | cut -d' ' -f1)" 401
	# Saying that one is at the other address is no use.
	for header in "X-Forwarded-Host: $first" "Forwarded: host=$first" "X-Original-Host: $first" "X-Host: $first" "Origin: https://$first" "X-Innkeeper-Brand: $first"; do
		got=$(me "$host" "$staff" -H "$header" | cut -d' ' -f1)
		if [[ $got == 401 || $got == 403 ]]; then ok "nor with '$header': $got"; else fail "with '$header', $admin is at $host: $got"; fi
	done
	# Nor to shake hands for one name, and to ask for the other.
	got=$(me "$host" "$theirs" -H "Host: $first" | cut -d' ' -f1)
	if [[ $got == 401 || $got == 421 ]]; then ok "nor to ask $host for $first: $got"; else fail "who asks $host for $first, gets $got"; fi
	sql -c "DELETE FROM sessions WHERE user_agent = 'brands.sh'" >/dev/null

	# The way back in says the same about everybody, and helps only those who belong there.
	before=$(grep -lxF "To: $admin" "$emails"/*.txt | wc -l)
	a=$(call "$host" innkeeper.identity.v1.RecoveryService/RequestRecovery "{\"email\":\"$admin\"}")
	b=$(call "$host" innkeeper.identity.v1.RecoveryService/RequestRecovery '{"email":"nobody@nowhere.example"}')
	expect "at $host, $admin is told what a stranger is" "$a" "$b"
	[[ $a == 200* ]] || fail "the way back in at $host answers: $a"
	sleep 5
	expect "and gets no email" "$(grep -lxF "To: $admin" "$emails"/*.txt | wc -l)" "$before"

	got=$(call "$host" innkeeper.identity.v1.AuthService/BeginSignIn '{}')
	if [[ $got == 200* && $got == *"$host"* && $got != *"$first"* ]]; then ok "$host asks for a passkey of its own"; else fail "$host asks for: ${got:0:300}"; fi

	if visit "wrong.$host" / -o /dev/null 2>/dev/null; then fail "wrong.$host has a certificate and answers"; else ok "wrong.$host has no certificate"; fi
	;;
brand-stopped)
	(($# == 3)) || usage
	hosts "$1" "$2" "$3"
	site=$1 host=$2 first=$3
	leads() { got=$(visit "$site" / || true) && grep -qF "https://$host/report" <<<"$got"; }
	for _ in $(seq 30); do
		if leads; then break; fi
		sleep 1
	done
	if leads; then ok "the page of $site leads to $host for reports"; else fail "the page of $site has no link to $host/report: ${got:0:600}"; fi
	has "the page of $site" "$got" "$first" || true
	;;
*) usage ;;
esac
((failures == 0))
