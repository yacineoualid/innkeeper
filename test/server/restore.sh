#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks that backups can be put back (ADR-0028, decision 7), for the browser
# test of the server checks (docs/testing.md); account.sh runs it for its
# actions. Run it as root:
#
#   restore.sh restore-change NAME UID SITE DATABASE
#       writes down what a WordPress has in its newest backup, then changes it:
#       files deleted, changed and added, posts gone
#   restore.sh restore-watch NAME UID SITE DOMAIN
#       from the start of a restore in place to its end: restarts the agent in
#       the middle, and asks the site for its pages. Nobody may ever be offered
#       WordPress's installer, which the empty database would lead to
#   restore.sh restore-back NAME UID SITE DOMAIN DATABASE
#       the site is as it was written down, with the same owners and modes, its
#       database user works, and nothing is left of the restore
#   restore.sh restore-beside NAME UID FOLDER PATH ENGINE DATABASE COPY
#       PATH is in FOLDER as it is in the home, but for FIFOs, and COPY has what
#       DATABASE has
#   restore.sh restore-swap NAME UID SITE OTHER start|end
#       while SITE is put back in place, the project swaps its folder for a link
#       to OTHER's site. Nothing of OTHER's may change
#   restore.sh restore-app-change NAME UID APP
#       writes down what is in the volume "data" of a container app, PostgreSQL's
#       of its service "db", then drops the table that container.sh made
#   restore.sh restore-app-back NAME UID APP
#       the app runs again, and its database has that table and nothing newer.
#       Its files belong to the same users inside the containers
#   restore.sh whole-before NAME UID APP DOMAIN...
#       writes down all that a project has before it is removed: its files, some
#       of them odd, its databases, users and keys, what runs, and what its
#       sites answer at DOMAIN...
#   restore.sh whole-watch NAME UID start|end APP DOMAIN...
#       while a removed project is put back, restarts the agent twice, and looks
#       at the project all the time. Until its data is there, nothing of it may
#       run, and no site may answer but as it did before
#   restore.sh whole-after NAME UID APP DOMAIN...
#       the project is as it was written down, and nothing is left of the restore
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail
export LC_ALL=C.UTF-8 # sort, and messages, alike on every system

