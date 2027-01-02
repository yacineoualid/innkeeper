# shellcheck shell=bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Makes a copy of the WordPress in WP_FROM, another site of the same project,
# in the folder WP_ROOT (ADR-0087). The agent runs it with bash, as the project
# and in its cage, after wordpress-common.sh, then moves the folder into the
# copy's place, WP_TO. Each run starts again from nothing. What it prints is
# what the panel shows.
#
# It only reads the live site. Nothing that makes the copy a copy goes into its
# database: that would come to the live site with the tables later.
# shellcheck disable=SC2154 # wordpress-common.sh has the variables that are not set here
# shellcheck disable=SC2016 # the dollar signs are for PHP

# What is not copied from wp-content: what can be made again, other tools'
# backups, and what may lead to the live site's own cache or database.
left_out=(
	cache updraft ai1wm-backups backups-dup-lite backups-dup-pro wpvividbackups upgrade upgrade-temp-backup wflogs debug.log
	object-cache.php advanced-cache.php db.php mu-plugins/innkeeper-page-cache.php mu-plugins/innkeeper-copy.php
)
# What tells everybody that this is a copy, and what the server needs to compare it later.
facts=$(dirname -- "$WP_TO")/.innkeeper-copy
client=$(command -v mariadb || command -v mysql) || fail "The server has no MariaDB client, which a copy of the database needs."

# into_copy: SQL from its input into the copy's database. Not by the settings in
# wp-config.php: a mistake in those must not lead to the live site's.
into_copy() {
	"$client" --defaults-extra-file=/tmp/copy.cnf --default-character-set=utf8mb4 "$DB_NAME"
}

# If it fails, nothing stays that takes the project's room: the live site needs
# it, too. It says nothing of it, so that the reason is the last line.
clean() {
	local status=$?
	if ((status != 0)); then
		find "$root" -mindepth 1 -delete || true
		empty_database || true
	fi
	return "$status"
}

empty_database() {
	local table
	"$client" --defaults-extra-file=/tmp/copy.cnf --skip-column-names -e "SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE() AND table_type = 'BASE TABLE'" "$DB_NAME" |
		while IFS= read -r table; do
			echo "SET foreign_key_checks = 0; DROP TABLE \`${table//\`/\`\`}\`;"
		done | into_copy
}

