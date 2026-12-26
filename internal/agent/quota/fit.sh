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

# ik_alone DISK PROGRAM...: runs a program that writes to a disk, and keeps udev from
# reading the disk meanwhile. udev looks at a disk again whenever something was written
# to it. One that it finds half written loses its names for a moment, and systemd then
# starts the server without it.
ik_alone() {
	disk=$1
	shift
	if [ -b "$disk" ] && udevadm lock --help >/dev/null 2>&1; then
		udevadm lock --timeout=30 --device="$disk" "$@"
	else
		"$@"
	fi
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
	said=$(ik_alone "$1" e2fsck -p "$1" 2>&1)
	code=$?
	if [ $code -ge 4 ]; then
		# In one line, for the console.
		# shellcheck disable=SC2116,SC2086
		ik_say "e2fsck ended with $code: $(echo $said)"
		return 0
	fi
	if [ "$should" = on ]; then set -- "$1" -Q prjquota; else set -- "$1" -O ^quota; fi
	said=$(ik_alone "$1" tune2fs "$2" "$3" "$1" 2>&1)
	code=$?
	# It is mounted by its name next, which udev gives it again.
	udevadm trigger --action=change "$1" >/dev/null 2>&1
	udevadm settle --timeout=30 >/dev/null 2>&1
	if [ $code -ne 0 ]; then
		ik_say "tune2fs: $said"
		return 0
	fi
	echo "innkeeper-quota: turned $should on $1" >/dev/kmsg
}
