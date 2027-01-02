#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Prepares and checks changes to a site's WordPress (ADR-0027, decisions 7
# and 8), for the browser test of the server checks (docs/testing.md);
# account.sh runs it for its actions. Run it as root, after `server.sh
# pebble`. Each action gets NAME UID SITE DOMAIN, and:
#
#   wordpress-age        makes it old: WordPress 7.1, an old plugin, and a post
#                        that says so, at another address than the site's. The
#                        project gets a profile that prints and goes elsewhere
#   wordpress-updated    it is a newer one, the site works, and there is a copy
#   wordpress-trap       makes the site break with any other version than its own
#   wordpress-old        it is as wordpress-age or wordpress-trap left it, and
#                        the site works. It takes the trap away
#   wordpress-moved      it lives at the site's address, with its links
#   wordpress-picky      gives it a page that fails with any other version of its
#                        plugin. Its home page works all the same
#   wordpress-tried      it is a newer one, its plugin is not, that page works, and
#                        nothing of the copy is left
#   wordpress-off        its plugin is turned off, and nothing else is different
#   wordpress-on         it is on again
#   wordpress-ticket TICKET NAME2 UID2
#                        a ticket that was used signs nobody in, nor does one
#                        that is late, made up, or another project's (NAME2)
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail
export LC_ALL=C.UTF-8 # sort, and messages, alike on every system

pebble_root=/var/tmp/ik-server-checks/acme/root.pem
old_core=7.1
old_plugin=1.6.3
old_address=https://old.innkeeper.test
failures=0

# A command that fails ends the script: it says which one.
trap 'printf "FAIL  line %s ended the check: %s\n" "$LINENO" "$BASH_COMMAND"' ERR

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
	sed -n '10,27p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "wordpress-changes.sh: run me as root" >&2
	exit 2
}
(($# >= 5)) || usage
action=$1 name=$2 uid=$3 site=$4 domain=$5
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ && $site =~ ^[a-z0-9][a-z0-9-]*$ && $domain =~ ^[a-z0-9.-]+$ ]] || usage
public=/home/$name/sites/$site/public
copy=/home/$name/.innkeeper/wordpress/$site/copy
page=https://$domain/.innkeeper/login

# as_account: as the project's user, in its cage, with its profile
as_account() {
	(cd / && setpriv --reuid="$uid" --regid="$uid" --clear-groups --no-new-privs env -i HOME="/home/$name" USER="$name" \
		PATH=/usr/sbin:/usr/bin:/sbin:/bin LANG=C.UTF-8 /usr/libexec/innkeeper/ik-cage -- bash -lc "$1")
}
# wp ARGS: WP-CLI in the site
wp() {
	local php phar
	php=$(printf '%s\n' /opt/innkeeper/runtimes/php-*/bin | tail -n 1)
	phar=$(printf '%s\n' /opt/innkeeper/runtimes/wp-cli-*.phar | tail -n 1)
	# Without what the profile of wordpress-age prints.
	as_account "cd $(printf %q "$public") && PATH=$php:\$PATH WP_CLI_CACHE_DIR=/tmp/wp php -d memory_limit=512M $phar --no-color $(printf '%q ' "$@")" | sed '/^ik-welcome$/d'
}
# ask ARGS: curl, to the site through the edge
ask() { curl -s --noproxy '*' --cacert "$pebble_root" --max-time 60 "$@" || true; }
status() { ask -o /dev/null -w '%{http_code}' "https://$domain/"; }

check_works() {
	expect "https://$domain/" "$(status)" 200
	expect "a site that is closed" "$(find /etc/innkeeper/closed-sites -type f 2>/dev/null | paste -sd' ')" ""
	# Whatever ran, it ran in the site, and not where the profile goes.
	expect "the project's other folder" "$(ls -A "/home/$name/ik-other")" kept
}

case $action in
wordpress-age)
	setpriv --reuid="$uid" --regid="$uid" --clear-groups env HOME="/home/$name" bash -c \
		'mkdir -p ~/ik-other && touch ~/ik-other/kept && printf "echo ik-welcome\ncd ~/ik-other\n" >~/.bash_profile'
	wp core download --version="$old_core" --force --skip-content >/dev/null
	wp core update-db >/dev/null
	wp plugin install classic-editor --version="$old_plugin" --activate --force >/dev/null
	# Left alone, it updates itself within a day, and other checks compare its files later.
	wp config set AUTOMATIC_UPDATER_DISABLED true --raw >/dev/null
	for option in home siteurl; do wp option update "$option" "$old_address" >/dev/null; done
	wp post create --post_status=publish --post_title='From before' --post_name=from-before \
		--post_content="<a href=\"$old_address/x\">link</a>" >/dev/null
	expect "WordPress" "$(wp core version)" "$old_core"
	expect "its plugin" "$(wp plugin get classic-editor --field=version)" "$old_plugin"
	expect "its address" "$(wp option get home)" "$old_address"
	;;
