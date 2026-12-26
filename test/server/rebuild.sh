#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Loses the server and has it rebuilt from its backups with the recovery kit
# (ADR-0028, decision 11), for the browser test of the server checks
# (docs/testing.md). account.sh runs it as root:
#
#   rebuild.sh server-kit NAME UID TEXT    keeps the recovery kit that the browser downloaded, in base64
#   rebuild.sh server-lost NAME UID        nothing of Innkeeper is left on this server, but for the
#                                          directory with the backups, as if its disk was another
#   rebuild.sh server-back NAME UID WEB-PORT
#                                          the installer rebuilds it from dist/ and the kit. Until its
#                                          data is there, the project's web app does not run
#   rebuild.sh server-refuses NAME UID     what a restore refuses on a server that is in use
#
# Never run it on a server that matters: it removes the accounts, the
# databases of all engines and the settings.
set -euo pipefail
export LC_ALL=C.UTF-8 # sort, and messages, alike on every system

state_dir=/run/ik-server-checks
repo=$(cd "$(dirname "$0")/../.." && pwd)
kit=/var/tmp/ik-server-checks/kit.txt
failures=0

ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
usage() {
	sed -n '8,16p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "rebuild.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage

# server_accounts prints the users with numbers of hosting accounts.
server_accounts() { awk -F: '$3 >= 100000 && $3 <= 199999 { print $1 }' /etc/passwd; }

check_server_kit() {
	mkdir -p "$(dirname "$kit")"
	(umask 077 && base64 -d <<<"$1" >"$kit")
	if grep -q 'install.sh --restore' "$kit"; then ok "the kit says how to rebuild the server"; else fail "the kit does not say how to rebuild the server"; fi
}

# gone NAME... removes packages that are installed, with their settings.
gone() {
	local there=() p
	if command -v apt-get >/dev/null; then
		for p in "$@"; do
			while read -r p; do there+=("$p"); done < <(dpkg-query -W -f '${Package} ${db:Status-Abbrev}\n' "$p" 2>/dev/null | awk '$2 != "un" { print $1 }')
		done
		((${#there[@]} == 0)) || DEBIAN_FRONTEND=noninteractive apt-get purge -yq "${there[@]}"
	else
		while read -r p; do there+=("$p"); done < <(rpm -qa --qf '%{NAME}\n' "$@")
		((${#there[@]} == 0)) || dnf -yq remove "${there[@]}"
	fi
}

check_server_lost() {
	local u unit left
	{
		systemctl stop innkeeper-core innkeeperd innkeeper-edge
		# What the agent runs, and what it made to run it.
		systemctl list-units --all --plain --no-legend 'innkeeper-*' | awk '{ print $1 }' | while read -r unit; do
			systemctl stop "$unit" || true
		done
		# The engines too: one that still ran would write into the files of the
		# next that has its folder.
		systemctl stop 'postgresql*' 'mariadb*' apache2 httpd postfix dovecot || true
		pkill -KILL -u postgres || true
		pkill -KILL -u mysql || true
		for u in $(server_accounts); do
			systemctl stop "user-$(id -u "$u").slice" || true
			pkill -KILL -U "$(id -u "$u")" || true
			rm -rf "/etc/systemd/system/user-$(id -u "$u").slice.d"
			userdel -rf "$u" || true
		done
		find /etc/systemd/system -name 'innkeeper-*' ! -type d -delete
		# One of them shows /home: nothing is removed below it.
		findmnt -rno TARGET | grep -E '^(/run/innkeeper|/home/\.innkeeper/.*/)' | sort -r | xargs -r -n 1 umount -l || true
	} >"$state_dir/lost.log" 2>&1 || true # what matters is looked at below
	if findmnt -rno TARGET | grep -E '^(/run/innkeeper|/home/\.innkeeper/.*/)'; then
		fail "the server could not be cleared: these are still mounted"
		return
	fi
	{
		find /home/.innkeeper -mindepth 1 -maxdepth 1 -exec rm -rf --one-file-system {} + || true
		gone 'innkeeper*' 'mariadb-server*' 'MariaDB-server*' 'apache2*' 'libapache2*' 'httpd*' 'php*' 'postgresql*' 'postfix*' 'dovecot*'
		rm -rf --one-file-system /etc/innkeeper /var/lib/innkeeper /opt/innkeeper /run/innkeeper /var/cache/innkeeper-backup /var/lib/mysql /etc/mysql /etc/my.cnf.d/innkeeper.cnf \
			/var/lib/postgresql /etc/postgresql /var/lib/pgsql /etc/apache2 /etc/httpd /etc/php /etc/opt/remi /var/log/innkeeper /etc/postfix /etc/dovecot \
			/etc/ssh/sshd_config.d/00-innkeeper.conf
		systemctl daemon-reload
		systemctl reset-failed
	} >>"$state_dir/lost.log" 2>&1 || fail "the server could not be cleared: $(tail -n 5 "$state_dir/lost.log")"
	left=$(server_accounts | tr '\n' ' ')
	if [[ -z $left && ! -e /etc/innkeeper && ! -e /var/lib/innkeeper && ! -e /home/$name && ! -x /usr/bin/innkeeperd ]]; then
		ok "nothing of Innkeeper is on the server"
	else
		fail "there is still: $left $(find /etc/innkeeper /var/lib/innkeeper "/home/$name" /usr/bin/innkeeperd -maxdepth 0 2>/dev/null | tr '\n' ' ')"
	fi
}

check_server_back() {
	local port=$1 log=$state_dir/back.log web early=0 pid
	# The project's web app answers on its port as soon as it runs.
	bash "$repo/packaging/install/install.sh" --from "$repo/dist" --restore "$kit" --yes >"$log" 2>&1 &
	pid=$!
	while kill -0 "$pid" 2>/dev/null; do
		web=$(curl -s --noproxy '*' --max-time 1 -o /dev/null -w '%{http_code}' "http://127.0.0.1:$port/" || true)
		if [[ $web != 000 ]] && ! grep -q "  $name is back" "$log"; then
			sleep 3 # it says so a moment later
			grep -q "  $name is back" "$log" || early=1
		fi
		sleep 0.5
	done
	if wait "$pid"; then ok "the installer rebuilt the server"; else fail "the installer failed"; fi
	sed 's/^/      /' "$log"
	if grep -q 'Innkeeper is back, as it was on' "$log"; then ok "Innkeeper is back"; else fail "Innkeeper is not back"; fi
	if grep -q "  $name is back" "$log"; then ok "$name is back"; else fail "$name is not back"; fi
	if ((early == 0)); then ok "nothing of $name ran before its data was there"; else fail "$name ran before its data was there"; fi
	if [[ ! -e /var/lib/innkeeper/rebuild ]]; then ok "what was read from the backup is gone from the disk"; else fail "/var/lib/innkeeper/rebuild is still there"; fi
	if [[ $(stat -c '%a %U:%G' /var/lib/innkeeper/core/kek /etc/innkeeper/core.env | tr '\n' ' ') == "600 innkeeper:innkeeper 640 root:innkeeper " ]]; then
		ok "the key and the settings are closed to others"
	else
		fail "the key and the settings: $(stat -c '%a %U:%G' /var/lib/innkeeper/core/kek /etc/innkeeper/core.env)"
	fi
}

check_server_refuses() {
	local out other=$state_dir/other-kit.txt
	# Another installation's key opens nothing.
	sed -E 's/^( {4})[0-9A-Z]{4}(-.*)$/\10000\2/' "$kit" >"$other"
	if out=$(innkeeper-core restore --kit "$other" --yes 2>&1); then
		fail "a restore with another key went through"
	elif grep -q 'the recovery key does not open the backup' <<<"$out" && systemctl is-active -q innkeeper-core innkeeperd; then
		ok "another key opens nothing, and nothing stopped"
	else
		fail "with another key: $out"
	fi
	rm -f "$other"
	# Nobody is there to say yes.
	if out=$(setsid -w innkeeper-core restore --kit "$kit" </dev/null 2>&1); then
		fail "a restore went on without asking"
	elif grep -q "stay as they are:.*$name" <<<"$out" && grep -q -- 'add --yes' <<<"$out" && systemctl is-active -q innkeeper-core innkeeperd; then
		ok "it would leave the projects that are there as they are, and asks first"
	else
		fail "without anybody: $out"
	fi
	if out=$(setpriv --reuid="$uid" --regid="$uid" --clear-groups innkeeper-core restore --kit /dev/null 2>&1); then
		fail "a project could start a restore"
	else
		ok "a project cannot start a restore: $(tail -n 1 <<<"$out")"
	fi
}

mkdir -p "$state_dir"
case $action in
server-kit)
	(($# == 4)) || usage
	check_server_kit "$4"
	;;
server-lost) check_server_lost ;;
server-back)
	(($# == 4)) || usage
	check_server_back "$4"
	;;
server-refuses) check_server_refuses ;;
*) usage ;;
esac
if ((failures > 0)); then
	printf '%d check(s) failed\n' "$failures"
	exit 1
fi