state=/var/lib/innkeeper/restore
keep=/run/ik-server-checks/restore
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
	sed -n '8,45p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "restore.sh: run me as root" >&2
	exit 2
}
(($# >= 4)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage

sql() { mariadb --batch --skip-column-names --protocol=socket --user=root -e "$1"; }
psql_in() { (cd / && runuser -u postgres -- psql -X -q -At -v ON_ERROR_STOP=1 -p 5433 -d "$1" -c "$2"); }

# files FOLDER: its files, folders and links with their owners, modes, and what
# is in them.
files() {
	(
		cd "$1" || exit # nor look at the whole server instead
		find . -type d -printf '%y %m %U:%G %p\n' | sort -k4
		find . -type l -printf '%y %U:%G %p -> %l\n' | sort -k3
		# To the second, as a backup has the times: a half one counts as a whole.
		find . -type f -printf '%m %U:%G %T@ %p\n' | awk '$3 ~ /^[0-9]+\.[0-9]+$/ { $3 = sprintf("%d", $3 + 0.5) } { print }' | sort -k4
		find . -type f -print0 | sort -z | xargs -0 sha256sum
	)
}

# posts DATABASE: what a WordPress's visitors read. Its options change with each
# visit, and its cron deletes what it has done from the posts' metadata.
posts() {
	local t
	for t in $(sql "SELECT TABLE_NAME FROM information_schema.TABLES WHERE TABLE_SCHEMA = '$1' AND TABLE_NAME REGEXP '(posts|users|terms|comments)\$' ORDER BY 1"); do
		sql "CHECKSUM TABLE \`$1\`.\`$t\`"
	done
}

# posts_in_backup DATABASE: the same, of the newest backup.
posts_in_backup() {
	local open scratch=ik_check_restore
	open=$(cd / && setpriv --reuid=innkeeper --regid=innkeeper --init-groups innkeeper-core backup-access --project "$name" 2>/dev/null)
	sql "DROP DATABASE IF EXISTS $scratch; CREATE DATABASE $scratch CHARACTER SET utf8mb4"
	(eval "$open" && /opt/innkeeper/tools/restic-0.20.0 --no-cache dump latest "/databases/mariadb/$1.sql") | mariadb --protocol=socket --user=root "$scratch"
	posts "$scratch" | sed "s/^$scratch\\./$1./"
	sql "DROP DATABASE $scratch"
}

check_change() {
	local site=/home/$name/sites/$1 db=$2 posts
	install -d -m 700 "$keep"
	files "$site" >"$keep/files"
	posts_in_backup "$db" >"$keep/posts"
	expect "tables of posts, users, terms and comments in the backup" "$(wc -l <"$keep/posts")" 4
	posts=$(sql "SELECT TABLE_NAME FROM information_schema.TABLES WHERE TABLE_SCHEMA = '$db' AND TABLE_NAME LIKE '%posts'")
	expect "tables of posts in $db" "$(wc -w <<<"$posts")" 1
	sql "DELETE FROM \`$db\`.\`$posts\`"
	setpriv --reuid="$uid" --regid="$uid" --clear-groups bash -s "$site" <<'CHANGE'
cd "$1/public" && rm wp-login.php && echo "<?php // changed" >>index.php && echo "a stranger was here" >newer.php &&
	mkdir -p wp-content/uploads/newer && echo x >wp-content/uploads/newer/x && rm -r wp-includes/images
CHANGE
	if [[ $(files "$site") == "$(<"$keep/files")" || $(posts "$db") == "$(<"$keep/posts")" ]]; then fail "nothing was changed: the check proves nothing"; else ok "the site was changed"; fi
}

# of KEY: what the state of the account's last restore has, such as its phase;
# empty without a restore.
of() { { grep -oE "\"$1\":\"[a-z0-9-]+\"" "$state/$name/state" 2>/dev/null || true; } | head -n 1 | cut -d'"' -f4; }

check_watch() {
	local domain=$1 end=$((SECONDS + 240)) page answer asked=0 seen='' now restarted=no id
	id=$(of id)
	if [[ $(of phase) != ended ]]; then id=''; fi # it runs already
	# The backup of the present state comes first.
	while ((SECONDS < end)); do
		now=$(of phase)
		if [[ -n $now && $(of id) != "$id" ]]; then
			[[ $seen == *"$now" ]] || seen+="${seen:+, }$now"
			if [[ $now == ended ]]; then break; fi
			if [[ $restarted == no ]]; then
				systemctl restart innkeeperd
				restarted=yes
			fi
		fi
		for page in / /wp-admin/install.php; do
			answer=$(curl -s --noproxy '*' --max-time 10 -H "Host: $domain" -H 'X-Forwarded-Proto: https' "http://127.0.0.1:8008$page" | tr '\0\n' '  ' || true)
			asked=$((asked + 1))
			if [[ $answer == *'name="weblog_title"'* || $answer == *'id="setup"'* || $answer == *'step=1'* ]]; then
				fail "$page offered the installer: ${answer:0:200}"
				break 2
			fi
		done
	done
	expect "the restore's last phase" "$(of phase)" ended
	ok "asked $asked times, through $seen; the agent was restarted: $restarted"
	expect "the agent was restarted while it ran" "$restarted" yes
}

nothing_left() {
	local left
	left=$(find "/home/$name" -name '.innkeeper-restore-*' 2>/dev/null)
	expect "folders that the restore left" "$left" ''
	expect "what the agent keeps" "$(find "$state/$name" -mindepth 1 -printf '%P' 2>&1)" state
	expect "$state/$name" "$(stat -c '%a %U' "$state/$name")" "700 root"
	if grep -qE '[0-9a-f]{64}' "$state/$name/state"; then fail "the state has a password"; else ok "the state has no password"; fi
	expect "readings left" "$(find /run/innkeeper/backup-read -mindepth 1 2>/dev/null | wc -l)" 0
	expect "services left" "$(systemctl list-units --all --no-legend --plain 'innkeeper-backup-read-*' 'innkeeper-restore-*' | wc -l)" 0
}

check_back() {
	local site=/home/$name/sites/$1 domain=$2 db=$3 out i
	if out=$(diff <(files "$site") "$keep/files"); then ok "$site has the same files, owners and modes, and nothing newer"; else fail "$site differs: $(head -n 12 <<<"$out")"; fi
	if out=$(diff <(posts "$db") "$keep/posts"); then ok "$db has the same posts, users and comments"; else fail "$db differs: $out"; fi
	for i in $(seq 20); do
		out=$(curl -s --noproxy '*' --max-time 20 -w ' %{http_code}' -H "Host: $domain" -H 'X-Forwarded-Proto: https' http://127.0.0.1:8008/ | tr '\0\n' '  ' || true)
		[[ $out != *'/wp-content/'*' 200' ]] || break
		sleep 1
	done
	if [[ $out == *'/wp-content/'*' 200' ]]; then ok "the site answers after $i try"; else fail "the site: ${out: -300}"; fi
	expect "users with rights on $db, but its owner" "$(sql "SELECT GROUP_CONCAT(DISTINCT User) FROM mysql.db WHERE Db = REPLACE('$db', '_', '\\\\_') AND User NOT LIKE 'ik\\\\_own\\\\_%'")" "$db"
	expect "$db's owner is locked" "$(sql "SELECT JSON_VALUE(Priv, '\$.account_locked') IN ('true', '1') FROM mysql.global_priv WHERE User = 'ik_own_$db'")" 1
	nothing_left
	rm -rf "$keep"
}

check_beside() {
	local folder=/home/$name/$1 path=$2 engine=$3 db=$4 copy=$5 out skip=() f
	[[ $1 =~ ^restored-[0-9-]+$ && $path != *..* ]] || usage
	expect "$folder" "$(stat -c '%a %u' "$folder" 2>&1)" "700 $uid"
	# FIFOs, which the attacks on the sites left, are not put back.
	while IFS= read -r f; do skip+=("--exclude=$f"); done < <(find "/home/$name/$path" -type p -printf '%f\n')
	if out=$(diff -r --no-dereference "${skip[@]}" "$folder/$path" "/home/$name/$path" 2>&1); then ok "$folder/$path is as in the home"; else fail "$folder/$path differs: $(head -n 5 <<<"$out")"; fi
	expect "what is in $folder that is not the project's" "$(find "$folder" ! -uid "$uid" | wc -l)" 0
	if [[ $engine == postgresql ]]; then
		out="SELECT string_agg(tablename || ' ' || (xpath('/row/n/text()', query_to_xml('SELECT count(*) AS n FROM ' || quote_ident(tablename), false, true, '')))[1]::text, ',' ORDER BY tablename) FROM pg_tables WHERE schemaname = 'public'"
		expect "tables of $copy" "$(psql_in "$copy" "$out")" "$(psql_in "$db" "$out")"
		expect "owners of $copy's tables" "$(psql_in "$copy" "SELECT string_agg(DISTINCT tableowner, ',') FROM pg_tables WHERE schemaname = 'public'")" "$copy"
	else
		out="SELECT GROUP_CONCAT(TABLE_NAME ORDER BY 1) FROM information_schema.TABLES WHERE TABLE_SCHEMA ="
		expect "tables of $copy" "$(sql "$out '$copy'")" "$(sql "$out '$db'")"
	fi
	nothing_left
}

check_swap() {
	local site=$1 other=$2 when=$3 target flip=$keep/flip
	target=/home/$other/sites
	case $when in
	start)
		install -d -m 755 "$keep"
		files "$target" >"$keep/other"
		cat >"$flip" <<'FLIP'
cd "$1" || exit 1
end=$((SECONDS + 90))
while ((SECONDS < end)); do
	mv -T "$2" "$2.away" 2>/dev/null && ln -s "$3" "$2"; sleep "0.0$((RANDOM % 9))"
	rm -f "$2" 2>/dev/null; mv -T "$2.away" "$2" 2>/dev/null; sleep "0.0$((RANDOM % 9))"
done
FLIP
		systemd-run --quiet --collect --unit="ik-restore-swap" --slice="user-$uid.slice" -p "User=$name" bash "$flip" "/home/$name/sites" "$site" "$target"
		ok "the project swaps sites/$site for a link to $target"
		;;
	end)
		systemctl stop ik-restore-swap 2>/dev/null || true
		if [[ -L /home/$name/sites/$site ]]; then rm "/home/$name/sites/$site"; fi
		if [[ -d /home/$name/sites/$site.away ]]; then
			# It was away just when a restore needed it, which then made a new one.
			rm -rf "/home/${name:?}/sites/${site:?}"
			mv -T "/home/$name/sites/$site.away" "/home/$name/sites/$site"
		fi
		if diff <(files "$target") "$keep/other" >/dev/null; then ok "nothing of $other's was changed"; else fail "$target was changed: $(diff <(files "$target") "$keep/other" | head -n 5)"; fi
		expect "what the restores left with $other" "$(find "/home/$other" -name '.innkeeper-restore-*' | wc -l)" 0
		find "/home/$name/sites" -name '.innkeeper-restore-*' -prune -exec rm -rf {} +
		rm -rf "$keep"
		;;
	*) usage ;;
	esac
}

