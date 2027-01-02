# shellcheck shell=bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# What the scripts that change a WordPress have in common (ADR-0027, ADR-0087).
# The agent puts it before each of them. It changes nothing by itself.
# shellcheck disable=SC2034 # the variables are for what comes after
set -euo pipefail
# The web server reads the files through the folder's group.
umask 027

export WP_CLI_CACHE_DIR=/tmp/wp-cli WP_CLI_PACKAGES_DIR=/tmp/wp-cli-packages WP_CLI_DISABLE_AUTO_CHECK_UPDATE=1
# The project's own profile ran before this, and may have gone elsewhere.
cd -- "$WP_ROOT"
root=$PWD
# Innkeeper's own programs in PHP.
share=${WP_SHARE:-/usr/share/innkeeper/wordpress}

# at FOLDER COMMAND...: WP-CLI on the WordPress there, with and without its own code.
at() {
	local folder=$1
	shift
	php -d memory_limit=512M "$WP_CLI" --path="$folder" --no-color "$@"
}
bare_at() { at "$1" --skip-plugins --skip-themes "${@:2}"; }
bare() { bare_at "$root" "$@"; }

fail() {
	echo "$*" >&2
	exit 1
}

# What is in wp-content that no update touches, and that can be large: what
# people uploaded, caches, and other tools' backups.
kept=(uploads cache updraft ai1wm-backups backups-dup-lite backups-dup-pro wpvividbackups)

# sql_at FOLDER QUERY: its rows, from that site's database. WordPress is not loaded.
sql_at() { bare_at "$1" db query "$2" --skip-column-names; }
sql() { sql_at "$root" "$1"; }

# The site's tables start with its prefix. Others may share its database.
prefix_at() {
	local prefix
	prefix=$(bare_at "$1" config get table_prefix)
	[[ $prefix =~ ^[A-Za-z0-9_]+$ ]] || fail "The prefix of the site's tables, in wp-config.php, is not one that WordPress takes."
	echo "$prefix"
}
prefix() { prefix_at "$root"; }
own_tables="FROM information_schema.tables WHERE table_schema = DATABASE() AND table_type = 'BASE TABLE' AND BINARY LEFT(table_name"
# tables_at FOLDER PREFIX: the names of its tables, one per line.
tables_at() { sql_at "$1" "SELECT table_name $own_tables, ${#2}) = '$2'"; }

# host_at FOLDER: the host where that WordPress says that it lives.
host_at() {
	local host
	host=$(bare_at "$1" option get home)
	host=${host#*://}
	host=${host%%/*}
	[[ $host =~ ^[A-Za-z0-9.-]+(:[0-9]+)?$ ]] || fail "WordPress does not say where it is."
	echo "$host"
}

# what_is FOLDER: its files, for comparing: size, time and name. The names may have
# anything in them but a zero.
what_is() {
	(cd -- "$1" && find . -type f -printf '%s\t%Ts\t%P\0')
}

# changes DO COPY: what was changed in the copy in that folder since it was made,
# for the live site in root (copy-changes.php).
changes() {
	local do=$1 copy=$2 lists
	lists=$(mktemp -d)
	what_is "$root" >"$lists/live"
	what_is "$copy" >"$lists/copy"
	IK_DO=$do IK_LIVE=$root IK_COPY=$copy IK_LISTS=$lists IK_FACTS=$(dirname -- "$copy")/.innkeeper-copy \
		IK_COPY_IS=$(bare_at "$copy" eval 'echo json_encode( array( DB_HOST, DB_USER, DB_PASSWORD, DB_NAME, get_option( "home" ) ) );') \
		bare eval-file "$share/copy-changes.php"
}

# mib KIB: as people read it.
mib() {
	if (($1 >= 1048576)); then
		echo "$(($1 / 1048576)).$(($1 % 1048576 * 10 / 1048576)) GiB"
	else
		echo "$((($1 + 1023) / 1024)) MiB"
	fi
}
