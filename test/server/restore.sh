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
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail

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
	sed -n '8,32p' "$0" >&2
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
		cd "$1"
		find . -type d -printf '%y %m %U:%G %p\n' | sort -k4
		find . -type l -printf '%y %U:%G %p -> %l\n' | sort -k3
		find . -type f -printf '%m %U:%G %TY%Tm%Td%TH%TM %p\n' | sort -k4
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
		if [[ -d /home/$name/sites/$site.away && ! -e /home/$name/sites/$site ]]; then mv -T "/home/$name/sites/$site.away" "/home/$name/sites/$site"; fi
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

case $action in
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
