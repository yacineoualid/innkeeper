# shellcheck shell=bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Changes the WordPress in WP_ROOT, a site's document root (ADR-0027, decision
# 8): WP_JOB is update, off, move, bring or undo. The agent runs it as the project, in
# its cage, and shows people what it prints. All but undo make a copy of the
# site first; undo puts it back. Only the agent knows whether the site works
# afterwards. The copy and undo run none of the site's code, so that they work
# for a site that does not. WP_JOB whole changes nothing: it succeeds if
# WordPress has its settings and tables, and so lets nobody install it.
# wordpress-common.sh stands before all of this.
# shellcheck disable=SC2154 # and has the variables that are not set here

store=$HOME/.innkeeper/wordpress/$WP_SITE
skip=()
wp() { at "$root" "${skip[@]}" "$@"; }

make_copy() {
	local exclude=() name files database free tables prefix
	command -v mariadb-dump mysqldump >/dev/null || fail "The server has no MariaDB client, which a copy of the database needs."
	for name in "${kept[@]}"; do exclude+=("--exclude=./wp-content/$name"); done
	echo "Making a copy of the site and its database."
	# The project's alone: it has the database's password in it.
	(umask 077 && mkdir -p "$store")
	rm -rf "${store:?}/new"
	files=$(du -sk "${exclude[@]}" . | cut -f 1)
	prefix=$(prefix)
	database=$(sql "SELECT CEIL(COALESCE(SUM(data_length + index_length), 0) / 1024) $own_tables, ${#prefix}) = '$prefix'")
	free=$(df -k --output=avail "$store" | tail -n 1 | tr -dc '0-9')
	# Room for the copy, for the new versions, and to spare.
	if ((free < (files + database) * 2 + 204800)); then
		fail "There is not enough room for a copy: it takes $(((files + database) / 1024)) MiB, and $((free / 1024)) MiB are free."
	fi
	(umask 077 && mkdir -p "$store/new/files")
	tar --anchored "${exclude[@]}" -cf - . | (umask 077 && tar -C "$store/new/files" -xpf -)
	tables=$(tables_at "$root" "$prefix" | paste -sd,)
	[[ -n $tables ]] || fail "The site's database has no tables of WordPress."
	(umask 077 && bare db export "$store/new/database.sql" --tables="$tables" --single-transaction --quiet)
	# The last one goes once this one is whole.
	rm -rf "${store:?}/old"
	if [[ -e $store/copy ]]; then mv -T "$store/copy" "$store/old"; fi
	mv -T "$store/new" "$store/copy"
	rm -rf "${store:?}/old"
}

# still KIND NAME...: those of them whose newest version is the one that was tried
# on a copy (ADR-0088), or all if nothing was.
still() {
	local kind=$1 name there want
	shift
	if [[ -z ${WP_TRIED:-} ]]; then
		printf '%s\n' "$@"
		return
	fi
	there=$(wp "$kind" list --update=available --fields=name,update_version --format=csv)
	for name; do
		want=$(awk -v kind="$kind" -v name="$name" '$1 == kind && $2 == name { print $3 }' <<<"$WP_TRIED")
		if [[ -n $want ]] && grep -qxF -- "$name,$want" <<<"$there"; then
			echo "$name"
		else
			echo "$name has another version by now than the one that was tried, so it stays as it is." >&2
		fi
	done
}

