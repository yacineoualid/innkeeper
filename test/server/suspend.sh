#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Looks at a project that somebody suspended (ADR-0044), for the browser test of the
# server checks (docs/testing.md); account.sh runs it. Run it as root:
#
#   suspend.sh suspended NAME UID SITE-DOMAIN WORDS
#       nothing runs as the project, and nothing begins again within some seconds;
#       nobody can sign in as it; its site says that it is not available, and nothing
#       of why, which has the WORDS
#   suspend.sh resumed NAME UID SITE-DOMAIN
#       all of that is over
#
# What its mailboxes do is in post.sh. Each check prints "ok" or "FAIL" with what it
# found; the script exits 1 when any fails.
set -euo pipefail
export LC_ALL=C.UTF-8 # sort, and messages, alike on every system

pebble_root=/var/tmp/ik-server-checks/acme/root.pem
failures=0

ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
usage() {
	sed -n '7,13p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "suspend.sh: run me as root" >&2
	exit 2
}
(($# >= 4)) || usage
action=$1 name=$2 uid=$3 domain=$4
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage

# running: the programs in the project's slice, where those of its containers are too,
# and any of its user's outside it.
running() {
	local pids
	pids=$({
		find "/sys/fs/cgroup/user.slice/user-$uid.slice" -name cgroup.procs -exec cat {} + 2>/dev/null || true
		pgrep -u "$uid" || true
	} | sort -nu)
	[[ -n $pids ]] || return 0
	ps -o pid=,args= -p "$(paste -sd, <<<"$pids")" | cut -c1-120 || true
}

# page: the status of the site and what it says.
page() {
	curl -sS --noproxy '*' --cacert "$pebble_root" --max-time 20 -w '\n%{http_code}' --resolve "$domain:443:127.0.0.1" "https://$domain/" 2>&1 || true
}

keys() { grep -c '^[^#]*ssh-' "/etc/innkeeper/ssh/authorized_keys/$name" 2>/dev/null || true; }

within() {
	local until=$((SECONDS + $1))
	shift
	until "$@"; do
		((SECONDS < until)) || return 1
		sleep 1
	done
}

case $action in
suspended)
	(($# == 5)) || usage
	words=$5
	nothing_runs() { [[ -z $(running) ]]; }
	# The staff's page says "Suspended" once all that ran was ended.
	if within 10 nothing_runs; then ok "nothing runs as $name"; else fail "these run as $name: $(running)"; fi
	# What starts by itself again does so within seconds.
	for _ in $(seq 15); do
		sleep 1
		nothing_runs || break
	done
	if nothing_runs; then ok "nor did anything begin again"; else fail "these began again: $(running)"; fi
	got=$(keys)
	if [[ ${got:-0} == 0 ]]; then ok "no key signs in as $name"; else fail "$got keys sign in as $name"; fi
	got=$(page)
	if [[ $got == *"This site is not available"*$'\n503' ]]; then ok "https://$domain/ says that it is not available, with the status 503"; else fail "https://$domain/ says: ${got: -200}"; fi
	if [[ $got != *"$words"* ]]; then ok "and not why"; else fail "https://$domain/ says why"; fi
	;;
resumed)
	(($# == 4)) || usage
	well() { [[ $(page) == *$'\n200' ]]; }
	if within 90 well; then ok "https://$domain/ answers again"; else
		got=$(page)
		fail "https://$domain/ says: ${got: -200}"
	fi
	if [[ -n $(running) ]]; then ok "$(running | wc -l) programs run as $name"; else fail "nothing runs as $name"; fi
	;;
*) usage ;;
esac

if ((failures > 0)); then
	printf '%d check(s) failed.\n' "$failures"
	exit 1
fi
