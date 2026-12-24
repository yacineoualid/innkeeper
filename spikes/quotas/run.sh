#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Can a server's own root file system get project quotas with one restart, and
# do they hold? Runs as root on a throwaway server, a phase at a time, with a
# restart after each of those that say so. Prints Markdown.
#
#   run.sh facts     what the server has
#   run.sh prepare   make it ready; then restart
#   run.sh check     what holds
#   run.sh break     take the kernel's quota module away; then restart (ext4 on Ubuntu)
#   run.sh broken    did the server start all the same; then restart
#   run.sh off       turn the quotas off again; then restart
#   run.sh gone      are they off
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd)
q() { python3 "$here/quota.py" "$@" 2>&1; }
row() { printf '| %s | %s |\n' "$1" "${2//$'\n'/<br>}"; }
head2() { printf '\n#### %s\n\n| What | Result |\n|---|---|\n' "$1"; }

read -r root_dev root_type root_opts < <(findmnt -no SOURCE,FSTYPE,OPTIONS /)
# shellcheck disable=SC1091
. /etc/os-release
hooks=/etc/initramfs-tools
module() {
	if grep -q QFMT_V2=y "/boot/config-$1" 2>/dev/null; then echo "built in"; elif modinfo -k "$1" quota_v2 >/dev/null 2>&1; then echo yes; else echo no; fi
}

facts() {
	head2 "$PRETTY_NAME, as it comes"
	row "Kernel" "$(uname -r)"
	row "Root" "$root_dev, $root_type ($root_opts)"
	row "Command line" "$(cat /proc/cmdline)"
	row "Started with an initramfs" "$(if [[ -d /run/initramfs ]] || dmesg | grep -qi 'unpacking initramfs'; then echo yes; else echo no; fi)"
	local k
	for k in /lib/modules/*; do row "Quota module for ${k##*/}" "$(module "${k##*/}")"; done
	[[ $root_type != ext4 ]] || row "ext4's features" "$(dumpe2fs -h "$root_dev" 2>/dev/null | sed -n 's/^Filesystem features: *//p')"
	row "Turning them on while it runs" "$(if [[ $root_type == ext4 ]]; then tune2fs -Q prjquota "$root_dev" 2>&1 | tail -n 1; else mount -o remount,prjquota / 2>&1; findmnt -no OPTIONS /; fi)"
}

prepare() {
	head2 "Making it ready"
	mkdir -p /etc/ik-quota
	case $root_type in
	ext4)
		if [[ $(module "$(uname -r)") == no ]]; then
			local t0=$SECONDS
			apt-get update -q >/dev/null 2>&1
			row "Install the kernel's other modules" "$(DEBIAN_FRONTEND=noninteractive apt-get install -yq "linux-modules-extra-$(uname -r)" 2>&1 | tail -n 1) ($((SECONDS - t0)) s)"
		fi
		cat >"$hooks/hooks/ik-quota" <<'E'
#!/bin/sh
[ "$1" = prereqs ] && exit 0
. /usr/share/initramfs-tools/hook-functions
copy_exec /sbin/tune2fs /sbin
copy_exec /sbin/e2fsck /sbin
manual_add_modules quota_v2
mkdir -p "$DESTDIR/etc"
cp /etc/ik-quota/want "$DESTDIR/etc/ik-quota"
E
		# Before the root is mounted: the file system is made to fit this
		# kernel. Whatever goes wrong here, the server goes on starting.
		cat >"$hooks/scripts/local-premount/ik-quota" <<'E'
