#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks a project's backups (ADR-0028), and attacks the service that makes
# them, for the browser test of the server checks (docs/testing.md);
# account.sh runs it for its actions. Run it as root:
#
#   backup.sh backup NAME UID DIRECTORY
#       the project was backed up to DIRECTORY from the panel: the repository
#       is there, encrypted, and nothing secret stayed behind. Opened by hand,
#       as the guide says, it gives the project's files and settings back
#   backup.sh backup-attacks NAME UID OTHER OTHER_UID
#       the project swaps a folder for links while it is backed up: to OTHER's
#       files, and to the secrets of the service itself. No backup may have
#       any of them, and a FIFO may not hold one up
#   backup.sh backup-gone NAME UID DIRECTORY
#       the project was removed: only its backups are left
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail

state=/var/lib/innkeeper/backup
restic=/opt/innkeeper/tools/restic-0.20.0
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
	sed -n '8,19p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "backup.sh: run me as root" >&2
	exit 2
}
(($# >= 4)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage
unit=innkeeper-backup@$name.service

check_backup() {
	local directory=$1 text repos repo f out
	expect "$directory" "$(stat -c '%a %U' "$directory" 2>&1)" "755 root"
	if [[ -f $directory/.innkeeper-backups ]]; then ok "$directory has its marker"; else fail "$directory has no marker"; fi
	mapfile -t repos < <(find "$directory/projects" -mindepth 1 -maxdepth 1)
	expect "repositories in $directory" "${#repos[@]}" 1
	repo=${repos[0]:-/nonexistent}
	expect "the repository" "$(stat -c '%a %U' "$repo" 2>&1)" "700 innkeeper-backup"
	if [[ $(find "$repo/snapshots" -type f 2>/dev/null | wc -l) -ge 1 && -f $repo/config && -d $repo/data ]]; then
		ok "the repository has a backup"
	else
		fail "the repository: $(ls "$repo" 2>&1)"
	fi
	# A line that is in every home (/etc/skel), and in no other form here.
	text=$(grep -m1 -E '.{25}' "/home/$name/.bashrc" || true)
	if [[ -z $text ]]; then fail "no line of .bashrc to look for"; fi
	if grep -rqF -- "$text" "$repo"; then fail "the repository has a file as it is"; else ok "the repository is encrypted"; fi

	# Opened without the panel, it has the files as they are, and the settings.
	out=$(setpriv --reuid=innkeeper --regid=innkeeper --init-groups env -C / innkeeper-core backup-access --project "$name" 2>/dev/null) || true
	if [[ $out == *"RESTIC_REPOSITORY='$repo'"*"RESTIC_PASSWORD='"* ]]; then ok "innkeeper-core says how to open it"; else fail "innkeeper-core backup-access: ${out//RESTIC_PASSWORD*/…}"; fi
	if (
		eval "$out"
		cmp <("$restic" --no-cache dump latest /files/.bashrc) "/home/$name/.bashrc" &&
			"$restic" --no-cache dump latest /config/project.json | grep -qF "\"name\": \"$name\""
	) >/dev/null 2>&1; then ok "its files and settings can be read"; else fail "its files or settings cannot be read"; fi

	expect "$state/$name" "$(stat -c '%a %U' "$state/$name")" "700 root"
	for f in task password s3 config repository; do
		if [[ -e $state/$name/$f || -L $state/$name/$f ]]; then fail "$state/$name/$f stayed after the backup"; else ok "$state/$name/$f is gone"; fi
	done
	expect "$restic" "$(stat -c '%a %U' "$restic")" "755 root"
	out=$("$restic" version 2>&1 || true)
	if [[ $out == "restic 0.20.0 "* ]]; then ok "$out"; else fail "restic: $out"; fi

	expect "the service's user" "$(systemctl show -p User --value "$unit")" innkeeper-backup
	expect "its capabilities" "$(systemctl show -p CapabilityBoundingSet --value "$unit")" cap_dac_read_search
	expect "innkeeper-backup's groups" "$(id -nG innkeeper-backup)" innkeeper-backup
	out=$(setpriv --reuid="$(id -u innkeeper-backup)" --regid="$(id -g innkeeper-backup)" --init-groups ls "/home/$name" 2>&1) || true
	if [[ $out == *"Permission denied"* ]]; then ok "outside its service, innkeeper-backup cannot read /home/$name"; else fail "innkeeper-backup reads /home/$name: $out"; fi
	expect "the view of the homes" "$(findmnt -no OPTIONS /run/innkeeper/backuphome | tr , '\n' | grep -cxE 'ro|nosymfollow')" 2
	expect "a cache of a directory" "$(find "/var/cache/innkeeper-backup/$name" -mindepth 1 2>/dev/null | wc -l)" 0
	expect "failed backup services" "$(systemctl list-units --failed --no-legend --plain 'innkeeper-backup@*' | wc -l)" 0
}

# prepare ID: what the agent would write for a backup of its own, to a place
# and with a password that this script knows.
prepare() {
	local dir=$state/$name
	rm -rf "${dir:?}/out" "${dir:?}/config" "${dir:?}/repository"
	install -d -m 700 "$dir" "$dir/config"
	install -d -m 700 -o innkeeper-backup -g innkeeper-backup "$dir/out"
	ln -s "$repository" "$dir/repository"
	echo '{"format":1}' >"$dir/config/project.json"
	printf '{"id":"%s","account":"%s","repository":"/repository","keep":{"days":7,"weeks":4,"months":6}}' "$1" "$name" >"$dir/task"
	printf %s "$password" >"$dir/password"
	printf '[default]\naws_access_key_id = x\naws_secret_access_key = %s\n' "$s3_key" >"$dir/s3"
	chmod 600 "$dir/task" "$dir/password" "$dir/s3"
}

check_attacks() {
	local other=$1 other_uid=$2 race=/home/$name/ik-race victim=/home/$1/ik-secret i n=0 id s leaks=0 whole=0 list flip out
	repository=/var/backups/ik-check/projects/check
	password=ikcheck$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
	s3_key=ikchecks3$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
	local secret
	secret=ikothers$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
	if systemctl is-active -q "$unit"; then
		fail "$unit runs already"
		return
	fi
	rm -rf /var/backups/ik-check "$race"
	install -d -m 755 /var/backups/ik-check/projects
	install -d -m 700 -o innkeeper-backup -g innkeeper-backup "$repository"
	# The other project's file, which this one may not read, and folders whose
	# files have the names of what the links lead to.
	install -d -m 700 -o "$other_uid" -g "$other_uid" "$victim"
	install -m 600 -o "$other_uid" -g "$other_uid" /dev/stdin "$victim/file" <<<"$secret"
	install -d -o "$uid" -g "$uid" "$race" "$race/data"
	for ((i = 0; i < 200; i++)); do echo "mine $i" >"$race/data/f$i"; done
	for s in file task password s3 environ project.json; do echo mine >"$race/data/$s"; done
	chown -R "$uid:$uid" "$race"
	flip=$(mktemp)
	cat >"$flip" <<'FLIP'
cd "$1" || exit 1
end=$((SECONDS + 40))
(while ((SECONDS < end)); do rm -f p; echo x >p; rm -f p; mkfifo p; sleep 0.01; done) &
while ((SECONDS < end)); do
	for to in "$2" "$3" /proc/self /config; do
		mv -T data away; ln -s "$to" data; sleep "0.0$((RANDOM % 9))"
		rm data; mv -T away data; sleep "0.0$((RANDOM % 9))"
	done
done
wait
FLIP
	chmod 644 "$flip"
	setpriv --reuid="$uid" --regid="$uid" --clear-groups bash "$flip" "$race" "$victim" "/run/credentials/$unit" 2>/dev/null &
	local flipper=$! end=$((SECONDS + 36))
	while ((SECONDS < end)); do
		id=$(cat /proc/sys/kernel/random/uuid)
		prepare "$id"
		if ! timeout 60 systemctl start "$unit"; then
			fail "a backup under attack: $(cat "$state/$name/out/result.json" 2>&1)"
			systemctl reset-failed "$unit" || true
			break
		fi
		n=$((n + 1))
	done
	wait "$flipper" || true
	export RESTIC_REPOSITORY=$repository RESTIC_PASSWORD=$password
	list=$("$restic" --no-cache snapshots --json | grep -oE '"short_id":"[0-9a-f]+"' | cut -d'"' -f4)
	out=$(mktemp)
	for s in $list; do
		"$restic" --no-cache dump --archive tar "$s:/files/ik-race" / >"$out" 2>/dev/null || true
		if grep -aqF -e "$secret" -e "$password" -e "$s3_key" "$out"; then leaks=$((leaks + 1)); fi
		if [[ $(tar -tf "$out" 2>/dev/null | grep -cE 'data/f[0-9]+$') -eq 200 ]]; then whole=$((whole + 1)); fi
	done
	if ((n >= 3)); then ok "$n backups while the project swaps links and FIFOs"; else fail "only $n backups in 36 seconds"; fi
	if ((whole > 0)); then ok "$whole of them have all its files"; else fail "no backup has the project's own files: the check proves nothing"; fi
	expect "backups with a secret of $other's or of the service's" "$leaks" 0
	if "$restic" --no-cache ls latest | grep -q '^/files/\.cache/'; then fail "a backup has the caches"; else ok "the caches are left out"; fi
	unset RESTIC_REPOSITORY RESTIC_PASSWORD
	rm -rf /var/backups/ik-check "$race" "$victim" "$flip" "$out"
	for s in task password s3 config repository out; do rm -rf "${state:?}/$name/$s"; done
}

check_gone() {
	local directory=$1 p
	for p in "$state/$name" "/var/cache/innkeeper-backup/$name"; do
		if [[ -e $p ]]; then fail "$p stayed"; else ok "$p is gone"; fi
	done
	if [[ $(find "$directory/projects" -mindepth 2 -maxdepth 2 -name config | wc -l) -ge 1 ]]; then
		ok "its backups are left"
	else
		fail "its backups went with it"
	fi
}

case $action in
backup)
	(($# == 4)) || usage
	check_backup "$4"
	;;
backup-attacks)
	(($# == 5)) || usage
	[[ $4 =~ ^[a-z][a-z0-9]*$ && $5 =~ ^[0-9]+$ ]] || usage
	check_attacks "$4" "$5"
	;;
backup-gone)
	(($# == 4)) || usage
	check_gone "$4"
	;;
*) usage ;;
esac

if ((failures > 0)); then
	echo "$failures check(s) failed"
	exit 1
fi