store=/home/.innkeeper/containers/$name

# in_db APP CMD...: a command in the container of an app's service "db", as the
# agent runs its health checks.
in_db() {
	local container=$1.db procs
	procs=/sys/fs/cgroup$(systemctl show -P ControlGroup "innkeeper-ctr-$name-$1.db.service")/runtime/cgroup.procs
	shift
	(
		echo "$BASHPID" >"$procs"
		cd /
		exec setpriv --reuid="$uid" --regid="$uid" --clear-groups env -i PATH=/usr/bin:/bin "HOME=$store" "XDG_RUNTIME_DIR=/run/innkeeper/containers/$name" \
			CONTAINERS_CONF=/etc/innkeeper/containers/containers.conf CONTAINERS_STORAGE_CONF=/etc/innkeeper/containers/storage.conf \
			podman exec "$container" "$@"
	) 2>&1 </dev/null
}

# app_files APP: the owners and modes of files that PostgreSQL never makes anew.
app_files() {
	(cd "$store/.local/share/containers/storage/volumes/$1_data" && find _data \( -name PG_VERSION -o -name '*.conf' -o ! -path '_data/*/*' \) -printf '%y %m %U:%G %p\n' | grep -v postmaster | sort)
}

check_app_change() {
	local app=$1 out
	install -d -m 700 "$keep"
	app_files "$app" >"$keep/app"
	if (($(grep -c . "$keep/app") > 8)) && ! grep -q " $uid:" "$keep/app"; then ok "PostgreSQL's files belong to its own user in the container: $(head -n 1 "$keep/app")"; else fail "the files of $app: $(head -n 5 "$keep/app")"; fi
	out=$(in_db "$app" psql -q -At -v ON_ERROR_STOP=1 -U postgres -c "drop table kept; create table newer (x int); select 'done'") || true
	expect "the table kept is dropped" "$out" 'done'
}

