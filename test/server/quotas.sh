#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Disk quotas on a disposable server (ADR-0031, docs/testing.md), in a virtual
# machine with a second, empty disk, as they change how the server starts. A
# restart belongs after each step that says so.
#
#   quotas.sh disk KIND      make the server one of its kind; then restart:
#                              as-is     as the image has it, without a restart
#                              home-ext4, home-xfs   /home on the second disk
#                              root-ext4, root-xfs   the whole system on it
#   quotas.sh set on|off     have the agent's own code prepare the server; then restart
#   quotas.sh expect on|off|without
#                            they are so, or off as the kernel that started has no
#                            module, and the server is as it should be
#   quotas.sh holds          a user is held to its space and its files, and cannot
#                            leave them from another user namespace
#   quotas.sh module away|back
#                            as if a kernel came without its quota module (Ubuntu);
#                            then restart
#
# QUOTA_TEST is internal/agent/quota's test program. Each check prints "ok" or
# "FAIL" with what it found; the script exits 1 when any fails.
set -euo pipefail

usage() {
	sed -n '9,22p' "$0" >&2
	exit 2
}
fails=0
ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	fails=$((fails + 1))
}
expect() { if [[ $2 == "$3" ]]; then ok "$1: $2"; else fail "$1: got '$2', want '$3'"; fi; }

[[ $EUID -eq 0 ]] || {
	echo "quotas.sh: run me as root" >&2
	exit 2
}
here=$(cd "$(dirname "$0")" && pwd)
q() { python3 "$here/../../spikes/quotas/quota.py" "$@"; }
program=${QUOTA_TEST:-$here/../../dist/tools/quota.test}

# spare: the second disk, which nothing uses
spare() {
	local d
	for d in /dev/vd[b-z]; do
		[[ -z $(blkid -p "$d" 2>/dev/null) && -z $(lsblk -nro MOUNTPOINT "$d" | tr -d '\n') ]] || continue
		echo "$d"
		return
	done
	echo "quotas.sh: this machine has no empty disk" >&2
	exit 2
}

make_disk() {
	local kind=$1 disk uuid new=/mnt/ik-new
	[[ $kind != as-is ]] || return 0
	disk=$(spare)
	"mkfs.${kind#*-}" -q "$disk"
	udevadm settle
	uuid=$(blkid -s UUID -o value "$disk")
	mkdir -p "$new"
	mount "$disk" "$new"
	case $kind in
	home-*)
		cp -a /home/. "$new/"
		echo "UUID=$uuid /home ${kind#*-} defaults 0 2" >>/etc/fstab
		if command -v restorecon >/dev/null; then restorecon -F "$new" || true; fi
		;;
	root-*)
		cp -ax / "$new/"
		sed -i -E "s#^[^ \t#]+([ \t]+/[ \t]+)[a-z0-9]+([ \t]+)[^ \t]+#UUID=$uuid\1${kind#*-}\2defaults#" "$new/etc/fstab"
		if command -v grubby >/dev/null; then
			grubby --update-kernel=ALL --args="root=UUID=$uuid"
		else
			sed -i -E "s#root=[^ ]+#root=UUID=$uuid#" /boot/grub/grub.cfg
		fi
		;;
	*) usage ;;
	esac
	umount "$new"
	ok "$kind: the second disk has it, $uuid"
}

# status: what the agent's code says, and does if it has to
status() {
	local out
	if ! out=$(INNKEEPER_TEST_SYSTEM=1 QUOTA_WANT=$1 "$program" -test.run '^TestRealServer$' -test.v 2>&1); then
		printf '%s\n' "$out" >&2
		return 1
	fi
	sed -n 's/^status: //p' <<<"$out"
}
field() { python3 -c 'import json, sys; print(json.load(sys.stdin).get(sys.argv[1]))' "$1"; }

