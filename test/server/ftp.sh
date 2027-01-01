#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks FTP with encryption (ADR-0062), for the browser test of the server checks
# (docs/testing.md); account.sh runs it as root. Programs that people use bring files here and
# back: curl, lftp, and Python's ftplib. They trust Pebble's certificates and nothing else.
#
#   ftp.sh ftp-off NAME UID                             FTP is off: nothing listens, and nothing of it is there
#   ftp.sh ftp-programs NAME UID LOGIN PASSWORD FOLDER  programs work in the login's folder of the home
#   ftp.sh ftp-reads NAME UID LOGIN PASSWORD FOLDER     a read-only login reads, and changes nothing
#   ftp.sh ftp-attacks NAME UID LOGIN PASSWORD FOLDER OTHER LOGIN2
#       ways out of the folder, into the project OTHER and into the server, and other tricks
#   ftp.sh ftp-busy NAME UID LOGIN PASSWORD             begins an upload that takes ten minutes
#   ftp.sh ftp-ended NAME UID                           it ended, and nothing of it runs on
#   ftp.sh ftp-refused NAME UID LOGIN PASSWORD          they let nobody in
#   ftp.sh ftp-old NAME UID LOGIN FOLDER                a login of an archive of test/cpmove lets in as before
#   ftp.sh ftp-outside NAME UID LOGIN PASSWORD          files get through the firewall, from firewall.sh's outside
#   ftp.sh ftp-guess NAME UID ADDRESS TIMES             wrong passwords, from there
#   ftp.sh ftp-secrets NAME UID PASSWORD...             the passwords are written nowhere
#
# Never run it on a server that matters.
set -euo pipefail
export LC_ALL=C.UTF-8

here=$(cd "$(dirname "$0")" && pwd)
root=/var/tmp/ik-server-checks/acme/root.pem
work=/var/lib/ik-server-checks/ftp
settings=/etc/innkeeper/ftp
failures=0
ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
# expect WHAT GOT WANT
expect() {
	if [[ $2 == "$3" ]]; then ok "$1: ${2:0:200}"; else fail "$1: got '${2:0:4000}', want '$3'"; fi
}
usage() {
	sed -n '8,20p' "$0" >&2
	exit 2
}
[[ $EUID -eq 0 ]] || {
	echo "ftp.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage
for x in "${@:4}"; do [[ $x =~ ^[A-Za-z0-9@./_-]+$ ]] || usage; done
home=/home/$name
install -d -m 0700 "$work"

# named COMMAND...: the server's name leads to this server, as it does for others
named() {
	printf '127.0.0.1 localhost\n%s %s\n' "${at:-127.0.0.1}" "$server" >"$work/hosts"
	# shellcheck disable=SC2016 # expanded inside
	unshare --mount bash -c 'mount --bind "$1" /etc/hosts; shift; exec "$@"' sh "$work/hosts" "$@"
}
# ftp ARGUMENTS...: curl as the login, with explicit encryption
ftp() { named curl -sS --noproxy '*' --cacert "$root" --max-time 60 --ssl-reqd -u "$login:$password" "$@" 2>&1; }
# world COMMAND ARGUMENTS...: ftpworld.py, which speaks FTP as no decent program does
world() { named python3 -I -W ignore "$here/ftpworld.py" "$root" "$server" "$@" 2>&1; }
host() { python3 -I -c 'import json, sys; print(json.load(open(sys.argv[1]))["host"])' "$settings/settings.json"; }
certified() { openssl verify -CAfile "$root" -untrusted "$settings/cert.pem" "$settings/cert.pem" >/dev/null 2>&1; }
scopes() { systemctl list-units --all --no-legend --plain 'innkeeper-ftp-*.scope' | awk '{print $1}'; }
# left_over: what serves files as the project, and not to somebody who looks at them in the panel. That one is in a
# scope of its own, and the agent ends it once nobody has used it for five minutes.
left_over() {
	local pid group
	for pid in $(pgrep -u "$uid" -f sftp-server || true); do
		group=$(cat "/proc/$pid/cgroup" 2>/dev/null) || continue
		[[ $group == */innkeeper-files-* ]] || echo "$pid"
	done
}
open_ports() { ss -Hltn | awk '{print $4}' | grep -oE '[0-9]+$' | sort -nu | grep -xE '21|990|300[0-9][0-9]' | paste -sd' ' || true; }
# file PATH: a file of the project's, with what comes from the input
file() {
	cat >"$1"
	chown "$name:" "$1"
}

login=${4:-} password=${5:-} server=
case $action in
ftp-off | ftp-ended | ftp-guess | ftp-secrets) ;;
*)
	# The certificate comes with the edge, some seconds after FTP was turned on.
	for _ in $(seq 90); do
		if [[ -f $settings/settings.json ]] && certified; then break; fi
		sleep 1
	done
	server=$(host)
	certified || fail "ik-ftp has no certificate of Pebble's for $server after 90 s"
	# A new account needs some seconds to get here.
	for _ in $(seq 30); do
		if [[ $action == ftp-refused || $action == ftp-old || $(ftp "ftp://$server/" || true) != *530* ]]; then break; fi
		sleep 1
	done
	;;