check_app_back() {
	local app=$1 out='' i s
	for i in $(seq 120); do
		out=$(in_db "$app" psql -At -U postgres -c 'select distinct word from kept' | tail -n 1) || true
		[[ $out != "$name" ]] || break
		sleep 1
	done
	expect "the table kept, after $i s" "$out" "$name"
	expect "tables of $app" "$(in_db "$app" psql -At -U postgres -c "select string_agg(tablename, ',') from pg_tables where schemaname = 'public'")" kept
	if out=$(diff <(app_files "$app") "$keep/app"); then ok "its files have the same owners and modes"; else fail "its files differ: $(head -n 10 <<<"$out")"; fi
	for s in db web; do
		for i in $(seq 60); do
			out=$(systemctl show -P ActiveState "innkeeper-ctr-$name-$app.$s.service")
			[[ $out != active ]] || break
			sleep 1
		done
		expect "the service $s" "$out, $(systemctl is-enabled "innkeeper-ctr-$name-$app.$s.service")" "active, enabled"
	done
	expect "what is in the volume's folder" "$(find "$store/.local/share/containers/storage/volumes/${app}_data" -mindepth 1 -maxdepth 1 -printf '%f ')" '_data '
	nothing_left
	rm -rf "$keep"
}

# whole_files: the files of the whole home, but for what its programs write
# while they run, and the copies for undoing WordPress updates, which no backup
# has. The web servers' group is by name, as a rebuilt server may give it another
# number.
whole_files() {
	files "/home/$name" | sed "s/:$(getent group innkeeper-web | cut -d: -f3) /:web /" | grep -avE " \./(\.innkeeper/wordpress/[a-z]+/copy|\.cache|\.npm|\.php/sessions|sites/[a-z]+/storage/(logs|framework)|sites/[a-z]+/public/wp-content/(cache|upgrade))(/|$)"
}

