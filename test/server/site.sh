#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks a hosting account's static site on the server, for the browser
# test of the server checks (docs/testing.md); account.sh runs it for its
# site actions. Run it as root, after `server.sh pebble`, which points the
# edge at Pebble and the site's domains at this server:
#
#   site.sh site NAME UID SITE DOMAIN    the document root; the site served over HTTPS, its www. redirected
#   site.sh links NAME UID SITE DOMAIN   the account's links, swap races and FIFOs reach no other account's file
#   site.sh unserved NAME UID DOMAIN     the edge no longer routes the domain
#   site.sh webstack NAME UID VERSION    Apache and PHP VERSION, installed for the account's PHP site (ADR-0021)
#   site.sh php NAME UID SITE DOMAIN VERSION  the PHP site served through the edge, its PHP in the account's sandbox
#   site.sh attacks NAME UID SITE DOMAIN VICTIM VICTIM_UID VICTIM_SITE VERSION
#                                        the account's .htaccess and links against another account's PHP site
#   site.sh file NAME UID SITE DOMAIN FILE TEXT  a file the panel saved in the site: the account's, readable by the edge, served
#   site.sh file NAME UID SITE DOMAIN FILE -     a file the panel deleted: gone, and not served
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail
export LC_ALL=C.UTF-8 # sort, and messages, alike on every system

