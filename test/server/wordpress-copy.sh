#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks a copy of a site's WordPress (ADR-0087), for the browser test of the
# server checks (docs/testing.md); account.sh runs it for its actions. Run it as
# root. Each action gets NAME UID SITE COPY, where COPY is the copy's name, and:
#
#   copy-before          prepares the live site: a folder of pictures that is a
#                        link to elsewhere, two pages, and a rule for its address
#   copy-quiet HOST      the copy, at HOST, has all of it, and a database of its
#                        own, and nothing in it leads to the live site. It sends no
#                        mail and runs no jobs, whoever asks, and the live site
#                        is as it was
#   copy-work            somebody works in the copy: a new page, a changed one, a
#                        picture, a plugin, a trial order of a kind. Meanwhile the
#                        live site gets a comment, a customer, and its own change
#   copy-brought         what was worked on is on the live site, which has kept
#                        all that it got, and sends its mail as before
#   copy-gone            nothing of the copy is left, and the live site is whole
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1 when
# any fails.
# shellcheck disable=SC2016 # the dollar signs are for PHP
set -euo pipefail
export LC_ALL=C.UTF-8

# A command that fails ends the script: it says which one.
trap 'printf "FAIL  line %s ended the check: %s\n" "$LINENO" "$BASH_COMMAND"' ERR

failures=0
ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
# expect WHAT GOT WANT
expect() {
	if [[ $2 == "$3" ]]; then ok "$1: $2"; else fail "$1: got '${2:0:400}', want '$3'"; fi
}
# has WHAT TEXT PART, and lacks WHAT TEXT PART
has() {
	if [[ $2 == *"$3"* ]]; then ok "$1"; else fail "$1: '$3' is not in '${2:0:400}'"; fi
}
lacks() {
	if [[ $2 == *"$3"* ]]; then fail "$1: '$3' is in '${2:0:400}'"; else ok "$1"; fi
}
usage() {
	sed -n '8,21p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "wordpress-copy.sh: run me as root" >&2
	exit 2
}
(($# >= 5)) || usage
action=$1 name=$2 uid=$3 site=$4 copy=$5
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ && $site =~ ^[a-z0-9][a-z0-9-]*$ && $copy =~ ^[a-z0-9][a-z0-9-]*$ ]] || usage
live=/home/$name/sites/$site/public
here=/home/$name/sites/$copy/public
mark=/home/$name/sites/$copy/.innkeeper-copy
outside=/home/$name/ik-pictures

# as_account: as the project's user, in its cage
as_account() {
	(cd / && setpriv --reuid="$uid" --regid="$uid" --clear-groups --no-new-privs env -i HOME="/home/$name" USER="$name" \
		PATH=/usr/sbin:/usr/bin:/sbin:/bin LANG=C.UTF-8 /usr/libexec/innkeeper/ik-cage -- bash -lc "$1")
}
# wp FOLDER ARGS: WP-CLI in one of the two. Another check has given the project a
# profile that prints and goes elsewhere (wordpress-changes.sh).
wp() {
	local folder=$1 php phar
	shift
	php=$(printf '%s\n' /opt/innkeeper/runtimes/php-*/bin | tail -n 1)
	phar=$(printf '%s\n' /opt/innkeeper/runtimes/wp-cli-*.phar | tail -n 1)
	as_account "cd $(printf %q "$folder") && PATH=$php:\$PATH WP_CLI_CACHE_DIR=/tmp/wp php -d memory_limit=512M $phar --no-color $(printf '%q ' "$@")" |
		sed '/^ik-welcome$/d'
}
# apache HOST PATH ARGS: a page past the edge, which keeps visitors out. Root may ask it
apache() { curl -s --noproxy '*' --max-time 60 -H "Host: $1" -H 'X-Forwarded-Proto: https' "${@:3}" "http://127.0.0.1:8008$2" || true; }
# write_as FILE TEXT: a file of the project's
write_as() {
	setpriv --reuid="$uid" --regid="$uid" --clear-groups bash -c 'umask 027; mkdir -p "$(dirname "$1")" && printf %s "$2" >"$1"' - "$1" "$2"
}
# held: how many mails the copy has kept. Their folder comes with the first one
held() {
	[[ -d $mark/mail ]] || {
		echo 0
		return
	}
	find "$mark/mail" -type f \( -name '*.json' -o -name '*.eml' \) | wc -l
}
id_of() { wp "$1" post list --post_type=page --name="$2" --field=ID; }

case $action in
copy-before)
	write_as "$outside/beach.txt" "a picture"
	setpriv --reuid="$uid" --regid="$uid" --clear-groups ln -sfn "$outside" "$live/wp-content/uploads/ik-linked"
	wp "$live" eval '
		foreach (array("ik-stays" => "Stays", "ik-changes" => "Changes", "ik-both" => "Both") as $slug => $title) {
			wp_insert_post(array("post_type" => "page", "post_status" => "publish", "post_name" => $slug, "post_title" => $title, "post_content" => "<a href=\"" . home_url("/x") . "\">x</a>"));
		}
		update_option("ik_object", (object) array("url" => home_url("/object"), "folder" => ABSPATH));
		update_option("ik_colour", "blue");'
	expect "pages of the live site" "$(wp "$live" post list --post_type=page --name=ik-stays --format=count)" 1
	;;

