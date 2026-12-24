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
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail

usage() {
	sed -n '8,10p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "numbers.sh: run me as root" >&2
	exit 2
}
(($# == 3)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage

case $action in
numbers-busy)
	systemd-run --quiet --collect --unit="ik-busy-$name" --slice="user-$uid.slice" --uid="$uid" --gid="$uid" \
		--property=RuntimeMaxSec=150 /bin/sh -c 'while :; do :; done'
	echo "ok    a program of $name uses a processor for 150 s"
	;;
*) usage ;;
esac
