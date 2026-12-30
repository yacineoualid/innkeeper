#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# A made-up old server with cPanel (ADR-0063), for the browser test of the server checks
# (docs/testing.md); account.sh runs it as root. It is a copy of this system in a network
# namespace: with an SSH server, a web server with PHP, homes, and programs with the names of
# cPanel's that answer as its public documentation says (test/cpmove makes them). Nobody of the
# project has cPanel. The last ones are about the switch (ADR-0064).
#
#   source.sh source-plant NAME 0 DOMAIN [NAME DOMAIN]...   starts old.iktest with these accounts. The
#       homes of all but the first have traps
#   source.sh source-let NAME 0 LINE       puts a line, in base64, into root's authorized_keys there
#   source.sh source-fingerprint NAME 0    prints the fingerprint of its host key
#   source.sh source-later NAME 0 DOMAIN [NAME DOMAIN]...   there, some days go by
#   source.sh source-here NAME UID DOMAIN  the account is here, and nobody sees it yet
#   source.sh source-changed NAME UID DOMAIN     so is what changed there since
#   source.sh source-traps NAME UID DOMAIN OTHER the traps in its home got it nothing
#   source.sh source-live NAME UID DOMAIN  its sites and its job, once it is live
#   source.sh source-visitors NAME 0 DOMAIN      from now on, somebody orders something five times a
#       second over there, and one writes an email while the site is moving
#   source.sh source-tied NAME 0 DOMAIN    its first page only works on the old server from now on
#   source.sh source-stays NAME UID DOMAIN       the old server serves it as ever, and nobody sees it here
#   source.sh source-led NAME UID DOMAIN panel|rules   the old server leads its visitors and mail here, by
#       cPanel's own way or by rules, its records lead here, and its jobs run here alone
#   source.sh source-orders NAME UID DOMAIN      no order was lost, and none came to the old server afterwards
#   source.sh source-back NAME UID DOMAIN  all is there again as it was
#   source.sh source-older NAME 0          this cPanel knows no way of its own to lead visitors on
#   source.sh source-forgotten NAME UID    nothing is left of the way there, nor of what was packed
#   source.sh source-gone NAME UID         ends the old server
#
# The next ones are for a host who moves with everything (ADR-0072). NAME is any account of it.
#
#   source.sh source-host NAME 0 DAY ACCOUNTS    starts old.iktest with so many accounts, those of
#       "whmcs mover" for the same day. It writes down what visitors read there
#   source.sh source-closed NAME 0 [NAME]...     all sites are here, but those of these, and nobody sees them yet
#   source.sh source-moved NAME 0 [NAME|DOMAIN]...   all are live here, but for these: visitors read what they
#       read before, here and by way of the old server. The files are the same, the mailboxes have as many
#       messages, with their old passwords, and no file over there is another one
#
# Never run it on a server that matters.
set -euo pipefail
export LC_ALL=C.UTF-8

