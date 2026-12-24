#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# A trial: which sandbox without the rest of the server does SELinux allow?
set -uo pipefail
semodule -DB # show what is denied silently
libs="/usr/lib /usr/lib64"
n=0
try() {
	local name=$1 from
	shift
	n=$((n + 1))
	from=$(wc -l </var/log/audit/audit.log)
	printf '\n== %s (SELinux %s)\n' "$name" "$(getenforce)"
	systemd-run --quiet --wait --pipe --unit="ik-try-$n" "$@" 2>&1 | head -8
	journalctl -u "ik-try-$n" --no-pager -o cat | head -6
	sleep 1
	tail -n +$((from + 1)) /var/log/audit/audit.log | grep 'avc:' | grep -v 'comm="\(sshd\|ausearch\)' |
		sed 's/.*avc: *//; s/pid=[0-9]* //; s/ino=[0-9]* //' | sort | uniq -c | head -15
	tail -n +$((from + 1)) /var/log/audit/audit.log | grep -E 'type=(SELINUX_ERR|USER_AVC)' | head -3
}
base=(-p SELinuxContext=-system_u:system_r:unconfined_service_t:s0 -p NoNewPrivileges=yes -p TemporaryFileSystem=/:ro)
show=(/usr/bin/bash -c 'id -Z; ls -dZ /etc /usr/bin/bash; head -1 /etc/hosts')
mkdir -p /var/lib/ik-trial/etc/ssl /var/lib/ik-trial/etc/pki
cp /etc/hosts /etc/resolv.conf /etc/nsswitch.conf /var/lib/ik-trial/etc/
file=(-p "BindReadOnlyPaths=/usr/bin $libs /etc/hosts")
links=(-p "BindReadOnlyPaths=/usr/bin /usr/lib:/lib /usr/lib64:/lib64 $libs")
try "a file" "${base[@]}" "${links[@]}" "${file[@]}" "${show[@]}"
setenforce 0
try "a file" "${base[@]}" "${links[@]}" "${file[@]}" "${show[@]}"
setenforce 1
try "folders only" "${base[@]}" "${links[@]}" -p "BindReadOnlyPaths=/var/lib/ik-trial/etc:/etc /etc/ssl /etc/pki" "${show[@]}"
try "a file, no TemporaryFileSystem" -p "BindReadOnlyPaths=/etc/hosts:/etc/ik-hosts" "${show[@]}"
try "a file in a folder's TemporaryFileSystem" -p TemporaryFileSystem=/srv -p "BindReadOnlyPaths=/etc/hosts:/srv/hosts" /usr/bin/ls -Z /srv
matchpathcon /run/systemd/unit-root/etc/hosts /etc/hosts
