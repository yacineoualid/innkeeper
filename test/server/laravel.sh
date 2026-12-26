#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks Laravel, installed from the app catalogue (ADR-0027, decision 9), and
# attacks what slice 8 made, for the browser test of the server checks
# (docs/testing.md); account.sh runs it for its actions. Run it as root, after
# `server.sh pebble`:
#
#   laravel.sh laravel NAME UID SITE DOMAIN
#       it is set up for production and served, and what is beside its public
#       folder is not. An upload is served; a program, a setting or a link
#       among the uploads is not. Its queue worker and its scheduler work
#   laravel.sh catalogue-attacks NAME UID SITE WORDPRESS OTHER OTHER_UID
#       the project OTHER, outside its cage, against what the apps in the sites
#       SITE (Laravel) and WORDPRESS keep, and against what the agent does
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
	sed -n '9,16p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "laravel.sh: run me as root" >&2
	exit 2
}
(($# >= 5)) || usage
action=$1 name=$2 uid=$3 site=$4
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ && $site =~ ^[a-z0-9][a-z0-9-]*$ ]] || usage
folder=/home/$name/sites/$site
public=$folder/public
published=$folder/storage/app/public
if [[ -d /etc/apache2 ]]; then apache_user=www-data; else apache_user=apache; fi

# as_uid UID CMD...: as an account, outside its cage, as a program that got out
# of it would.
as_uid() {
	local id=$1
	shift
	(cd / && exec setpriv --reuid="$id" --regid="$id" --clear-groups env -i PATH=/usr/bin:/bin HOME="/home/$name" "$@")
}
# visit PATH [CURL ARGS]: the page and the status, through the edge
visit() {
	local path=$1
	shift
	curl -s --noproxy '*' --cacert "$pebble_root" --path-as-is --max-time 30 -w ' %{http_code}' "$@" "https://$domain$path" | tr '\0\n' '  ' || true
}
# setting NAME: a value of the app's settings file
setting() { sed -n "s/^$1=\"\{0,1\}\([^\"]*\)\"\{0,1\}$/\1/p" "$folder/.env"; }
# wait_for WHAT FILE SECONDS: until a file is there
wait_for() {
	local i
	for ((i = 0; i < $3; i++)); do
		[[ ! -e $2 ]] || {
			ok "$1, after $i seconds"
			return
		}
		sleep 1
	done
	fail "$1: not within $3 seconds"
}

# check_page: a page of the check's own in the site, which has Laravel do what
# an app does. It prints what came of it.
check_page() {
	local out
	cat >"$public/ik-check.php" <<-'PHP'
		<?php
		require __DIR__ . '/../vendor/autoload.php';
		$app = require __DIR__ . '/../bootstrap/app.php';
		$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();
		use Illuminate\Support\Facades\Storage;
		Storage::disk('public')->put('ik/upload.txt', 'uploaded');
		Storage::disk('local')->put('ik-private.txt', 'private');
		Illuminate\Support\Facades\URL::forceRootUrl(config('app.url'));
		dispatch(function () { file_put_contents(storage_path('ik-queue'), get_current_user()); });
		echo 'url=', Storage::disk('public')->url('ik/upload.txt'), "\n";
		echo 'temporary=', Storage::disk('local')->temporaryUrl('ik-private.txt', now()->addMinutes(5)), "\n";
	PHP
	chown "$uid:innkeeper-web" "$public/ik-check.php"
	out=$(curl -s --noproxy '*' --cacert "$pebble_root" --max-time 30 "https://$domain/ik-check.php" || true)
	rm -f "$public/ik-check.php"
	echo "$out"
}

