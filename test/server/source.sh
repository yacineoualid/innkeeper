#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# A made-up old server with cPanel (ADR-0063), for the browser test of the server checks
# (docs/testing.md); account.sh runs it as root. It is a copy of this system in a network
# namespace: with an SSH server, homes, and programs with the names of cPanel's that answer
# as its public documentation says (test/cpmove makes them). Nobody of the project has cPanel.
#
#   source.sh source-plant CPMOVE NAME DOMAIN [NAME DOMAIN]...   starts old.iktest with these accounts
#   source.sh source-let LINE              puts a line into authorized_keys of root's there
#   source.sh source-fingerprint           prints the fingerprint of its host key
#   source.sh source-later CPMOVE NAME DOMAIN...    there, some days go by
#   source.sh source-gone                  ends it
#
# Never run it on a server that matters.
set -euo pipefail
export LC_ALL=C.UTF-8

space=ik-source
ip=11.22.44.44
host=old.iktest
top=/var/lib/ik-server-checks/source
root=$top/root
usage() {
	sed -n '10,14p' "$0" >&2
	exit 2
}
[[ $EUID -eq 0 ]] || {
	echo "source.sh: run me as root" >&2
	exit 2
}
(($# >= 1)) || usage

end() {
	systemctl stop ik-source-sshd 2>/dev/null || true
	umount -R "$root" 2>/dev/null || true
	umount "$top" 2>/dev/null || true
	ip netns del "$space" 2>/dev/null || true
	sed -i '/ old\.iktest$/d' /etc/hosts
}
# copy makes a copy of this system that nothing here sees. Its files are in memory.
copy() {
	local d
	mkdir -p "$top"
	mount -t tmpfs -o size=4g,mode=0755 ik-source "$top"
	mkdir -p "$root" "$top"/{upper,work}
	mount -t overlay ik-source -o "lowerdir=/,upperdir=$top/upper,workdir=$top/work" "$root"
	for d in etc usr var; do
		if mountpoint -q "/$d"; then
			mkdir -p "$top/upper-$d" "$top/work-$d"
			mount -t overlay ik-source -o "lowerdir=/$d,upperdir=$top/upper-$d,workdir=$top/work-$d" "$root/$d"
		fi
	done
	mount -t proc ik-source "$root/proc"
	mount --rbind /dev "$root/dev"
	mount --make-rslave "$root/dev"
	for d in run home; do mount -t tmpfs -o size=4g,mode=755 ik-source "$root/$d"; done
	mount -t tmpfs -o mode=1777 ik-source "$root/tmp"
	mkdir -p "$root/run/sshd" "$root/home2"
}
network() {
	ip netns add "$space"
	ip link add ik-source0 type veth peer name eth0 netns "$space"
	ip addr add 11.22.44.1/24 dev ik-source0
	ip link set ik-source0 up
	ip -n "$space" addr add "$ip/24" dev eth0
	ip -n "$space" link set eth0 up
	ip -n "$space" link set lo up
	printf '%s %s\n' "$ip" "$host" >>/etc/hosts
}

case "$1" in
source-plant)
	(($# >= 4)) || usage
	end
	copy
	"$2" server "$root" now "${@:3}"
	rm -rf "$root/root/.ssh"
	install -d -m 0700 "$root/root/.ssh"
	rm -f "$root"/etc/ssh/old_*
	ssh-keygen -q -t ed25519 -N '' -f "$root/etc/ssh/old_ed25519"
	ssh-keygen -q -t rsa -N '' -f "$root/etc/ssh/old_rsa"
	cat >"$root/etc/ssh/old.conf" <<-C
		ListenAddress $ip
		HostKey /etc/ssh/old_rsa
		HostKey /etc/ssh/old_ed25519
		PermitRootLogin prohibit-password
		PasswordAuthentication no
		KbdInteractiveAuthentication no
		UsePAM no
		PidFile none
	C
	echo 'echo "Welcome to the old server"' >"$root/root/.bashrc" # some hosts have that
	network
	label=()
	if command -v getenforce >/dev/null && [[ $(getenforce) != Disabled ]]; then label=(-p SELinuxContext=system_u:system_r:unconfined_service_t:s0); fi
	systemd-run --quiet --collect --unit=ik-source-sshd "${label[@]}" -p "NetworkNamespacePath=/run/netns/$space" -p "RootDirectory=$root" \
		/bin/sh -c 'exec /usr/sbin/sshd -D -e -f /etc/ssh/old.conf'
	for _ in $(seq 50); do
		if timeout 1 bash -c "exec 3<>/dev/tcp/$ip/22" 2>/dev/null; then break; fi
		sleep 0.2
	done
	ssh-keyscan -t ed25519 "$ip" 2>/dev/null | grep -q ed25519 || {
		journalctl -u ik-source-sshd --no-pager | tail -20 >&2
		exit 1
	}
	echo "$host"
	;;
source-let)
	(($# == 2)) || usage
	printf '%s\n' "$2" >"$root/root/.ssh/authorized_keys"
	chmod 600 "$root/root/.ssh/authorized_keys"
	;;
source-fingerprint)
	chroot "$root" ssh-keygen -lf /etc/ssh/old_ed25519.pub
	;;
source-later)
	(($# >= 4)) || usage
	"$2" server "$root" later "${@:3}"
	;;
source-gone)
	end
	;;
*) usage ;;
esac
