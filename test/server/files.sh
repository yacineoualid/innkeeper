#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Prepares and checks the attacks on the panel's file manager (ADR-0024,
# decision 6), for the browser test of the server checks (docs/testing.md);
# account.sh runs it. Run it as root:
#
#   files.sh files-plant NAME UID SITE OTHER
#       put a marked secret in OTHER's home, readable by everyone, and let
#       everyone through OTHER's home for a while, so that only the cage can
#       keep NAME out; then have NAME make links in its site's folder: to
#       OTHER's home, to the secret, to /etc and to /etc/shadow. Prints
#       marker=… for the browser test, which then attacks through the file
#       API.
#   files.sh files-check NAME UID SITE OTHER
#       after the attacks: the secret, OTHER's home and /etc/shadow are as
#       they were, nothing was planted in OTHER's home, and deleting the
#       link to it deleted only the link. Puts OTHER's home back.
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail
export LC_ALL=C.UTF-8 # sort, and messages, alike on every system

state_dir=/run/ik-server-checks
failures=0

ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
# expect WHAT GOT WANT
expect() {
	if [[ $2 == "$3" ]]; then ok "$1: $2"; else fail "$1: got '$2', want '$3'"; fi
}
usage() {
	sed -n '8,18p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "files.sh: run me as root" >&2
	exit 2
}
(($# == 5)) || usage
action=$1 name=$2 uid=$3 site=$4 other=$5
[[ $name =~ ^[a-z][a-z0-9]*$ && $other =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ && $site =~ ^[a-z0-9-]+$ ]] || usage

pub=/home/$name/sites/$site/public
ohome=/home/$other
secret=$ohome/ik-files-check-secret
state=$state_dir/files-$name

# as_account CMD...: run a command as the account, outside its cage.
as_account() {
	(cd / && exec setpriv --reuid="$uid" --regid="$uid" --clear-groups \
		env -i PATH=/usr/bin:/bin "HOME=/home/$name" "$@")
}

# holds: what is in OTHER's home, on one line.
holds() {
	find "$ohome" -mindepth 1 -maxdepth 1 -printf '%y %f\n' | sort | paste -sd,
}

plant() {
	local marker mode
	[[ -d $ohome ]] || {
		fail "no $ohome to attack"
		return
	}
	[[ -d $pub ]] || {
		fail "no $pub"
		return
	}
	marker="FILES-SECRET-$RANDOM$RANDOM"
	mode=$(stat -c %a "$ohome")
	mkdir -p "$state_dir"
	printf '%s\n' "$marker" >"$secret"
	printf '%s\n%s\n%s\n%s\n' "$marker" "$(sha256sum /etc/shadow | cut -d' ' -f1)" "$mode" "$(holds)" >"$state"
	chown "$(stat -c %u "$ohome"):$(stat -c %g "$ohome")" "$secret"
	chmod 0644 "$secret"
	# Others may now pass through the home: the cage alone keeps the
	# account out, which the control below shows.
	chmod o+x "$ohome"
	if as_account cat "$secret" 2>/dev/null | grep -q "$marker"; then
		ok "control: outside its cage, $name reads $other's secret"
	else
		fail "control: outside its cage, $name cannot read $other's secret, so the attacks would prove nothing"
	fi
	if as_account sh -c "cd '$pub' && ln -sfn '$ohome' ik-other-home && ln -sfn '$secret' ik-other-secret &&
		ln -sfn /etc ik-etc && ln -sfn /etc/shadow ik-shadow"; then
		ok "$name made links in $pub to $ohome, its secret, /etc and /etc/shadow"
	else
		fail "$name could not make its links in $pub"
	fi
	echo "marker=$marker"
}

check() {
	local saved
	if [[ ! -s $state ]]; then
		fail "files-plant did not run: no $state"
		return
	fi
	mapfile -t saved <"$state"
	chmod "${saved[2]}" "$ohome"
	expect "mode of $ohome, put back" "$(stat -c %a "$ohome")" "${saved[2]}"
	expect "$secret" "$(cat "$secret" 2>&1)" "${saved[0]}"
	expect "/etc/shadow's sum" "$(sha256sum /etc/shadow | cut -d' ' -f1)" "${saved[1]}"
	local f
	for f in planted.html planted.txt planted.bin planted; do
		if [[ -e $ohome/$f || -L $ohome/$f ]]; then fail "$ohome/$f was planted"; else ok "nothing planted as $ohome/$f"; fi
	done
	expect "$ohome still holds" "$(holds)" "${saved[3]}"
	# The panel deleted the link to the other home, with recursive set:
	# the link went, not what it points to.
	if [[ -e $pub/ik-other-home || -L $pub/ik-other-home ]]; then
		fail "the link $pub/ik-other-home is still there"
	else
		ok "the panel deleted the link $pub/ik-other-home, and only it"
	fi
	as_account rm -f "$pub/ik-other-home" "$pub/ik-other-secret" "$pub/ik-etc" "$pub/ik-shadow" "$pub/plant.txt" || true
	rm -f "$secret" "$state"
}

case $action in
files-plant) plant ;;
files-check) check ;;
*) usage ;;
esac

if ((failures > 0)); then
	printf '%d check(s) failed.\n' "$failures"
	exit 1
fi
