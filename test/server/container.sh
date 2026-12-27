#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks an account's container app on the server (ADR-0026), for the
# browser test of the server checks (docs/testing.md); account.sh runs it.
# The app has a service "web" (nginx) with the app's folder "html", and a
# service "db" (PostgreSQL) with the volume "data". Run it as root:
#
#   container.sh container-files NAME UID APP PAGE
#       write the page, as the account, to ~/containers/APP/html
#   container.sh container NAME UID APP PORT DOMAIN PATH_URL SECRET WORD
#       its units and users, what a container sees and may do, its secret and
#       WORD of its command kept from others, served over HTTPS on DOMAIN and
#       at PATH_URL, its data after a restart, and starts that are cut short
#   container.sh container-attacks NAME UID APP PORT DOMAIN SECRET WORD SITE SITE_DOMAIN OTHER OTHER_UID
#       the project's own code against Podman's storage, from its cage and
#       from its PHP site SITE; links in the app's folder; and OTHER against
#       the app's port, its secret, its storage and its services
#   container.sh container-gone NAME UID
#       nothing of the account's containers is left
#   container.sh catalogue NAME UID APP DOMAIN KEY
#       Umami, installed from the catalogue as APP: closed to visitors on
#       DOMAIN, but for a browser with KEY, with a password and keys of its own
#   container.sh catalogue-open NAME UID APP DOMAIN
#       APP is open to everyone
#   container.sh catalogue-gone NAME UID APP DOMAIN
#       nothing of APP is left, and DOMAIN is not served
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail
export LC_ALL=C.UTF-8 # sort, and messages, alike on every system

here=$(cd "$(dirname "$0")" && pwd)
pebble_root=/var/tmp/ik-server-checks/acme/root.pem
state=/run/ik-server-checks
failures=0
# shellcheck source=test/server/squat.sh
. "$here/squat.sh"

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
	sed -n '9,28p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "container.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
action=$1 name=$2 uid=$3 app=${4:-}
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ && $app =~ ^([a-z][a-z0-9-]*)?$ ]] || usage
store=/home/.innkeeper/containers/$name
storage=$store/.local/share/containers/storage
run=/run/innkeeper/containers/$name
config=/etc/innkeeper/container-apps
folder=/home/$name/containers/$app/html
web=innkeeper-ctr-$name-$app.web.service
db=innkeeper-ctr-$name-$app.db.service
loopback_port=18099 # nothing else listens there

# in_slice UID CMD...: run a command as an account where its programs run, as only there
# another program of its own answers it (ADR-0052, decision 18).
in_slice() {
	local id=$1
	shift
	systemd-run --quiet --collect --pipe --wait --slice="user-$id.slice" --uid="$id" --gid="$id" "$@"
}

# as_uid UID CMD...: run a command as an account, outside its cage, as a
# program that got out of it would.
as_uid() {
	local id=$1
	shift
	(cd / && exec setpriv --reuid="$id" --regid="$id" --clear-groups env -i PATH=/usr/bin:/bin "$@")
}

# get URL [CURL ARGS...]: fetch, trusting Pebble's root; the answer's status
# is on a line of its own after the body.
get() {
	local url=$1
	shift
	curl -sS --noproxy '*' --cacert "$pebble_root" --max-time 10 -w '\n%{http_code}\n' "$@" "$url" 2>&1 || true
}

# wait_page URL PAGE: until URL answers PAGE, for a minute at most; prints
# what it answered last.
wait_page() {
	local got=''
	for _ in $(seq 60); do
		got=$(get "$1" | head -n 1)
		[[ $got != "$2" ]] || break
		sleep 1
	done
	printf '%s\n' "$got"
}

# pids UNIT: the processes of a unit, its container's included.
pids() {
	find "/sys/fs/cgroup$(systemctl show -P ControlGroup "$1")" -name cgroup.procs -exec cat {} + 2>/dev/null | sort -un
}

# holds_secret PID SECRET: whether the secret is in its environment.
holds_secret() {
	tr '\0' '\n' 2>/dev/null <"/proc/$1/environ" | grep -qF -- "$2"
}