# own_databases: its databases with what their users may do, and what is in
# them, as far as visits do not change it.
own_databases() {
	local db
	for db in $(sql "SHOW DATABASES LIKE '${name}\\_%'"); do
		echo "mariadb $db: $(sql "SELECT GROUP_CONCAT(TABLE_NAME ORDER BY 1) FROM information_schema.TABLES WHERE TABLE_SCHEMA = '$db'")"
		posts "$db"
	done
	for db in $(sql "SELECT User FROM mysql.global_priv WHERE User LIKE '${name}\\_%' ORDER BY 1"); do sql "SHOW GRANTS FOR '$db'@localhost" | sed "s/IDENTIFIED .*//"; done
	for db in $(psql_in postgres "SELECT datname FROM pg_database WHERE datname LIKE '${name}\\_%' ORDER BY 1"); do
		echo "postgresql $db: $(psql_in "$db" "SELECT string_agg(tablename || ' ' || tableowner || ' ' || (xpath('/row/n/text()', query_to_xml('SELECT count(*) AS n FROM ' || quote_ident(tablename), false, true, '')))[1]::text, ',' ORDER BY tablename) FROM pg_tables WHERE schemaname = 'public'")"
	done
	psql_in postgres "SELECT rolname, rolcanlogin, rolconnlimit FROM pg_roles WHERE rolname LIKE '${name}\\_%' ORDER BY 1"
}

# running: its services and timers that run.
running() {
	# Not the jobs that a timer starts, as they run for a moment each minute. Their timers are in it.
	systemctl list-units --no-legend --plain --state=active,activating,reloading "innkeeper-proc-$name-*" "innkeeper-ctr-$name-*" | awk '{ print $1 }' |
		{ grep -vxF -f <(systemctl list-units --all --no-legend --plain "innkeeper-proc-$name-*.timer" | awk '{ sub(/\.timer$/, ".service", $1); print $1 }') || true; } | sort
}

