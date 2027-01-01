#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks WordPress, installed from the app catalogue (ADR-0027, decision 5),
# for the browser test of the server checks (docs/testing.md); account.sh
# runs it for its actions. Run it as root, after `server.sh pebble`:
#
#   wordpress.sh wordpress-watch NAME UID SITE DOMAIN
#       from the start of its installation to its end: what the site answers,
#       past the edge's closed page. Never half a WordPress, nor its installer
#   wordpress.sh wordpress NAME UID SITE DOMAIN TITLE LANGUAGE
#       it is set up and served to everyone, its files are the account's, and
#       its database's password is in wp-config.php only
#   wordpress.sh wordpress-shop NAME UID SITE DOMAIN TITLE
#       it has WooCommerce in it, its goods are on the front page, and
#       visitors read that it is not open yet
#   wordpress.sh wordpress-gone NAME UID SITE DATABASE
#       nothing is left of an installation that was given up
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail
export LC_ALL=C.UTF-8 # sort, and messages, alike on every system

pebble_root=/var/tmp/ik-server-checks/acme/root.pem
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
	sed -n '9,20p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "wordpress.sh: run me as root" >&2
	exit 2
}
(($# >= 5)) || usage
action=$1 name=$2 uid=$3 site=$4
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ && $site =~ ^[a-z0-9][a-z0-9-]*$ ]] || usage
folder=/home/$name/sites/$site
public=$folder/public
unit=innkeeper-install-$name-$site.service

# apache DOMAIN PATH: the site as Apache has it. Root may ask it directly;
# the edge would answer for a site that is closed to visitors.
apache() {
	curl -s --noproxy '*' --max-time 10 -H "Host: $1" -H 'X-Forwarded-Proto: https' -w ' %{http_code}' "http://127.0.0.1:8008$2" | tr '\0\n' '  ' || true
}

# kind PAGE: what a page is
kind() {
	case $1 in
	*'<title>403 Forbidden</title>'*) echo nothing ;; # Apache does not know the site yet
	*setup-config* | *'id="setup"'* | *install.php* | *'wp-core-ui'*) echo installer ;;
	*'This site is ready. Upload its files'*) echo new ;;
	*'/wp-content/'*' 200') echo wordpress ;;
	*' 000' | *' 421' | *' 404') echo nothing ;;
	*) echo "other: ${1: -160}" ;;
	esac
}

check_watch() {
	local domain=$1 end=$((SECONDS + 900)) answer now seen='' last='' page asked=0
	while ((SECONDS < end)); do
		for page in / /wp-admin/install.php /wp-admin/setup-config.php; do
			answer=$(apache "$domain" "$page")
			now=$(kind "$answer")
			asked=$((asked + 1))
			# Of the installer's own pages, "nothing" is right until WordPress
			# is there; it then says that it is installed, without a form.
			if [[ $page == / ]]; then
				[[ $now == "$last" ]] || seen+="${seen:+, }$now"
				last=$now
			elif [[ $now == installer && $last != wordpress ]]; then
				# WordPress may have taken the page's place since the home page was
				# asked for. Then it is there, set up, and offers no step.
				if [[ $answer != *'<form'* && $answer != *'step='* && $(kind "$(apache "$domain" /)") == wordpress ]]; then
					seen+=", wordpress"
					last=wordpress
					break
				fi
				fail "$page answered before the site was WordPress: ${answer:0:300}"
				seen+=", $page"
				last=installer
			fi
		done
		[[ $last != wordpress ]] || break
		if [[ $(systemctl is-failed "$unit" 2>/dev/null) == failed ]]; then
			fail "the installation failed: $(journalctl -q -b -u "$unit" -o cat --no-pager | tail -n 5 | paste -sd'|')"
			return
		fi
		sleep 0.1
	done
	# Apache may have had no such site when the installation began.
	expect "what the site was, in turn" "${seen#nothing, }" "new, wordpress"
	ok "asked $asked times"
}

