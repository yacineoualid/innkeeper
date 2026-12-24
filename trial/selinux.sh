#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# A trial: which sandbox without the rest of the server does SELinux allow?
set -uo pipefail
semodule -DB # show what is denied silently
try() {
	local name=$1 since
	shift
	since=$(date '+%H:%M:%S')
	sleep 1
	printf '\n== %s\n' "$name"
	if systemd-run --quiet --wait --pipe -p SELinuxContext=-system_u:system_r:unconfined_service_t:s0 -p NoNewPrivileges=yes "$@" /usr/bin/bash -c 'id -Z; ls -Z /etc /usr/bin | head -4; cat /etc/hosts | head -1' 2>&1 | head -8; then :; fi
	journalctl --since "$since" --no-pager -o cat 2>/dev/null | grep -i "namespac\|denied\|mount point" | head -3
	ausearch -m AVC,USER_AVC,SELINUX_ERR -ts "$since" -i 2>/dev/null | grep '^type=AVC' | sed 's/.*avc: *//' | sort | uniq -c | head -12
}
libs="/usr/lib /usr/lib64 /lib64 /lib"
try "files as mount points" -p TemporaryFileSystem=/:ro -p "BindReadOnlyPaths=/usr/bin $libs /etc/hosts"
mkdir -p /var/lib/ik-trial/etc/ssl /var/lib/ik-trial/etc/pki
cp /etc/hosts /etc/resolv.conf /etc/nsswitch.conf /var/lib/ik-trial/etc/
try "folders only" -p TemporaryFileSystem=/:ro -p "BindReadOnlyPaths=/usr/bin $libs /var/lib/ik-trial/etc:/etc /etc/ssl /etc/pki"
try "one program as a file" -p TemporaryFileSystem=/:ro -p "BindReadOnlyPaths=/usr/bin/bash /usr/bin/ls $libs"
printf '(allow init_t tmpfs_t (file (create getattr open write setattr mounton relabelfrom relabelto)))\n' >/tmp/ik-trial.cil
semodule -i /tmp/ik-trial.cil && try "files, with a rule" -p TemporaryFileSystem=/:ro -p "BindReadOnlyPaths=/usr/bin $libs /etc/hosts"
sesearch --allow -s init_t -t tmpfs_t -c file 2>/dev/null
systemctl --version | head -1
rpm -q selinux-policy