wordpress-moved)
	check_works
	expect "its address" "$(wp option get home) $(wp option get siteurl)" "https://$domain https://$domain"
	expect "a link in a post" "$(wp post list --name=from-before --field=post_content)" "<a href=\"https://$domain/x\">link</a>"
	;;
wordpress-updated)
	check_works
	version=$(wp core version)
	if [[ $version != "$old_core" ]]; then ok "WordPress $version"; else fail "WordPress is still $version"; fi
	version=$(wp plugin get classic-editor --field=version)
	if [[ $version != "$old_plugin" ]]; then ok "its plugin $version"; else fail "its plugin is still $version"; fi
	if out=$(wp core verify-checksums 2>&1); then ok "its files are WordPress's own"; else fail "its files: ${out:0:300}"; fi
	expect "the copy" "$(stat -c '%u %a' "$copy" "${copy%/*}" | paste -sd' ')" "$uid 700 $uid 700"
	expect "others can read of it" "$(find "$copy" "${copy%/*}" -maxdepth 0 -perm /077 | paste -sd' ')" ""
	expect "uploads in the copy" "$(find "$copy/files/wp-content" -maxdepth 1 -name uploads | wc -l)" 0
	# While a copy is put back, there is no database for a moment, and
	# WordPress would let anyone install it: the agent closes the site then.
	touch "/etc/innkeeper/closed-sites/$name-$site"
	for path in / /wp-admin/install.php /wp-admin/setup-config.php /wp-content/index.php /.innkeeper/login; do
		expect "https://$domain$path, closed" "$(ask -o /dev/null -w '%{http_code}' "https://$domain$path")" 503
	done
	rm "/etc/innkeeper/closed-sites/$name-$site"
	expect "https://$domain/, open again" "$(status)" 200
	# Written since: undoing the update loses it.
	wp post create --post_status=publish --post_title='From after' --post_name=from-after >/dev/null
	;;
wordpress-trap)
	# shellcheck disable=SC2016 # PHP's variables
	wp eval '@mkdir(WPMU_PLUGIN_DIR, 0750, true); file_put_contents(WPMU_PLUGIN_DIR . "/ik-trap.php",
		"<?php if (!defined(\"WP_CLI\") && \$GLOBALS[\"wp_version\"] !== \"'"$old_core"'\") { throw new Error(\"ik-trap\"); }");'
	expect "https://$domain/, with the trap" "$(status)" 200
	;;
wordpress-picky)
	# shellcheck disable=SC2016 # PHP's variables
	wp eval '@mkdir(WPMU_PLUGIN_DIR, 0750, true); file_put_contents(WPMU_PLUGIN_DIR . "/ik-picky.php",
		"<?php add_action(\"template_redirect\", function () {
			require_once ABSPATH . \"wp-admin/includes/plugin.php\";
			if (is_page(\"ik-picky\") && get_plugin_data(WP_PLUGIN_DIR . \"/classic-editor/classic-editor.php\")[\"Version\"] !== \"'"$old_plugin"'\") { throw new Error(\"ik-picky\"); }
		});");
		wp_insert_post(array("post_type" => "page", "post_status" => "publish", "post_name" => "ik-picky", "post_title" => "Picky", "post_content" => "<p>It works.</p>"));'
	expect "https://$domain/ik-picky/" "$(ask -o /dev/null -L -w '%{http_code}' "https://$domain/?pagename=ik-picky")" 200
	;;
wordpress-tried)
	check_works
	version=$(wp core version)
	if [[ $version != "$old_core" ]]; then ok "WordPress $version"; else fail "WordPress is still $version"; fi
	expect "its plugin, which the page does not get on with" "$(wp plugin get classic-editor --field=version)" "$old_plugin"
	expect "https://$domain/ik-picky/" "$(ask -o /dev/null -L -w '%{http_code}' "https://$domain/?pagename=ik-picky")" 200
	for _ in {1..60}; do [[ -e /home/$name/sites/$site-try ]] || break; sleep 1; done
	expect "what is left of the copy" "$(find "/home/$name/sites" "/home/$name/.innkeeper/wordpress" -maxdepth 1 -name "$site-try*" | paste -sd' ')" ""
	expect "its database" "$(mariadb -N -e "SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name LIKE '${name}\\_${site}\\_try%'")" 0
	# shellcheck disable=SC2016 # PHP's variables
	wp eval '@unlink(WPMU_PLUGIN_DIR . "/ik-picky.php"); wp_delete_post(get_page_by_path("ik-picky")->ID, true);'
	;;
wordpress-old)
	check_works
	expect "WordPress" "$(wp core version)" "$old_core"
	expect "its plugin" "$(wp plugin get classic-editor --field=version)" "$old_plugin"
	expect "posts from before" "$(wp post list --name=from-before --format=count)" 1
	expect "posts from after" "$(wp post list --name=from-after --format=count)" 0
	if out=$(wp core verify-checksums 2>&1); then ok "its files are WordPress's own"; else fail "its files: ${out:0:300}"; fi
	# Everything as an installation has it (wordpress.sh).
	web=$(getent group innkeeper-web | cut -d: -f3)
	expect "$public" "$(stat -c '%u:%g %a' "$public")" "$uid:$web 2750"
	expect "folders without the web servers' group" "$(find "$public" -type d \( ! -gid "$web" -o ! -perm -2000 \) | head -n 3 | paste -sd' ')" ""
	expect "wp-config.php" "$(stat -c '%u %a' "$public/wp-config.php")" "$uid 600"
	# The trap has done its work. It would break the site with its next update.
	# shellcheck disable=SC2016 # PHP's variables
	wp eval '$trap = WPMU_PLUGIN_DIR . "/ik-trap.php"; if (file_exists($trap)) { unlink($trap); }'
	;;
wordpress-off | wordpress-on)
	check_works
	expect "its plugin" "$(wp plugin get classic-editor --fields=version,status --format=csv | tail -n +2 | paste -sd' ')" \
		"version,$old_plugin status,$([[ $action == wordpress-on ]] && echo active || echo inactive)"
	;;
wordpress-ticket)
	(($# == 8)) || usage
	used=$6 name2=$7 uid2=$8
	[[ $used =~ ^[A-Za-z0-9_-]{43}$ && $name2 =~ ^[a-z][a-z0-9]*$ && $uid2 =~ ^[0-9]+$ ]] || usage
	# refused WHAT TICKET
	refused() {
		local out
		out=$(ask -D - -d "ticket=$2" -w ' %{http_code}' "$page")
		if [[ $out == *' 403' && ${out,,} != *set-cookie:* ]]; then ok "$1 is refused"; else fail "$1: ${out:0:400}"; fi
	}
	# ticket_of HOME UID EXPIRES: writes a ticket as the agent does, prints it
	ticket_of() {
		local ticket folder=$1/.innkeeper/wordpress-tickets
		ticket=$(head -c 32 /dev/urandom | base64 | tr '+/' '-_' | tr -d '=')
		# shellcheck disable=SC2016 # the inner shell's variables
		setpriv --reuid="$2" --regid="$2" --clear-groups bash -c 'umask 077; mkdir -p "$1"; printf %s "$2" >"$1/$3"' - "$folder" \
			"{\"login\":\"ada\",\"expires\":$3,\"root\":\"$public\"}" "$(printf %s "$ticket" | sha256sum | cut -d' ' -f1)"
		echo "$ticket"
	}
	now=$(date +%s)
	refused "a ticket that was used" "$used"
	refused "one that is late" "$(ticket_of "/home/$name" "$uid" $((now - 1)))"
	refused "one that is made up" "$(printf 'A%.0s' {1..43})"
	refused "another project's" "$(ticket_of "/home/$name2" "$uid2" $((now + 60)))"
	rm -rf "/home/${name2:?}/.innkeeper/wordpress-tickets"
	expect "the same way, one that is good" "$(ask -o /dev/null -d "ticket=$(ticket_of "/home/$name" "$uid" $((now + 60)))" -w '%{http_code} %{redirect_url}' "$page")" \
		"302 https://$domain/wp-admin/"
	expect "tickets that are left" "$(find "/home/$name/.innkeeper/wordpress-tickets" -type f -mmin +10 | wc -l)" 0
	expect "the page, root's own" "$(stat -c '%u:%g %a' /usr/share/innkeeper/wordpress/login.php)" "0:0 644"
	if journalctl -q -b --no-pager 2>/dev/null | grep -qF -- "$used"; then fail "the ticket is in the journal"; else ok "the ticket is not in the journal"; fi
	if grep -rqF -- "$used" /var/log 2>/dev/null; then fail "the ticket is in a log"; else ok "the ticket is in no log"; fi
	;;
*) usage ;;
esac

if ((failures > 0)); then
	printf '%d check(s) failed.\n' "$failures"
	exit 1
fi