# A folder that the live site keeps its things in must be below its own: the
# copy would work in the live site's otherwise.
inside() {
	local real
	real=$(readlink -f -- "$1" 2>/dev/null) || return 0 # not there
	[[ $real == "$from" || $real == "$from"/* ]] ||
		fail "The site keeps its $2 in $1, outside its own folder. A copy would change them, too, so it cannot be made."
}

copy_files() {
	local exclude=() name
	for name in "${left_out[@]}"; do exclude+=("--exclude=./wp-content/$name"); done
	# Each file with its own mode, and folders with the group that they get here.
	tar -C "$from" --anchored "${exclude[@]}" -cf - . | (umask 0 && tar --no-same-permissions -xf -)
	if [[ ! -e wp-config.php ]]; then # WordPress also looks one folder above
		cp -- "$(dirname -- "$from")/wp-config.php" .
	fi
}

# What links lead to outside the site's folder is copied in their place. Else
# what somebody deletes in the copy would be gone from the live site.
copy_links() {
	local link real
	while IFS= read -r -d '' link; do
		[[ -e ./$link || -L ./$link ]] || continue # it was left out
		rm -rf -- "./$link"
		printf '%s\n' "$link" >>"$facts/ours"
		real=$(readlink -f -- "$from/$link") || continue
		if [[ $real == "$from"/* ]]; then
			ln -s -- "$to${real#"$from"}" "./$link"
		elif [[ -e $real && $from/ != "$real"/* ]]; then
			cp -RL --preserve=timestamps -- "$real" "./$link"
		fi
	done < <(cd -- "$from" && find . -type l -printf '%P\0')
}

main() {
	local from to prefix database files free left tables host new triggers old_hosts why
	from=$(readlink -f -- "$WP_FROM")
	to=$WP_TO
	new=${WP_URL#https://}
	trap clean EXIT
	find . -mindepth 1 -delete
	rm -f -- "$facts/ours"
	(umask 077 && mkdir -p "$facts" && printf '[client]\nuser="%s"\npassword="%s"\nhost="%s"\nsocket="%s"\n' \
		"$DB_USER" "$DB_PASSWORD" localhost "${DB_SOCKET:-/run/mysqld/mysqld.sock}" >/tmp/copy.cnf)
	date +%s >"$facts/made.new"
	# It is made at the same time, and a server's first one takes a while.
	echo "Waiting for the copy's database."
	until why=$(into_copy <<<'SELECT 1' 2>&1 >/dev/null); do
		((SECONDS < 900)) || fail "The copy's database cannot be used: $why"
		sleep 1
	done

	if bare_at "$from" core is-installed --network 2>/dev/null; then
		fail "This WordPress is a network of sites, which cannot be copied here."
	fi
	bare_at "$from" core is-installed || fail "The site's WordPress is not set up, or does not reach its database."
	prefix=$(prefix_at "$from")
	host=$(host_at "$from")
	inside "$(bare_at "$from" eval 'echo WP_CONTENT_DIR;')" "themes and plugins"
	inside "$(bare_at "$from" eval 'echo WP_PLUGIN_DIR;')" "plugins"
	inside "$(bare_at "$from" eval 'echo wp_upload_dir( null, false )["basedir"];')" "pictures"

	files=$(cd -- "$from" && du -skD "${left_out[@]/#/--exclude=./wp-content/}" . | cut -f 1)
	database=$(sql_at "$from" "SELECT CEIL(COALESCE(SUM(data_length + index_length), 0) / 1024) $own_tables, ${#prefix}) = '$prefix'")
	free=$(df -k --output=avail . | tail -n 1 | tr -dc '0-9')
	if ((free < files + database * 2 + 204800)); then
		fail "There is not enough room on the server for a copy: it takes $(mib $((files + database))), and $(mib "$free") are free."
	fi
	left=''
	if [[ -s $facts/left ]]; then left=$(tr -dc '0-9' <"$facts/left"); fi
	if [[ -n $left ]] && ((left < files + 10240)); then
		fail "There is not enough room in the plan for a copy: its files take $(mib "$files"), and $(mib "$left") are left."
	fi

	echo "Copying the files, $(mib "$files")."
	# Before the files: one that changes meanwhile counts as changed later, and is not missed.
	what_is "$from" >"$facts/files.new"
	copy_files
	copy_links

	echo "Copying the database, $(mib "$database")."
	empty_database
	tables=$(tables_at "$from" "$prefix" | paste -sd,)
	[[ -n $tables ]] || fail "The site's database has no tables of WordPress."
	# Triggers belong to the user that made them, whom the copy does not have.
	bare_at "$from" db export - --tables="$tables" --single-transaction --quick --skip-triggers --quiet | into_copy
	triggers=$(sql_at "$from" "SELECT COUNT(*) FROM information_schema.triggers WHERE trigger_schema = DATABASE()")
	((triggers == 0)) || echo "The live site's database has triggers, which the copy does not get: $triggers."

	echo "Giving the copy its own settings."
	IK_FACTS=$facts IK_HOST_FROM=$host IK_HOST_TO=$new IK_FOLDER_FROM=$from IK_FOLDER_TO=$to php "$WP_CLI" --path="$root" --no-color --skip-wordpress \
		eval-file "$share/copy-settings.php"
	mkdir -p wp-content/mu-plugins
	cp -- "$share/copy-plugin.php" wp-content/mu-plugins/innkeeper-copy.php
	[[ $(bare eval 'echo $GLOBALS["wpdb"]->get_var( "SELECT DATABASE()" );') == "$DB_NAME" ]] ||
		fail "The copy's wp-config.php gets its database from elsewhere, and would use the live site's. It cannot be copied here."
	[[ $(bare eval 'echo class_exists( "Innkeeper_Copy", false ) ? "held" : "";') == held ]] ||
		fail "The copy would send mail and run jobs, as the live site does: its must-use plugins are not where they usually are."

	# What each row is, so that one can tell later what was changed in the copy.
	IK_DO=before IK_FACTS=$facts bare eval-file "$share/copy-changes.php"
	echo "Changing the address from $host to $new."
	old_hosts=$host
	case $host in
	www.*) old_hosts+=" ${host#www.}" ;;
	*) old_hosts+=" www.$host" ;;
	esac
	IK_HOST_FROM=$old_hosts IK_HOST_TO=$new IK_FOLDER_FROM=$from IK_FOLDER_TO=$to bare eval-file "$share/address.php"
	IK_DO=after IK_FACTS=$facts bare eval-file "$share/copy-changes.php"
	[[ $(host_at "$root") == "$new" ]] || fail "The copy still says that it lives at $(host_at "$root")."
	if at "$root" eval 'true;' >/dev/null 2>&1; then
		at "$root" rewrite flush --quiet || true
	else
		echo "The live site's own code does not run, and so the copy's does not either."
	fi

	# What was there when the copy was made, all at once.
	mv -- "$facts/files.new" "$facts/files"
	mv -- "$facts/made.new" "$facts/made"
	echo "The copy is ready: WordPress $(bare core version), at $new."
}

# In a shell of its own: when a login shell ends in a function, it runs the
# project's ~/.bash_logout there, and bash then prints faults of its own.
(main)