update() {
	local failed='' core plugins=() themes=() network=()
	if bare core is-installed --network 2>/dev/null; then network=(--network); fi
	read -ra plugins <<<"$WP_PLUGINS"
	read -ra themes <<<"$WP_THEMES"
	if ((${#plugins[@]} > 0)); then readarray -t plugins < <(still plugin "${plugins[@]}"); fi
	if ((${#themes[@]} > 0)); then readarray -t themes < <(still theme "${themes[@]}"); fi
	if [[ $WP_CORE == yes ]]; then
		echo "Updating WordPress."
		core=$(awk '$1 == "core" { print $2 }' <<<"${WP_TRIED:-}")
		{ wp core update ${core:+--version="$core"} && wp core update-db "${network[@]}"; } || failed=yes
	fi
	if ((${#plugins[@]} > 0)); then
		echo "Updating plugins."
		wp plugin update "${plugins[@]}" || failed=yes
	fi
	if ((${#themes[@]} > 0)); then
		echo "Updating themes."
		wp theme update "${themes[@]}" || failed=yes
	fi
	if [[ $WP_TRANSLATIONS == yes ]]; then
		echo "Updating translations."
		{ wp language core update && wp language plugin update --all && wp language theme update --all; } || failed=yes
	fi
	[[ -z $failed ]] || fail "Not everything could be updated."
}

# off: turns WP_PLUGINS off. Their files and what they have in the database stay.
off() {
	local plugins=()
	read -ra plugins <<<"$WP_PLUGINS"
	echo "Turning off: ${plugins[*]}."
	wp plugin deactivate "${plugins[@]}"
}

# move: to WP_URL, https://<host>. What comes after the host stays.
move() {
	local name old host to=${WP_URL#https://}
	host=$(host_at "$root")
	echo "Moving WordPress from $host to $to."
	for name in home siteurl; do
		old=$(bare option get "$name")
		old=${old#*://}
		if [[ $old == */* ]]; then old=/${old#*/}; else old=; fi
		bare option update "$name" "$WP_URL$old" --quiet
		if bare config has "WP_${name^^}" --type=constant 2>/dev/null; then
			bare config set "WP_${name^^}" "$WP_URL$old" --type=constant --quiet
		fi
	done
	echo "Changing the links in its content."
	IK_HOST_FROM=$host IK_HOST_TO=$to bare eval-file "$share/address.php"
	wp rewrite flush --quiet
	bare cache flush --quiet
}

# bring: WP_UNITS from the copy in WP_COPY, one per line, and of them WP_OVER
# although the live site has changed them, too (ADR-0087).
bring() {
	local todo what state name slug failed=''
	todo=$(mktemp)
	trap 'rm -f -- .maintenance' EXIT
	IK_UNITS=$WP_UNITS IK_OVER=$WP_OVER IK_KEEP=$store/copy/pictures IK_OUT=$todo changes apply "$WP_COPY"
	# What is turned off goes first: two that do the same may not both be on.
	while read -r what state name; do
		slug=${name%%/*}
		slug=${slug%.php}
		case "$what $state" in
		"core new") wp core update-db || failed=yes ;;
		"plugin off") wp plugin deactivate "$slug" || failed=yes ;;
		"plugin on") wp plugin activate "$slug" || failed=yes ;;
		"theme on") wp theme activate "$name" || failed=yes ;;
		esac
	done < <(sort -k 2,2 -- "$todo")
	echo "Counting anew, and emptying the caches."
	wp eval-file "$share/copy-after.php" || true
	wp rewrite flush --quiet || true
	bare cache flush --quiet || true
	rm -f -- .maintenance
	[[ -z $failed ]] || fail "Not everything could be turned on or off as it is in the copy."
}

# undo: the agent has closed the site at the web server. Without that,
# visitors would meet WordPress's own installer while there is no database.
undo() {
	local keep=() name table tables=() prefix
	[[ -d $store/copy/files && -f $store/copy/database.sql ]] || fail "There is no copy to put back."
	echo "Putting the copy back."
	for name in "${kept[@]}"; do keep+=(! -name "$name"); done
	find . -mindepth 1 -maxdepth 1 ! -name wp-content -exec rm -rf {} +
	mkdir -p wp-content
	find wp-content -mindepth 1 -maxdepth 1 "${keep[@]}" -exec rm -rf {} +
	# Each file with its own mode. Without -p, folders keep the group bit that
	# they get here, which has the web server read what is made in them.
	tar -C "$store/copy/files" -cf - . | (umask 0 && tar --no-same-permissions -xf -)
	# Pictures that others took the place of (bring).
	if [[ -d $store/copy/pictures ]]; then
		tar -C "$store/copy/pictures" -cf - . | (umask 0 && tar --no-same-permissions -xf -)
	fi
	rm -f -- .maintenance
	prefix=$(prefix)
	readarray -t tables < <(tables_at "$root" "$prefix")
	for table in "${tables[@]}"; do
		[[ -n $table ]] || continue
		sql "SET foreign_key_checks = 0; DROP TABLE \`${table//\`/\`\`}\`"
	done
	bare db import "$store/copy/database.sql" --quiet
	# A cache of the database, if the site has one, still has what was.
	bare cache flush --quiet 2>/dev/null || true
	echo "WordPress $(bare core version) is back as it was."
}

whole() {
	local prefix
	prefix=$(prefix)
	[[ $(sql "SELECT option_name FROM \`${prefix}options\` WHERE option_name = 'siteurl'") == siteurl ]]
}

main() {
	case $WP_JOB in
	undo) undo ;;
	whole) whole ;;
	update | off | move | bring)
		# A site whose own code does not run is changed without it.
		if ! wp eval 'true;' >/dev/null 2>&1; then
			echo "The site's own code does not run, so this is done without it."
			skip=(--skip-plugins --skip-themes)
		fi
		# Before the copy: it takes the place of the last one.
		if [[ $WP_JOB == move ]] && bare core is-installed --network 2>/dev/null; then
			fail "This WordPress is a network of sites, which must be moved by hand."
		fi
		# Before the copy, too: nothing has happened yet if this refuses.
		if [[ $WP_JOB == bring ]]; then
			echo "Looking what was changed in the copy."
			IK_UNITS=$WP_UNITS IK_OVER=$WP_OVER changes check "$WP_COPY"
		fi
		make_copy
		"$WP_JOB"
		echo "Done: WordPress $(bare core version)."
		;;
	*) fail "unknown job" ;;
	esac
}

# In a shell of its own: when a login shell ends in a function, it runs the
# project's ~/.bash_logout there, and bash then prints faults of its own.
(main)