#!/bin/sh
[ "$1" = prereqs ] && exit 0
. /scripts/functions
dev=$(resolve_device "$ROOT")
want=$(cat /etc/ik-quota)
[ "$(blkid -o value -s TYPE "$dev")" = ext4 ] || exit 0
if modprobe quota_v2 2>/dev/null; then can=on; else can=off; fi
if tune2fs -l "$dev" | grep -q '^Filesystem features:.* quota'; then is=on; else is=off; fi
echo "ik-quota: want=$want can=$can is=$is" >/dev/kmsg
if [ "$want" = on ] && [ "$can" = on ]; then should=on; else should=off; fi
[ "$is" = "$should" ] && exit 0
e2fsck -p "$dev" >/dev/kmsg 2>&1
t0=$(cut -d. -f1 /proc/uptime)
if [ "$should" = on ]; then tune2fs -Q prjquota "$dev" >/dev/kmsg 2>&1; else tune2fs -O ^quota "$dev" >/dev/kmsg 2>&1; fi
echo "ik-quota: turned $should: $? after $(($(cut -d. -f1 /proc/uptime) - t0)) s" >/dev/kmsg
exit 0
E
		chmod 755 "$hooks/hooks/ik-quota" "$hooks/scripts/local-premount/ik-quota"
		echo on >/etc/ik-quota/want
		local t0=$SECONDS
		row "Build the initramfs again" "$(update-initramfs -u -k all 2>&1 | tail -n 2) ($((SECONDS - t0)) s)"
		;;
	xfs)
		row "Kernel's command line" "$(grubby --update-kernel=ALL --args=rootflags=prjquota 2>&1; grubby --info=DEFAULT | sed -n 's/^args=//p')"
		;;
	esac
	# A disk as servers have it: many files.
	local t0=$SECONDS
	python3 - <<'E'
import os
for d in range(2000):
    p = f"/var/ik-many/{d:04d}"
    os.makedirs(p)
    for f in range(200):
        open(f"{p}/{f}", "w").close()
E
	row "Files on the disk" "$(df --output=iused / | tail -n 1) (400,000 made in $((SECONDS - t0)) s)"
	systemd-analyze 2>/dev/null | head -n 1 >/etc/ik-quota/before
}

