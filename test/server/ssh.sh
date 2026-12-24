#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks a hosting account's SSH and SFTP on the server (ADR-0024), for the
# browser test of the server checks (docs/testing.md); account.sh runs it.
# Run it as root:
#
#   ssh.sh ssh-key NAME UID
#       make a key pair for the account's checks and print its public key,
#       which the browser test adds in the panel
#   ssh.sh ssh NAME UID OTHER
#       log in with that key: commands, a terminal and SFTP run in the
#       account's cage; passwords, keys in the home, forwarding and the key
#       for OTHER, another account, are refused; internal-sftp runs in the
#       cage too; no systemd user manager runs for it
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail
export LC_ALL=C.UTF-8 # sort, and messages, alike on every system

keys_dir=/var/tmp/ik-server-checks/ssh
cage=/usr/libexec/innkeeper/ik-cage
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
	sed -n '7,15p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "ssh.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage
key=$keys_dir/$name
# sshd checks for its empty directory even for -T and -i; on Ubuntu,
# ssh.service makes it when it first starts.
install -d -m 0755 /run/sshd

# port: what sshd listens on.
port() { sshd -T -C "user=root,host=localhost,addr=127.0.0.1" 2>/dev/null | awk '$1 == "port" {print $2; exit}'; }

# ssh_opts: the options of every connection with the check's key.
ssh_opts() {
	printf '%s\n' -i "$key" -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=no \
		-o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -o ConnectTimeout=10
}
# run_ssh USER [SSH OPTIONS...] [-- COMMAND]: connect with the check's key,
# from loopback, and print what came back.
run_ssh() {
	local user=$1
	shift
	local -a opts extra=() command=()
	mapfile -t opts < <(ssh_opts)
	while (($# > 0)); do
		if [[ $1 == -- ]]; then
			shift
			command=("$@")
			break
		fi
		extra+=("$1")
		shift
	done
	timeout 30 ssh "${opts[@]}" -p "$(port)" "${extra[@]}" "$user@127.0.0.1" "${command[@]}" 2>&1
}

cmd_ssh_key() {
	install -d -m 0700 "$keys_dir"
	rm -f "$key" "$key.pub"
	ssh-keygen -q -t ed25519 -N "" -C "server checks" -f "$key" >/dev/null
	cat "$key.pub"
}

cmd_ssh() {
	local other=$1 out secret drop=/etc/ssh/sshd_config.d/00-innkeeper.conf
	[[ $other =~ ^[a-z][a-z0-9]*$ ]] || usage
	[[ -s $key ]] || {
		fail "no key at $key: run ssh.sh ssh-key first"
		return
	}

	# How Innkeeper set the server up for the account.
	if [[ -f $drop ]]; then ok "$drop is there"; else fail "$drop is missing"; fi
	expect "sshd's forced command for $name" "$(sshd -T -C "user=$name,host=localhost,addr=127.0.0.1" | awk '$1 == "forcecommand" {$1=""; print substr($0, 2)}')" "$cage -ssh"
	expect "sshd's forced command for root" "$(sshd -T -C "user=root,host=localhost,addr=127.0.0.1" | awk '$1 == "forcecommand" {print $2}')" none
	expect "$name's keys file" "$(stat -c '%U %a' "/etc/innkeeper/ssh/authorized_keys/$name" 2>&1)" "root 644"
	if grep -q "^restrict,pty $(cut -d' ' -f1,2 "$key.pub") " "/etc/innkeeper/ssh/authorized_keys/$name"; then
		ok "the panel's key is in it, with Innkeeper's options"
	else
		fail "the panel's key is not in /etc/innkeeper/ssh/authorized_keys/$name"
	fi

	# A command over SSH runs in the cage. Another account's file, readable
	# by all, is not there.
	# Without that account, a missing file proves nothing: the check says so.
	secret=/home/$other/ik-ssh-check-secret
	if [[ -d /home/$other ]]; then
		echo "other-secret" >"$secret"
		chmod 0644 "$secret"
	else
		fail "no /home/$other to check against"
	fi
	# shellcheck disable=SC2016 # expanded on the server, in the cage
	out=$(run_ssh "$name" -- 'echo "user=$(id -un)"; echo "homes=$(ls -A /home | paste -sd, -)"
		echo "passwd=$(wc -l </etc/passwd)"
		if [ -e /etc/shadow ]; then echo shadow=there; else echo shadow=absent; fi
		if cat '"$secret"' >/dev/null 2>&1; then echo other=read; else echo other=refused; fi
		if mkfifo /tmp/ik-fifo 2>/dev/null; then echo fifo=made; else echo fifo=refused; fi
		echo "pid1=$(cat /proc/1/comm)"; echo "shell=$SHELL"') || true
	local -A seen=()
	local k v
	while IFS='=' read -r k v; do
		if [[ $k =~ ^[a-z0-9]+$ ]]; then seen[$k]=$v; fi
	done <<<"$out"
	local before=$failures
	expect "ssh: user" "${seen[user]:-}" "$name"
	expect "ssh: /home lists" "${seen[homes]:-}" "$name"
	expect "ssh: /etc/passwd lines" "${seen[passwd]:-}" 3
	expect "ssh: /etc/shadow" "${seen[shadow]:-}" absent
	expect "ssh: $other's file" "${seen[other]:-}" refused
	expect "ssh: mkfifo" "${seen[fifo]:-}" refused
	expect "ssh: PID 1" "${seen[pid1]:-}" bwrap
	expect "ssh: SHELL" "${seen[shell]:-}" /bin/bash
	if ((failures > before)); then printf 'ssh printed:\n%s\n' "$out"; fi

	# A login with a terminal: bash in the cage.
	out=$(printf 'tty; ls --color=never -1A /home; exit\n' | run_ssh "$name" -tt | tr -d '\r') || true
	if [[ $out == *"/dev/"* && $(grep -cx "$name" <<<"$out") -ge 1 && $out != *"$other"* ]]; then
		ok "a login with a terminal runs in the cage"
	else
		fail "a login with a terminal: $out"
	fi

	# The session is in the account's slice, and no user manager runs.
	run_ssh "$name" -- 'sleep 17' >/dev/null &
	local pid cg=""
	for _ in 1 2 3 4 5 6 7 8 9 10; do
		pid=$(pgrep -u "$uid" -fx 'sleep 17' | head -1 || true)
		[[ -n $pid ]] && break
		sleep 0.5
	done
	if [[ -n $pid ]]; then cg=$(sed -n 's/^0:://p' "/proc/$pid/cgroup"); fi
	if [[ $cg == /user.slice/user-$uid.slice/session-*.scope* ]]; then ok "the session is in user-$uid.slice: $cg"; else fail "the session's cgroup: '${cg:-no process}'"; fi
	expect "user@$uid.service" "$(systemctl is-enabled "user@$uid.service" 2>&1)" masked
	expect "user@$uid.service running" "$(systemctl is-active "user@$uid.service" 2>&1)" inactive
	pkill -u "$uid" -fx 'sleep 17' || true
	wait || true

	# SFTP, in the cage: an upload, a download, and links that lead nowhere.
	local work batch
	work=$(mktemp -d)
	echo "uploaded by the checks" >"$work/up.txt"
	batch=$work/batch
	cat >"$batch" <<-EOF
		put $work/up.txt ik-sftp-check.txt
		get ik-sftp-check.txt $work/down.txt
		-ls /home
		-symlink /etc/shadow ik-shadow-link
		-get ik-shadow-link $work/shadow
		-symlink $secret ik-other-link
		-get ik-other-link $work/other
		rm ik-sftp-check.txt
		-rm ik-shadow-link
		-rm ik-other-link
	EOF
	local -a opts
	mapfile -t opts < <(ssh_opts)
	out=$(timeout 60 sftp "${opts[@]}" -P "$(port)" -b "$batch" "$name@127.0.0.1" 2>&1) || true
	expect "sftp: the file back" "$(cat "$work/down.txt" 2>&1)" "uploaded by the checks"
	if [[ ! -e $work/shadow && ! -e $work/other ]]; then ok "sftp: links to /etc/shadow and to $other's file led nowhere"; else fail "sftp: a link was followed"; fi
	# Listing lines only: the batch's own lines, echoed, name $other's file.
	if grep -Eq "^/home/$other([[:space:]]|$)" <<<"$out"; then
		fail "sftp: /home lists $other: $out"
	elif grep -Eq "^/home/$name([[:space:]]|$)" <<<"$out"; then
		ok "sftp: /home lists $name only"
	else
		fail "sftp: /home: $out"
	fi

	# With internal-sftp, which runs inside sshd, the forced command still
	# sends SFTP to the cage. It is the server's own sshd, for a moment: SELinux
	# lets no other one open a session.
	local cfg=/etc/ssh/sshd_config service=ssh.service
	[[ -f /usr/lib/systemd/system/ssh.service ]] || service=sshd.service
	cp -p "$cfg" "$work/sshd_config"
	sed 's#^[[:space:]]*Subsystem[[:space:]].*#Subsystem sftp internal-sftp#' "$work/sshd_config" >"$cfg"
	grep -q '^Subsystem sftp internal-sftp' "$cfg" || echo 'Subsystem sftp internal-sftp' >>"$cfg"
	expect "sshd's own SFTP" "$(sshd -T | awk '$1 == "subsystem" {print $3}')" internal-sftp
	systemctl reload "$service"
	printf -- '-ls /home\n' >"$batch"
	out=$(timeout 60 sftp "${opts[@]}" -P "$(port)" -b "$batch" "$name@127.0.0.1" 2>&1) || true
	cat "$work/sshd_config" >"$cfg"
	systemctl reload "$service"
	if grep -Eq "^/home/$name([[:space:]]|$)" <<<"$out" && ! grep -Eq "^/home/$other([[:space:]]|$)" <<<"$out"; then
		ok "internal-sftp: in the cage, /home lists $name only"
	else
		fail "internal-sftp: $out"
	fi

	# Refused: passwords, a key the account placed in its home, forwarding,
	# and the key for another account.
	out=$(run_ssh "$name" -o PubkeyAuthentication=no -o PreferredAuthentications=password,keyboard-interactive -- true) || true
	if [[ $out == *"Permission denied"* ]]; then ok "a password login is refused"; else fail "a password login: $out"; fi
	ssh-keygen -q -t ed25519 -N "" -C planted -f "$work/planted" >/dev/null
	install -d -o "$uid" -g "$uid" -m 0700 "/home/$name/.ssh"
	install -o "$uid" -g "$uid" -m 0600 "$work/planted.pub" "/home/$name/.ssh/authorized_keys"
	out=$(timeout 30 ssh -i "$work/planted" -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=no \
		-o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -p "$(port)" "$name@127.0.0.1" true 2>&1) || true
	if [[ $out == *"Permission denied"* ]]; then ok "a key in ~/.ssh/authorized_keys is refused"; else fail "a key in ~/.ssh/authorized_keys: $out"; fi
	rm -rf "/home/$name/.ssh"
	out=$(run_ssh "$name" -W 127.0.0.1:22 </dev/null) || true
	if [[ $out == *"forwarding failed"* || $out == *"prohibited"* ]]; then ok "forwarding is refused"; else fail "forwarding: $out"; fi
	out=$(run_ssh "$other" -- true) || true
	if [[ $out == *"Permission denied"* ]]; then ok "the key does not sign in as $other"; else fail "the key as $other: $out"; fi

	rm -rf "$work" "$secret"
}

case $action in
ssh-key)
	(($# == 3)) || usage
	cmd_ssh_key
	exit 0
	;;
ssh)
	(($# == 4)) || usage
	cmd_ssh "$4"
	;;
*) usage ;;
esac

if ((failures > 0)); then
	printf '%d check(s) failed.\n' "$failures"
	exit 1
fi