# visit DOMAIN PATH: the status and the page, through the edge
visit() {
	curl -s --noproxy '*' --cacert "$pebble_root" --max-time 20 -w ' %{http_code}' "https://$1$2" | tr '\0\n' '  ' || true
}

# secret_places SECRET: the files of the server and the journal that have it.
# webhome is the web servers' view of the homes, so the same files again.
secret_places() {
	# webhome and backuphome are the homes themselves, as Apache, the backups and the look for
	# harmful files see them: backup.sh checks that no project gets there.
	grep -rlF --exclude-dir=webhome --exclude-dir=backuphome -- "$1" /etc/innkeeper /etc/systemd/system /var/lib/innkeeper /run/innkeeper /run/systemd 2>/dev/null || true
	if journalctl -q -b --no-pager 2>/dev/null | grep -qF -- "$1"; then echo "the journal"; fi
}

check_wordpress() {
	local domain=$1 title=$2 language=$3 out password web file code apache_user
	for _ in $(seq 30); do # the edge opens the site a moment after
		out=$(visit "$domain" /)
		[[ $out != *' 503' ]] || {
			sleep 1
			continue
		}
		break
	done
	if [[ $out == *' 200' && $out == *"$title"* && $out == *"lang=\"$language\""* ]]; then
		ok "https://$domain/ is WordPress, titled $title, in $language"
	else
		fail "https://$domain/: ${out:0:300} … ${out: -20}"
	fi
	out=$(visit "$domain" /feed/)
	if [[ $out == *'<rss'*' 200' ]]; then ok "addresses without index.php work"; else fail "/feed/: ${out: -200}"; fi
	out=$(visit "$domain" /wp-login.php)
	if [[ $out == *'name="log"'*' 200' ]]; then ok "its sign-in page answers"; else fail "/wp-login.php: ${out: -200}"; fi
	for file in install.php setup-config.php; do
		out=$(visit "$domain" "/wp-admin/$file")
		if [[ $out != *'<form'* ]]; then ok "/wp-admin/$file has no form"; else fail "/wp-admin/$file can be used"; fi
	done
	out=$(visit "$domain" /wp-config.php)
	if [[ $out != *DB_PASSWORD* ]]; then ok "wp-config.php is not shown"; else fail "wp-config.php is shown"; fi

	web=$(getent group innkeeper-web | cut -d: -f3)
	expect "$public" "$(stat -c '%u:%g %a' "$public")" "$uid:$web 2750"
	expect "wp-config.php" "$(stat -c '%u %a' "$public/wp-config.php")" "$uid 600"
	expect "files that are not the account's" "$(find "$public" ! -uid "$uid" | head -n 3 | paste -sd' ')" ""
	# WordPress's own updater gives what it installs the project's group, and
	# lets others read it: the site's folder keeps them out.
	if [[ -d /etc/apache2 ]]; then apache_user=www-data; else apache_user=apache; fi
	expect "files that the web server cannot read" \
		"$(cd "$public" && setpriv --reuid="$apache_user" --regid="$apache_user" --init-groups find . ! -readable | paste -sd' ')" "./wp-config.php"
	expect "files that others can change" "$(find "$public" ! -type l -perm /o=w | head -n 3 | paste -sd' ')" ""

	# The only copy of the password is WordPress's.
	password=$(sed -n "s/^define( 'DB_PASSWORD', '\(.*\)' );$/\1/p" "$public/wp-config.php")
	if ((${#password} >= 20)); then ok "the database has a password of ${#password} characters"; else fail "no password in wp-config.php"; fi
	# The control plane takes the installation off the server a moment after.
	for _ in $(seq 30); do
		out=$(secret_places "$password" | sort -u | paste -sd' ')
		[[ -n $out ]] || break
		sleep 1
	done
	expect "other places with the password" "${out:-none}" none
	if journalctl -q -b --no-pager 2>/dev/null | grep -qi 'admin password'; then
		fail "the administrator's password is in the journal"
	else
		ok "the administrator's password is not in the journal"
	fi
	out=$(grep -c 'put your unique phrase here' "$public/wp-config.php" || true)
	expect "keys that WordPress would share with others" "$out" 0

	# What it stores: its folder for uploads, made as the site makes it.
	cat >"$public/ik-check.php" <<-'PHP'
		<?php
		require __DIR__ . '/wp-load.php';
		$dir = wp_upload_dir();
		$file = wp_upload_bits('ik.txt', null, 'uploaded');
		echo 'uploads=', $dir['error'] ?: ($file['error'] ?: file_get_contents($file['file'])), "\n";
		@unlink($file['file'] ?? '');
	PHP
	chown "$uid:$web" "$public/ik-check.php"
	out=$(visit "$domain" /ik-check.php)
	rm -f "$public/ik-check.php"
	expect "WordPress stores an upload" "${out% *}" "uploads=uploaded "

	check_left
	code=$(stat -c '%u:%g %a' /opt/innkeeper/runtimes/wp-cli-*.phar 2>&1)
	expect "WP-CLI, root's own" "$code" "0:0 644"
}

check_shop() {
	local domain=$1 title=$2 out apache_user
	out=$(visit "$domain" /)
	if [[ $out == *' 200' && $out == *"$title"* && $out == *coming-soon* && $out != *'Hello world'* ]]; then
		ok "https://$domain/ is the shop, titled $title, and not open yet"
	else
		fail "https://$domain/: ${out:0:300} … ${out: -20}"
	fi
	expect "WooCommerce" "$(stat -c '%u' "$public/wp-content/plugins/woocommerce/woocommerce.php" 2>&1)" "$uid"
	expect "the memory that it may use" "$(grep -c "define( 'WP_MEMORY_LIMIT', '256M' );" "$public/wp-config.php")" 1
	out=$(mariadb -N -e "SELECT count(*) >= 20 FROM information_schema.tables WHERE table_schema = '${name}_${site}' AND (table_name LIKE 'wp\\_wc\\_%' OR table_name LIKE 'wp\\_woocommerce\\_%')" 2>&1)
	expect "its tables are there" "$out" 1
	if [[ -d /etc/apache2 ]]; then apache_user=www-data; else apache_user=apache; fi
	expect "files that the web server cannot read" \
		"$(cd "$public" && setpriv --reuid="$apache_user" --regid="$apache_user" --init-groups find . ! -readable | head -n 5 | paste -sd' ')" "./wp-config.php"
	expect "files that others can change" "$(find "$public" ! -type l -perm /o=w | head -n 3 | paste -sd' ')" ""
	check_left
}

# check_left: nothing of the installation itself is left
check_left() {
	local out
	out=$(find /etc/innkeeper/installations -type f 2>/dev/null | paste -sd' ') || true
	expect "files of installations" "${out:-none}" none
	expect "$unit" "$(systemctl show -P LoadState "$unit")" not-found
	expect "$folder/.innkeeper-new" "$(test -e "$folder/.innkeeper-new" && echo exists || echo none)" none
}

check_wordpress_gone() {
	local database=$1 out
	[[ $database =~ ^[a-z0-9_]+$ ]] || usage
	check_left
	out=$(pgrep -u "$uid" -fa 'wp-cli|wp core' | head -n 3 || true)
	expect "its programs" "${out:-none}" none
	if ! command -v mariadb >/dev/null; then
		ok "MariaDB was never installed for the database $database"
		return
	fi
	out=$(mariadb -N -e "SELECT (SELECT count(*) FROM information_schema.schemata WHERE schema_name = '$database') + (SELECT count(*) FROM mysql.user WHERE user = '$database')" 2>&1)
	expect "the database $database and its user" "$out" 0
}

case $action in
wordpress-watch)
	(($# == 5)) || usage
	check_watch "$5"
	;;
wordpress)
	(($# == 7)) || usage
	check_wordpress "$5" "$6" "$7"
	;;
wordpress-shop)
	(($# == 6)) || usage
	check_shop "$5" "$6"
	;;
wordpress-gone)
	(($# == 5)) || usage
	check_wordpress_gone "$5"
	;;
*) usage ;;
esac

if ((failures > 0)); then
	printf '%d check(s) failed.\n' "$failures"
	exit 1
fi