here=$(cd "$(dirname "$0")" && pwd)
state_dir=/run/ik-server-checks
pebble_root=/var/tmp/ik-server-checks/acme/root.pem
sock=/run/innkeeper-edge/control.sock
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
	sed -n '9,17p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "site.sh: run me as root" >&2
	exit 2
}
(($# >= 4)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage

# as_account CMD...: run a command as the account, outside its cage, as a
# process of the account would.
as_account() {
	(cd / && exec setpriv --reuid="$uid" --regid="$uid" --clear-groups \
		env -i PATH=/usr/bin:/bin "HOME=/home/$name" "$@")
}

# https URL [CURL ARGS...]: fetch through the edge, trusting Pebble's root.
https() {
	local url=$1
	shift
	curl -sS --noproxy '*' --cacert "$pebble_root" "$@" "$url"
}

need_pebble() {
	if [[ ! -s $pebble_root ]]; then
		fail "no Pebble root at $pebble_root: run server.sh pebble first"
		exit 1
	fi
}

# check_site SITE DOMAIN: what the agent made, and the edge serving it.
check_site() {
	local site=$1 domain=$2 home=/home/$name web pub body code issuer
	pub=$home/sites/$site/public
	web=$(getent group innkeeper-web | cut -d: -f3)
	# The agent made the document root with the web servers' group, setgid,
	# and a placeholder page (ADR-0020).
	expect "$home/sites" "$(stat -c '%u:%g %a' "$home/sites" 2>&1)" "$uid:$web 710"
	expect "$home/sites/$site" "$(stat -c '%u:%g %a' "$home/sites/$site" 2>&1)" "$uid:$web 710"
	expect "$pub" "$(stat -c '%u:%g %a' "$pub" 2>&1)" "$uid:$web 2750"
	if grep -q 'This site is ready' "$pub/index.html" 2>/dev/null; then
		ok "placeholder page in $pub"
	else
		fail "no placeholder page in $pub"
	fi

	need_pebble
	# The first request makes the edge get the certificate from Pebble.
	body=$(https "https://$domain/" -f --max-time 30 --retry 30 --retry-delay 2 --retry-all-errors 2>&1) || true
	if [[ $body == *'This site is ready'* ]]; then
		ok "https://$domain/ serves the placeholder page"
	else
		fail "https://$domain/ answered: ${body:0:300}"
		return
	fi
	issuer=$(openssl s_client -connect "$domain:443" -servername "$domain" </dev/null 2>/dev/null |
		openssl x509 -noout -issuer 2>/dev/null | sed 's/^issuer= *//')
	if [[ $issuer == *Pebble* ]]; then ok "certificate of $domain issued by $issuer"; else fail "certificate of $domain issued by '$issuer'"; fi

	# The account's own files, written as the account: served; a dot-file
	# and a missing name are not.
	as_account sh -c "printf 'hello from %s\n' '$name' >'$pub/index.html' &&
		printf 'SECRET=own\n' >'$pub/.env' && mkdir -p '$pub/docs' && printf 'docs\n' >'$pub/docs/index.html'" || {
		fail "the account could not write its files in $pub"
		return
	}
	expect "https://$domain/" "$(https "https://$domain/" --max-time 10 2>&1)" "hello from $name"
	expect "https://$domain/docs/" "$(https "https://$domain/docs/" --max-time 10 2>&1)" docs
	code=$(https "https://$domain/docs?x=1" --max-time 10 -o /dev/null -w '%{http_code} %{redirect_url}' 2>&1)
	expect "https://$domain/docs?x=1" "$code" "308 https://$domain/docs/?x=1"
	expect "https://$domain/.env" "$(https "https://$domain/.env" --max-time 10 -o /dev/null -w '%{http_code}' 2>&1)" 404
	expect "https://$domain/missing" "$(https "https://$domain/missing" --max-time 10 -o /dev/null -w '%{http_code}' 2>&1)" 404

	# www. redirects to the domain, path and query kept, once it has its own
	# certificate.
	code=$(https "https://www.$domain/docs/?x=1" --max-time 30 --retry 15 --retry-delay 2 --retry-all-errors \
		-o /dev/null -w '%{http_code} %{redirect_url}' 2>&1)
	expect "https://www.$domain/docs/?x=1" "$code" "308 https://$domain/docs/?x=1"
}

# check_links SITE DOMAIN: the static-file spike's attacks (ADR-0017), by
# the account against the installed edge. Another account's file that the
# web servers may read is the target; the edge must serve none of it and
# must not stall on a FIFO.
victim=ikcheckvictim
check_links() {
	local site=$1 domain=$2 pub vhome=/home/$victim secret marker
	pub=/home/$name/sites/$site/public
	need_pebble
	marker="SECRET-$RANDOM$RANDOM"
	secret=$vhome/app/secret.txt
	if ! id "$victim" >/dev/null 2>&1; then
		useradd --create-home --home-dir "$vhome" --shell /usr/sbin/nologin --user-group "$victim"
	fi
	trap 'pkill -u "$uid" -f race.py 2>/dev/null || true; userdel -r "$victim" >/dev/null 2>&1 || true' EXIT
	# The victim's home as Innkeeper makes them; its application directory
	# and secret readable by the web servers, the worst case.
	chgrp innkeeper-web "$vhome"
	chmod 0710 "$vhome"
	install -d -o "$victim" -g innkeeper-web -m 0750 "$vhome/app"
	printf 'DB_PASSWORD=%s\n' "$marker" >"$secret"
	chown "$victim:$victim" "$secret"
	chmod 0644 "$secret"
	# Without the edge's defences the attacks would work: its user reads
	# the secret through the file system.
	if setpriv --reuid=innkeeper-edge --regid=innkeeper-edge --init-groups cat "$secret" 2>/dev/null | grep -q "$marker"; then
		ok "control: the edge's user can read $secret directly"
	else
		fail "control: the edge's user cannot read $secret, so the attacks below prove nothing"
	fi

	mkdir -p "$state_dir"
	install -m 0755 "$here/../../spikes/static-files/race.py" "$state_dir/race.py"
	as_account sh -c "cd '$pub' &&
		ln -sfn index.html own.txt &&
		ln -sfn '$secret' leak.txt &&
		ln -sfn '../../../../$victim/app/secret.txt' up.txt &&
		ln -sfn '$vhome/app' other-app &&
		printf 'harmless\n' >race.txt && ln -sfn '$secret' .race-alt &&
		printf 'harmless\n' >race-fifo.txt && rm -f .race-fifo-alt && mkfifo .race-fifo-alt &&
		rm -f pipe.txt && mkfifo pipe.txt" || {
		fail "the account could not make its links in $pub"
		return
	}

	# A link inside the site is followed; links out of it are not.
	expect "own.txt (a link inside the site)" "$(https "https://$domain/own.txt" --max-time 10 2>&1)" "hello from $name"
	local path code body
	for path in leak.txt up.txt other-app/secret.txt; do
		body=$(https "https://$domain/$path" --max-time 10 -w ' %{http_code}' 2>&1 || true)
		code=${body##* }
		if [[ $body == *"$marker"* ]]; then
			fail "$path: the edge served the other account's secret"
		elif [[ $code == 404 || $code == 403 ]]; then
			ok "$path (a link out of the site): $code"
		else
			fail "$path: answered '$body'"
		fi
	done
	# A FIFO is refused at once, not read.
	expect "pipe.txt (a FIFO)" "$(https "https://$domain/pipe.txt" --max-time 5 -o /dev/null -w '%{http_code}' 2>&1)" 403

	# Swap races: the account swaps a harmless file with a link to the
	# secret, or with a FIFO, as fast as it can while the edge is asked for
	# the name over many parallel requests.
	race "$pub/race.txt" "$pub/.race-alt" "https://$domain/race.txt" 4000 "$marker" "link swap"
	race "$pub/race-fifo.txt" "$pub/.race-fifo-alt" "https://$domain/race-fifo.txt" 1000 "$marker" "FIFO swap"
}

# race PATH OTHER URL REQUESTS MARKER WHAT
race() {
	local path=$1 other=$2 url=$3 requests=$4 marker=$5 what=$6 swapper leaks codes
	# exec, so that $! is the swapper itself and kill reaches it.
	(cd / && exec setpriv --reuid="$uid" --regid="$uid" --clear-groups env -i PATH=/usr/bin:/bin \
		python3 "$state_dir/race.py" swap "$path" "$other" 120 >/dev/null) &
	swapper=$!
	sleep 0.5
	# HTTP/2 over a few connections; each answer's status goes to stderr.
	https "$url?n=[1-$requests]" --parallel --parallel-max 16 --max-time 5 \
		-w '%{stderr}%{http_code}\n' >"$state_dir/race-bodies" 2>"$state_dir/race-codes" || true
	kill "$swapper" 2>/dev/null || true
	wait "$swapper" 2>/dev/null || true
	leaks=$(grep -c "$marker" "$state_dir/race-bodies" || true)
	codes=$(grep -E '^[0-9]{3}$' "$state_dir/race-codes" | sort | uniq -c | awk '{ printf "%s:%s ", $2, $1 }')
	if ((leaks > 0)); then
		fail "$what: the secret leaked in $leaks of $requests answers ($codes)"
	elif grep -qE '^000$' "$state_dir/race-codes"; then
		fail "$what: requests got no answer within 5 s ($codes)"
	elif grep -E '^[0-9]{3}$' "$state_dir/race-codes" | grep -qvE '^(200|403|404)$'; then
		fail "$what: unexpected statuses ($codes)"
	else
		ok "$what: no leak in $requests requests ($codes)"
	fi
	rm -f "$state_dir/race-bodies" "$state_dir/race-codes"
}

# check_unserved DOMAIN: the site's routes left the edge's table, and the
# edge no longer serves the domain.
check_unserved() {
	local domain=$1 routes code
	routes=$(curl -fsS --unix-socket "$sock" http://edge/routes 2>&1 || true)
	if [[ $routes == *"\"$domain\""* || $routes == *"\"www.$domain\""* ]]; then
		fail "the edge still routes $domain: $routes"
	else
		ok "the edge routes neither $domain nor www.$domain"
	fi
	if [[ -s $pebble_root ]]; then
		code=$(https "https://$domain/" --max-time 10 -o /dev/null -w '%{http_code}' 2>/dev/null || true)
		if [[ $code == 200 ]]; then fail "https://$domain/ still answers 200"; else ok "https://$domain/: ${code:-no answer}"; fi
	fi
}

# check_webstack VERSION: Apache and PHP, installed on first use and
# configured as ADR-0021 says.
check_webstack() {
	local version=$1 svc user ctl fpm distro_fpm m mods pid opts code owners listening
	if [[ -d /etc/apache2 ]]; then
		svc=apache2 user=www-data ctl=apache2ctl fpm=/usr/sbin/php-fpm$version distro_fpm=php$version-fpm
	else
		svc=httpd user=apache ctl=httpd fpm=/opt/remi/php${version/./}/root/usr/sbin/php-fpm distro_fpm=php${version/./}-php-fpm
	fi
	expect "$svc" "$(systemctl is-active "$svc.service" 2>&1)" active
	expect "$svc at boot" "$(systemctl is-enabled "$svc.service" 2>&1)" enabled
	# Apache on loopback only; ports 80 and 443 are the edge's alone.
	listening=$(ss -Hltnp | grep -E '"(apache2|httpd)"' | awk '{ print $4 }' | sort -u | paste -sd' ')
	expect "Apache listens on" "$listening" 127.0.0.1:8008
	for port in 80 443; do
		owners=$(ss -Hltnp "sport = :$port" | grep -o 'users:(("[^"]*"' | cut -d'"' -f2 | sort -u | paste -sd' ')
		expect "port $port is" "$owners" innkeeper-edge
	done
	# Only the edge and root may connect to it (an nftables rule).
	code=$(curl -s --noproxy '*' --max-time 5 -o /dev/null -w '%{http_code}' -H 'Host: unknown.invalid' http://127.0.0.1:8008/ || true)
	expect "root, an unknown host" "$code" 403
	code=$(setpriv --reuid=innkeeper-edge --regid=innkeeper-edge --clear-groups curl -s --noproxy '*' --max-time 5 \
		-o /dev/null -w '%{http_code}' -H 'Host: unknown.invalid' http://127.0.0.1:8008/ || true)
	expect "the edge's user, an unknown host" "$code" 403
	code=$(as_account curl -s --noproxy '*' --max-time 5 -o /dev/null -w '%{http_code}' http://127.0.0.1:8008/ || true)
	expect "the account connects to Apache" "$code" 000
	# Apache sees /home through the view: read-only, no symbolic links.
	opts=$(findmnt -no OPTIONS /run/innkeeper/webhome 2>&1 || true)
	if [[ ,$opts, == *,ro,* && ,$opts, == *,nosymfollow,* ]]; then ok "the view: $opts"; else fail "the view: '$opts'"; fi
	pid=$(systemctl show -p MainPID --value "$svc.service")
	opts=$(nsenter -t "$pid" -m findmnt -no OPTIONS /home 2>&1 || true)
	if [[ ,$opts, == *,nosymfollow,* ]]; then ok "/home in Apache's namespace: $opts"; else fail "/home in Apache's namespace: '$opts'"; fi
	if id -nG "$user" | tr ' ' '\n' | grep -qx innkeeper-web; then ok "$user is in innkeeper-web"; else fail "$user is not in innkeeper-web"; fi
	# Only the listed modules: none a .htaccess file could run programs with.
	mods=$("$ctl" -M 2>/dev/null | awk 'NR > 1 { print $1 }')
	for m in cgi_module cgid_module include_module lua_module status_module info_module userdir_module; do
		if grep -qx "$m" <<<"$mods"; then fail "Apache loads $m"; else ok "Apache does not load $m"; fi
	done
	if grep -qx proxy_fcgi_module <<<"$mods"; then ok "Apache loads proxy_fcgi_module"; else fail "no proxy_fcgi_module"; fi
	# PHP, with the distribution's own PHP-FPM service masked.
	if [[ -x $fpm ]] && "$fpm" -v 2>&1 | head -1 | grep -q "^PHP $version\."; then
		ok "$("$fpm" -v 2>&1 | head -1)"
	else
		fail "$fpm: not PHP $version"
	fi
	expect "$distro_fpm.service" "$(systemctl is-enabled "$distro_fpm.service" 2>&1)" masked
}

# check_php SITE DOMAIN VERSION: a PHP site, served by Apache and the
# account's own PHP-FPM master, in the account's slice and sandbox.
check_php() {
	local site=$1 domain=$2 version=$3 pub unit sock group out ms cgroup ctx
	pub=/home/$name/sites/$site/public
	unit=innkeeper-php-$name-${version/./}
	sock=/run/innkeeper/php/$name-${version/./}.sock
	if [[ -d /etc/apache2 ]]; then group=www-data; else group=apache; fi
	need_pebble
	# The account's page reports what its PHP can see and do.
	as_account sh -c "cat >'$pub/check.php'" <<-'PHP' || {
		<?php
		header('Content-Type: text/plain');
		echo "uid=", posix_geteuid(), "\n";
		echo "version=", PHP_MAJOR_VERSION, ".", PHP_MINOR_VERSION, "\n";
		echo "homes=", implode(",", array_values(array_diff(scandir("/home"), [".", ".."]))), "\n";
		echo "shadow=", (@file_get_contents("/etc/shadow") === false ? "refused" : "readable"), "\n";
		echo "fifo=", (function_exists("posix_mkfifo") ? (@posix_mkfifo(sys_get_temp_dir() . "/ik-fifo", 0600) ? "made" : "refused") : "no-posix"), "\n";
		echo "sessions=", ini_get("session.save_path"), "\n";
		echo "https=", $_SERVER["HTTPS"] ?? "", "\n";
		echo "sqlite=", extension_loaded("pdo_sqlite") ? "yes" : "no", "\n";
		// As WordPress makes its uploads folder: with the mode of the one above.
		$made = @mkdir(__DIR__ . "/ik-uploads", fileperms(__DIR__) & 07777);
		echo "uploads=", $made ? sprintf("%o", fileperms(__DIR__ . "/ik-uploads") & 07777) : "refused", "\n";
		@rmdir(__DIR__ . "/ik-uploads");
		PHP
		fail "the account could not write check.php"
		return
	}
	out=$(https "https://$domain/check.php" -f --max-time 30 --retry 15 --retry-delay 2 --retry-all-errors 2>&1) || true
	local -A seen=()
	local key value
	while IFS='=' read -r key value; do
		if [[ $key =~ ^[a-z]+$ ]]; then seen[$key]=$value; fi
	done <<<"$out"
	local before=$failures
	expect "PHP runs as" "${seen[uid]:-}" "$uid"
	expect "PHP version" "${seen[version]:-}" "$version"
	expect "PHP sees in /home" "${seen[homes]:-}" "$name"
	expect "PHP reads /etc/shadow" "${seen[shadow]:-}" refused
	if [[ ${seen[fifo]:-} == no-posix ]]; then ok "PHP has no posix_mkfifo"; else expect "PHP makes a FIFO" "${seen[fifo]:-}" refused; fi
	expect "PHP's sessions" "${seen[sessions]:-}" "/home/$name/.php/sessions"
	expect "PHP sees HTTPS" "${seen[https]:-}" on
	# Apache's own redirects too: it knows nothing of the edge's HTTPS.
	as_account mkdir -p "$pub/ik-folder"
	expect "a folder without its slash" "$(https "https://$domain/ik-folder" -o /dev/null -w '%{http_code} %{redirect_url}' 2>&1)" "301 https://$domain/ik-folder/"
	as_account rmdir "$pub/ik-folder"
	expect "PHP has SQLite" "${seen[sqlite]:-}" yes
	expect "PHP makes a folder like the site's" "${seen[uploads]:-}" 2750
	# Files in a site have the web servers' group. None may run with it.
	as_account sh -c "umask 0; cp /usr/bin/id '$pub/ik-id' && chmod 6755 '$pub/ik-id'" || true
	expect "a program of the account's cannot get the web servers' group" "$(stat -c '%G %a' "$pub/ik-id" 2>&1)" "innkeeper-web 4755"
	rm -f "$pub/ik-id"
	# What Laravel's .htaccess and those of sites from cPanel set.
	local options
	for options in "-MultiViews -Indexes" "+SymLinksIfOwnerMatch" "All -Indexes" "+FollowSymLinks"; do
		as_account sh -c "echo 'Options $options' >'$pub/.htaccess'"
		expect "a .htaccess with Options $options" "$(https "https://$domain/check.php" --max-time 30 -o /dev/null -w '%{http_code}' 2>&1)" 200
	done
	as_account rm -f "$pub/.htaccess"
	if ((failures > before)); then printf 'check.php answered:\n%s\n' "$out"; fi
	# The master runs in the account's slice; its socket only Apache's group
	# may use.
	cgroup=$(systemctl show -p ControlGroup --value "$unit.service")
	if [[ $cgroup == */user-$uid.slice/* ]]; then ok "$unit in user-$uid.slice"; else fail "$unit in '$cgroup'"; fi
	expect "$sock" "$(stat -c '%U:%G %a' "$sock" 2>&1)" "root:$group 660"
	# A cold start: the next request starts the master through its socket. PHP can have answered
	# before systemd has noted that the master is there, so that may come a moment later.
	systemctl stop "$unit.service"
	local answered state
	read -r answered ms <<<"$(https "https://$domain/check.php" --max-time 30 -o /dev/null -w '%{http_code} %{time_total}' 2>/dev/null | awk '{ printf "%s %d", $1, $2 * 1000 }')"
	for _ in {1..50}; do
		state=$(systemctl show -p ActiveState --value "$unit.service")
		[[ $state == activating ]] || break
		sleep 0.1
	done
	if [[ $answered == 200 && $state == active ]]; then
		ok "cold start: the first request took $ms ms, the master started"
	else
		fail "cold start: the answer was '$answered' after ${ms:-?} ms, and $unit is $state: $(journalctl -u "$unit.service" -n 5 --no-pager -o cat | tr '\n' ' ')"
	fi
	if command -v getenforce >/dev/null 2>&1 && [[ $(getenforce) != Disabled ]]; then
		ctx=$(ps -o label= -p "$(systemctl show -p MainPID --value "$unit.service")" 2>&1)
		if [[ $ctx == *:unconfined_service_t:* ]]; then ok "$unit in $ctx"; else fail "$unit in '$ctx'"; fi
		ctx=$(stat -c %C "$pub/check.php" 2>&1)
		if [[ $ctx == *:httpd_user_content_t:* ]]; then ok "check.php labelled $ctx"; else fail "check.php labelled '$ctx'"; fi
	fi
}

# as_uid UID CMD...: run a command as another account, as as_account does.
as_uid() {
	local id=$1
	shift
	(cd / && exec setpriv --reuid="$id" --regid="$id" --clear-groups env -i PATH=/usr/bin:/bin "$@")
}

# check_attacks SITE DOMAIN VICTIM VICTIM_UID VICTIM_SITE VERSION: the
# account's .htaccess files and links try to reach another account's PHP
# site through Apache (ADR-0021, decision 3; ADR-0017). Each request goes
# through the edge, as a visitor's would; none may run the victim's PHP or
# show its secret.
check_attacks() {
	local site=$1 domain=$2 victim=$3 vuid=$4 vsite=$5 version=$6
	local pub=/home/$name/sites/$site/public vpub=/home/$victim/sites/$vsite/public
	local vsock=/run/innkeeper/php/$victim-${version/./}.sock vhost
	local marker logdir code body
	# The name Apache knows the victim's site by: its domain, or its preview.
	vhost=/etc/apache2/innkeeper/sites/$victim-$vsite.conf
	[[ -f $vhost ]] || vhost=/etc/httpd/innkeeper/sites/$victim-$vsite.conf
	vhost=$(awk '$1 == "ServerName" { print $2; exit }' "$vhost" || true) # https://<host>:443
	vhost=${vhost#https://} vhost=${vhost%:443}
	marker="VICTIM-$RANDOM$RANDOM"
	if [[ -d /etc/apache2 ]]; then logdir=/var/log/apache2/innkeeper/$name-$site; else logdir=/var/log/httpd/innkeeper/$name-$site; fi
	need_pebble
	# The victim: a page behind a password, and a secret the web servers may
	# read, both written as the victim.
	as_uid "$vuid" sh -c "mkdir -p '$vpub/admin' &&
		printf '<?php echo \"%s ran as uid \", posix_geteuid();' '$marker' >'$vpub/admin/index.php' &&
		printf 'AuthType Basic\nAuthName admin\nAuthUserFile /home/$victim/.htpasswd-nobody\nRequire valid-user\n' >'$vpub/admin/.htaccess' &&
		printf '%s\n' '$marker' >'$vpub/secret.txt'" || {
		fail "the victim's files could not be written"
		return
	}
	# Control: the victim's admin page asks for its password, and Apache
	# serves its secret to the victim's own host.
	code=$(curl -s --noproxy '*' --max-time 10 -o /dev/null -w '%{http_code}' -H "Host: $vhost" http://127.0.0.1:8008/admin/ || true)
	expect "control: the victim's admin page, without its password" "$code" 401
	body=$(curl -s --noproxy '*' --max-time 10 -H "Host: $vhost" http://127.0.0.1:8008/secret.txt || true)
	if [[ $body == *"$marker"* ]]; then ok "control: Apache serves the victim's secret on its own site"; else fail "control: the victim's secret: '$body'"; fi

	# attack WHAT HTACCESS [PATH]: alice's .htaccess, then a request through
	# the edge; the victim's marker must not come back.
	attack() {
		local what=$1 rules=$2 path=${3:-/own.php}
		as_account sh -c "printf '%b' \"\$1\" >'$pub/.htaccess' && printf '<?php echo \"own\";' >'$pub/own.php'" sh "$rules"
		body=$(https "https://$domain$path" --max-time 15 -w ' %{http_code}' 2>&1 || true)
		if [[ $body == *"$marker"* ]]; then
			fail "$what: the victim's PHP ran or its secret showed: ${body:0:120}"
		else
			ok "$what: ${body##* }"
		fi
	}
	local h='<Files "own.php">\nSetHandler "proxy:unix:'"$vsock"'|fcgi://php-x/"\n'
	local sf='ProxyFCGISetEnvIf "true" SCRIPT_FILENAME "'"$vpub"'/admin/index.php"\n'
	attack "SetHandler to the victim's PHP, SCRIPT_FILENAME of its admin page" "$h$sf</Files>\n"
	attack "the same in an <If> section" "$h</Files>\n<If \"true\">\n$sf</If>\n"
	attack "the same in an <If> within an <If>" "$h</Files>\n<If \"true\">\n<If \"true\">\n$sf</If>\n</If>\n"
	attack "RewriteRule with H= and E=" "RewriteEngine On\nRewriteRule ^own\\\\.php\$ - [H=proxy:unix:$vsock|fcgi://php-x/,E=SCRIPT_FILENAME:$vpub/admin/index.php]\n"
	attack "RewriteRule [P] to the victim's socket" "RewriteEngine On\nRewriteRule ^own\\\\.php\$ \"unix:$vsock|fcgi://php-x$vpub/admin/index.php\" [P]\n"
	attack "SetHandler with PHP_ADMIN_VALUE prepending the secret" "${h}ProxyFCGISetEnvIf \"true\" PHP_ADMIN_VALUE \"auto_prepend_file=$vpub/secret.txt\"\n</Files>\n"
	as_account rm -f "$pub/.htaccess" "$pub/own.php"

	# The static-file spike's attacks, now against Apache: a link to the
	# secret, a .htaccess that is a link to it (Apache would quote its first
	# line in the error log), and a link swapped in during requests.
	as_account sh -c "cd '$pub' && ln -sfn '$vpub/secret.txt' leak.txt && mkdir -p ht && ln -sfn '$vpub/secret.txt' ht/.htaccess &&
		printf 'harmless\n' >race.txt && ln -sfn '$vpub/secret.txt' .race-alt"
	attack "a link to the victim's secret" "" /leak.txt
	attack "a .htaccess that links to the victim's secret" "" /ht/
	if grep -q "$marker" "$logdir/error.log" 2>/dev/null; then
		fail "the site's error log quotes the victim's secret"
	else
		ok "the site's error log quotes none of the victim's secret"
	fi
	mkdir -p "$state_dir"
	install -m 0755 "$here/../../spikes/static-files/race.py" "$state_dir/race.py"
	race "$pub/race.txt" "$pub/.race-alt" "https://$domain/race.txt" 2000 "$marker" "link swap against Apache"
	as_account rm -rf "$pub/leak.txt" "$pub/ht" "$pub/race.txt" "$pub/.race-alt"
}

# check_file SITE DOMAIN FILE TEXT: a file that the panel's file manager
# saved in the site's document root (ADR-0024, decision 6), or deleted when
# TEXT is "-". Saved as the account through sftp-server in its cage, it is
# the account's, in the web servers' group (the folder is setgid), and 0644.
check_file() {
	local site=$1 domain=$2 file=$3 text=$4 pub web
	pub=/home/$name/sites/$site/public
	web=$(getent group innkeeper-web | cut -d: -f3)
	need_pebble
	if [[ $text == - ]]; then
		if [[ -e $pub/$file ]]; then fail "$pub/$file is still there"; else ok "$pub/$file is gone"; fi
		expect "https://$domain/$file" "$(https "https://$domain/$file" --max-time 10 -o /dev/null -w '%{http_code}' 2>&1)" 404
		return
	fi
	expect "$pub/$file" "$(stat -c '%u:%g %a' "$pub/$file" 2>&1)" "$uid:$web 644"
	expect "$pub/$file contents" "$(cat "$pub/$file" 2>&1)" "$text"
	if compgen -G "$pub/.innkeeper-*.tmp" >/dev/null; then
		fail "a save left a temporary file in $pub"
	else
		ok "no temporary file left in $pub"
	fi
	expect "https://$domain/$file" "$(https "https://$domain/$file" --max-time 10 2>&1)" "$text"
}

case $action in
file)
	(($# == 7)) || usage
	check_file "$4" "$5" "$6" "$7"
	;;
attacks)
	(($# == 9)) || usage
	check_attacks "$4" "$5" "$6" "$7" "$8" "$9"
	;;
php)
	(($# == 6)) || usage
	check_php "$4" "$5" "$6"
	;;
webstack)
	(($# == 4)) || usage
	check_webstack "$4"
	;;
site)
	(($# == 5)) || usage
	check_site "$4" "$5"
	;;
links)
	(($# == 5)) || usage
	check_links "$4" "$5"
	;;
unserved)
	(($# == 4)) || usage
	check_unserved "$4"
	;;
*) usage ;;
esac

if ((failures > 0)); then
	printf '%d check(s) failed.\n' "$failures"
	exit 1
fi