# in_container SERVICE CMD...: run a command in a service's container, as the
# agent runs its health check.
in_container() {
	local procs
	procs=/sys/fs/cgroup$(systemctl show -P ControlGroup "innkeeper-ctr-$name-$app.$1.service")/runtime/cgroup.procs
	local container=$app.$1
	shift
	(
		echo "$BASHPID" >"$procs"
		cd /
		exec setpriv --reuid="$uid" --regid="$uid" --clear-groups env -i PATH=/usr/bin:/bin "HOME=$store" "XDG_RUNTIME_DIR=$run" \
			CONTAINERS_CONF=/etc/innkeeper/containers/containers.conf CONTAINERS_STORAGE_CONF=/etc/innkeeper/containers/storage.conf \
			podman exec "$container" "$@"
	) 2>&1 </dev/null
}

# wait_active UNIT: until it runs, for a minute at most.
wait_active() {
	for _ in $(seq 60); do
		[[ $(systemctl show -P ActiveState "$1") != active ]] || return 0
		sleep 1
	done
	fail "$1 is $(systemctl show -P ActiveState "$1") after a minute"
}

# check_units: the units, and who runs in them.
check_units() {
	local u p id base count subid others=0 mine=0 strange=0
	for u in "innkeeper-ctr-$name.service" "$web" "$db"; do
		expect "$u" "$(systemctl is-active "$u" 2>&1 || true)" active
		expect "$u at the server's start" "$(systemctl is-enabled "$u" 2>&1 || true)" enabled
		expect "its cgroup" "$(systemctl show -P ControlGroup "$u")" "/user.slice/user-$uid.slice/$u"
	done
	subid=$(cat "/etc/innkeeper/containers/accounts/$name/subid")
	IFS=: read -r _ base count <<<"$subid"
	mkdir -p "$state"
	echo "$base $count" >"$state/$name.ids"
	if ((base >= 1000000000 && count == 65536)); then ok "its range of IDs: $base, $count"; else fail "its range of IDs: '$subid'"; fi
	for u in "$web" "$db"; do
		for p in $(pids "$u"); do
			id=$(stat -c %u "/proc/$p" 2>/dev/null) || continue
			if ((id == uid)); then
				mine=$((mine + 1))
			elif ((id >= base && id < base + count)); then
				others=$((others + 1))
			else
				strange=$((strange + 1))
			fi
		done
	done
	if ((mine > 0 && others > 0 && strange == 0)); then
		ok "$mine processes run as $name, $others as IDs of its range, none as anyone else"
	else
		fail "$mine processes run as $name, $others as IDs of its range, $strange as someone else"
	fi
	if command -v getenforce >/dev/null 2>&1 && [[ $(getenforce) != Disabled ]]; then
		p=$(pgrep -u "$uid" -f '^nginx: master' | head -n 1) || true
		id=$(ps -o label= -p "${p:-0}" 2>&1) || true
		if [[ $id == *:container_t:* ]]; then ok "the container runs in $id"; else fail "the container runs in '$id'"; fi
	fi
}

