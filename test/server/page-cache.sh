#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks the page cache (ADR-0032) with a site's WordPress, for the browser test
# of the server checks (docs/testing.md); account.sh runs it for its actions. Run
# it as root, after `server.sh pebble`:
#
#   page-cache.sh page-cache NAME UID SITE DOMAIN NAME2 UID2
#       with pages kept for 10 seconds: who gets a kept page, what WordPress
#       empties, a site that fails, and what tricks do, also of another project
#       (NAME2)
#   page-cache.sh page-cache-off NAME UID SITE DOMAIN
#       nothing of it is left once it is off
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
	sed -n '8,14p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "page-cache.sh: run me as root" >&2
	exit 2
}
(($# >= 5)) || usage
action=$1 name=$2 uid=$3 site=$4 domain=$5
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ && $site =~ ^[a-z0-9][a-z0-9-]*$ && $domain =~ ^[a-z0-9.-]+$ ]] || usage
public=/home/$name/sites/$site/public
plugin=$public/wp-content/mu-plugins/innkeeper-page-cache.php
closed=/etc/innkeeper/closed-sites/$name-$site
work=$(mktemp -d)
trap 'rm -rf -- "${work:?}"; rm -f -- "$closed" "$public/ik-check.php" "$public/ik-echo.php"' EXIT

# Who comes over loopback is Innkeeper, and passes the cache by. A visitor is who
# comes from another address, such as this server's own.
self=$(hostname -I | cut -d' ' -f1)

# at ADDRESS PATH ARGS: asks the site at an address of the edge. Then how is what
# the edge says of the cache, code the status, and the page is in $work/page.
at() {
	how='' code=000
	curl -s --noproxy '*' --cacert "$pebble_root" --resolve "$domain:443:$1" --max-time 30 -D "$work/head" -o "$work/page" "${@:3}" "https://$domain$2" || true
	code=$(sed -n '1s/^[^ ]* \([0-9]*\).*/\1/p' "$work/head")
	how=$(tr -d '\r' <"$work/head" | sed -n 's/^innkeeper-cache: //Ip')
}
visit() { at "$self" "$@"; }
has() { if grep -qF -- "$1" "$work/page"; then echo "with $1"; else echo "without $1"; fi; }
# keep PATH: has a page kept
keep() { for _ in 1 2; do visit "$1"; done; }

# word USER_ID ADDRESS_OF_EDGE: tells the edge to empty the cache, and says what it
# answered
word() {
	setpriv --reuid="$1" --regid="$1" --clear-groups curl -s --noproxy '*' -k --resolve "$domain:443:$2" --max-time 20 -o /dev/null -w '%{http_code}' \
		-X POST "https://$domain/.innkeeper/cache" || true
}

# put FILE: a page of the site's own, from standard input
put() {
	install -o "$uid" -g "$uid" -m 0644 /dev/stdin "$public/$1"
}

# wp ARGS: WP-CLI, as the project uses it over SSH
wp() {
	local php phar
	php=$(printf '%s\n' /opt/innkeeper/runtimes/php-*/bin/php | tail -n 1) # the cage has a PATH of its own
	phar=$(printf '%s\n' /opt/innkeeper/runtimes/wp-cli-*.phar | tail -n 1)
	(cd / && setpriv --reuid="$uid" --regid="$uid" --clear-groups --no-new-privs env -i HOME="/home/$name" USER="$name" PATH=/usr/bin:/bin LANG=C.UTF-8 \
		WP_CLI_CACHE_DIR=/tmp/wp /usr/libexec/innkeeper/ik-cage -- "$php" -d memory_limit=512M "$phar" --no-color --path="$public" "$@")
}