# answer DOMAIN: how a site answers through the edge, in short: the status, and
# the page's title or first line.
answer() {
	curl -s --noproxy '*' --cacert /var/tmp/ik-server-checks/acme/root.pem --connect-to "$1:443:127.0.0.1:443" --max-time 10 -w '\n%{http_code}' "https://$1/" 2>/dev/null |
		tr -d '\0' | awk 'NR > 1 && line == "" { line = last } match($0, /<title>[^<]*/) && title == "" { title = substr($0, RSTART + 7, RLENGTH - 7) } { last = $0 } END { print last, title == "" ? substr(line, 1, 60) : title }'
}

keys_file=/etc/innkeeper/ssh/authorized_keys/$name

check_whole_before() {
	local app=$1 domain out
	shift
	install -d -m 700 "$keep"
	(cd / && setpriv --reuid="$uid" --regid="$uid" --clear-groups bash -s "/home/$name/ik-whole") <<'ODD'
mkdir -p "$1/empty" "$1/a b/c" "$1/closed" && cd "$1" || exit 1
echo x >"$(printf 'two\nlines')"; echo x >"$(printf 'no-utf8-\377')"; echo x >'-rf *'; echo x >'a b/c/.hidden'
ln -s /etc/passwd out; ln -s nowhere dangling; ln -s 'a b/c' folder; echo x >linked; ln linked again
head -c 3000000 /dev/urandom >large; : >nothing
echo x >secret; chmod 600 secret; echo x >tool; chmod 755 tool; chmod 777 'a b'; chmod 750 'a b/c'; chmod 500 closed
touch -d '2001-02-03 04:05' tool empty
for d in ../sites/*/public; do # what the web servers may not read
	echo x >"$d/ik-own" && chgrp "$(id -g)" "$d/ik-own" && chmod 640 "$d/ik-own"
done
ODD
	expect "files of the project's own group in its sites" "$(find "/home/$name/sites" -path '*/public/ik-own' -gid "$uid" | wc -l)" "$(find "/home/$name/sites" -mindepth 2 -maxdepth 2 -name public | wc -l)"
	whole_files >"$keep/files"
	own_databases >"$keep/databases"
	app_files "$app" >"$keep/app"
	in_db "$app" psql -At -U postgres -c 'select distinct word from kept' >"$keep/kept"
	cp "$keys_file" "$keep/keys"
	running >"$keep/running"
	: >"$keep/answers"
	for domain in "$@"; do echo "$domain $(answer "$domain")" >>"$keep/answers"; done
	for out in files databases app kept keys running answers; do
		if [[ -s $keep/$out ]]; then ok "the project's $out: $(wc -l <"$keep/$out") lines"; else fail "nothing to compare of the project's $out"; fi
	done
	if grep -vE ' 200 .' "$keep/answers"; then fail "a site did not answer to begin with"; fi
}

# whole_look DOMAIN...: looks at a project that comes back, until it is told to
# stop.
whole_look() {
	local domain got phase stopped='' times=0
	while [[ ! -e $keep/stop ]]; do
		phase=$(of phase)
		got=$(running | head -n 3 | tr '\n' ' ')
		# Asked again, as it may have ended in between.
		if [[ -n $phase && $phase != ended && -n $got && $(of phase) != ended ]]; then echo "ran while its data came ($phase): $got" >>"$keep/seen"; fi
		if [[ $phase == fetching && $stopped == '' || $phase == changing && $stopped != *changing ]]; then
			systemctl restart innkeeperd
			stopped+=" $phase"
			echo "$stopped" >"$keep/restarted"
		fi
		for domain in "$@"; do
			got=$(answer "$domain")
			times=$((times + 1))
			# None yet, closed, or not up yet.
			if [[ $got =~ ^(000|404|421|502|503|504)\  ]] || grep -qxF -- "$domain $got" "$keep/answers"; then continue; fi
			echo "$domain answered $got" >>"$keep/seen"
		done
		echo "$times" >"$keep/times"
	done
}