copy-quiet)
	(($# == 6)) || usage
	host=$6
	[[ $host =~ ^[a-z0-9.-]+$ ]] || usage
	old=$(wp "$live" option get home)
	old=${old#https://}
	expect "the copy's address" "$(wp "$here" option get home)" "https://$host"
	expect "its database" "$(wp "$here" config get DB_NAME)" "${name}_${copy//-/_}"
	# Its user gets into no other.
	expect "the live site's database, for the copy" \
		"$(wp "$here" eval "echo @mysqli_query(\$GLOBALS['wpdb']->dbh, 'SELECT 1 FROM $(wp "$live" config get DB_NAME).wp_options LIMIT 1') ? 'read' : 'refused';" 2>/dev/null || echo refused)" refused
	expect "a page in it" "$(wp "$here" post list --post_type=page --name=ik-stays --field=post_content)" "<a href=\"https://$host/x\">x</a>"
	expect "what a plugin keeps as an object" "$(wp "$here" eval '$o = get_option("ik_object"); echo $o->url, " ", $o->folder;')" "https://$host/object $here/"
	expect "rows with the live site's address" "$(wp "$here" db query "SELECT (SELECT COUNT(*) FROM wp_posts WHERE post_content LIKE '%//$old/%') +
		(SELECT COUNT(*) FROM wp_postmeta WHERE meta_value LIKE '%//$old/%') + (SELECT COUNT(*) FROM wp_options WHERE option_value LIKE '%//$old/%')" --skip-column-names)" 0
	if [[ -L $here/wp-content/uploads/ik-linked ]]; then fail "the copy's pictures are the live site's"; else ok "what the link led to is copied"; fi
	expect "its picture" "$(cat "$here/wp-content/uploads/ik-linked/beach.txt")" "a picture"
	web=$(getent group innkeeper-web | cut -d: -f3)
	expect "its folder" "$(stat -c '%u:%g %a' "$here")" "$uid:$web 2750"
	expect "folders without the web servers' group" "$(find "$here" -type d \( ! -gid "$web" -o ! -perm -2000 \) | head -n 3 | paste -sd' ')" ""
	expect "wp-config.php" "$(stat -c '%u %a' "$here/wp-config.php")" "$(stat -c '%u %a' "$live/wp-config.php")"
	expect "its mark" "$(stat -c '%u %a' "$mark")" "$uid 700"

	# What a visitor would meet, if the edge let them in.
	has "its page says what it is" "$(apache "$host" /)" "This is a copy of $old, made on "
	has "it wants to be left out" "$(apache "$host" / -o /dev/null -D -)" "noindex"
	lacks "its mark, over the web" "$(apache "$host" /../.innkeeper-copy/about.json --path-as-is)" '"of"'

	# Mail, by every way that there is.
	before=$(held)
	expect "what WordPress believes" "$(wp "$here" eval 'var_export(wp_mail("ik-bob@example.net", "ik-by-wordpress", "text"));')" true
	write_as "$here/ik-mail.php" '<?php var_export(mail("ik-bob@example.net", "ik-by-php", "text"));'
	expect "a program in its folder" "$(apache "$host" /ik-mail.php)" true
	# A server without the mail server's has Innkeeper's all the same.
	sendmail=/usr/sbin/sendmail
	[[ -x $sendmail ]] || sendmail=/usr/libexec/innkeeper/sendmail
	expect "what sendmail says" "$(wp "$here" eval 'exec("printf \"To: ik-bob@example.net\nSubject: ik-by-sendmail\n\ntext\n\" | '"$sendmail"' -t 2>&1; echo \$?", $out); echo implode(" ", $out);')" 0
	rm -f "$here/ik-mail.php"
	expect "mails that were kept" "$(($(held) - before))" 3
	if journalctl -q --since=-5min --no-pager 2>/dev/null | grep -q 'ik-bob@example.net'; then fail "one of them is in the journal"; else ok "none of them went out"; fi

	# Jobs: by a visit, by wp-cron.php, and by what WooCommerce has.
	wp "$here" eval 'wp_schedule_single_event(time() - 60, "ik_job");' >/dev/null
	apache "$host" / >/dev/null
	apache "$host" /wp-cron.php >/dev/null
	expect "a job that is due" "$(wp "$here" cron event list --hook=ik_job --format=count)" 1

	# The live site has noticed nothing.
	expect "the live site's address" "$(wp "$live" option get home)" "https://$old"
	lacks "the live site's page" "$(apache "$old" /)" "This is a copy"
	expect "search engines, on the live site" "$(wp "$live" option get blog_public)" 1
	;;

copy-work)
	wp "$here" eval '
		$page = function ($slug) { return get_page_by_path($slug)->ID; };
		$new = wp_insert_post(array("post_type" => "page", "post_status" => "publish", "post_name" => "ik-new", "post_title" => "New in the copy", "post_content" => "<a href=\"" . home_url("/y") . "\">y</a>"));
		wp_update_post(array("ID" => $page("ik-changes"), "post_title" => "Changed in the copy"));
		wp_update_post(array("ID" => $page("ik-both"), "post_title" => "Both, in the copy"));
		file_put_contents(WP_CONTENT_DIR . "/uploads/ik-new.txt", "a new picture");
		update_option("blogname", "From the copy");
		update_option("ik_colour", "red");
		wp_insert_comment(array("comment_post_ID" => $page("ik-stays"), "comment_content" => "a trial", "comment_approved" => 1));
		echo "$new\n";'
	wp "$here" plugin install classic-widgets --activate --force >/dev/null
	wp "$live" eval '
		$page = function ($slug) { return get_page_by_path($slug)->ID; };
		wp_insert_comment(array("comment_post_ID" => $page("ik-stays"), "comment_content" => "ik: from a visitor", "comment_approved" => 1));
		wp_insert_user(array("user_login" => "ik-bob", "user_pass" => wp_generate_password(), "user_email" => "ik-bob@example.net"));
		wp_update_post(array("ID" => $page("ik-both"), "post_title" => "Both, on the live site"));' >/dev/null
	expect "a comment on the live site" "$(wp "$live" comment list --search='ik: from a visitor' --format=count)" 1
	;;

copy-brought)
	address=$(wp "$live" option get home)
	expect "a page that is new" "$(wp "$live" post list --post_type=page --name=ik-new --field=post_content)" "<a href=\"$address/y\">y</a>"
	expect "one that was changed" "$(wp "$live" post get "$(id_of "$live" ik-changes)" --field=post_title)" "Changed in the copy"
	expect "one that was changed on both sides" "$(wp "$live" post get "$(id_of "$live" ik-both)" --field=post_title)" "Both, on the live site"
	expect "the site's name" "$(wp "$live" option get blogname)" "From the copy"
	expect "a setting that was not chosen" "$(wp "$live" option get ik_colour)" blue
	expect "a picture" "$(cat "$live/wp-content/uploads/ik-new.txt")" "a new picture"
	expect "a plugin that was turned on" "$(wp "$live" plugin get classic-widgets --field=status)" active
	expect "a visitor's comment" "$(wp "$live" comment list --search='ik: from a visitor' --format=count)" 1
	expect "a trial in the copy" "$(wp "$live" comment list --search='a trial' --format=count)" 0
	expect "a new customer" "$(wp "$live" user get ik-bob --field=user_email)" ik-bob@example.net
	expect "its address" "$address" "$(wp "$live" option get siteurl)"
	expect "search engines" "$(wp "$live" option get blog_public)" 1
	expect "the copy's plugin" "$(find "$live/wp-content/mu-plugins" -name 'innkeeper-copy.php' 2>/dev/null | wc -l)" 0
	expect "whether it is a copy" "$(wp "$live" eval 'echo class_exists("Innkeeper_Copy", false) ? "yes" : "no", " ", wp_get_environment_type();')" "no production"
	expect "a page that says that it is back in a moment" "$(find "$live" -maxdepth 1 -name .maintenance | wc -l)" 0
	expect "the live site" "$(apache "${address#https://}" / -o /dev/null -w '%{http_code}')" 200
	web=$(getent group innkeeper-web | cut -d: -f3)
	expect "folders without the web servers' group" "$(find "$live" -type d \( ! -gid "$web" -o ! -perm -2000 \) | head -n 3 | paste -sd' ')" ""
	;;

copy-gone)
	# The server has it from the panel, and takes a moment.
	for _ in {1..60}; do [[ -e /home/$name/sites/$copy ]] || break; sleep 1; done
	sleep 3
	expect "the copy's folder" "$(find "/home/$name/sites" -maxdepth 1 -name "$copy" | wc -l)" 0
	expect "its database" "$(mariadb -N -e "SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name = '${name}_${copy//-/_}'")" 0
	expect "its user" "$(mariadb -N -e "SELECT COUNT(*) FROM mysql.user WHERE user = '${name}_${copy//-/_}'")" 0
	expect "the live site's picture, by its link" "$(cat "$live/wp-content/uploads/ik-linked/beach.txt")" "a picture"
	# What the next checks do not expect.
	wp "$live" eval 'foreach (array("ik-stays", "ik-changes", "ik-both") as $slug) { wp_delete_post(get_page_by_path($slug)->ID, true); }
		delete_option("ik_object"); delete_option("ik_colour");'
	rm -f "$live/wp-content/uploads/ik-linked" "$live/wp-content/uploads/ik-new.txt"
	rm -rf "${outside:?}"
	;;
*) usage ;;
esac

if ((failures > 0)); then
	printf '%d check(s) failed.\n' "$failures"
	exit 1
fi
