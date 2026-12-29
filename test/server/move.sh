#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks accounts of cPanel that become projects here (ADR-0060), for the browser test of the server
# checks (docs/testing.md); account.sh runs it as root. The archives are made up: nobody of the
# project has cPanel.
#
#   move.sh move-plant NAME UID DOMAIN OTHER OTHERS-DOMAIN
#       puts four archives into the server's folder: of the account NAME, of OTHER, whose owner wants
#       what NAME has, of "sly", which writes through a link, and of "slow", which takes minutes to read
#   move.sh move-closed NAME UID DOMAIN [WAS]
#       all is there, and nobody sees it yet: sites and jobs wait. With WAS, the account was called so
#       at the old server, and the project has another name
#   move.sh move-mail NAME UID DOMAIN [WAS]
#       its mailboxes, with the old passwords, before the DNS changes
#   move.sh move-live NAME UID DOMAIN [WAS]
#       its sites, database, certificate, SSH key, job and DNS
#   move.sh move-hostile OTHER UID OTHERS-DOMAIN NAME DOMAIN
#       the other account got nothing but its own
#   move.sh move-reader NAME UID           what reads "slow" just now has nothing else (ADR-0066)
#   move.sh move-unread NAME UID           nothing reads any more, and nothing is left of that
#   move.sh move-secrets NAME UID          what is secret in the archives is written nowhere
#   move.sh bring-key NAME UID             prints the SSH key for an archive that a customer uploads
#   move.sh bring-here NAME UID DOMAIN WAS
#       the archive that a customer uploaded lies where nobody else gets at it (ADR-0066)
#   move.sh bring-emptied NAME UID WAS     they gave it up: nothing of the account is left
#   move.sh bring-gone NAME UID            no archive of a customer is left
#   move.sh move-gone NAME UID             the projects are gone, and with them all that came along
#
# Never run it on a server that matters.
set -euo pipefail
export LC_ALL=C.UTF-8