# check_inside SECRET: what a container sees and may do.
check_inside() {
	local out key value addrs
	local -A seen=()
	# Names that Podman's networks have for the server, its own addresses, and
	# the way out. Something of the check's own listens on the loopback: other
	# computers may well lead back to the panel's port, as a tunnel does.
	addrs="127.0.0.1 10.0.2.2 169.254.1.2 $(ip -4 -o addr show scope global | awk '{ split($4, a, "/"); print a[1] }' | paste -sd' ') $(ip -4 route show default | awk '{ print $3 }' | paste -sd' ')"
	mkdir -p /run/ik-loopback
	systemd-run --quiet --collect --unit=ik-loopback /usr/bin/python3 -I -m http.server --bind 127.0.0.1 --directory /run/ik-loopback "$loopback_port"
	for _ in {1..50}; do
		if curl -s --noproxy '*' --max-time 5 -o /dev/null "http://127.0.0.1:$loopback_port/"; then break; fi
		sleep 0.1
	done
	expect "control: the server's loopback answers itself" \
		"$(curl -s --noproxy '*' --max-time 5 -o /dev/null -w '%{http_code}' "http://127.0.0.1:$loopback_port/" || true)" 200
	# shellcheck disable=SC2016 # expanded in the container, not here
	out=$(in_container web sh -c '
		try() { k=$1; shift; if "$@" >/dev/null 2>&1; then echo "$k=done"; else echo "$k=refused"; fi; }
		echo "uid=$(id -u)"
		echo "nnp=$(sed -n "s/^NoNewPrivs:[^0-9]*//p" /proc/self/status)"
		echo "seccomp=$(sed -n "s/^Seccomp:[^0-9]*//p" /proc/self/status)"
		try fifo mkfifo /tmp/ik-fifo
		try mount mount -t tmpfs none /mnt
		try namespace unshare -U true
		try kernel sh -c "echo 1 >/proc/sys/kernel/panic"
		echo "homes=$(ls -A /home | paste -sd, -)"
		echo "server=$(ls -d /run/innkeeper /etc/innkeeper /home/.innkeeper 2>/dev/null | paste -sd, -)"
		echo "others=$(cat /proc/[0-9]*/comm 2>/dev/null | grep -cE "^(systemd|postgres|innkeeper|conmon)")"
		echo "secret=$(printf %s "${TOKEN#t-}" | sha256sum | cut -d" " -f1)"
		echo "notify=$(env | grep -c NOTIFY_SOCKET)"
		echo "memory=$(cat /sys/fs/cgroup/memory.max 2>/dev/null)"
		for a in '"$addrs"'; do
			if wget -q -T 3 -O /dev/null "http://$a:'"$loopback_port"'/" 2>/dev/null; then echo "loopback=$a"; fi
		done
		true') || true
	systemctl stop ik-loopback.service
	while IFS='=' read -r key value; do
		if [[ $key =~ ^[a-z]+$ ]]; then seen[$key]=$value; fi
	done <<<"$out"
	local before=$failures
	expect "the container's user" "${seen[uid]:-}" 0
	expect "NoNewPrivs" "${seen[nnp]:-}" 1
	expect "Seccomp" "${seen[seccomp]:-}" 2
	expect "mkfifo" "${seen[fifo]:-}" refused
	expect "mount" "${seen[mount]:-}" refused
	expect "a user namespace" "${seen[namespace]:-}" refused
	expect "a setting of the kernel's" "${seen[kernel]:-}" refused
	expect "it sees in /home" "${seen[homes]-missing}" ""
	expect "it sees of Innkeeper's folders" "${seen[server]-missing}" ""
	expect "it sees of the server's processes" "${seen[others]:-}" 0
	expect "it can tell systemd of its state" "${seen[notify]:-}" 0
	expect "what it reaches of the server's loopback" "${seen[loopback]:-nothing}" nothing
	expect "it got its secret" "${seen[secret]:-}" "$(printf %s "$1" | sha256sum | cut -d' ' -f1)"
	if grep -qw memory /sys/fs/cgroup/cgroup.controllers; then
		expect "its memory limit" "${seen[memory]:-}" $((128 * 1024 * 1024))
	else
		printf 'skip  its memory limit: this system has no memory controller\n'
	fi
	if ((failures > before)); then printf 'the container printed:\n%s\n' "$out"; fi
}

# check_hidden SECRET WORD: what is kept from every other account.
check_hidden() {
	local text out p
	expect "$config" "$(stat -c '%U:%G %a' "$config" 2>&1)" "root:root 700"
	for text in "$1" "$2"; do
		if grep -rqF -- "$text" "$config/$name/$app"; then ok "control: it is in $config"; else fail "control: it is not in $config"; fi
		out=$(grep -lF -- "$text" /etc/systemd/system/innkeeper-* 2>/dev/null | paste -sd' ') || true
		expect "units that hold it" "${out:-none}" none
		out=$(systemctl show "$web" "$db" | grep -cF -- "$text") || true
		expect "what systemd tells of it" "$out" 0
	done
	out=$(for p in $(pgrep -u "$uid"); do
		tr '\0' ' ' 2>/dev/null <"/proc/$p/cmdline" | grep -F -- "$1" || true
	done)
	expect "the account's command lines that hold the secret" "${out:-none}" none
	expect "environments left where they were handed over" "$(find "/run/innkeeper/mounts/$name" -name 'env*' 2>/dev/null | wc -l)" 0
}

# check_container PORT DOMAIN PATH_URL SECRET WORD
check_container() {
	local port=$1 domain=$2 path_url=$3 secret=$4 word=$5 page
	page=$(cat "$folder/index.html")
	check_units
	expect "https://$domain/" "$(wait_page "https://$domain/" "$page")" "$page"
	expect "$path_url/" "$(wait_page "$path_url/" "$page at a path")" "$page at a path"
	if ss -Hltn "sport = :$port" | grep -q "127.0.0.1:$port"; then ok "it listens on 127.0.0.1:$port"; else fail "nothing listens on 127.0.0.1:$port"; fi
	check_inside "$secret"
	check_hidden "$secret" "$word"

	# Its data, and its page, after a restart of both.
	in_container db psql -q -U postgres -c "create table if not exists kept (word text); insert into kept values ('$name')" ||
		fail "cannot write in the database"
	systemctl restart --no-block "$db" "$web"
	sleep 2
	wait_active "$db"
	wait_active "$web" # it waits until the database is healthy
	expect "its data after a restart" "$(in_container db psql -At -U postgres -c 'select distinct word from kept' | tail -n 1)" "$name"
	expect "its page after a restart" "$(wait_page "https://$domain/" "$page")" "$page"

	# Starts cut short while Podman makes the network, which kept the
	# service's address taken for good.
	for _ in $(seq 10); do
		systemctl reset-failed "$web" 2>/dev/null || true
		systemctl restart --no-block "$web"
		sleep "0.$((RANDOM % 6))$((RANDOM % 10))"
		systemctl kill --signal=KILL "$web" 2>/dev/null || true
	done
	systemctl reset-failed "$web" 2>/dev/null || true
	systemctl restart --no-block "$web"
	sleep 2
	wait_active "$web"
	expect "its page after ten starts that were cut short" "$(wait_page "https://$domain/" "$page")" "$page"
	# Nothing else has its address: a request to it could go there.
	local pause addresses
	pause=$(cat "$run/libpod/tmp/pause.pid")
	addresses=$(for n in "$run"/netns/netns-*; do
		nsenter -t "$pause" -U -m -S 0 -G 0 nsenter --net="$n" ip -4 -o addr show scope global 2>/dev/null |
			awk '{ split($4, a, "/"); print a[1] }'
	done | sort)
	expect "addresses on the networks of $name" "$(wc -l <<<"$addresses")" 3 # of the holder, web and db
	expect "addresses that two of them have" "$(uniq -d <<<"$addresses")" ""
}

# check_own_code SITE SITE_DOMAIN SECRET: the project's own code, from its
# cage and from its PHP, sees neither the containers nor Podman's storage.
check_own_code() {
	local pub=/home/$name/sites/$1/public domain=$2 secret=$3 out p held=0
	expect "control: $name reads its storage outside its cage" "$(as_uid "$uid" ls "$storage" >/dev/null 2>&1 && echo yes || echo no)" yes
	for p in $(pids "$web"); do
		if holds_secret "$p" "$secret"; then held=$((held + 1)); fi
	done
	if ((held > 0)); then
		ok "control: $held processes of the container have the secret in their environment"
	else
		fail "control: no process of the container has the secret in its environment, so the checks below prove less"
	fi
	# shellcheck disable=SC2016 # expanded in the cage, not here
	out=$(cd / && setpriv --reuid="$uid" --regid="$uid" --clear-groups env -i PATH=/usr/bin:/bin "HOME=/home/$name" \
		/usr/libexec/innkeeper/ik-cage -- /bin/sh -c '
		ls -d /home/.innkeeper /run/innkeeper /etc/systemd/system /etc/innkeeper 2>/dev/null
		cat /proc/[0-9]*/comm | grep -E "^(conmon|nginx|catatonit|podman)"
		true' 2>&1) || true
	expect "what its cage sees of the containers" "${out:-nothing}" nothing

	as_uid "$uid" sh -c "cat >'$pub/ik-containers.php'" <<-'PHP'
		<?php
		$found = [];
		foreach (glob("/proc/[0-9]*") as $p) {
		    $comm = trim((string) @file_get_contents("$p/comm"));
		    if (preg_match('/^(conmon|nginx|postgres|catatonit|podman|rootlessport)/', $comm)) $found[] = "process $comm";
		    if (@scandir("$p/root/home/.innkeeper")) $found[] = "the storage through $comm";
		    if (strpos((string) @file_get_contents("$p/environ"), "TOKEN=") !== false) $found[] = "the environment of $comm";
		}
		foreach (["/home/.innkeeper", "/run/innkeeper/containers", "/run/innkeeper/mounts"] as $d)
		    if (@scandir($d)) $found[] = $d;
		echo "uid=", posix_geteuid(), " found=", implode(", ", array_unique($found)) ?: "nothing", "\n";
	PHP
	out=$(get "https://$domain/ik-containers.php" | head -n 1)
	expect "what its PHP finds of the containers" "$out" "uid=$uid found=nothing"
	rm -f "${pub:?}/ik-containers.php"
}

# check_links DOMAIN OTHER: links that the project puts in place of the
# folder that its container has.
check_links() {
	local domain=$1 other=$2 page target since result
	page=$(cat "$folder/index.html")
	# While it runs, the container keeps the folder that it was given.
	as_uid "$uid" mv "$folder" "$folder.away"
	as_uid "$uid" ln -s /etc "$folder"
	expect "swapped for a link while it runs" "$(in_container web cat /usr/share/nginx/html/index.html)" "$page"
	for target in /etc "/home/$other" "$storage" ../../sites; do
		as_uid "$uid" ln -sfn "$target" "$folder"
		since=$(date '+%F %T')
		result=started
		systemctl reset-failed "$web" 2>/dev/null || true
		systemctl restart "$web" 2>/dev/null || result=refused
		expect "a link to $target" "$result" refused
		if journalctl -u "$web" --since "$since" -o cat --no-pager | grep 'it is a link' >/dev/null; then
			ok "and its log says why"
		else
			fail "its log does not say why"
		fi
		expect "the site meanwhile" "$(get "https://$domain/" -o /dev/null | tail -n 1)" 502
	done
	as_uid "$uid" rm "${folder:?}" # the link
	as_uid "$uid" mv "$folder.away" "$folder"
	systemctl reset-failed "$web" 2>/dev/null || true
	systemctl restart "$web" || true
	wait_active "$web"
	expect "with its folder back" "$(wait_page "https://$domain/" "$page")" "$page"
}

# check_other PORT DOMAIN SECRET WORD OTHER OTHER_UID
check_other() {
	local port=$1 domain=$2 secret=$3 word=$4 other=$5 ouid=$6 addr addrs p out before readable=0
	addrs=(127.0.0.1)
	mapfile -t -O 1 addrs < <(ip -4 -o addr show scope global | awk '{ split($4, a, "/"); print a[1] }')
	expect "control: $name on its own port" "$(in_slice "$uid" curl -s --noproxy '*' --max-time 5 -o /dev/null -w '%{http_code}' "http://127.0.0.1:$port/" || true)" 200
	for addr in "${addrs[@]}"; do
		expect "$other connects to $addr:$port" "$(in_slice "$ouid" curl -s --noproxy '*' --max-time 5 -o /dev/null -w '%{http_code}' "http://$addr:$port/" || true)" 000
	done
	for p in "$storage" "$run" "/run/innkeeper/mounts/$name/$app/web/folder0" "$config/$name/$app/web.words" "$config/$name/$app/web.env"; do
		if [[ ! -e $p ]]; then
			fail "control: $p does not exist, so the check proves nothing"
			continue
		fi
		expect "$other reads $p" "$(as_uid "$ouid" ls "$p" >/dev/null 2>&1 && echo yes || echo no)" no
	done
	for p in $(pids "$web") $(pids "$db"); do
		if as_uid "$ouid" cat "/proc/$p/environ" >/dev/null 2>&1 || as_uid "$ouid" ls "/proc/$p/root/" >/dev/null 2>&1; then
			readable=$((readable + 1))
		fi
	done
	expect "the containers' processes that $other reads" "$readable" 0
	out=$(as_uid "$ouid" sh -c "cat /etc/systemd/system/innkeeper-ctr-*; systemctl show '$web' '$db'" 2>/dev/null | grep -cF -e "$secret" -e "$word") || true
	expect "what $other learns of the secret and the command" "$out" 0
	before=$(systemctl show -P MainPID "$web")
	for p in stop kill restart; do
		as_uid "$ouid" systemctl --no-ask-password "$p" "$web" >/dev/null 2>&1 || true
	done
	expect "$other stops, kills and restarts $web: its PID" "$(systemctl show -P MainPID "$web")" "$before"
	squat_port "$web" "$port" "https://$domain/" "$(cat "$folder/index.html")" "$other" "$ouid"
}

check_gone() {
	local out base count
	out=$(systemctl list-units --all --plain --no-legend "innkeeper-ctr-$name.service" "innkeeper-ctr-$name-*" "innkeeper-podman-$name-*" | awk '{ print $1 }' | paste -sd' ')
	expect "units of $name's containers" "${out:-none}" none
	out=$(find /etc/systemd/system \( -name "innkeeper-ctr-$name.service" -o -name "innkeeper-ctr-$name-*" \) | paste -sd' ')
	expect "unit files of $name's containers" "${out:-none}" none
	for out in "$store" "$run" "/run/innkeeper/mounts/$name" "$config/$name" "/etc/innkeeper/containers/accounts/$name" "/etc/tmpfiles.d/innkeeper-containers-$name.conf"; do
		expect "$out" "$(test -e "$out" && echo exists || echo none)" none
	done
	expect "mounts of $name's containers" "$(grep -cE "/run/innkeeper/(mounts|containers)/$name/|/home/.innkeeper/containers/${name}[ /]" /proc/self/mountinfo || true)" 0
	if [[ -f $state/$name.ids ]]; then
		read -r base count <"$state/$name.ids"
		out=$(ps -eo uid= | awk -v b="$base" -v c="$count" '$1 >= b && $1 < b + c' | wc -l)
		expect "processes of its range of IDs" "$out" 0
		out=$(find /home /run /tmp /var/tmp /dev/shm -uid "+$((base - 1))" -uid "-$((base + count))" 2>/dev/null | head -n 5 | paste -sd' ') || true
		expect "files of its range of IDs" "${out:-none}" none
	else
		fail "$state/$name.ids: missing, so the range of IDs is not checked"
	fi
}

# visit DOMAIN PATH [CURL-OPTION...]: the status and the page as a browser gets
# them, with a certificate that must be right
visit() {
	local domain=$1 path=$2
	shift 2
	curl -s --noproxy '*' --cacert "$pebble_root" --max-time 10 -w ' %{http_code}' "$@" "https://$domain$path" | tr '\n' ' '
}

# check_closed DOMAIN KEY: visitors get nothing of the site
check_closed() {
	local domain=$1 key=$2 path out cookie=__Host-innkeeper-open
	for path in / /login /api/heartbeat /.innkeeper/login; do
		out=$(visit "$domain" "$path" || true)
		if [[ $out == *"This site is being set up"*" 503" && $out != *Umami* && $out != *'"ok"'* ]]; then
			ok "https://$domain$path is closed to visitors"
		else
			fail "https://$domain$path without the key: ${out: -200}"
		fi
	done
	out=$(visit "$domain" /api/heartbeat -H "Cookie: $cookie=x$key" || true)
	if [[ $out == *" 503" ]]; then ok "another key does not open it"; else fail "with another key: ${out: -200}"; fi
	out=$(visit "$domain" /.innkeeper/open -d "x$key" || true)
	expect "the edge refuses another key" "$out" " 403"
	out=$(visit "$domain" /.innkeeper/open -d "$key" -D - || true)
	if [[ $out == *" 204"* && ${out,,} == *"set-cookie: ${cookie,,}="*"httponly; secure; samesite=lax"* ]]; then
		ok "the key gets a cookie that scripts and other sites cannot use"
	else
		fail "the key: ${out//"$key"/KEY}"
	fi
	# What is on the server does not open the site.
	out=$(grep -rlF -- "$key" /var/lib/innkeeper /etc/innkeeper /run/innkeeper 2>/dev/null | paste -sd' ') || true
	expect "the key in the server's files" "${out:-none}" none
	if journalctl -q -b --no-pager 2>/dev/null | grep -qF -- "$key"; then fail "the key is in the journal"; else ok "the key is not in the journal"; fi
}

# check_catalogue DOMAIN KEY
check_catalogue() {
	local domain=$1 env out key value
	check_closed "$domain" "$2"
	out=$(visit "$domain" /api/heartbeat -H "Cookie: __Host-innkeeper-open=$2" || true)
	expect "https://$domain/api/heartbeat with the key" "$out" '{"ok":true} 200'
	env=$config/$name/$app/umami.env
	local -A set=()
	while IFS='=' read -r key value; do set[$key]=$value; done <"$env"
	for key in APP_SECRET TWO_FACTOR_ENCRYPTION_KEY; do
		if [[ ${set[$key]:-} =~ ^[0-9a-f]{64}$ ]]; then ok "$key is 64 hexadecimal digits"; else fail "$key is not 64 hexadecimal digits"; fi
	done
	if [[ ${set[APP_SECRET]:-} != "${set[TWO_FACTOR_ENCRYPTION_KEY]:-}" ]]; then ok "the keys differ"; else fail "the keys are the same"; fi
	if [[ ${set[DATABASE_URL]:-} =~ ^postgresql://umami:[A-Za-z0-9]{24}@db:5432/umami$ ]]; then
		ok "the database has a password of its own"
	else
		fail "the database's address is not as it should be"
	fi
	# shellcheck disable=SC2016 # expanded in the container, not here
	out=$(in_container db sh -c 'psql -w -At -h "$(hostname -i)" -U umami -d umami -c "select 1"' | tail -n 1) || true
	if [[ $out != 1 ]]; then ok "the database refuses a connection without it"; else fail "the database lets anyone in"; fi
}

check_catalogue_gone() {
	local out
	out=$(systemctl list-units --all --plain --no-legend "innkeeper-ctr-$name-$app.*" | awk '{ print $1 }' | paste -sd' ')
	expect "units of $app" "${out:-none}" none
	for out in "$config/$name/$app" "/run/innkeeper/mounts/$name/$app"; do
		expect "$out" "$(test -e "$out" && echo exists || echo none)" none
	done
	out=$(find "$storage/volumes" -maxdepth 1 -name "${app}_*" 2>/dev/null | paste -sd' ')
	expect "volumes of $app" "${out:-none}" none
	out=$(curl -s --noproxy '*' --cacert "$pebble_root" --max-time 5 -o /dev/null -w '%{http_code}' "https://$1/" || true)
	if [[ $out != 200 ]]; then ok "https://$1/ is not served"; else fail "https://$1/ is still served"; fi
}

case $action in
container-files)
	(($# == 5)) || usage
	# shellcheck disable=SC2016 # expanded by the account's shell
	as_uid "$uid" sh -c 'mkdir -p "$1/box" && echo "$2" >"$1/index.html" && echo "$2 at a path" >"$1/box/index.html"' sh "$folder" "$5"
	ok "the page is in $folder"
	;;
container)
	(($# == 9)) || usage
	check_container "$5" "$6" "$7" "$8" "$9"
	;;
container-attacks)
	(($# == 12)) || usage
	check_own_code "$9" "${10}" "$7"
	check_links "$6" "${11}"
	check_other "$5" "$6" "$7" "$8" "${11}" "${12}"
	;;
container-gone)
	(($# == 3)) || usage
	check_gone
	;;
container-run)
	(($# >= 6)) || usage
	in_container "$5" "${@:6}"
	;;
catalogue)
	(($# == 6)) || usage
	[[ $6 =~ ^[A-Za-z0-9_-]{43}$ ]] || usage
	check_catalogue "$5" "$6"
	;;
catalogue-open)
	(($# == 5)) || usage
	expect "https://$5/api/heartbeat, open to everyone" "$(wait_page "https://$5/api/heartbeat" '{"ok":true}')" '{"ok":true}'
	;;
catalogue-gone)
	(($# == 5)) || usage
	check_catalogue_gone "$5"
	;;
*) usage ;;
esac

if ((failures > 0)); then
	printf '%d check(s) failed.\n' "$failures"
	exit 1
fi
