# shellcheck shell=bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Changes the WordPress in WP_ROOT, a site's document root (ADR-0027, decision
# 8): WP_JOB is update, move or undo. The agent runs it as the project, in its
# cage, and shows people what it prints. An update and a move make a copy
# first; undo puts it back. Only the agent knows whether the site works
# afterwards. The copy and undo run none of the site's code, so that they work
# for a site that does not. WP_JOB whole changes nothing: it succeeds if
# WordPress has its settings and tables, and so lets nobody install it.
set -euo pipefail
# The web server reads the files through the folder's group.
umask 027

export WP_CLI_CACHE_DIR=/tmp/wp-cli WP_CLI_PACKAGES_DIR=/tmp/wp-cli-packages WP_CLI_DISABLE_AUTO_CHECK_UPDATE=1
# The project's own profile ran before this, and may have gone elsewhere.
cd -- "$WP_ROOT"
root=$PWD
store=$HOME/.innkeeper/wordpress/$WP_SITE
skip=()
wp() { php -d memory_limit=512M "$WP_CLI" --path="$root" --no-color "${skip[@]}" "$@"; }
bare() { php -d memory_limit=512M "$WP_CLI" --path="$root" --no-color --skip-plugins --skip-themes "$@"; }
fail() {
	echo "$*" >&2
	exit 1
}

# What is in wp-content that no update touches, and that can be large: what
# people uploaded, caches, and other tools' backups. It is not copied, and
# undo leaves it as it is.
kept=(uploads cache updraft ai1wm-backups backups-dup-lite backups-dup-pro wpvividbackups)

# sql QUERY: its rows, from the site's database. WordPress is not loaded.
sql() { bare db query "$1" --skip-column-names; }

# The site's tables start with its prefix. Others may share its database.
prefix() {
	local prefix
	prefix=$(bare config get table_prefix)
	[[ $prefix =~ ^[A-Za-z0-9_]+$ ]] || fail "The prefix of the site's tables, in wp-config.php, is not one that WordPress takes."
	echo "$prefix"
}
own_tables="FROM information_schema.tables WHERE table_schema = DATABASE() AND table_type = 'BASE TABLE' AND BINARY LEFT(table_name"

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
	tables=$(sql "SELECT table_name $own_tables, ${#prefix}) = '$prefix'" | paste -sd,)
	[[ -n $tables ]] || fail "The site's database has no tables of WordPress."
	(umask 077 && bare db export "$store/new/database.sql" --tables="$tables" --single-transaction --quiet)
	# The last one goes once this one is whole.
	rm -rf "${store:?}/old"
	if [[ -e $store/copy ]]; then mv -T "$store/copy" "$store/old"; fi
	mv -T "$store/new" "$store/copy"
	rm -rf "${store:?}/old"
}

update() {
	local failed='' plugins=() themes=() network=()
	if bare core is-installed --network 2>/dev/null; then network=(--network); fi
	read -ra plugins <<<"$WP_PLUGINS"
	read -ra themes <<<"$WP_THEMES"
	if [[ $WP_CORE == yes ]]; then
		echo "Updating WordPress."
		{ wp core update && wp core update-db "${network[@]}"; } || failed=yes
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

# move: to WP_URL, https://<host>. What comes after the host stays.
move() {
	local name old host to=${WP_URL#https://}
	host=$(bare option get home)
	host=${host#*://}
	host=${host%%/*}
	[[ $host =~ ^[A-Za-z0-9.-]+(:[0-9]+)?$ ]] || fail "WordPress does not say where it is."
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
	# Also as its editor and page builders keep them, in JSON: https:\/\/. Not
	# what only starts alike: example.com is not in example.com.au.
	bare search-replace "https?:(\\\\*/\\\\*/)${host//./\\.}(?!\\.?[a-z0-9-]|:[0-9])" "https:\${1}$to" --regex --regex-flags=i --regex-delimiter='#' \
		--all-tables-with-prefix --skip-columns=guid --report-changed-only
	wp rewrite flush --quiet
	bare cache flush --quiet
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
	prefix=$(prefix)
	readarray -t tables < <(sql "SELECT table_name $own_tables, ${#prefix}) = '$prefix'")
	for table in "${tables[@]}"; do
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
	update | move)
		# A site whose own code does not run is changed without it.
		if ! wp eval 'true;' >/dev/null 2>&1; then
			echo "The site's own code does not run, so this is done without it."
			skip=(--skip-plugins --skip-themes)
		fi
		# Before the copy: it takes the place of the last one.
		if [[ $WP_JOB == move ]] && bare core is-installed --network 2>/dev/null; then
			fail "This WordPress is a network of sites, which must be moved by hand."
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
