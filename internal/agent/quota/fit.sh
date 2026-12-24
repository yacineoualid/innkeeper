#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Written by innkeeper-agent (ADR-0031, decision 3). Changes here are
# overwritten.
#
# Has an ext4 file system fit the kernel that starts, before it is mounted:
# quotas on if they are wanted and this kernel can do them, and off otherwise.
# A kernel that cannot do them could not write to the file system. Whatever goes
# wrong here, the server goes on starting.
ik_want=@WANT@

ik_say() {
	echo "innkeeper-quota: $*" >/dev/kmsg
	echo "$*" >/run/innkeeper-quota
}

ik_fit() {
	tune2fs -l "$1" >/dev/null 2>&1 || return 0 # it is not ext4
	is=off should=off can=off
	if tune2fs -l "$1" | grep -q -e '^Filesystem features:.* quota ' -e '^Filesystem features:.* quota$'; then is=on; fi
	# modprobe also knows what is built into the kernel.
	if modprobe quota_v2 >/dev/null 2>&1; then can=on; fi
	if [ "$ik_want$can" = onon ]; then should=on; fi
	rm -f /run/innkeeper-quota
	if [ "$ik_want$can" = onoff ]; then ik_say module; fi
	if [ "$is" = "$should" ]; then return 0; fi
	e2fsck -p "$1" >/dev/kmsg 2>&1
	if [ $? -ge 4 ]; then
		ik_say "e2fsck found errors on $1"
		return 0
	fi
	if [ "$should" = on ]; then said=$(tune2fs -Q prjquota "$1" 2>&1); else said=$(tune2fs -O ^quota "$1" 2>&1); fi || {
		ik_say "tune2fs: $said"
		return 0
	}
	echo "innkeeper-quota: turned $should on $1" >/dev/kmsg
}