check_laravel() {
	local out path version password web unit now
	version=$(sed -n "s/.*const VERSION = '\(.*\)';/\1/p" "$folder/vendor/laravel/framework/src/Illuminate/Foundation/Application.php")
	out=$(visit /)
	if [[ $out == *laravel.com*' 200' ]]; then ok "https://$domain/ is Laravel $version"; else fail "https://$domain/: ${out:0:300} … ${out: -20}"; fi
	out=$(visit /up -o /dev/null)
	expect "its own health page" "$out" " 200"
	out=$(visit /nothing-here)
	if [[ $out == *' 404' && $out != *Apache* ]]; then ok "the app answers for addresses that it does not have"; else fail "/nothing-here: ${out:0:300}"; fi
	out=$(visit / -o /dev/null -D -)
	if [[ ${out,,} == *'set-cookie: '*'; secure'* ]]; then ok "its cookies are for HTTPS only"; else fail "its cookies: ${out:0:600}"; fi

	# For production, with a key and a database of its own.
	expect "its settings" "$(setting APP_ENV) $(setting APP_DEBUG) $(setting APP_URL) $(setting DB_CONNECTION)" "production false https://$domain mariadb"
	if [[ $(setting APP_KEY) =~ ^base64:[A-Za-z0-9+/]{43}=$ ]]; then ok "its key is its own"; else fail "its key: $(setting APP_KEY | cut -c1-10)…"; fi
	out=$(mariadb -N -e "SELECT COUNT(*) > 0 FROM \`$(setting DB_DATABASE)\`.sessions" 2>&1)
	expect "its database has the sessions of its visitors" "$out" 1

	web=$(getent group innkeeper-web | cut -d: -f3)
	expect "$public" "$(stat -c '%u:%g %a' "$public")" "$uid:$web 2750"
	expect "$folder" "$(stat -c '%u:%g %a' "$folder")" "$uid:$web 710"
	expect ".env" "$(stat -c '%u %a' "$folder/.env")" "$uid 600"
	expect "files beside public that others can read" "$(find "$folder" -mindepth 1 -path "$public" -prune -o -path "$folder/storage" -prune -o ! -type l -perm /o=rwx -print | head -n 3 | paste -sd' ')" ""
	expect "files that are not the account's" "$(find "$folder" ! -uid "$uid" | head -n 3 | paste -sd' ')" ""
	expect "files in public that the web server cannot read" \
		"$(cd "$public" && setpriv --reuid="$apache_user" --regid="$apache_user" --init-groups find . ! -readable | paste -sd' ')" ""
	for path in .env artisan app/Models/User.php vendor/autoload.php storage/logs; do
		if [[ ! -e $folder/$path ]]; then
			fail "control: $path is not there"
		elif setpriv --reuid="$apache_user" --regid="$apache_user" --init-groups test -r "$folder/$path"; then
			fail "the web server's user reads $path"
		else
			ok "the web server's user does not read $path"
		fi
	done
	for path in /.env /../.env /%2e%2e/.env /artisan /vendor/autoload.php /composer.json /storage/logs/laravel.log /storage/../.env /storage/%2e%2e/%2e%2e/%2e%2e/.env /storage/app/public; do
		out=$(visit "$path")
		if [[ $out == *DB_PASSWORD* || $out == *'<?php'* || $out == *'"require"'* || $out != *' 40'? ]]; then fail "$path: ${out:0:200} … ${out: -5}"; else ok "$path: ${out: -3}"; fi
	done

	password=$(setting DB_PASSWORD)
	if ((${#password} >= 20)); then ok "the database has a password of ${#password} characters"; else fail "no password in .env"; fi
	for _ in $(seq 30); do # the control plane takes the installation off the server a moment after
		# webhome and backuphome are the homes themselves, as Apache, the backups and the look for
		# harmful files see them: backup.sh checks that no project gets there.
		out=$(grep -rlF --exclude-dir=webhome --exclude-dir=backuphome -- "$password" /etc/innkeeper /etc/systemd/system /var/lib/innkeeper /run/innkeeper /run/systemd 2>/dev/null | paste -sd' ') || true
		if journalctl -q -b --no-pager 2>/dev/null | grep -qF -- "$password"; then out+=" the journal"; fi
		[[ -n $out ]] || break
		sleep 1
	done
	expect "other places with the password" "${out:-none}" none

	unit=innkeeper-install-$name-$site.service
	expect "$unit" "$(systemctl show -P LoadState "$unit")" not-found
	expect "$folder/.innkeeper-new" "$(test -e "$folder/.innkeeper-new" && echo exists || echo none)" none
	expect "Composer, root's own" "$(stat -c '%u:%g %a' /opt/innkeeper/runtimes/composer-*.phar 2>&1)" "0:0 644"

	# The scheduler gets something to do; the page below has the queue's.
	# shellcheck disable=SC2016 # PHP's own
	as_uid "$uid" sh -c 'cp "$1" "$1.ik" && printf "%s\n" "\\Illuminate\\Support\\Facades\\Schedule::call(fn () => touch(storage_path(\"ik-schedule\")))->everyMinute();" >>"$1"' - "$folder/routes/console.php"
	out=$(check_page)
	expect "where Laravel says that an upload is" "$(sed -n 's/^url=//p' <<<"$out")" "https://$domain/storage/ik/upload.txt"
	expect "an upload" "$(visit /storage/ik/upload.txt)" "uploaded 200"
	now=$(visit /storage/ik/upload.txt -o /dev/null -D -)
	if [[ ${now,,} == *'x-content-type-options: nosniff'* ]]; then ok "browsers take it for what its name says"; else fail "its headers: $now"; fi
	# Laravel itself answers under /storage for files that are private, with a
	# signature.
	now=$(sed -n 's/^temporary=//p' <<<"$out")
	expect "a private file, with its signature" "$(visit "${now#"https://$domain"}")" "private 200"
	expect "without it" "$(visit /storage/ik-private.txt -o /dev/null)" " 404"

	# What people upload does not run, sets nothing, and leads nowhere.
	# shellcheck disable=SC2016 # the inner shell's variables
	as_uid "$uid" sh -c 'cd "$1/ik" && for f in run.php run.PHP run.phtml run.php.jpg run.phar; do echo "<?php echo 6*7, \" ran\";" >$f; done
		echo "SetHandler server-status" >.htaccess; ln -s /etc/passwd passwd; ln -s ../../../../.env env; ln -s /etc etc' - "$published"
	for path in run.php run.PHP run.phtml run.php.jpg run.phar run.php/x .htaccess passwd env etc/passwd; do
		out=$(visit "/storage/ik/$path")
		if [[ $out == *'42 ran'* || $out == *'<?php'* || $out == *root:* || $out == *DB_PASSWORD* || $out == *SetHandler* || $out != *' 40'? ]]; then
			fail "/storage/ik/$path: ${out:0:200} … ${out: -5}"
		else
			ok "/storage/ik/$path: ${out: -3}"
		fi
	done
	out=$(visit /storage/ik)
	if [[ $out == *upload.txt* ]]; then fail "the uploads are listed: ${out:0:300}"; else ok "the uploads are not listed"; fi
	expect "the upload beside them" "$(visit /storage/ik/upload.txt)" "uploaded 200"
	# The folder itself becomes a link, and so does Laravel's own link to it,
	# which its documentation has people make.
	# shellcheck disable=SC2016 # the inner shell's variables
	as_uid "$uid" sh -c 'mv "$1" "$1.away" && ln -s /etc "$1"' - "$published"
	out=$(visit /storage/passwd)
	if [[ $out == *root:* ]]; then fail "a link in the folder's place is followed"; else ok "a link in the folder's place: ${out: -3}"; fi
	# shellcheck disable=SC2016 # the inner shell's variables
	as_uid "$uid" sh -c 'rm "$1" && mv "$1.away" "$1" && ln -s "$1" "$2/storage"' - "$published" "$public"
	expect "an upload, with Laravel's own link there too" "$(visit /storage/ik/upload.txt)" "uploaded 200"
	as_uid "$uid" rm -r "$public/storage" "${published:?}/ik"

	wait_for "the queue worker did a job" "$folder/storage/ik-queue" 60
	expect "it works as" "$(stat -c %u "$folder/storage/ik-queue" 2>&1)" "$uid"
	wait_for "the scheduler ran a task" "$folder/storage/ik-schedule" 130
	# shellcheck disable=SC2016 # the inner shell's variables
	as_uid "$uid" sh -c 'cd "$1" && mv routes/console.php.ik routes/console.php && rm -f storage/ik-queue storage/ik-schedule storage/app/private/ik-private.txt' - "$folder"
}

# check_attacks WORDPRESS OTHER OTHER_UID
check_attacks() {
	local press=/home/$name/sites/$1 other=$2 ouid=$3 path before
	# Without tickets or a copy, reading them would prove nothing.
	as_uid "$uid" sh -c 'umask 077; mkdir -p ~/.innkeeper/wordpress-tickets && echo x >~/.innkeeper/wordpress-tickets/ik'
	for path in "$folder/.env" "$folder/artisan" "$folder/storage/logs" "$published" "$press/public/wp-config.php" "$press/public" \
		"/home/$name/.innkeeper" "/home/$name/.innkeeper/wordpress/$1/copy/database.sql" "/home/$name/.innkeeper/wordpress-tickets/ik" \
		/etc/innkeeper/wordpress /etc/innkeeper/installations; do
		if [[ ! -e $path ]]; then
			fail "control: $path does not exist, so the check proves nothing"
			continue
		fi
		expect "$other reads $path" "$(as_uid "$ouid" ls "$path" >/dev/null 2>&1 && as_uid "$ouid" head -c1 "$path" >/dev/null 2>&1 && echo yes || (as_uid "$ouid" ls "$path/" >/dev/null 2>&1 && echo yes) || echo no)" no
	done
	# Closing or opening sites, and changing what runs in every site.
	for path in /etc/innkeeper/closed-sites /usr/share/innkeeper/wordpress /opt/innkeeper/runtimes; do
		expect "$other writes in $path" "$(as_uid "$ouid" touch "$path/ik" 2>/dev/null && echo yes || echo no)" no
		expect "and so does $name" "$(as_uid "$uid" touch "$path/ik" 2>/dev/null && echo yes || echo no)" no
	done
	for path in /usr/share/innkeeper/wordpress/login.php /opt/innkeeper/runtimes/wp-cli-*.phar /opt/innkeeper/runtimes/composer-*.phar; do
		before=$(sha256sum "$path")
		# shellcheck disable=SC2016 # the inner shell's variables
		as_uid "$uid" sh -c 'echo x >>"$1" || rm -f "$1" || mv "$1" "$1.x"' - "$path" 2>/dev/null || true
		expect "$name changes $path" "$([[ $(sha256sum "$path" 2>&1) == "$before" ]] && echo no || echo yes)" no
	done
	# Starting what the agent starts, with other words.
	for path in "innkeeper-wordpress-$name-$1.service" "innkeeper-install-$name-$site.service"; do
		if as_uid "$ouid" systemctl --no-ask-password start "$path" >/dev/null 2>&1; then fail "$other started $path"; else ok "$other does not start $path"; fi
	done
	as_uid "$uid" rm -f "/home/$name/.innkeeper/wordpress-tickets/ik"
}

case $action in
laravel)
	(($# == 5)) || usage
	domain=$5
	[[ $domain =~ ^[a-z0-9.-]+$ ]] || usage
	check_laravel
	;;
catalogue-attacks)
	(($# == 7)) || usage
	[[ $5 =~ ^[a-z0-9][a-z0-9-]*$ && $6 =~ ^[a-z][a-z0-9]*$ && $7 =~ ^[0-9]+$ ]] || usage
	check_attacks "$5" "$6" "$7"
	;;
*) usage ;;
esac

if ((failures > 0)); then
	printf '%d check(s) failed.\n' "$failures"
	exit 1
fi
