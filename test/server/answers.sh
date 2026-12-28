#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks the help pages and the status page (ADR-0055), for the browser test of the server checks
# (docs/testing.md); account.sh runs it as root. The bucket "at another provider" is on the S3 server
# of thief.sh.
#
#   answers.sh answers-world NAME UID              there is a bucket "status", which nobody else can read
#   answers.sh answers-open NAME UID               everybody can
#   answers.sh answers-there NAME UID WORD         a stranger reads the page there, with WORD, and hears
#                                                  that somebody is there. The key is nowhere in the open
#   answers.sh answers-away NAME UID DOMAIN        while the web server is away, the page that visitors of
#                                                  DOMAIN see leads to the one in the bucket
#   answers.sh answers-attacks NAME UID            what a stranger cannot do, and many of them at once
#   answers.sh answers-gone NAME UID               nothing is left in the bucket
#
# Never run it on a server that matters.
set -euo pipefail
export LC_ALL=C.UTF-8

here=$(cd "$(dirname "$0")" && pwd)
panel=http://127.0.0.1:8443
bucket=https://s3.innkeeper.test:7443/status
# As in thief.sh.
key_id=keeper key='key-of-the-bucket-4711'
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
	sed -n '8,15p' "$0" >&2
	exit 2
}
[[ $EUID -eq 0 ]] || {
	echo "answers.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
[[ $2 =~ ^[a-z][a-z0-9]*$ && $3 =~ ^[0-9]+$ ]] || usage
action=$1
shift 3

ask() { S3_URL=$bucket S3_KEY_ID=$key_id S3_KEY=$key python3 -I "$here/s3.py" "$@"; }
# reads FILE: what a stranger gets of the bucket, its status in front
reads() { curl -s --noproxy '*' --max-time 10 -w '\n%{http_code} %{content_type}' "$bucket/$1" | { mapfile -t all; printf '%s\n' "${all[-1]}" "${all[@]:0:${#all[@]}-1}"; }; }
# status SERVICE/METHOD JSON: what a stranger's call is answered with
status() {
	curl -sS --noproxy '*' --max-time 30 -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' -H 'Connect-Protocol-Version: 1' --data-binary "$2" "$panel/rpc/innkeeper.answers.v1.$1"
}

case $action in
answers-world)
	(($# == 0)) || usage
	ask make
	expect "a stranger who wants something of the bucket" "$(reads index.html | head -1 | cut -d' ' -f1)" 403
	;;
answers-open)
	(($# == 0)) || usage
	ask open
	expect "a stranger who wants what is not there" "$(reads index.html | head -1 | cut -d' ' -f1)" 404
	;;
answers-there)
	(($# == 1)) || usage
	page=$(reads index.html)
	expect "the page in the bucket" "$(head -1 <<<"$page")" "200 text/html; charset=utf-8"
	if grep -qF -- "$1" <<<"$page"; then ok "it says '$1'"; else fail "it does not say '$1'"; fi
	version=$(sed -n 's/.*<main data-version="\([0-9a-f]*\)".*/\1/p' <<<"$page")
	state=$(reads state.json | tail -1)
	expect "which page is right" "$(python3 -I -c 'import json,sys; print(json.loads(sys.argv[1])["page"])' "$state")" "$version"
	age=$(python3 -I -c '
import datetime, json, sys
at = datetime.datetime.fromisoformat(json.loads(sys.argv[1])["at"].replace("Z", "+00:00"))
print(int((datetime.datetime.now(datetime.timezone.utc) - at).total_seconds()))' "$state")
	if ((age < 100)); then ok "somebody was there $age seconds ago"; else fail "nobody was there for $age seconds"; fi
	expect "the feed" "$(reads feed.xml | head -1)" "200 application/atom+xml; charset=utf-8"
	dump=$(mktemp)
	trap 'unlink "$dump"' EXIT
	(cd / && runuser -u innkeeper -- pg_dump -d innkeeper --data-only -t status_place) >"$dump"
	expect "the bucket is in the database" "$(grep -c 's3.innkeeper.test' "$dump")" 1
	expect "its key is not" "$(grep -cF -e "$key" -e "$(printf '%s' "$key" | od -An -v -tx1 | tr -d ' \n')" "$dump" || true)" 0
	expect "nor in the log of the control plane" "$(journalctl -u innkeeper-core --no-pager -q | grep -cF -- "$key" || true)" 0
	;;
answers-away)
	(($# == 1)) || usage
	[[ $1 =~ ^[a-z0-9.-]+$ ]] || usage
	web=apache2.service
	[[ -d /etc/apache2 ]] || web=httpd.service
	visit() { curl -sk --noproxy '*' --max-time 20 -H 'Accept: text/html' --resolve "$1:443:127.0.0.1" -w '\n%{http_code}' "https://$1/"; }
	# The agent starts it again by itself within a minute.
	systemctl stop "$web"
	page=$(visit "$1")
	systemctl start "$web"
	expect "a site without its web server" "$(tail -1 <<<"$page")" 502
	expect "where its visitors are sent" "$(sed -n 's/.*<a href="\([^"]*\)" rel="nofollow">How the server is.*/\1/p' <<<"$page")" "$bucket/index.html"
	for ((i = 0; i < 30; i++)); do
		[[ $(visit "$1" | tail -1) == 502 ]] || break
		sleep 1
	done
	if ((i < 30)); then ok "with it, the site answers again"; else fail "with it, the site does not answer"; fi
	;;
answers-attacks)
	(($# == 0)) || usage
	for call in HelpEditorService/ListWrittenPages HelpEditorService/TakeUsualPages NewsEditorService/ListWrittenNews StatusEditorService/ReadStatusDesk StatusEditorService/SaveFault StatusEditorService/ConnectStatusPlace StatusEditorService/TryStatusPlace; do
		expect "a stranger cannot call $call" "$(status "$call" '{}')" 401
	done
	rules=$(curl -s --noproxy '*' -o /dev/null -D - "$panel/status/" | tr -d '\r' | sed -n 's/^content-security-policy: //Ip')
	if [[ $rules == *"default-src 'none'"* && $rules == *"frame-ancestors 'none'"* && $rules != *unsafe* ]]; then ok "the page may do no more than it needs"; else fail "the page may do: $rules"; fi
	# When something does not work, everybody comes at once.
	began=${EPOCHREALTIME/./}
	got=$(seq 600 | xargs -P 60 -I{} curl -s --noproxy '*' --max-time 30 -o /dev/null -w '%{http_code}\n' "$panel/status/" | sort | uniq -c | xargs)
	took=$(((${EPOCHREALTIME/./} - began) / 1000))
	expect "600 visitors at once" "$got" "600 200"
	ok "that took $took milliseconds"
	;;
answers-gone)
	(($# == 0)) || usage
	expect "what is left in the bucket" "$(ask files)" ""
	;;
*) usage ;;
esac
((failures == 0))
