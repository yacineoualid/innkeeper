#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# A virtual machine for the server checks (docs/testing.md), as new as a rented
# server, on a Linux machine with KVM, such as a GitHub runner. Needs QEMU,
# qemu-img, cloud-localds (cloud-image-utils), curl and OpenSSH.
#
#   vm.sh boot              download the cloud image, start the machine, wait for SSH
#   vm.sh ssh COMMAND...    run a command in the machine as root: a line for its
#                           shell, or a program and its arguments as they are
#   vm.sh push DIR [NAME]   copy DIR (a checkout with its dist folder) to /root/ik,
#                           or to /root/NAME
#   vm.sh pull PATH DIR     copy a path out of the machine into DIR
#   vm.sh tunnel PORT [TO]  forward 127.0.0.1:PORT to the machine's localhost:TO, or PORT
#   vm.sh restart           restart the machine, wait for it, and open the tunnels again
#   vm.sh back              the same for a machine that somebody else restarts
#   vm.sh stop              stop the machine
#
# VM_OS is the system: almalinux (9, the default) or ubuntu (24.04), each from
# the latest of its makers' own cloud images, checked against the checksums next
# to it. VM_DIR is the working directory (default /var/tmp/ik-vm). VM_MEMORY
# (MiB, default 4096) and VM_CPUS (default 2) size the machine. VM_SSH_PORT
# (default 2222) is where it answers here. With VM_LINK=MAC, it has another network
# card with that address, on a network that all such machines here share.
set -euo pipefail

dir=${VM_DIR:-/var/tmp/ik-vm}
os=${VM_OS:-almalinux}
ssh_port=${VM_SSH_PORT:-2222}

say() { printf 'vm.sh: %s\n' "$*" >&2; }
die() {
	say "$*"
	exit 1
}
usage() {
	sed -n '8,16p' "$0" >&2
	exit 2
}
case $os in
almalinux)
	image_url=https://repo.almalinux.org/almalinux/9/cloud/x86_64/images/AlmaLinux-9-GenericCloud-latest.x86_64.qcow2
	sums=CHECKSUM
	;;
ubuntu)
	image_url=https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-amd64.img
	sums=SHA256SUMS
	;;
*) die "VM_OS is $os, not almalinux or ubuntu" ;;
esac
vm_ssh() { ssh -F "$dir/ssh_config" vm "$@"; }