check() {
	head2 "After the restart"
	row "Root" "$root_type ($root_opts)"
	row "The start of the server, before" "$(cat /etc/ik-quota/before)"
	row "The start of the server, now" "$(systemd-analyze 2>/dev/null | head -n 1)"
	dmesg | grep -i 'ik-quota\|quota' | sed 's/^/    /' >/tmp/ik-dmesg
	row "The kernel says" "$(cut -c1-300 /tmp/ik-dmesg | head -n 12)"
	useradd -m -u 199971 ik-a 2>/dev/null
	useradd -m -u 199972 ik-b 2>/dev/null
	chmod 700 /home/ik-a /home/ik-b
	as() { setpriv --reuid="$1" --regid="$1" --clear-groups "${@:2}"; }
	cp "$here/quota.py" /usr/local/bin/ik-quota.py
	as 199971 python3 -c "
import os
os.makedirs('/home/ik-a/old/sub')
open('/home/ik-a/old/sub/file', 'wb').write(b'x' * (5 << 20))
os.symlink('/etc/passwd', '/home/ik-a/old/link')
os.mkfifo('/home/ik-a/old/pipe')"
	head2 "Do they hold"
	[[ $root_type != ext4 ]] || row "Have ext4 enforce them, while it runs" "$(q enforce /)"
	row "Mark a home that exists" "$(q mark 199971 /home/ik-a)"
	row "Limit it to 64 MiB and 1,000 files" "$(q limit 199971 64 1000 / && echo yes)"
	row "What it uses" "$(q use 199971 /)"
	row "A new file has the mark" "$(as 199971 touch /home/ik-a/new; q show /home/ik-a/new)"
	row "Its owner writes 100 MiB" "$(as 199971 python3 /usr/local/bin/ik-quota.py fill /home/ik-a/big 100)"
	row "What it uses" "$(q use 199971 /)"
	row "Another project writes 100 MiB" "$(as 199972 python3 /usr/local/bin/ik-quota.py fill /home/ik-b/big 100)"
	row "Root writes into the home" "$(q fill /home/ik-a/root 10)"
	rm -f /home/ik-a/root
	# shellcheck disable=SC2016 # it is for the other shell
	row "Its owner makes 2,000 files" "$(as 199971 bash -c 'rm -f /home/ik-a/big; n=0; while [ $n -lt 2000 ] && : >/home/ik-a/f$n; do n=$((n+1)); done; echo "$n"; rm -f /home/ik-a/f*' 2>&1 | tail -n 2)"
	head2 "Ways out for a project"
	# Ubuntu allows user namespaces to programs with a profile only, as ik-cage has.
	sysctl -qw kernel.apparmor_restrict_unprivileged_userns=0 2>/dev/null || true
	row "Give a file another mark, as its owner" "$(as 199971 python3 /usr/local/bin/ik-quota.py move 0 /home/ik-a/new; q show /home/ik-a/new)"
	q move 199971 /home/ik-a/new >/dev/null
	row "The same in a user namespace, as in the cage" "$(as 199971 unshare -U -r python3 /usr/local/bin/ik-quota.py move 0 /home/ik-a/new 2>&1 | tail -n 1; q show /home/ik-a/new)"
	row "A folder that does not inherit, in a user namespace" "$(as 199971 unshare -U -r python3 - 2>&1 <<'E' | tail -n 1
import fcntl, os, struct
os.makedirs('/home/ik-a/free', exist_ok=True)
fd = os.open('/home/ik-a/free', os.O_RDONLY)
a = list(struct.unpack('IIIII8s', fcntl.ioctl(fd, 0x801C581F, bytes(28))))
a[0] &= ~0x200
fcntl.ioctl(fd, 0x401C5820, struct.pack('IIIII8s', *a))
print('done')
E
q show /home/ik-a/free)"
	row "Move a file in from an unmarked folder" "$(mkdir -p /var/tmp/ik-out && chown 199971 /var/tmp/ik-out && as 199971 bash -c 'echo x >/var/tmp/ik-out/f && mv /var/tmp/ik-out/f /home/ik-a/moved && echo moved' 2>&1; q show /home/ik-a/moved)"
	row "Write outside the home, such as /var/tmp" "$(as 199971 python3 /usr/local/bin/ik-quota.py fill /var/tmp/ik-out/big 10; rm -rf /var/tmp/ik-out)"
	if command -v getenforce >/dev/null; then row "SELinux" "$(getenforce)"; fi
}

case ${1:-} in
facts | prepare | check) "$1" ;;
break)
	head2 "A kernel without the module"
	echo "blacklist quota_v2" >/etc/modprobe.d/ik-quota.conf
	find /lib/modules -name 'quota_v2.ko*' -exec mv {} {}.away \;
	depmod -a
	row "Build the initramfs again" "$(update-initramfs -u -k all 2>&1 | tail -n 1)"
	row "The module" "$(module "$(uname -r)")"
	;;
broken | gone)
	head2 "After that restart"
	row "Root" "$root_type ($root_opts)"
	row "Root can be written to" "$(touch /etc/ik-quota/x && echo yes)"
	row "The kernel says" "$(dmesg | grep -i 'ik-quota' | cut -c1-200)"
	row "What the project uses" "$(q use 199971 /)"
	if [[ $1 == broken ]]; then
		find /lib/modules -name 'quota_v2.ko*.away' | while read -r f; do mv "$f" "${f%.away}"; done
		rm -f /etc/modprobe.d/ik-quota.conf
		depmod -a
		update-initramfs -u -k all >/dev/null 2>&1
	fi
	;;
off)
	head2 "Turning them off"
	if [[ $root_type == ext4 ]]; then
		echo off >/etc/ik-quota/want
		update-initramfs -u -k all >/dev/null 2>&1
	else
		grubby --update-kernel=ALL --remove-args=rootflags=prjquota
	fi
	row "Asked for" yes
	;;
*) sed -n '8,14p' "$0" >&2; exit 2 ;;
esac