check_whole_watch() {
	local when=$1 app=$2
	shift 2
	case $when in
	start)
		rm -f "$keep/stop" "$keep/seen" "$keep/restarted" "$keep/times"
		expect "the project's files" "$(find "/home/$name" 2>/dev/null | wc -l)" 0
		systemd-run --quiet --collect --unit=ik-whole-look bash "$(realpath "$0")" whole-look "$name" "$uid" "$app" "$@"
		ok "watched from now on"
		;;
	end)
		touch "$keep/stop"
		while systemctl is-active -q ik-whole-look; do sleep 0.5; done
		if [[ -s $keep/seen ]]; then fail "seen: $(sort "$keep/seen" | uniq -c | head -n 10)"; else ok "asked $(cat "$keep/times") times: no site answered but as before, and nothing ran before its data was there"; fi
		ok "the agent was restarted while it was$(cat "$keep/restarted" 2>/dev/null || echo ' not')"
		;;
	*) usage ;;
	esac
}

check_whole_after() {
	local app=$1 domain out i
	shift
	for i in $(seq 120); do
		out=$(diff <(running) "$keep/running") && break
		sleep 1
	done
	if [[ -z $out ]]; then ok "the same services run, after $i s"; else fail "other services run: $out"; fi
	if out=$(diff <(whole_files) "$keep/files"); then ok "its $(grep -c . "$keep/files") files are the same"; else fail "its files differ: $(head -n 20 <<<"$out")"; fi
	if out=$(diff <(own_databases) "$keep/databases"); then ok "its databases and their users are the same"; else fail "its databases differ: $(head -n 20 <<<"$out")"; fi
	if cmp -s "$keys_file" "$keep/keys"; then ok "its keys sign in"; else fail "its keys differ: $(cat "$keys_file" 2>&1)"; fi
	if out=$(diff <(app_files "$app") "$keep/app"); then ok "the files of $app have the same owners and modes"; else fail "the files of $app differ: $(head -n 10 <<<"$out")"; fi
	for i in $(seq 60); do
		out=$(in_db "$app" psql -At -U postgres -c 'select distinct word from kept') || true
		[[ $out != "$(<"$keep/kept")" ]] || break
		sleep 1
	done
	expect "the table in $app" "$out" "$(<"$keep/kept")"
	for domain in "$@"; do
		for i in $(seq 90); do
			out="$domain $(answer "$domain")"
			! grep -qxF -- "$out" "$keep/answers" || break
			sleep 1
		done
		expect "after $i s, a site" "$out" "$(grep -F "$domain " "$keep/answers")"
	done
	nothing_left
	rm -f "/home/$name"/sites/*/public/ik-own
	rm -rf "/home/$name/ik-whole" "$keep"
}

case $action in
whole-before)
	(($# >= 5)) || usage
	check_whole_before "${@:4}"
	;;
whole-look) # for whole-watch
	whole_look "${@:5}"
	;;
whole-watch)
	(($# >= 6)) || usage
	check_whole_watch "${@:4}"
	;;
whole-after)
	(($# >= 5)) || usage
	check_whole_after "${@:4}"
	;;
restore-app-change)
	(($# == 4)) || usage
	check_app_change "$4"
	;;
restore-app-back)
	(($# == 4)) || usage
	check_app_back "$4"
	;;
restore-change)
	(($# == 5)) || usage
	check_change "$4" "$5"
	;;
restore-watch)
	(($# == 5)) || usage
	check_watch "$5"
	;;
restore-back)
	(($# == 6)) || usage
	check_back "$4" "$5" "$6"
	;;
restore-beside)
	(($# == 8)) || usage
	check_beside "$4" "$5" "$6" "$7" "$8"
	;;
restore-swap)
	(($# == 6)) || usage
	check_swap "$4" "$5" "$6"
	;;
*) usage ;;
esac

if ((failures > 0)); then
	echo "$failures check(s) failed"
	exit 1
fi