esac

case $action in
ftp-off)
	# The agent has some seconds to turn it off.
	for _ in $(seq 30); do
		[[ -n $(open_ports) || $(systemctl is-active innkeeper-ftp.socket innkeeper-ftp.service | sort -u) != inactive ]] || break
		sleep 1
	done
	expect "ports of FTP that somebody listens on" "$(open_ports)" ""
	expect "its units" "$(systemctl is-active innkeeper-ftp.socket innkeeper-ftp.service | paste -sd' ')" "inactive inactive"
	expect "whether systemd starts it with the server" "$(systemctl is-enabled innkeeper-ftp.socket 2>&1)" disabled
	expect "its settings and its key" "$(find "$settings" /run/innkeeper-ftp 2>/dev/null)" ""
	expect "connections of projects" "$(scopes)" ""
	;;
ftp-programs)
	(($# == 6)) || usage
	folder=$home/$6
	command -v lftp >/dev/null || if command -v apt-get >/dev/null; then
		apt-get install -yq --no-install-recommends lftp >/dev/null
	else
		dnf install -y -q lftp >/dev/null
	fi
	# Those for data stay open once somebody used them.
	expect "ports of FTP that somebody listens on" "$(open_ports | sed -E 's/ 300[0-9]{2}//g')" "21 990"
	run=$(mktemp -d "$work/run.XXXXXX")
	head -c 60000000 /dev/urandom >"$run/big"
	printf '<p>A page over FTP</p>\n' >"$run/page"
	mkdir -p "$run/tree/a" "$run/tree/b/c"
	for i in $(seq 300); do echo "$i" >"$run/tree/a/f$i"; done
	echo deep >"$run/tree/b/c/schöner Name.txt"

	# curl, with both ways to encrypt. It reads nothing while it uploads: the end has to arrive.
	expect "curl brings a page" "$(ftp -T "$run/page" "ftp://$server/page.html")" ""
	expect "whose it is, and who may read it" "$(stat -c '%U %a' "$folder/page.html" 2>&1)" "$name 644"
	expect "the folder that was made for the login" "$(stat -c '%U %a' "$folder" 2>&1 | sed 's/ 2755$/ 755/')" "$name 755"
	expect "curl fetches it with implicit encryption" "$(ftp "ftps://$server:990/page.html")" "$(<"$run/page")"
	for i in 1 2 3; do
		expect "curl brings 60 MB, time $i" "$(ftp -T "$run/big" "ftp://$server/big")" ""
		if cmp "$run/big" "$folder/big"; then ok "all of it is here"; else fail "it is not whole"; fi
	done
	head -c 25000000 "$run/big" | file "$folder/half"
	expect "curl goes on with an upload" "$(ftp -C - -T "$run/big" "ftp://$server/half")" ""
	if cmp "$run/big" "$folder/half"; then ok "it is whole"; else fail "it is not whole"; fi

	# lftp, with eight connections at once.
	lftp() { named timeout 120 lftp -e "set ssl:ca-file $root; set ftp:ssl-force yes; set net:max-retries 2; set net:reconnect-interval-base 1; open -u $login,$password $server; $1; bye" </dev/null 2>&1; }
	expect "lftp brings 301 files" "$(lftp "mirror -R --parallel=8 $run/tree tree")" ""
	expect "what differs here" "$(diff -r "$run/tree" "$folder/tree" 2>&1)" ""
	expect "lftp fetches them" "$(lftp "mirror --parallel=8 tree $run/back")" ""
	expect "what differs there" "$(diff -r "$run/tree" "$run/back" 2>&1)" ""
	expect "lftp deletes them, and the large files" "$(lftp "rm -r tree; rm big half")" ""
	expect "what is left" "$(cd "$folder" && find . -mindepth 1)" "./page.html"

	# Python's ftplib, which resumes no TLS session, and what programs have buttons for.
	expect "Python" "$(world python "$login" "$password")" "ok"
	for _ in $(seq 20); do
		[[ -n $(scopes) ]] || break
		sleep 0.5
	done
	expect "connections that stay" "$(scopes)" ""
	rm -rf "${run:?}"
	;;
ftp-reads)
	(($# == 6)) || usage
	folder=$home/$6
	echo "for the reader" | file "$folder/read.txt"
	before=$(find "$folder" -printf '%P %s %m %T@\n' | sort)
	expect "it reads" "$(ftp "ftp://$server/read.txt")" "for the reader"
	expect "Python cannot change anything" "$(world readonly "$login" "$password")" "ok"
	expect "the folder" "$(find "$folder" -printf '%P %s %m %T@\n' | sort)" "$before"
	unlink "$folder/read.txt"
	;;
ftp-attacks)
	(($# == 8)) || usage
	folder=$home/$6 other=$7 login2=$8
	[[ -d /home/$other ]] || fail "there is no project $other to look into"
	echo "of $other" >"/home/$other/ftp-secret"
	chmod 0644 "/home/$other/ftp-secret"
	echo "of the home" | file "$home/ftp-secret"
	# Links that lead out of the folder, and out of the handle through which the cage opened it.
	links=("/home/$other/ftp-secret" "$home/ftp-secret" "../../../../../$other/ftp-secret" /etc/shadow "$settings" /proc/self/fd/3 /proc/self/fd/3/../../../ftp-secret /proc/1/root/etc/shadow /proc/self/cwd/../ftp-secret)
	n=0
	for to in "${links[@]}"; do
		ln -sfn "$to" "$folder/out$n"
		chown -h "$name:" "$folder/out$n"
		n=$((n + 1))
	done
	# The cage has a list of users of its own, with the project alone.
	ln -sfn /etc/passwd "$folder/passwd"
	chown -h "$name:" "$folder/passwd"
	# A name that makes another line in a list.
	forged=$folder/$'a\n-rw-r--r-- 1 ftp ftp 5 Dec 29 01:00 forged.txt'
	echo x | file "$forged"
	expect "attacks" "$(world attacks "$login" "$password" "$login2" "$n" "$other")" "ok"
	expect "the other project's file" "$(cat "/home/$other/ftp-secret")" "of $other"
	expect "that of the home" "$(cat "$home/ftp-secret")" "of the home"
	expect "a data connection from another address" "$(world thief "$login" "$password")" "ok"

	# What the program itself could reach, if somebody broke into it.
	world hold "$login" "$password" 10 >/dev/null &
	holder=$!
	for _ in $(seq 20); do
		[[ -z $(scopes) ]] || break
		sleep 0.5
	done
	pid=$(systemctl show -p MainPID --value innkeeper-ftp.service)
	expect "whom it runs as" "$(ps -o user:32= -p "$pid" | tr -d ' ')" innkeeper-ftp
	expect "its rights" "$(awk '/^Cap(Eff|Prm|Bnd|Inh|Amb):/ {s = s $2} END {print s ~ /^0+$/ ? "none" : s}' "/proc/$pid/status")" none
	expect "whether it can get more, and its filter" "$(awk '/^(NoNewPrivs|Seccomp):/ {print $2}' "/proc/$pid/status" | paste -sd' ')" "1 2"
	expect "programs that it sees" "$(find "/proc/$pid/root/" "/proc/$pid/root/usr/libexec/innkeeper" -xdev -type f -perm /111 -printf '%f\n' 2>/dev/null | sort -u)" ik-ftp
	expect "homes that it sees" "$(find "/proc/$pid/root/home" -mindepth 1 2>/dev/null | head -3)" ""
	expect "hashes in its settings" "$(grep -rlE '[$](2[aby]|5|6)[$]' "$settings" 2>/dev/null)" ""
	unit=$(scopes | head -1)
	expect "where the connection's programs count" "$(systemctl show -p Slice --value "$unit")" "user-$uid.slice"
	expect "whose they are" "$(xargs -a "/sys/fs/cgroup$(systemctl show -p ControlGroup --value "$unit")/cgroup.procs" -n1 ps -o user:32= -p | tr -d ' ' | sort -u)" "$name"
	wait "$holder" || true
	if command -v getenforce >/dev/null && [[ $(getenforce) != Disabled ]]; then
		expect "what SELinux refused" "$(ausearch -m AVC -ts today 2>/dev/null | grep -E 'comm="(ik-ftp|ik-cage|sftp-server|bwrap)"' | tail -3)" ""
	fi
	for ((i = 0; i < n; i++)); do unlink "$folder/out$i"; done
	unlink "$folder/passwd"
	unlink "$forged"
	unlink "/home/$other/ftp-secret"
	unlink "$home/ftp-secret"
	;;
ftp-busy)
	(($# == 5)) || usage
	named true # which writes the names down
	# shellcheck disable=SC2016 # expanded there
	systemd-run --quiet --collect --unit=ik-ftp-busy --description="An upload of the check's" -p "BindPaths=$work/hosts:/etc/hosts" \
		bash -c 'head -c 1200000000 /dev/zero | curl -sS --noproxy "*" --cacert "$0" --ssl-reqd --limit-rate 2M -u "$1" -T - "ftp://$2/film.mp4"' "$root" "$login:$password" "$server"
	for _ in $(seq 20); do
		[[ -z $(scopes) ]] || break
		sleep 0.5
	done
	if [[ -n $(scopes) ]]; then ok "an upload goes on"; else fail "no upload began"; fi
	;;
ftp-ended)
	for _ in $(seq 20); do
		[[ -n $(scopes) || $(systemctl is-active ik-ftp-busy.service) == active ]] || break
		sleep 0.5
	done
	expect "connections" "$(scopes)" ""
	if [[ $(systemctl is-active ik-ftp-busy.service) == active ]]; then fail "the program uploads on"; else ok "the program that uploaded has ended"; fi
	expect "sftp-servers of the project" "$(left_over)" ""
	film=$(find "$home" -name film.mp4 -size +1M)
	if [[ -n $film ]]; then ok "what came of the film is here"; else fail "nothing of the film is here"; fi
	[[ -z $film ]] || unlink "$film"
	;;
ftp-refused)
	(($# == 5)) || usage
	out=$(ftp "ftp://$server/" || true)
	if [[ $out == *530* ]]; then ok "nobody gets in: $out"; else fail "it answers: ${out:0:300}"; fi
	;;
ftp-old)
	(($# == 5)) || usage
	folder=$home/${5#.} password=Winter-Morning-7
	folder=${folder%/}
	[[ -d $folder ]] || install -d -o "$name" -g "$(id -gn "$name")" "$folder"
	echo "still here" | file "$folder/ftp-old.txt"
	expect "$login, with its old password" "$(ftp "ftp://$server/ftp-old.txt")" "still here"
	unlink "$folder/ftp-old.txt"
	;;
ftp-outside)
	(($# == 5)) || usage
	# As the other network sees it, whose way to the ports for data is through the firewall.
	at=198.51.100.1
	expect "somebody outside brings a file" "$(echo "from outside" | ftp -T - "ftp://$server/outside.txt")" ""
	outside() { named ip netns exec ik-outside curl -sS --noproxy '*' --cacert "$root" --max-time 30 --ssl-reqd -u "$login:$password" "$@" 2>&1; }
	expect "and fetches it" "$(outside "ftp://$server/outside.txt")" "from outside"
	expect "and deletes it" "$(outside -Q "-DELE outside.txt" "ftp://$server/" >/dev/null && echo gone)" gone
	;;
ftp-guess)
	(($# == 5)) || usage
	expect "guesses" "$(ip netns exec ik-outside python3 -I -W ignore "$here/ftpworld.py" "$root" "$(host)" guess "$4" "$name" "$5" 2>&1)" "ok"
	;;
ftp-secrets)
	for secret in "${@:4}"; do
		expect "files of the server that have it" "$(grep -rlF -- "$secret" /etc/innkeeper /run/innkeeper* /var/lib/innkeeper* "$home" 2>/dev/null | head -5)" ""
		expect "lines of the journal that have it" "$(journalctl --quiet --no-pager --output=cat --since -3h -u innkeeper-ftp -u innkeeperd -u innkeeper-core -u innkeeper-edge | grep -cF -- "$secret" || true)" 0
		expect "rows of the database that have it" "$( (cd / && runuser -u innkeeper -- pg_dump -d innkeeper --data-only 2>/dev/null) | grep -cF -- "$secret" || true)" 0
	done
	;;
*) usage ;;
esac
((failures == 0)) || {
	journalctl --quiet --no-pager --output=cat -u innkeeper-ftp -n 15 >&2 || true
	exit 1
}