check_cache() {
	local other=$1 other_uid=$2 title i
	for i in $(seq 60); do # the server gets the setting a moment later
		visit /
		if [[ -n $how && -f $plugin ]]; then break; fi
		sleep 1
	done
	expect "the plugin's owner" "$(stat -c '%u %a' "$plugin" 2>&1)" "$uid 644"
	keep /
	visit /
	expect "a visitor's page" "$how $code" "hit 200"
	visit / -H 'Accept-Encoding: gzip, br'
	expect "it is sent compressed" "$(tr -d '\r' <"$work/head" | sed -n 's/^content-encoding: //Ip')" gzip
	visit "/?utm_source=check&fbclid=1"
	expect "from an advertisement" "$how" hit
	for i in 'wordpress_logged_in_x=1' 'woocommerce_items_in_cart=1' 'comment_author_x=ada'; do
		visit / -H "Cookie: _ga=1; $i"
		expect "with the cookie $i" "$how" pass
	done
	visit / -H 'X-Requested-With: XMLHttpRequest'
	expect "a script's request" "$how" pass
	keep /wp-login.php
	visit /wp-login.php
	expect "the sign-in page" "$how" pass
	at 127.0.0.1 /
	expect "Innkeeper's own check" "$how $code" " 200"

	# WordPress says when something changes: from the web, and over SSH.
	put ik-check.php <<-'E1'
		<?php
		require __DIR__ . '/wp-load.php';
		echo wp_insert_post(['post_title' => $_POST['title'], 'post_content' => 'x', 'post_status' => $_POST['status']]);
	E1
	title=Checked$RANDOM
	keep /
	visit /ik-check.php -d "title=$title&status=draft"
	visit /
	expect "after a draft" "$how, $(has "$title")" "hit, without $title"
	visit /ik-check.php -d "title=$title&status=publish"
	expect "a post is published" "$code" 200
	visit /
	expect "right after it" "$how, $(has "$title")" "miss, with $title"
	title=Typed$RANDOM
	keep /
	wp post create --post_title="$title" --post_status=publish --porcelain >"$work/wp" 2>&1 || fail "WP-CLI: $(tail -n 3 "$work/wp")"
	visit /
	expect "after a post by WP-CLI" "$how, $(has "$title")" "miss, with $title"

	# Tricks. The site writes what it is told into its page.
	put ik-echo.php <<<"<?php header('Content-Type: text/html'); echo json_encode(\$_SERVER);"
	for i in 1 2; do
		visit /ik-echo.php -H 'X-Forwarded-Host: evil.test' -H 'X-Forwarded-For: 6.6.6.6' -H 'User-Agent: evil' -H 'Referer: https://evil.test/' -H 'Cookie: _ga=evil'
	done
	visit /ik-echo.php
	expect "a page that somebody tried to poison" "$how, $(has evil), $(has 6.6.6.6), $(has '"REMOTE_ADDR":"192.0.2.1"')" \
		'hit, without evil, without 6.6.6.6, with "REMOTE_ADDR":"192.0.2.1"'
	expect "$other's word to empty it" "$(word "$other_uid" 127.0.0.1)" 403
	expect "root's" "$(word 0 127.0.0.1)" 403
	expect "$name's own, as a visitor" "$(word "$uid" "$self")" 404
	visit /ik-echo.php
	expect "it is still there" "$how" hit
	expect "$name's own" "$(word "$uid" 127.0.0.1)" 204
	visit /ik-echo.php
	expect "now it is not" "$how" miss

	# The site fails: visitors have the last page that worked.
	keep /
	touch "$closed"
	sleep 11
	visit /
	expect "the site fails" "$how $code, $(has "$title")" "stale 200, with $title"
	visit / -H 'Cookie: wordpress_logged_in_x=1'
	expect "for somebody who is signed in" "$how $code" "pass 503"
	at 127.0.0.1 /
	expect "for Innkeeper's own check" "$code" 503
	rm -f "$closed"
	sleep 11
	visit / # has a new one fetched
	sleep 2
	visit /
	expect "it works again" "$how $code" "hit 200"

	expect "what the plugin says in the site's log" "$(find /var/log -path "*/$name-$site/error.log" -exec grep -h "page-cache.php" {} + | tail -n 3)" ""
}

check_off() {
	local i
	for i in $(seq 60); do
		visit /
		if [[ -z $how && ! -e $plugin ]]; then break; fi
		sleep 1
	done
	expect "the site has no page cache" "'$how' $code" "'' 200"
	if [[ -e $plugin ]]; then fail "the plugin is still there"; else ok "the plugin is gone"; fi
}

case $action in
page-cache)
	(($# == 7)) || usage
	[[ $6 =~ ^[a-z][a-z0-9]*$ && $7 =~ ^[0-9]+$ ]] || usage
	check_cache "$6" "$7"
	;;
page-cache-off) check_off ;;
*) usage ;;
esac
if ((failures > 0)); then
	printf '%d check(s) failed.\n' "$failures"
	exit 1
fi