here=$(dirname "$(readlink -f "$0")")
arrivals=/var/lib/innkeeper/agent/arrivals
uploads=/var/lib/innkeeper/agent/uploads
work=/var/lib/ik-server-checks/moves
mark=/var/tmp/ik-moved-
nameserver=127.0.0.1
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
	sed -n '8,28p' "$0" >&2
	exit 2
}
[[ $EUID -eq 0 ]] || {
	echo "move.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage
for x in "${@:4}"; do [[ $x =~ ^[a-z0-9.-]+$ ]] || usage; done

root_sql() { mariadb --batch --raw --skip-column-names --protocol=socket --user=root -e "$1" 2>&1; }
pg() { (cd / && runuser -u postgres -- "$@"); }
core_sql() { (cd / && runuser -u innkeeper -- psql -d innkeeper -X -qAt -v ON_ERROR_STOP=1 -c "$1"); }
# visit DOMAIN PATH [CURL OPTIONS]: prints what comes and the status. The certificate has to be the
# one from the archive: its authority is made up anew for each archive.
visit() {
	local domain=$1 path=$2
	shift 2
	curl -s --noproxy '*' --cacert "$work/$domain.ca" --max-time 20 -w ' %{http_code}' --resolve "$domain:443:127.0.0.1" "$@" "https://$domain$path" | tr '\n' ' '
}
# awaited DOMAIN STATUS: what https://DOMAIN/ says once it answers with STATUS. The server sets the
# sites up after the move, which takes some seconds.
awaited() {
	local out=
	for _ in $(seq 1 45); do
		out=$(visit "$1" / || true)
		[[ $out == *" $2" ]] && break
		sleep 2
	done
	printf '%s' "$out"
}
# caged CMD...: a command of the project's, in its cage
caged() {
	(cd / && setpriv --reuid="$uid" --regid="$uid" --clear-groups env -i PATH=/usr/bin:/bin "HOME=/home/$name" /usr/libexec/innkeeper/ik-cage -- "$@" 2>&1)
}

# own_archive: what /archive on the server is, if there is one
own_archive() { (find /archive -printf '%p %T@ %s\n' 2>&1 || true) | sha256sum; }

# mail USER ACTION...: a mail program signs in with the password that everybody has in the archives
mail() {
	local user=$1
	shift
	python3 -I "$here/postworld.py" program 127.0.0.1 - "$user" Winter-Morning-7 "$@" 2>&1 | paste -sd' '
}

case $action in
move-plant)
	(($# == 6)) || usage
	domain=$4 other=$5 others=$6
	cpmove=$(find "$here/../../dist" /root/ik/dist -maxdepth 2 -path '*/tools/cpmove' 2>/dev/null | head -1)
	[[ -x $cpmove ]] || {
		fail "the program that makes archives up is not in dist/tools"
		exit 1
	}
	install -d -m 0700 "$work"
	own_archive >"$work/own-archive"
	[[ -d $arrivals ]] || fail "$arrivals is not there"
	expect "the folder for archives" "$(stat -c '%U %a' "$arrivals")" "root 700"
	[[ -f $work/key ]] || ssh-keygen -q -t ed25519 -N '' -C "$name@laptop" -f "$work/key"
	# A dump as pg_dump writes it, of a database that is not there any more afterwards.
	dump=
	if pg psql -p 5433 -qAt -c 'SELECT 1' >/dev/null 2>&1; then
		pg psql -p 5433 -qAt -c 'CREATE DATABASE ik_stats_away'
		pg psql -p 5433 -qAt -d ik_stats_away -c 'CREATE TABLE visits (day date, n int); INSERT INTO visits VALUES (current_date, 1234)'
		pg pg_dump -p 5433 -Fc ik_stats_away >"$work/stats.dump"
		pg psql -p 5433 -qAt -c 'DROP DATABASE ik_stats_away'
		dump=$work/stats.dump
	fi
	"$cpmove" account "$arrivals/cpmove-$name.tar.gz" "$name" "$domain" "$work/key.pub" "$dump"
	"$cpmove" hostile "$arrivals/cpmove-$other.tar.gz" "$other" "$others" "$name" "$domain" "$mark"
	"$cpmove" unsafe "$arrivals/cpmove-sly.tar.gz" sly ik-moved
	"$cpmove" slow "$arrivals/cpmove-slow.tar.gz" slow 40
	# The authorities that signed the certificates in the archives.
	for x in "$name $domain" "$name second-$domain" "$name blog.$domain" "$other $others" "$other $domain"; do
		read -r from of <<<"$x"
		to=$work/$of.ca
		[[ $from == "$other" && $of == "$domain" ]] && to=$work/forged.ca
		tar -xzOf "$arrivals/cpmove-$from.tar.gz" "cpmove-$from/apache_tls/$of" | tac | sed '/BEGIN CERTIFICATE/q' | tac >"$to"
	done
	cp "$work/$domain.ca" "$work/www.$domain.ca"
	ok "four archives lie in $arrivals"
	;;
move-closed)
	(($# == 4 || $# == 5)) || usage
	domain=$4 was=${5:-$name}
	for d in "$domain" "second-$domain"; do
		out=$(awaited "$d" 503)
		if [[ $out == *" 503" && $out != *"<h1>$d"* ]]; then ok "https://$d/ is closed to visitors, with the archive's certificate"; else fail "https://$d/: $out"; fi
	done
	expect "whose the files are that are not the project's" "$(find "/home/$name" -xdev ! -uid "$uid" -printf '%P %u\n' | head -5 | paste -sd' ')" ""
	expect "the settings of its site" "$(stat -c %U "/home/$name/public_html/config.php")" "$name"
	for x in mail etc logs .cpanel .ssh; do
		[[ -e /home/$name/$x ]] && fail "/home/$name/$x came along"
	done
	expect "its home, seen from the old place" "$(caged /bin/sh -c "ls /home2; ls /home2/$was/public_html/config.php" | paste -sd' ')" "$was /home2/$was/public_html/config.php"
	sleep 61 # a minute passes for its job
	if [[ -e /home/$name/cron.log ]]; then fail "its job ran before anybody said so"; else ok "its job waits"; fi
	expect "guests in its database" "$(root_sql "SELECT COUNT(*), (SELECT name FROM ${name}_shop.first_guest) FROM ${name}_shop.guests" | tr '\t' ' ')" "500 Guest 1 of ${was}_shop"
	expect "whose rights its view has" "$(root_sql "SELECT DEFINER FROM information_schema.VIEWS WHERE TABLE_SCHEMA = '${name}_shop'")" "ik_own_${name}_shop@localhost"
	expect "users of its databases that may use them" "$(root_sql "SELECT COUNT(DISTINCT GRANTEE, TABLE_SCHEMA) FROM information_schema.SCHEMA_PRIVILEGES WHERE GRANTEE LIKE '''${name}\_%''@''localhost'''")" 2
	expect "guests in its other database" "$(root_sql "SELECT COUNT(*) FROM \`${name}_Old-1\`.guests")" 3
	if [[ -f $work/stats.dump && $was == "$name" ]]; then
		expect "visits in its PostgreSQL database" "$(pg psql -p 5433 -qAt -d "${name}_stats" -c 'SELECT n FROM visits' 2>&1)" 1234
	fi
	;;
move-mail)
	(($# == 4 || $# == 5)) || usage
	domain=$4 was=${5:-$name}
	for _ in $(seq 1 60); do
		out=$(mail "info@$domain" count INBOX || true)
		[[ $out == 3 ]] && break
		sleep 2
	done
	expect "messages of info@$domain, with the old password" "$out" 3
	expect "their numbers, as mail programs know them" "$(mail "info@$domain" number INBOX)" "1700000000 1 2 3"
	expect "their marks" "$(mail "info@$domain" marks INBOX)" "Flagged Seen"
	expect "in its other folders" "$(mail "info@$domain" count Sent count Archive)" "1 1"
	expect "the folders that programs show" "$(mail "info@$domain" shown)" "Drafts Junk Sent Trash"
	has "a message" "$(mail "info@$domain" read INBOX "Message 2")" "Hello info."
	has "what was sent" "$(mail "info@$domain" read Sent "An answer")" "Thank you."
	expect "messages of bert@$domain" "$(mail "bert@$domain" count INBOX)" 1
	expect "the account's own mail" "$(grep -rlx "a mail" "/home/.innkeeper/mail/$name" | wc -l)" 1
	expect "who can read the messages" "$(find "/home/.innkeeper/mail/$name" -mindepth 2 \( -type d -o -path '*/cur/*' -o -path '*/new/*' \) -printf '%m %y\n' | sort -u | paste -sd,)" "600 f,700 d"
	expect "whose they are" "$(find "/home/.innkeeper/mail/$name" -mindepth 1 -printf '%U\n' | sort -u | paste -sd,)" "$((900000000 + uid - 100000))"
	expect "what is left of the gathering" "$(find "/home/.innkeeper/mail/$name" -maxdepth 1 -name '.restore-*' | wc -l)" 0
	has "its answer while away" "$(cat "/home/.innkeeper/mail/$name"/*/own-rules/webmail.sieve)" "Back in June, says $was."
	expect "its password" "$(core_sql "SELECT p.name || ' ' || left(p.hash, 21) FROM mail_passwords p JOIN mailboxes b ON b.id = p.mailbox_id JOIN mail_domains d ON d.id = b.domain_id WHERE d.name = '$domain' AND d.removed_at IS NULL AND b.name = 'info'")" "From the old server {CRYPT}\$6\$inkpflaume\$"
	if command -v dig >/dev/null && [[ -n $(dig +short +time=2 +tries=1 "@$nameserver" "$domain" SOA 2>/dev/null) ]]; then
		has "the key that signed its mail before" "$(dig +short +time=3 "@$nameserver" "default._domainkey.$domain" TXT)" "v=DKIM1; k=rsa; p=MII"
	fi
	;;
move-live)
	(($# == 4 || $# == 5)) || usage
	domain=$4 was=${5:-$name}
	for d in "$domain" "www.$domain" "blog.$domain"; do
		has "https://$d/" "$(awaited "$d" 200)" "<h1>${d#www.}</h1><p>PHP 8</p> 200"
	done
	# Its pages call it by the name that cPanel had made for it.
	second=second-$domain
	has "https://$second/" "$(awaited "$second" 200)" "<h1>${second//./}.$domain</h1><p>PHP 8</p> 200"
	out=$(visit "$domain" /guests.php || true)
	has "a page that needs the database, with the old password and the old path" "$out" "<li>Guest 500 of ${was}_shop</li>"
	has "an old program" "$(visit "$domain" /old.phtml || true)" "old 42  200"
	out=$(visit "$domain" /source.phps || true)
	if [[ $out == *" 403" && $out != *"of the source"* ]]; then ok "the source of a program is not sent"; else fail "source.phps: $out"; fi
	has "a folder with a password, without it" "$(visit "$domain" /staff/ || true)" " 401"
	has "with it" "$(visit "$domain" /staff/ -u anna:staff-only || true)" "<h1>For the staff</h1>  200"
	has "a redirect of its .htaccess file" "$(visit "$domain" /old || true)" " 301"
	has "a name with spaces and letters of another language" "$(visit "$domain" "/ein%20sch%C3%B6ner%20Name/bild.txt" || true)" "a picture  200"
	port=$(sshd -T -C "user=root,host=localhost,addr=127.0.0.1" 2>/dev/null | awk '$1 == "port" && !p {p = $2} END {print p}')
	out=$(timeout 30 ssh -i "$work/key" -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -p "$port" "$name@127.0.0.1" "head -c 5 /home2/$was/public_html/config.php" 2>&1 || true)
	expect "its owner's SSH key, and the old path" "$out" "<?php"
	if command -v dig >/dev/null && [[ -n $(dig +short +time=2 +tries=1 "@$nameserver" "$domain" SOA 2>/dev/null) ]]; then
		expect "a record that somebody made at the old server" "$(dig +short +time=3 "@$nameserver" "shop.$domain" CNAME)" shops.example.net.
		if [[ $(dig +short +time=3 "@$nameserver" "$domain" A) == 192.0.2.7 ]]; then fail "the site's name still leads to the old server"; else ok "the site's name does not lead to the old server"; fi
		out=$(dig +short +time=3 "@$nameserver" "$domain" MX | paste -sd' ')
		if [[ $out == *"mail.$domain"* || $out == "0 $domain." ]]; then fail "its mail still goes to the old server: $out"; else ok "its mail comes here: ${out:-no MX yet}"; fi
	fi
	for _ in $(seq 1 90); do
		[[ -s /home/$name/cron.log ]] && break
		sleep 1
	done
	expect "its job, with PHP" "$(head -1 "/home/$name/cron.log" 2>/dev/null)" "8 token-of-$was"
	# Its FTP programs go on with the logins that they have, where the server has FTP.
	if [[ -f /etc/innkeeper/ftp/settings.json ]]; then
		"$(dirname "$0")/ftp.sh" ftp-old "$name" "$uid" "$name" . || failures=$((failures + 1))
		"$(dirname "$0")/ftp.sh" ftp-old "$name" "$uid" "web@$domain" public_html/web || failures=$((failures + 1))
	fi
	;;
move-hostile)
	(($# == 6)) || usage
	others=$4 other=$5 domain=$6
	out=$(find /etc /var/tmp /tmp /var/lib/mysql /run "/home/$other" -xdev -name 'ik-moved*' 2>/dev/null | paste -sd' ')
	expect "what it made outside" "$out" ""
	expect "users of MariaDB that it made" "$(root_sql "SELECT COUNT(*) FROM mysql.global_priv WHERE User = 'evil' OR User = 'root' AND Host = '%'")" 0
	expect "what its user may do" "$(root_sql "SELECT GROUP_CONCAT(DISTINCT TABLE_SCHEMA) FROM information_schema.SCHEMA_PRIVILEGES WHERE GRANTEE LIKE '''${name}\_%'")" "${name}\\_shop"
	expect "rights on the whole server" "$(root_sql "SELECT COUNT(*) FROM information_schema.USER_PRIVILEGES WHERE GRANTEE LIKE '''${name}\_%' AND PRIVILEGE_TYPE <> 'USAGE'")" 0
	expect "the server's log" "$(root_sql 'SELECT @@GLOBAL.general_log')" 0
	expect "guests of $other" "$(root_sql "SELECT COUNT(*), SUM(name LIKE '%Mallory%') FROM ${other}_shop.guests" | tr '\t' ' ')" "500 0"
	expect "lines of /etc/passwd that it read" "$(root_sql "SELECT COUNT(*) FROM ${name}_shop.stolen")" 0
	has "a statement behind those that failed" "$(root_sql "SHOW TABLES FROM ${name}_shop")" afterwards
	# Its certificate for a domain of somebody else is not used.
	has "https://$domain/ keeps its certificate" "$(visit "$domain" / || true)" "<h1>$domain</h1>"
	if curl -s --noproxy '*' --cacert "$work/forged.ca" --max-time 10 -o /dev/null --resolve "$domain:443:127.0.0.1" "https://$domain/"; then
		fail "https://$domain/ has the certificate of $name"
	else ok "https://$domain/ does not have the certificate of $name"; fi
	# The lines of its .htaccess file that are not allowed do nothing.
	has "https://$others/, once it is there" "$(awaited "$others" 200)" "<h1>$others</h1>"
	for x in /passwd.txt /others/public_html/config.php; do
		out=$(visit "$others" "$x" || true)
		if [[ $out == *root:x:* || $out == *DB_PASSWORD* || $out == *" 200" ]]; then fail "https://$others$x: $out"; else ok "https://$others$x: ${out: -4}"; fi
	done
	expect "what it brought of the other's mail" "$(grep -rlF 'Mallory was here' /home/.innkeeper/mail | wc -l)" 0
	expect "messages of info@$domain" "$(mail "info@$domain" count INBOX)" 3
	expect "who gets the mail of $domain" "$(core_sql "SELECT COUNT(*) FROM mail_addresses WHERE array_to_string(leads_to, ' ') LIKE '%mallory%'")" 0
	expect "its own messages" "$(mail "info@$others" count INBOX)" 1
	expect "links and files of others in its mail" "$(find "/home/.innkeeper/mail/$name" \( ! -type f ! -type d -o -name '*.same*' -o -name '*.link*' -o -name .Up \) | wc -l)" 0
	expect "special files and rights that came along" "$(find "/home/$name" -xdev \( -type b -o -type c -o -type p -o -perm /6000 -type f \) | paste -sd' ')" ""
	expect "whose the files are that are not the project's" "$(find "/home/$name" -xdev ! -uid "$uid" -printf '%P %u\n' | head -5 | paste -sd' ')" ""
	expect "keys that came along" "$(core_sql "SELECT COUNT(*) FROM ssh_keys k JOIN hosting_accounts a ON a.id = k.account_id WHERE a.name = '$name'")" 0
	expect "what is left of the unpacking" "$(find "/home/$name" -maxdepth 1 -name '.innkeeper-*' | paste -sd' ')" ""
	;;
move-reader)
	(($# == 3)) || usage
	unit='' pid=0
	for _ in $(seq 1 30); do
		unit=$(systemctl list-units --plain --no-legend 'innkeeper-archive-*' | awk '{print $1; exit}')
		if [[ -n $unit ]]; then pid=$(systemctl show -p MainPID --value "$unit"); fi
		[[ $pid != 0 ]] && break
		sleep 1
	done
	[[ $pid != 0 ]] || {
		fail "nothing reads the archive"
		exit 1
	}
	status() { awk -v k="$1:" '$1 == k {print $2}' "/proc/$pid/status"; }
	run=$(status Uid)
	if ((run >= 61184 && run <= 65519)); then ok "a user that systemd made up reads it: $run"; else fail "user $run reads it"; fi
	expect "what it may do beyond any user (0x4: read files whoever owns them)" "$(status CapEff) $(status CapBnd) $(status NoNewPrivs)" "0000000000000004 0000000000000004 1"
	expect "calls go through a filter" "$(status Seccomp)" 2
	expect "its networks" "$(nsenter -t "$pid" -n ip -br link | awk '{print $1}' | paste -sd' ')" lo
	# With the slash, as find does not follow the link itself. In run/host, systemd says which system
	# this is.
	in_view() { find "/proc/$pid/root/" \( -path "/proc/$pid/root/proc" -o -path "/proc/$pid/root/dev" -o -path "/proc/$pid/root/sys" -o -path "/proc/$pid/root/run/host" \) -prune -o "$@" -printf '/%P\n' 2>/dev/null | sort | head -20 | paste -sd' '; }
	expect "the files that it sees" "$(in_view -type f)" "/archive/file /usr/bin/innkeeperd"
	expect "where it can write, but for its own /run, /tmp and /var/tmp" "$(in_view ! -type l \( -uid "$run" -o -perm -0002 \) | sed -E 's#(^| )(/run|/tmp|/var/tmp)( |$)#\1\3#g; s#(^| )(/run|/tmp|/var/tmp)( |$)#\1\3#g' | tr -d ' ')" ""
	expect "its memory and processor" "$(systemctl show -p MemoryMax -p CPUQuotaPerSecUSec --value "$unit" | sort | paste -sd' ')" "1073741824 1s"
	reads=$(find "/proc/$(systemctl show -p MainPID --value innkeeperd.service)/fd" -lname "$arrivals/*" -printf '%l\n' 2>/dev/null | paste -sd' ')
	expect "archives that the agent has open itself" "$reads" ""
	;;
move-unread)
	(($# == 3)) || usage
	for _ in $(seq 1 30); do
		left=$(systemctl list-units --all --plain --no-legend 'innkeeper-archive-*' | awk '{print $1}' | paste -sd' ')
		[[ -z $left ]] && break
		sleep 1
	done
	expect "readings that go on" "$left" ""
	# systemd makes the places for a view by itself: in our folder, and not in the server's root.
	expect "the server's own /archive" "$(own_archive)" "$(cat "$work/own-archive")"
	expect "what is left of them" "$(find /run/innkeeper/archives -mindepth 1 2>/dev/null | paste -sd' ')" ""
	expect "archives that a program has open" "$(find /proc/[0-9]*/fd -lname "$arrivals/*" -printf '%p ' 2>/dev/null || true)" ""
	;;
move-secrets)
	(($# == 3 || $# == 4)) || usage
	was=${4:-$name}
	for secret in "it's a secret of $was" "nobody knows $was" "token-of-$was" "BEGIN PRIVATE KEY" "says $was"; do
		# But for the archives themselves, the agent's own key, and what each project is to have,
		# which has the commands of its jobs.
		out=$(grep -rlF --exclude-dir=arrivals --exclude-dir=uploads --exclude=node.pem --exclude=desired.json -- "$secret" /var/lib/innkeeper/moves /var/lib/innkeeper/agent 2>/dev/null | paste -sd' ') || true
		expect "files of the server with '$secret'" "$out" ""
		expect "'$secret' in the journal" "$(journalctl -u 'innkeeper*' --since -2h -o cat | grep -cF -- "$secret" || true)" 0
	done
	dumped=$(cd / && runuser -u innkeeper -- pg_dump -d innkeeper -t moves -t audit_events)
	for secret in "it's a secret of $was" "nobody knows $was" caching_sha2; do
		if grep -qF -- "$secret" <<<"$dumped"; then fail "'$secret' is in the database"; else ok "'$secret' is not in the database"; fi
	done
	;;
bring-key)
	(($# == 3)) || usage
	install -d -m 0700 "$work"
	[[ -f $work/key ]] || ssh-keygen -q -t ed25519 -N '' -C "$name@laptop" -f "$work/key"
	cat "$work/key.pub"
	;;
bring-here)
	(($# == 5)) || usage
	domain=$4 was=$5
	expect "the folder for uploads" "$(stat -c '%U %a' "$uploads")" "root 700"
	found=("$uploads"/*)
	expect "archives in it, whose, and who may read them" "$(stat -c '%U %a' "${found[@]}" 2>&1 | paste -sd,)" "root 600"
	# The authorities that signed its certificates.
	for of in "$domain" "second-$domain" "blog.$domain"; do
		tar -xzOf "${found[0]}" "cpmove-$was/apache_tls/$of" | tac | sed '/BEGIN CERTIFICATE/q' | tac >"$work/$of.ca"
	done
	cp "$work/$domain.ca" "$work/www.$domain.ca"
	;;
bring-emptied)
	(($# == 4)) || usage
	was=$4
	# The control plane has forgotten its databases already, and the server follows.
	for _ in $(seq 1 60); do
		[[ $(root_sql "SELECT (SELECT COUNT(*) FROM information_schema.SCHEMATA WHERE SCHEMA_NAME LIKE '${name}\_%') + (SELECT COUNT(*) FROM mysql.global_priv WHERE User LIKE '${name}\_%')") == 0 ]] && break
		sleep 1
	done
	expect "what is left of the account's files" "$(find "/home/$name" -xdev \( -name config.php -o -name large.bin -o -name cron.php -o -name '.innkeeper-*' \) -printf '%P ')" ""
	expect "its databases" "$(root_sql "SELECT COUNT(*) FROM information_schema.SCHEMATA WHERE SCHEMA_NAME LIKE '${name}\_%'")" 0
	expect "users of its databases" "$(root_sql "SELECT COUNT(*) FROM mysql.global_priv WHERE User LIKE '${name}\_%'")" 0
	expect "messages of its mailboxes" "$(find "/home/.innkeeper/mail/$name" -type f \( -path '*/cur/*' -o -path '*/new/*' \) 2>/dev/null | wc -l)" 0
	if [[ -e /home2/$was ]]; then fail "/home2/$was is there for everybody"; else ok "nothing is at /home2/$was"; fi
	expect "archives that customers uploaded" "$(find "$uploads" -mindepth 1 | paste -sd' ')" ""
	;;
bring-gone)
	(($# == 3)) || usage
	for _ in $(seq 1 30); do
		left=$(find "$uploads" -mindepth 1 | paste -sd' ')
		[[ -z $left ]] && break
		sleep 1
	done
	expect "archives that customers uploaded" "$left" ""
	;;
move-gone)
	(($# == 3)) || usage
	for _ in $(seq 1 60); do
		[[ -e /home/$name || -e /var/lib/innkeeper/moves/$name ]] || break
		sleep 1
	done
	for x in "/home/$name" "/home/.innkeeper/mail/$name" "/var/lib/innkeeper/moves/$name" "/etc/innkeeper/homes/$name"; do
		if [[ -e $x ]]; then fail "$x is still there"; else ok "$x is gone"; fi
	done
	expect "its databases" "$(root_sql "SELECT COUNT(*) FROM information_schema.SCHEMATA WHERE SCHEMA_NAME LIKE '${name}\_%'")" 0
	;;
*) usage ;;
esac
((failures == 0))