case ${1:-} in
disk)
	(($# == 2)) || usage
	make_disk "$2"
	;;
set)
	(($# == 2)) || usage
	said=$(status "$2")
	echo "      $said"
	expect "it is ready for a restart" "$(field Restart <<<"$said")" True
	expect "nothing is in the way" "$(field Impossible <<<"$said")" ""
	expect "kernels without quotas" "$(field KernelsWithout <<<"$said")" None
	;;
expect)
	(($# == 2)) || usage
	echo "      $(findmnt -no SOURCE,FSTYPE,OPTIONS --target /home)"
	if [[ $2 == without ]]; then
		expect "what the start says" "$(cat /run/innkeeper-quota)" module
		dev=$(findmnt -no SOURCE --target /home)
		expect "the disk's quotas" "$(tune2fs -l "$dev" | grep -c '^Filesystem features:.* quota' || true)" 0
	else
		said=$(status "$2")
		echo "      $said"
		expect "quotas" "$(field On <<<"$said")" "$([[ $2 == on ]] && echo True || echo False)"
		expect "no other restart is needed" "$(field Restart <<<"$said")" False
	fi
	if touch /root/ik-written /home/ik-written; then ok "the disks can be written to"; else fail "a disk cannot be written to"; fi
	expect "failed units" "$(systemctl --failed --no-legend --plain | grep -v 'NetworkManager-wait-online\|systemd-networkd-wait-online' | awk '{print $1}' | tr '\n' ' ')" ""
	journalctl -k --no-pager -o cat | grep -i 'innkeeper-quota' | sed 's/^/      /' || true
	;;
holds)
	(($# == 1)) || usage
	id -u ik-a >/dev/null 2>&1 || useradd -m -u 199971 ik-a
	id -u ik-b >/dev/null 2>&1 || useradd -m -u 199972 ik-b
	mount=$(findmnt -no TARGET --target /home)
	as() { (cd / && setpriv --reuid="$1" --regid="$1" --clear-groups "${@:2}"); }
	install -m 0755 "$here/../../spikes/quotas/quota.py" /usr/local/bin/ik-quota.py
	q mark 199971 /home/ik-a >/dev/null
	q limit 199971 64 1000 "$mount"
	out=$(as 199971 python3 /usr/local/bin/ik-quota.py fill /home/ik-a/big 100)
	if [[ $out == "stopped after 6"* ]]; then ok "a limit of 64 MiB: $out"; else fail "a limit of 64 MiB: $out"; fi
	expect "another user" "$(as 199972 python3 /usr/local/bin/ik-quota.py fill /home/ik-b/big 100)" "wrote 100 MiB"
	rm -f /home/ik-a/big
	# shellcheck disable=SC2016 # it is for the other shell
	n=$(as 199971 bash -c 'n=0; while [ $n -lt 2000 ] && : >/home/ik-a/f$n; do n=$((n+1)); done 2>/dev/null; echo "$n"')
	if ((n > 900 && n <= 1000)); then ok "a limit of 1,000 files: $n"; else fail "a limit of 1,000 files: $n"; fi
	find /home/ik-a -name 'f*' -type f -delete
	as 199971 touch /home/ik-a/mine
	sysctl -qw kernel.apparmor_restrict_unprivileged_userns=0 2>/dev/null || true
	as 199971 unshare -U -r python3 /usr/local/bin/ik-quota.py move 0 /home/ik-a/mine >/dev/null 2>&1 || true
	expect "a file cannot leave from another user namespace" "$(q show /home/ik-a/mine | tr -d ' ')" 199971
	q limit 199971 0 0 "$mount"
	;;
module)
	(($# == 2)) || usage
	kept=/root/ik-quota-modules
	case $2 in
	away)
		for f in /lib/modules/*/kernel/fs/quota; do
			mkdir -p "$kept${f%/quota}"
			mv "$f" "$kept$f"
		done
		;;
	back) for f in "$kept"/lib/modules/*; do cp -a "$f/." "/lib/modules/${f##*/}/"; done ;;
	*) usage ;;
	esac
	depmod -a
	update-initramfs -u -k all >/dev/null
	ok "the module is $2"
	;;
*) usage ;;
esac
((fails == 0)) || {
	printf '%d check(s) failed.\n' "$fails"
	exit 1
}