space=ik-source
ip=11.22.44.44
host=old.iktest
top=/var/lib/ik-server-checks/source
root=$top/root
panel=$root/usr/local/cpanel/made-up
# The new server's address, as setup has it (setup.yaml), and that of a visitor.
new=192.0.2.10
visitor=11.22.44.50
here=$(dirname "$(readlink -f "$0")")
agent=/var/lib/innkeeper/agent
failures=0
ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
# expect WHAT GOT WANT
expect() {
	if [[ $2 == "$3" ]]; then ok "$1: ${2:0:200}"; else fail "$1: got '${2:0:400}', want '$3'"; fi
}
# has WHAT GOT PART
has() {
	if [[ $2 == *"$3"* ]]; then ok "$1: $3"; else fail "$1: got '${2:0:400}', want '$3' in it"; fi
}
usage() {
	sed -n '10,38p' "$0" >&2
	exit 2
}
[[ $EUID -eq 0 ]] || {
	echo "source.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage

cpmove=$(find "$here/../../dist" /root/ik/dist -maxdepth 2 -path '*/tools/cpmove' 2>/dev/null | head -1)
root_sql() { mariadb --batch --raw --skip-column-names --protocol=socket --user=root -e "$1" 2>&1; }
core_sql() { (cd / && runuser -u innkeeper -- psql -d innkeeper -X -qAt -v ON_ERROR_STOP=1 -c "$1"); }
# mail USER ACTION...: a mail program signs in with the password that everybody has over there
mail() {
	local user=$1
	shift
	python3 -I "$here/postworld.py" program 127.0.0.1 - "$user" Winter-Morning-7 "$@" 2>&1 | paste -sd' '
}
# counted ADDRESS N: whether a mailbox has N messages, after a while
counted() {
	local out=
	for _ in $(seq 1 60); do
		out=$(mail "$1" count INBOX || true)
		[[ $out == "$2" ]] && break
		sleep 2
	done
	expect "messages of $1, with the old password" "$out" "$2"
}
# visit DOMAIN PATH: prints what comes, and the status. Whoever signed the certificate: it is from the
# old server, and move.sh looks at those.
visit() {
	curl -sk --noproxy '*' --max-time 20 -w ' %{http_code}' --resolve "$1:443:127.0.0.1" "https://$1$2" | tr '\n' ' '
}
# awaited DOMAIN PATH STATUS: what comes once it answers with STATUS
awaited() {
	local out=
	for _ in $(seq 1 45); do
		out=$(visit "$1" "$2" || true)
		[[ $out == *" $3" ]] && break
		sleep 2
	done
	printf '%s' "$out"
}
# same: whether the files of its sites are what they are there, but for the paths in .htaccess files
same() {
	expect "how its sites' files differ from those there" "$(diff -rq --no-dereference -x .htaccess "$root/home2/$name/public_html" "/home/$name/public_html" 2>&1 | head -5 | paste -sd';')" ""
	expect "whose the files are that are not the project's" "$(find "/home/$name" -xdev ! -uid "$uid" -printf '%P %u\n' | head -5 | paste -sd' ')" ""
}
# homes: every file over there, with when it was written. That of a folder changes with what is in it.
# Orders are the visitors', and so is the email that comes while a site is moving.
homes() { (cd "$root" && find home home2 ! -type d ! -name orders.txt ! -name '*.minutes,*' -printf '%P %y %U %m %s %T@ %l\n' | sort); }
there() { ip netns exec "$space" "$@"; }
# old DOMAIN PATH [CURL...]: what a visitor gets who still comes to the old server, and the status
old() {
	there curl -sk --noproxy '*' --interface "$visitor" --max-time 20 -w ' %{http_code}' --resolve "$1:443:$ip" --resolve "$1:80:$ip" "${@:3}" "https://$1$2" | tr '\n' ' '
}
# crontab_there: the account's jobs over there
crontab_there() { chroot "$root" crontab -u "$name" -l 2>/dev/null | grep -v -e '^# ' -e '^$' || true; }
# zone DOMAIN: its records over there, one on a line
zone() {
	python3 -I - "$panel/zones/$1.json" <<-'P'
		import json, sys
		for r in json.load(open(sys.argv[1]))["Records"]:
		    if not r.get("gone") and r["record_type"] != "SOA": print(r["dname"].rstrip("."), r["ttl"], r["record_type"], *r["data"])
	P
}
# mail_here FROM TO: gives this server a message as the old one would. It comes from far away.
mail_here() {
	there python3 -I "$here/postworld.py" write "$ip" "$new" "$1" "$2" 2>&1
}
# web: starts the old web server, and PHP for each account
web() {
	local fpm='' x user conf=$root/run/made-up-fpm.conf children=static
	(($# <= 20)) || children=ondemand
	for x in /usr/sbin/php-fpm8* /opt/remi/php8*/root/usr/sbin/php-fpm; do if [[ -x $x ]]; then fpm=$x; fi; done
	[[ -n $fpm ]] || {
		fail "this system has no PHP for the old server"
		exit 1
	}
	user=www-data
	if ! id -u www-data >/dev/null 2>&1; then user=apache; fi
	printf '[global]\nerror_log=/run/made-up-fpm.log\ndaemonize=no\n' >"$conf"
	while (($# > 1)); do
		x=$(awk -F: -v n="$1" '$1 == n {print $3}' "$root/etc/passwd")
		printf '[%s]\nuser=%s\ngroup=%s\nlisten=/run/made-up-php-%s.sock\nlisten.owner=%s\npm=%s\npm.max_children=3\npm.process_idle_timeout=5s\n' "$1" "$x" "$x" "$1" "$user" "$children" >>"$conf"
		shift 2
	done
	# cPanel's Apache has HTTPS. AlmaLinux has that in a package of its own, which Innkeeper does not
	# need. Only the copy gets it, as a file: the packages' database does not bear being written in an
	# overlay.
	if [[ -d $root/usr/lib64/httpd/modules && ! -e $root/usr/lib64/httpd/modules/mod_ssl.so ]]; then
		mkdir -p "$top/ssl/root"
		if dnf install -yq --downloadonly --downloaddir="$top/ssl" mod_ssl >"$top/ssl.log" 2>&1 &&
			rpm --root "$top/ssl/root" -i --nodeps --noscripts --notriggers "$top"/ssl/mod_ssl-*.rpm >>"$top/ssl.log" 2>&1; then
			cp "$top/ssl/root/usr/lib64/httpd/modules/mod_ssl.so" "$root/usr/lib64/httpd/modules/"
		else
			fail "no HTTPS for the old server: $(tail -3 "$top/ssl.log")"
		fi
		[[ ! -e /usr/lib64/httpd/modules/mod_ssl.so ]] || fail "the server itself got it, too"
	fi
	# Copies: on AlmaLinux, the files' own labels would have them in the domains of the real ones.
	cp "$fpm" "$panel/fpm"
	service ik-source-php /usr/local/cpanel/made-up/fpm -y /run/made-up-fpm.conf
	# shellcheck disable=SC2016 # for that shell
	service ik-source-web /bin/sh -c '/usr/local/cpanel/scripts/rebuildhttpdconf && exec "$(sed -n "s/.*\"Program\": \"\(.*\)\",/\1/p" /usr/local/cpanel/made-up/web.json)" -DFOREGROUND -f /etc/apache2/conf/httpd.conf'
}
# service UNIT COMMAND...: runs something on the old server
service() {
	local label=()
	if command -v getenforce >/dev/null && [[ $(getenforce) != Disabled ]]; then label=(-p SELinuxContext=system_u:system_r:unconfined_service_t:s0); fi
	# Without /sys, it does not see SELinux. Otherwise sshd wants to have each session in the domain
	# of whoever signs in, which only the system's own sshd may.
	# shellcheck disable=SC2016 # for that shell
	systemd-run --quiet --collect --unit="$1" "${label[@]}" -p MountAPIVFS=no -p "NetworkNamespacePath=/run/netns/$space" -p "RootDirectory=$root" \
		/usr/bin/unshare --uts /bin/sh -c 'hostname "$0" && exec "$@"' "$host" "${@:2}"
}

end() {
	systemctl stop ik-source-visitors ik-source-sshd ik-source-web ik-source-php 2>/dev/null || true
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
	printf '127.0.0.1 localhost\n%s %s\n' "$ip" "$host" >"$root/etc/hosts"
}
network() {
	ip netns add "$space"
	ip link add ik-source0 type veth peer name eth0 netns "$space"
	ip addr add 11.22.44.1/24 dev ik-source0
	ip link set ik-source0 up
	ip -n "$space" addr add "$ip/24" dev eth0
	ip -n "$space" link set eth0 up
	ip -n "$space" link set lo up
	ip -n "$space" addr add "$visitor/24" dev eth0
	ip -n "$space" route add default via 11.22.44.1
	# The address at which the internet reaches this server, if nothing else gave it that one.
	if [[ -z $(ip -o addr show to "$new/32") ]]; then ip addr add "$new/32" dev ik-source0; fi
	printf '%s %s\n' "$ip" "$host" >>/etc/hosts
}

# starts: the old server runs, with the accounts that it has. NAME DOMAIN [NAME DOMAIN]...
starts() {
	local a out
	homes >"$top/before"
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
	# Some images of a system have no cron. This is enough of one, as nothing runs jobs over there.
	[[ -x $root/usr/bin/crontab ]] || {
		cat >"$root/usr/bin/crontab" <<-'C'
			#!/bin/sh
			f=/var/spool/crontab-$2
			case $3 in
			-l) cat "$f" 2>/dev/null || { echo "no crontab for $2" >&2; exit 1; } ;;
			-) cat >"$f" ;;
			*) cat "$3" >"$f" ;;
			esac
		C
		chmod 755 "$root/usr/bin/crontab"
	}
	for a in "$@"; do
		[[ $a == *.* || ! -f $panel/accounts/cpmove-$a/cron/$a ]] || chroot "$root" crontab -u "$a" "/usr/local/cpanel/made-up/accounts/cpmove-$a/cron/$a"
	done
	web "$@"
	service ik-source-sshd /bin/sh -c 'exec /usr/sbin/sshd -D -e -f /etc/ssh/old.conf'
	for _ in $(seq 50); do
		if timeout 1 bash -c "exec 3<>/dev/tcp/$ip/22" 2>/dev/null; then break; fi
		sleep 0.2
	done
	ssh-keyscan -t ed25519 "$ip" 2>/dev/null | grep -q ed25519 || {
		journalctl -u ik-source-sshd --no-pager | tail -20 >&2
		exit 1
	}
	for _ in $(seq 150); do
		out=$(old "$2" /where.php || true)
		[[ $out == *" 200" ]] && break
		sleep 0.2
	done
	expect "what the old server's site says" "$out" "there $visitor  200"
	((failures == 0)) || journalctl -u ik-source-web -u ik-source-php --no-pager | tail -30 >&2
	echo "$host"
}
# all WHAT FOLDER: asks for the pages of all sites, WHERE they are: there, or here. What comes is in a file for each, in FOLDER. Of
# PHP, only the version may be another one.
all() {
	local from=$1 to=$2
	rm -rf "$to"
	mkdir -p "$to"
	export -f old visit there
	export space visitor ip to from
	# shellcheck disable=SC2016 # for that shell
	while read -r _ domain _ state others; do
		[[ $state == active ]] || continue
		for d in $domain $others; do printf '%s /\n' "$d"; done
		printf '%s /guests.php\n%s /page-2.html\n' "$domain" "$domain"
	done <"$top/accounts" | xargs -P 12 -L 1 bash -c '
		if [[ $from == there ]]; then out=$(old "$0" "$1"); else out=$(visit "$0" "$1"); fi
		sed "s/PHP [78]/PHP/" <<<"$out" >"$to/$0${1//\//_}"' || true
}

# boxes [NAME]...: each mailbox of the accounts that run, but for these, with how many messages it has there, and here
boxes() {
	local user domain home state box
	export -f mail
	export here
	# shellcheck disable=SC2016 # for that shell
	while read -r user domain home state _; do
		[[ $state == active && " $* " != *" $user "* ]] || continue
		for box in "$root$home/mail/$domain"/*/; do
			[[ -d $box/cur ]] || continue
			printf '%s@%s %s\n' "$(basename "$box")" "$domain" "$(find "$box/cur" "$box/new" -type f | wc -l)"
		done
	done <"$top/accounts" | xargs -r -P 8 -L 1 bash -c 'printf "%s %s %s\n" "$0" "$1" "$(mail "$0" count INBOX)"' || true
}

# leave FOLDER [NAME]...: forgets the pages of these accounts, and those of a domain that is named
leave() {
	local d
	awk -v names=" ${*:2} " '{for (i = 2; i <= NF; i++) if (i != 3 && i != 4 && (index(names, " " $1 " ") || index(names, " " $i " "))) print $i}' "$top/accounts" | while read -r d; do
		rm -f "$1/$d"_*
	done
}

case $action in
source-plant)
	(($# >= 4)) || usage
	[[ -x $cpmove ]] || {
		fail "the program that makes accounts up is not in dist/tools"
		exit 1
	}
	end
	copy
	"$cpmove" server "$root" "$ip" now "$name" "${@:4}"
	starts "$name" "${@:4}"
	;;
source-host)
	(($# == 5)) || usage
	end
	copy
	"$cpmove" host "$root" "$ip" "$4" "$5" >"$top/accounts"
	mapfile -t those < <(cut -d' ' -f1,2 "$top/accounts" | tr ' ' '\n')
	starts "${those[@]}"
	all there "$top/pages"
	expect "sites that do not answer over there" "$(grep -L ' 200$' "$top"/pages/*_ | wc -l)" 0
	expect "accounts over there" "$(wc -l <"$top/accounts")" "$5"
	homes >"$top/before"
	;;
source-closed)
	all here "$top/closed"
	leave "$top/closed" "${@:4}"
	expect "sites that anybody sees" "$(grep -L ' 503$' "$top"/closed/*_ | wc -l)" 0
	;;
source-moved)
	for x in here there; do
		all "$x" "$top/$x"
		leave "$top/$x" "${@:4}"
		leave "$top/pages" "${@:4}"
		expect "pages that are another one than before, $x" "$(diff -rq "$top/pages" "$top/$x" | head -5 | paste -sd';')" ""
	done
	different=
	while read -r user _ home state _; do
		[[ $state == active && " ${*:4} " != *" $user "* ]] || continue
		diff -rq --no-dereference -x .htaccess "$root$home/public_html" "/home/$user/public_html" >/dev/null 2>&1 || different+="$user "
	done <"$top/accounts"
	expect "accounts whose files differ" "$different" ""
	different=
	while read -r user domain _ state _; do
		[[ $state == suspended ]] || continue
		out=$(visit "$domain" / || true)
		[[ $out == *"is not available"*" 503" ]] || different+="$user "
	done <"$top/accounts"
	expect "suspended accounts whose site does not say so here" "$different" ""
	boxes "${@:4}" >"$top/boxes"
	expect "mailboxes with another number of messages" "$(awk '$2 != $3' "$top/boxes" | head -5 | paste -sd';')" ""
	if [[ $(wc -l <"$top/boxes") -ge 5 ]]; then ok "$(wc -l <"$top/boxes") mailboxes with $(awk '{n += $2} END {print n}' "$top/boxes") messages"; else fail "there are only $(wc -l <"$top/boxes") mailboxes"; fi
	expect "files over there that are not as they were" "$(homes | diff "$top/before" - | head -5 | paste -sd';')" ""
	;;
source-let)
	(($# == 4)) || usage
	base64 -d <<<"$4" >"$root/root/.ssh/authorized_keys"
	echo >>"$root/root/.ssh/authorized_keys"
	chmod 600 "$root/root/.ssh/authorized_keys"
	;;
source-fingerprint)
	chroot "$root" ssh-keygen -lf /etc/ssh/old_ed25519.pub
	;;
source-later)
	(($# >= 4)) || usage
	"$cpmove" server "$root" "$ip" later "$name" "${@:4}"
	chroot "$root" /usr/local/cpanel/scripts/rebuildhttpdconf
	chroot "$root" /usr/local/cpanel/scripts/restartsrv_httpd --graceful
	homes >"$top/before"
	;;
source-here)
	(($# == 4)) || usage
	domain=$4
	same
	for x in mail etc logs .cpanel; do
		[[ -e /home/$name/$x ]] && fail "/home/$name/$x came along"
	done
	has "https://$domain/ is closed to visitors" "$(awaited "$domain" / 503)" " 503"
	expect "guests in its database" "$(root_sql "SELECT COUNT(*) FROM ${name}_shop.guests")" 500
	expect "guests in its other database" "$(root_sql "SELECT COUNT(*) FROM \`${name}_Old-1\`.guests")" 3
	counted "info@$domain" 3
	expect "their marks" "$(mail "info@$domain" marks INBOX)" "Flagged Seen"
	expect "messages of bert@$domain" "$(mail "bert@$domain" count INBOX)" 1
	if [[ -e /home/$name/cron.log ]]; then fail "its job ran before anybody said so"; else ok "its job waits"; fi
	expect "what is left of the way of its files" "$(find "/home/$name" -maxdepth 1 -name '.innkeeper-*' | paste -sd' ')" ""
	;;
source-changed)
	(($# == 4)) || usage
	domain=$4
	same
	expect "a file that is new there" "$(cat "/home/$name/public_html/later.txt" 2>&1)" "came later"
	if [[ -e /home/$name/public_html/old.phtml ]]; then fail "a file that is gone there is still here"; else ok "a file that is gone there is gone here"; fi
	expect "guests in its database" "$(root_sql "SELECT COUNT(*) FROM ${name}_shop.guests")" 507
	expect "guests in a database that is new" "$(root_sql "SELECT COUNT(*) FROM ${name}_later.guests")" 2
	expect "users who may use it" "$(root_sql "SELECT COUNT(DISTINCT GRANTEE) FROM information_schema.SCHEMA_PRIVILEGES WHERE GRANTEE LIKE '''${name}\_%''@''localhost''' AND TABLE_SCHEMA LIKE '${name}%later'")" 1
	counted "info@$domain" 5
	counted "newcomer@$domain" 1
	has "https://later-$domain/, which is closed, too" "$(awaited "later-$domain" / 503)" " 503"
	expect "events of what is new" "$(core_sql "SELECT string_agg(DISTINCT action, ' ' ORDER BY action) FROM audit_events WHERE action IN ('hosting.site_created', 'mail.mailbox_created', 'hosting.database_created') AND details->>'project' = '$name' AND concat_ws(' ', details->>'name', details->>'address') ~ 'later|newcomer'")" "hosting.database_created hosting.site_created mail.mailbox_created"
	;;
source-traps)
	(($# == 5)) || usage
	domain=$4 other=$5
	for x in public_html/passwd.txt:/etc/passwd "public_html/others:/home2/$other" loot:/etc up:../../../../etc; do
		expect "${x%%:*}, a link still" "$(readlink "/home/$name/${x%%:*}")" "${x#*:}"
	done
	expect "pipes, devices and rights that came along" "$(find "/home/$name" -xdev \( -type b -o -type c -o -type p -o -perm /6000 -type f \) | paste -sd' ')" ""
	if [[ -e /home/$name/closed.txt ]]; then fail "a file came that only root may read there"; else ok "what only root may read there did not come"; fi
	expect "a file with an odd name" "$(cat "/home/$name/public_html/"a*another.txt 2>&1)" "an odd name"
	# But for the one that Dovecot makes for its automatic answer.
	expect "links in its mail" "$(find "/home/.innkeeper/mail/$name" ! -type f ! -type d ! -lname own-rules/webmail.sieve -printf '%P -> %l\n' | paste -sd,)" ""
	expect "what is not its own in its mail" "$(find "/home/.innkeeper/mail/$name" -mindepth 1 ! -uid "$((900000000 + uid - 100000))" | wc -l)" 0
	for x in /passwd.txt /others/public_html/config.php; do
		out=$(visit "$domain" "$x" || true)
		if [[ $out == *root:x:* || $out == *DB_PASSWORD* || $out == *" 200" ]]; then fail "https://$domain$x: $out"; else ok "https://$domain$x: ${out: -4}"; fi
	done
	;;
source-live)
	(($# == 4)) || usage
	domain=$4
	for d in "$domain" "blog.$domain"; do
		has "https://$d/" "$(awaited "$d" / 200)" "<h1>$d</h1><p>PHP 8</p> 200"
	done
	has "a site that is new" "$(awaited "later-$domain" / 200)" "PHP 8</p> 200"
	has "a page that needs the database, with the old password and the old path" "$(visit "$domain" /guests.php || true)" "<li>Guest 507 of ${name}_shop</li>"
	for _ in $(seq 1 90); do
		[[ -s /home/$name/cron.log ]] && break
		sleep 1
	done
	expect "its job, with PHP" "$(head -1 "/home/$name/cron.log" 2>/dev/null)" "8 token-of-$name"
	;;
source-visitors)
	(($# == 4)) || usage
	rm -f "$top/visitors" "$top/visitors.stop"
	service=(-p "NetworkNamespacePath=/run/netns/$space")
	systemd-run --quiet --collect --unit=ik-source-visitors "${service[@]}" \
		python3 -I "$here/visitors.py" "$ip" "$4" "$top/visitors" "$root/home2/$name/mail/$4/info" "$(stat -c %u "$root/home2/$name")"
	for _ in $(seq 50); do
		if [[ $(grep -c ' 200 there$' "$top/visitors" 2>/dev/null) -ge 3 ]]; then break; fi
		sleep 0.2
	done
	expect "the first orders" "$(head -3 "$top/visitors" | cut -d' ' -f1,3- | paste -sd,)" "1 200 there,2 200 there,3 200 there"
	;;
source-tied)
	(($# == 4)) || usage
	page=$root/home2/$name/public_html/index.php
	{ echo "<?php if (!is_dir('/usr/local/cpanel')) { http_response_code(500); exit('No licence for this server'); } ?>"; cat "$page"; } >"$page.new"
	chown --reference="$page" "$page.new"
	mv "$page.new" "$page"
	homes >"$top/before"
	has "https://$4/ over there" "$(old "$4" /)" "PHP 8</p> 200"
	;;
source-stays)
	(($# == 4)) || usage
	domain=$4
	has "https://$domain/ on the old server" "$(old "$domain" /)" "PHP 8</p> 200"
	expect "where that ran" "$(old "$domain" /where.php)" "there $visitor  200"
	expect "its jobs that stand still over there" "$(crontab_there | grep -c '^#' || true)" 0
	expect "its jobs over there" "$(crontab_there | grep -c '^[*@]' || true)" 2
	expect "its address in the DNS" "$(zone "$domain" | awk -v d="$domain" '$1 == d && $3 == "A" {print $4}')" "$ip"
	expect "rules of ours over there" "$(find "$root/etc/apache2/conf.d/userdata" -path "*/$name/*" -type f 2>/dev/null | wc -l)" 0
	has "https://$domain/ is closed to visitors here" "$(awaited "$domain" / 503)" " 503"
	;;
source-led)
	(($# == 5)) || usage
	domain=$4
	for d in "$domain" "blog.$domain"; do
		has "https://$d/ by way of the old server" "$(old "$d" /)" "PHP 8</p> 200"
	done
	# The visitor's own address, not the old server's.
	expect "where that ran, and who came" "$(old "$domain" /where.php)" "here $visitor  200"
	# A name may have no certificate over there, so nobody is sent to HTTPS.
	expect "without encryption" "$(there curl -s --noproxy '*' --interface "$visitor" --max-time 20 --resolve "$domain:80:$ip" "http://$domain/where.php")" "here $visitor"
	rules=$(find "$root/etc/apache2/conf.d/userdata" -path "*/$name/*" -type f 2>/dev/null | wc -l)
	if [[ $5 == rules ]]; then expect "files with rules" "$rules" 2; else expect "files with rules" "$rules" 0; fi
	expect "its jobs over there that still run" "$(crontab_there | grep -vc '^#innkeeper#' || true)" 0
	runs() { grep -c . "/home/$name/cron.log" 2>/dev/null || true; }
	before=$(runs)
	for _ in $(seq 1 90); do
		[[ $(runs) -gt $before ]] && break
		sleep 1
	done
	if [[ $(runs) -gt $before ]]; then ok "its job runs here"; else fail "its job does not run here"; fi
	z=$(zone "$domain")
	has "its address in the DNS over there" "$z" "$domain 300 A $new"
	has "its panel's address there" "$z" "cpanel.$domain 14400 A $ip"
	has "who may send its mail" "$z" "$domain 300 TXT v=spf1 ip4:$new ip4:$ip +a +mx ~all"
	expect "what else led there" "$(awk -v ip="$ip" '$4 == ip && $1 !~ /^cpanel\./' <<<"$z")" ""
	if [[ $5 == panel ]]; then
		is=$(mail "info@$domain" count INBOX)
		junk=$(mail "info@$domain" count Junk)
		# The checks of mail closed them in the system's firewall when they were done.
		bash "$here/post.sh" post-ports "$name" "$uid" open
		received="Received: from mx.far.iktest ([198.18.53.80]:4711 helo=mx.far.iktest) by old.iktest with esmtps (Exim 4.98) id 1abcde-000000-00; Tue, 29 Dec 2026 06:00:00 +0000"
		expect "a message that the old server passes on" "$(printf '%s\nFrom: <x@far.iktest>\nTo: <info@%s>\nSubject: hello\n\nHello.\n' "$received" "$domain" | mail_here x@far.iktest "info@$domain")" taken
		expect "one that is spam is not sent back" "$(printf '%s\nFrom: <x@far.iktest>\nTo: <info@%s>\nSubject: test\n\nXJS*C4JDBQADN1.NSBN3*2IDNEN*GTUBE-STANDARD-ANTI-UBE-TEST-EMAIL*C.34X\n' "$received" "$domain" | mail_here x@far.iktest "info@$domain")" taken
		for _ in $(seq 1 30); do
			[[ $(mail "info@$domain" count Junk) == "$((junk + 1))" && $(mail "info@$domain" count INBOX) == "$((is + 1))" ]] && break
			sleep 1
		done
		expect "messages in the inbox, and in Junk" "$(mail "info@$domain" count INBOX) $(mail "info@$domain" count Junk)" "$((is + 1)) $((junk + 1))"
		bash "$here/post.sh" post-ports "$name" "$uid" close
	fi
	;;
source-orders)
	(($# == 4)) || usage
	touch "$top/visitors.stop"
	for _ in $(seq 100); do
		systemctl is-active -q ik-source-visitors || break
		sleep 0.2
	done
	expect "what visitors read, one after the other" "$(cut -d' ' -f3- "$top/visitors" | uniq | paste -sd,)" "200 there,503 moving,200 here"
	printf '      they read that for %s seconds\n' "$(awk '$4 == "moving" {if (!a) a = $2; b = $2} END {printf "%.0f", b - a}' "$top/visitors")"
	expect "orders that are lost, or here twice" "$(diff <(awk '$3 == 200 {print $1}' "$top/visitors") "/home/$name/orders.txt" | head -5 | paste -sd';')" ""
	expect "orders that came to the old server alone" "$(sort "$root/home2/$name/orders.txt" | comm -23 - <(sort "/home/$name/orders.txt") | wc -l)" 0
	has "the email of these minutes" "$(mail "info@$4" read INBOX "In these minutes" | tail -3)" "while the site was moving"
	;;
source-back)
	(($# == 4)) || usage
	bash "$here/source.sh" source-stays "$name" "$uid" "$4" || failures=1
	expect "where its mail goes over there" "$(chroot "$root" /usr/sbin/exim -bt "info@$4" | grep -c manualmx || true)" 0
	;;
source-older)
	sed -i 's/"OldPanel": false/"OldPanel": true/' "$panel/web.json"
	expect "this cPanel is an older one" "$(grep -c '"OldPanel": true' "$panel/web.json")" 1
	;;
source-forgotten)
	expect "keys for old servers" "$(find "$agent/old-servers" -type f 2>/dev/null | wc -l)" 0
	expect "what is left of accounts that were packed" "$(find "$agent" \( -name 'account.tar*' -o -name home.tar -o -name home.json \) 2>/dev/null | paste -sd' ')" ""
	expect "folders of ours over there" "$(find "$root/home" "$root/home2" "$root/tmp" "$root/root" -maxdepth 1 -name 'innkeeper-????????-????????' | paste -sd' ')" ""
	expect "what is different in the homes over there" "$(homes | diff "$top/before" - | head -5 | paste -sd';')" ""
	expect "what cPanel was asked for" "$(awk '$1 != "whmapi1" {print $1; next} {for (i = 2; i <= NF; i++) if ($i !~ /^-/) {print $i; break}}' "$panel/asked" | sort -u | paste -sd' ')" "get_domain_info listaccts listips listpkgs mass_edit_dns_zone parse_dns_zone php_get_vhost_versions pkgacct set_manual_mx_redirects set_service_proxy_backends unset_all_service_proxy_backends unset_manual_mx_redirects"
	for secret in "it's a secret of $name" "nobody knows $name" "token-of-$name" "says $name"; do
		out=$(grep -rlF --exclude=desired.json -- "$secret" /var/lib/innkeeper/moves "$agent" 2>/dev/null | paste -sd' ') || true
		expect "files of the server with '$secret'" "$out" ""
		expect "'$secret' in the journal" "$(journalctl -u 'innkeeper*' --since -2h -o cat | grep -cF -- "$secret" || true)" 0
	done
	;;
source-gone)
	end
	;;
*) usage ;;
esac
((failures == 0))