boot() {
	[[ -w /dev/kvm ]] || die "/dev/kvm is missing or not writable: this machine cannot run the virtual machine"
	mkdir -p "$dir"
	local base=$dir/base.qcow2
	if [[ ! -f $base ]]; then
		say "Downloading $image_url"
		# --retry alone gives up at once where nobody answers.
		local again=(--retry 6 --retry-all-errors --retry-max-time 300)
		curl -fsSL --proto '=https' "${again[@]}" -o "$base.part" "$image_url"
		curl -fsSL --proto '=https' "${again[@]}" -o "$dir/$sums" "${image_url%/*}/$sums"
		local sum
		sum=$(sha256sum "$base.part" | cut -d' ' -f1)
		grep -q "$sum" "$dir/$sums" || die "the image's SHA-256 $sum is not in ${image_url%/*}/$sums"
		say "Checked the image: $(grep "$sum" "$dir/$sums" | head -n 1)"
		mv "$base.part" "$base"
	fi

	# A throwaway key, for this machine only.
	[[ -f $dir/key ]] || ssh-keygen -q -t ed25519 -N '' -C ik-vm -f "$dir/key"
	# QEMU has this machine answer the other's DNS questions, with what is in its
	# /etc/hosts too. GitHub's runners have names there that lead to programs of
	# their own: api.github.com is at 127.0.0.2. In the machine that is itself. So
	# it asks the name servers that this machine asks.
	local servers
	servers=$(awk '$1 == "nameserver" && $2 ~ /^[0-9.]+$/ && $2 !~ /^127\./ { print $2 }' /run/systemd/resolve/resolv.conf /etc/resolv.conf 2>/dev/null | sort -u | head -n 2 || true)
	servers=$(paste -sd, <<<"${servers:-1.1.1.1}")
	say "It asks these name servers: $servers"
	cat >"$dir/user-data" <<EOF
#cloud-config
hostname: $os
fqdn: $os.example.test
disable_root: false
ssh_authorized_keys:
  - $(cat "$dir/key.pub")
write_files:
  - path: /etc/systemd/resolved.conf.d/ik.conf
    content: |
      [Resolve]
      DNS=${servers//,/ }
      Domains=~.
  - path: /etc/NetworkManager/conf.d/ik.conf
    content: |
      [global-dns-domain-*]
      servers=$servers
  - path: /etc/containers/registries.conf.d/ik.conf
    content: |
      # Amazon's registry has a limit for each address, which GitHub's machines
      # reach together. The same images are on Docker Hub, which has none for them.
      [[registry]]
      location = "public.ecr.aws/docker/library"
      [[registry.mirror]]
      location = "docker.io/library"
# Ubuntu upgrades itself between 6 and 7 o'clock (UTC). In the middle of a check that
# restarts the services, and holds the lock that an update of Innkeeper needs.
bootcmd:
  - systemctl mask --now apt-daily.timer apt-daily-upgrade.timer || true
runcmd:
  - systemctl try-restart systemd-resolved
  - systemctl try-reload-or-restart NetworkManager
EOF
	printf 'instance-id: ik-%s\nlocal-hostname: %s\n' "$os" "$os" >"$dir/meta-data"
	cloud-localds "$dir/seed.img" "$dir/user-data" "$dir/meta-data"
	cat >"$dir/ssh_config" <<EOF
Host vm
	HostName 127.0.0.1
	Port $ssh_port
	User root
	IdentityFile $dir/key
	IdentitiesOnly yes
	StrictHostKeyChecking no
	UserKnownHostsFile /dev/null
	LogLevel ERROR
	ServerAliveInterval 15
	ServerAliveCountMax 8
EOF

	: >"$dir/tunnels"

	# A copy-on-write disk of 40 GB: the installer wants 10 GB free, and
	# cloud-init grows the root file system to fill it.
	rm -f "$dir/disk.qcow2"
	qemu-img create -q -f qcow2 -F qcow2 -b "$base" "$dir/disk.qcow2" 40G
	# An empty one, for the check of disk quotas.
	rm -f "$dir/spare.qcow2"
	qemu-img create -q -f qcow2 "$dir/spare.qcow2" 20G
	local link=()
	if [[ -n ${VM_LINK:-} ]]; then
		link=(-netdev "socket,id=net1,mcast=230.0.0.1:5353,localaddr=127.0.0.1" -device "virtio-net-pci,netdev=net1,mac=$VM_LINK")
	fi
	say "Starting the machine"
	qemu-system-x86_64 -machine q35,accel=kvm -cpu host \
		-smp "${VM_CPUS:-2}" -m "${VM_MEMORY:-4096}" \
		-drive "if=virtio,file=$dir/disk.qcow2" \
		-drive "if=virtio,format=raw,file=$dir/seed.img" \
		-drive "if=virtio,file=$dir/spare.qcow2" \
		-netdev "user,id=net0,hostfwd=tcp:127.0.0.1:$ssh_port-:22" \
		-device virtio-net-pci,netdev=net0 "${link[@]}" \
		-display none -serial "file:$dir/serial.log" \
		-daemonize -pidfile "$dir/qemu.pid"

	local i
	for ((i = 0; i < 60; i++)); do
		if vm_ssh -o ConnectTimeout=5 true 2>/dev/null; then
			# cloud-init may still be growing the disk or adding packages.
			vm_ssh cloud-init status --wait >/dev/null 2>&1 || true
			vm_ssh cat /proc/sys/kernel/random/boot_id >"$dir/boot_id"
			say "The machine is up: $(vm_ssh "sed -n 's/^PRETTY_NAME=//p' /etc/os-release; uname -r" | tr '\n' ' ')"
			return
		fi
		sleep 5
	done
	tail -n 40 "$dir/serial.log" >&2 || true
	die "the machine did not answer on SSH within five minutes"
}

# tunnel PORT TO: 127.0.0.1:PORT here is localhost:TO in the machine.
tunnel() {
	ssh -F "$dir/ssh_config" -f -N -o ExitOnForwardFailure=yes -L "127.0.0.1:$1:localhost:$2" vm
}

# restart: as the owner of a server does it.
restart() {
	say "Restarting the machine"
	vm_ssh systemctl reboot || true
	back
}

# back: wait until the machine has started again, whoever had it do so. The
# tunnels ended with it.
back() {
	local was is="" port to
	was=$(<"$dir/boot_id")
	for _ in $(seq 60); do
		sleep 5
		is=$(vm_ssh -o ConnectTimeout=5 cat /proc/sys/kernel/random/boot_id 2>/dev/null) || continue
		[[ $is == "$was" ]] || break
	done
	[[ -n $is && $is != "$was" ]] || die "the machine did not come back within five minutes"
	echo "$is" >"$dir/boot_id"
	if [[ -f $dir/tunnels ]]; then
		while read -r port to; do tunnel "$port" "$to" </dev/null; done <"$dir/tunnels"
	fi
	say "The machine is back"
}

[[ ${1:-} ]] || usage
action=$1
shift
case $action in
boot)
	(($# == 0)) || usage
	boot
	;;
restart)
	(($# == 0)) || usage
	restart
	;;
back)
	(($# == 0)) || usage
	back
	;;
ssh)
	(($# > 0)) || usage
	# ssh joins its arguments with spaces, and the machine's shell splits them.
	if (($# > 1)); then set -- "$(printf '%q ' "$@")"; fi
	vm_ssh "$@"
	;;
push)
	if (($# < 1 || $# > 2)) || [[ ! ${2:-ik} =~ ^[a-z]+$ ]]; then usage; fi
	tar -C "$1" --exclude=./.git --exclude='./web/*/node_modules' --exclude=./web/node_modules --exclude=./last -cf - . |
		vm_ssh "rm -rf /root/${2:-ik} && mkdir -p /root/${2:-ik} && tar -C /root/${2:-ik} -xf -"
	;;
pull)
	(($# == 2)) || usage
	mkdir -p "$2"
	vm_ssh tar -C "$(dirname "$1")" -cf - "$(basename "$1")" | tar -C "$2" -xf -
	;;
tunnel)
	if (($# < 1 || $# > 2)) || [[ ! "$*" =~ ^[0-9\ ]+$ ]]; then usage; fi
	tunnel "$1" "${2:-$1}"
	echo "$1 ${2:-$1}" >>"$dir/tunnels"
	;;
stop)
	if [[ -f $dir/qemu.pid ]]; then
		kill "$(cat "$dir/qemu.pid")" 2>/dev/null || true
		rm -f "$dir/qemu.pid"
	fi
	;;
*) usage ;;
esac
