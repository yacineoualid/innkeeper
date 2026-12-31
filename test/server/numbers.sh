#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Gives the numbers of servers and projects something to show (ADR-0029), for
# the browser test of the server checks (docs/testing.md); account.sh runs it.
# Run it as root:
#
#   numbers.sh numbers-busy NAME UID
#       a program of the project's uses one processor for two and a half
#       minutes, so that at least one whole minute is measured
#   numbers.sh numbers-visits NAME UID DOMAIN
#       9 visits to a site that go well, two of them to www., 5 to pages that
#       are not there, and 4 over loopback, as Innkeeper's own checks come,
#       which must not count
#   numbers.sh numbers-page NAME UID ADDRESS HEADERS
#       a page of a site, asked for from outside with the headers of a browser:
#       one a line, in base64
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail
export LC_ALL=C.UTF-8 # sort, and messages, alike on every system

usage() {
	sed -n '8,17p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "numbers.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
action=$1 name=$2 uid=$3
pebble_root=/var/tmp/ik-server-checks/acme/root.pem
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage

case $action in
numbers-busy)
	systemd-run --quiet --collect --unit="ik-busy-$name" --slice="user-$uid.slice" --uid="$uid" --gid="$uid" \
		--property=RuntimeMaxSec=150 /bin/sh -c 'while :; do :; done'
	echo "ok    a program of $name uses a processor for 150 s"
	;;
numbers-visits)
	(($# == 4)) || usage
	domain=$4
	# visit WANT URL [ADDRESS]
	visit() {
		local got
		got=$(curl -sS --noproxy '*' --cacert "$pebble_root" --max-time 20 -o /dev/null -w '%{http_code}' \
			--resolve "*:443:${3:-$address}" "$2" 2>&1 || true)
		[[ $got == "$1" ]] || {
			echo "FAIL  $2 at ${3:-$address}: got '$got', want $1"
			exit 1
		}
	}
	address=$(getent ahostsv4 "$domain" | awk '{ print $1; exit }')
	for _ in 1 2 3 4 5 6 7; do visit 200 "https://$domain/"; done
	for _ in 1 2; do visit 308 "https://www.$domain/"; done
	for n in 1 2 3 4 5; do visit 404 "https://$domain/not-there-$n"; done
	for _ in 1 2 3 4; do visit 200 "https://$domain/" 127.0.0.1; done
	echo "ok    visits to $domain: 9 went well, 5 found nothing, and 4 were not from outside"
	;;
numbers-page)
	if (($# != 5)) || [[ ! $4 =~ ^https://([a-z0-9.-]+)/ ]]; then usage; fi
	domain=${BASH_REMATCH[1]}
	address=$(getent ahostsv4 "$domain" | awk '{ print $1; exit }')
	# The browser of the test comes through a tunnel, so to the server it is the server itself.
	got=$(base64 -d <<<"$5" | curl -sS --noproxy '*' --cacert "$pebble_root" --max-time 20 -o /dev/null \
		-w '%{http_code} %{content_type}' --resolve "*:443:$address" -H @- "$4" 2>&1 || true)
	[[ $got =~ ^(200\ text/html|304\ ) ]] || {
		echo "FAIL  $4 at $address: got '$got', want a page"
		exit 1
	}
	echo "ok    $4 for a browser: $got"
	;;
*) usage ;;
esac
