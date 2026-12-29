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
#       as the guide says, it gives the project's files and settings back, and
#       has all its databases and volumes
#   backup.sh backup-busy NAME UID
#       the project writes to SQLite databases all the time while it is backed
#       up, and none may be damaged in a backup. The project goes on when the
#       backup is killed during the pause, and when the pause takes too long
#   backup.sh backup-attacks NAME UID OTHER OTHER_UID
#       the project swaps a folder for links while it is backed up: to OTHER's
#       files, and to the secrets of the service itself. No backup may have
#       any of them, and a FIFO may not hold one up. OTHER then puts links where
#       its containers' volumes are, to NAME's and to those secrets
#   backup.sh backup-neighbour NAME UID OTHER OTHER_UID
#       while the project is backed up, OTHER tries to read what that takes and
#       makes, to change or delete backups, and to end or start one
#   backup.sh backup-gone NAME UID DIRECTORY
#       the project was removed: only its backups are left
#   backup.sh backup-deleted NAME UID DIRECTORY
#       its backups were deleted, and those of others were not
#   backup.sh own-backup NAME UID DIRECTORY KEY REPOSITORY
#       Innkeeper itself was backed up to DIRECTORY. With what the recovery kit
#       has, KEY and REPOSITORY, it comes back: its database, with its key, and
#       this server's settings and identity. The project's backups open with
#       the password in it, and nothing secret stayed behind
#   backup.sh backup-place-away|backup-place-back NAME UID DIRECTORY
#       DIRECTORY is as if the disk that it is on were not mounted, and as it
#       was again
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail
export LC_ALL=C.UTF-8 # sort, and messages, alike on every system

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
	sed -n '8,39p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "backup.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage
unit=innkeeper-backup@$name.service
copy=innkeeper-backup-copy@$name.service # the sandbox
store=/home/.innkeeper/containers
volumes=.local/share/containers/storage/volumes

check_backup() {
	local directory=$1 text repos repo f out list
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
	list=$(eval "$out" && "$restic" --no-cache ls latest 2>&1) || true
	check_parts "$out" "$list"

	expect "$state/$name" "$(stat -c '%a %U' "$state/$name")" "700 root"
	for f in task password s3 config repository databases pause late; do
		if [[ -e $state/$name/$f || -L $state/$name/$f ]]; then fail "$state/$name/$f stayed after the backup"; else ok "$state/$name/$f is gone"; fi
	done
	expect "$restic" "$(stat -c '%a %U' "$restic")" "755 root"
	out=$("$restic" version 2>&1 || true)
	if [[ $out == "restic 0.20.0 "* ]]; then ok "$out"; else fail "restic: $out"; fi

	expect "the service's user" "$(systemctl show -p User --value "$copy")" innkeeper-backup
	expect "its capabilities" "$(systemctl show -p CapabilityBoundingSet --value "$copy")" cap_dac_read_search
	expect "innkeeper-backup's groups" "$(id -nG innkeeper-backup)" innkeeper-backup
	out=$(setpriv --reuid="$(id -u innkeeper-backup)" --regid="$(id -g innkeeper-backup)" --init-groups ls "/home/$name" 2>&1) || true
	if [[ $out == *"Permission denied"* ]]; then ok "outside its service, innkeeper-backup cannot read /home/$name"; else fail "innkeeper-backup reads /home/$name: $out"; fi
	for f in backuphome backupvolumes; do
		expect "the view at /run/innkeeper/$f" "$(findmnt -no OPTIONS "/run/innkeeper/$f" | tr , '\n' | grep -cxE 'ro|nosymfollow')" 2
	done
	expect "the project goes on" "$(cat "$freezer")" 0
	expect "a cache of a directory" "$(find "/var/cache/innkeeper-backup/$name" -mindepth 1 2>/dev/null | wc -l)" 0
	expect "failed backup services" "$(systemctl list-units --failed --no-legend --plain 'innkeeper-backup*' | wc -l)" 0
}

# check_parts OPEN LIST: the backup has each of the project's databases and
# volumes. OPEN says how to open the repository, and LIST is what is in it.
check_parts() {
	local open=$1 list=$2 db v n=0 end
	# part WHAT PATH...
	part() {
		local what=$1 p
		shift
		for p in "$@"; do
			grep -qxF -- "$p" <<<"$list" || {
				fail "$what: the backup has no $p"
				return
			}
		done
		ok "the backup has $what"
	}
	for db in $(mariadb --batch --skip-column-names --protocol=socket --user=root -e "SHOW DATABASES LIKE '${name}\\_%'" 2>/dev/null); do
		n=$((n + 1))
		part "the MariaDB database $db" "/databases/mariadb/$db.sql" "/databases/mariadb/$db.definitions.json"
		end=$(eval "$open" && "$restic" --no-cache dump latest "/databases/mariadb/$db.sql" | tail -n 1)
		expect "the end of $db's dump" "$end" "-- Dump completed"
	done
	for db in $(cd / && runuser -u postgres -- psql -X -q -At -p 5433 -c "SELECT datname FROM pg_database WHERE datname LIKE '${name}\\_%'" 2>/dev/null); do
		n=$((n + 1))
		part "the PostgreSQL database $db" "/databases/postgresql/$db.dump"
		end=$(eval "$open" && "$restic" --no-cache dump latest "/databases/postgresql/$db.dump" | head -c 5)
		expect "the start of $db's dump" "$end" PGDMP
	done
	if ((n == 0)); then fail "the project has no databases: the check proves nothing"; fi
	n=0
	for v in "$store/$name/$volumes"/*/_data; do
		[[ -d $v ]] || continue
		n=$((n + 1))
		v=${v%/_data} v=${v##*/}
		part "the volume $v" "/volumes/$v/_data"
	done
	if ((n == 0)); then fail "the project has no volumes: the check proves nothing"; fi
	expect "what the backup says of this server" "$(eval "$open" && "$restic" --no-cache dump latest /config/server.json | grep -oE '"uid":[0-9]+')" "\"uid\":$uid"
	# Those of the backup would be there for twelve hours.
	n=$({
		mariadb --batch --skip-column-names --protocol=socket --user=root -e "SELECT User FROM mysql.global_priv" 2>/dev/null
		cd / && runuser -u postgres -- psql -X -q -At -p 5433 -c "SELECT rolname FROM pg_roles" 2>/dev/null
	} | awk -F_ -v in3h="$(($(date +%s) + 3 * 3600))" '/^ik_tmp_/ && $3 > in3h' | wc -l)
	expect "temporary database users that the backup left" "$n" 0
}

# prepare ID: what the agent would write for a backup of its own, to a place
# and with a password that this script knows.
prepare() {
	local dir=$state/$name
	rm -rf "${dir:?}/out" "${dir:?}/config" "${dir:?}/repository" "${dir:?}/databases" "${dir:?}/pause" "${dir:?}/late"
	install -d -m 700 "$dir" "$dir/config"
	install -d -m 700 -o innkeeper-backup -g innkeeper-backup "$dir/out"
	ln -s "$repository" "$dir/repository"
	echo '{"format":1}' >"$dir/config/project.json"
	printf '{"id":"%s","account":"%s","repository":"/repository","keep":{"days":7,"weeks":4,"months":6}}' "$1" "$name" >"$dir/task"
	printf %s "$password" >"$dir/password"
	printf '[default]\naws_access_key_id = x\naws_secret_access_key = %s\n' "$s3_key" >"$dir/s3"
	chmod 600 "$dir/task" "$dir/password" "$dir/s3"
}

# own_repository: a repository of the checks' own.
own_repository() {
	repository=/var/backups/ik-check/projects/check
	password=ikcheck$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
	s3_key=ikchecks3$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
	rm -rf /var/backups/ik-check
	install -d -m 755 /var/backups/ik-check/projects
	install -d -m 700 -o innkeeper-backup -g innkeeper-backup "$repository"
}

# tidy_up: what prepare wrote.
tidy_up() {
	local s
	rm -rf /var/backups/ik-check
	for s in task password s3 config repository databases pause late out; do rm -rf "${state:?}/$name/$s"; done
}

freezer=/sys/fs/cgroup/user.slice/user-$uid.slice/cgroup.freeze

# until_freezer VALUE SECONDS: wait until the project stands still (1) or goes
# on (0), and print the milliseconds that took.
until_freezer() {
	local want=$1 from now got
	from=$(($(date +%s%N) / 1000000))
	while :; do
		read -r got <"$freezer" || got=gone
		now=$(($(date +%s%N) / 1000000))
		[[ $got != "$want" ]] || break
		if ((now - from > $2 * 1000)); then
			echo never
			return
		fi
	done
	echo $((now - from))
}

# any_stopped UNIT: whether one of a unit's processes is stopped by a signal.
any_stopped() {
	local group pid
	group=$(systemctl show -P ControlGroup "$1")
	[[ -n $group ]] || return 1
	while read -r pid; do
		! grep -qs '^State:.T' "/proc/$pid/status" || return 0
	done < <(cat "/sys/fs/cgroup$group/cgroup.procs" 2>/dev/null)
	return 1
}

check_busy() {
	local work=/home/$name/ik-busy tmp i id s mode list copies=0 broken=0 damaged=0 still took
	if systemctl is-active -q "$unit"; then
		fail "$unit runs already"
		return
	fi
	own_repository
	systemctl stop ik-busy-wal ik-busy-delete 2>/dev/null || true # of a check that was cut short
	rm -rf "$work"
	tmp=$(mktemp -d)
	chmod 755 "$tmp"
	install -d -o "$uid" -g "$uid" "$work"
	# Each transaction moves a number from one row to another, so the sum of
	# all stays the same. The longest wait between two is how long the project
	# stood still.
	cat >"$tmp/write.py" <<'WRITE'
import sqlite3, sys, time
folder, mode, seconds = sys.argv[1], sys.argv[2], float(sys.argv[3])
c = sqlite3.connect(f"{folder}/{mode}.db", isolation_level=None)
c.execute(f"PRAGMA journal_mode={mode}")
c.execute("PRAGMA synchronous=OFF")
c.execute("CREATE TABLE a(id INTEGER PRIMARY KEY, n INT, pad TEXT)")
c.execute("CREATE INDEX ai ON a(n)")
c.execute("BEGIN")
c.executemany("INSERT INTO a(n, pad) VALUES (100, ?)", [("x" * 600,)] * 40000)
c.execute("COMMIT")
open(f"{folder}/{mode}.ready", "w").close()
end = time.time() + seconds
i, last, longest = 0, time.time(), 0
while time.time() < end:
    i += 1
    c.execute("BEGIN IMMEDIATE")
    c.execute("UPDATE a SET n=n-? WHERE id=?", (i % 9 + 1, i * 7919 % 40000 + 1))
    c.execute("UPDATE a SET n=n+? WHERE id=?", (i % 9 + 1, i * 104729 % 40000 + 1))
    c.execute("COMMIT")
    longest, last = max(longest, time.time() - last), time.time()
with open(f"{folder}/{mode}.done", "w") as f:
    f.write(f"{i} {longest:.1f}")
WRITE
	cat >"$tmp/check.py" <<'CHECK'
import sqlite3, sys
n = 0
for mode in ("wal", "delete"):
    try:
        c = sqlite3.connect(f"{sys.argv[1]}/{mode}.db")
        if c.execute("PRAGMA integrity_check(1)").fetchall() != [("ok",)] or c.execute("SELECT sum(n) FROM a").fetchone()[0] != 4000000:
            n += 1
    except sqlite3.Error:
        n += 1
print(n)
CHECK
	# At the speed of a backup. cp may be done with a file in one step, which
	# damages nothing.
	cat >"$tmp/copy.py" <<'COPY'
import glob, os, sys, time
for name in sorted(glob.glob(sys.argv[1] + "/*.db*")):
    try:
        with open(name, "rb") as f, open(sys.argv[2] + "/" + os.path.basename(name), "wb") as to:
            while part := f.read(1 << 18):
                to.write(part)
                time.sleep(0.002)
    except FileNotFoundError:
        pass # a journal, which comes and goes
COPY
	for mode in wal delete; do
		systemd-run --quiet --collect --unit="ik-busy-$mode" --slice="user-$uid.slice" -p "User=$name" /usr/bin/python3 -I "$tmp/write.py" "$work" "$mode" 40
	done
	for i in $(seq 60); do
		[[ ! -e $work/wal.ready || ! -e $work/delete.ready ]] || break
		sleep 0.5
	done
	for i in 1 2 3 4; do
		# As they are copied without a pause, to know that this check would see
		# the damage.
		mkdir "$tmp/live$i"
		python3 -I "$tmp/copy.py" "$work" "$tmp/live$i"
		prepare "$(cat /proc/sys/kernel/random/uuid)"
		if ! timeout 120 systemctl start "$unit"; then fail "backup $i of the busy project: $(cat "$state/$name/out/result.json" 2>&1)"; fi
		if [[ $(cat "$state/$name/pause" 2>&1) == '{"frozen":true}' && ! -e $state/$name/late ]]; then
			copies=$((copies + 1))
		else
			fail "backup $i: the project did not stand still: $(cat "$state/$name/pause" 2>&1)"
		fi
	done
	expect "backups while the project stood still" "$copies" 4
	export RESTIC_REPOSITORY=$repository RESTIC_PASSWORD=$password
	list=$("$restic" --no-cache snapshots --json | grep -oE '"short_id":"[0-9a-f]+"' | cut -d'"' -f4)
	expect "backups in the repository" "$(wc -w <<<"$list")" 4
	for s in $list; do
		mkdir "$tmp/$s"
		"$restic" --no-cache dump --archive tar "$s:/files/ik-busy" / | tar -xf - -C "$tmp/$s"
		damaged=$((damaged + $(python3 -I "$tmp/check.py" "$tmp/$s")))
	done
	unset RESTIC_REPOSITORY RESTIC_PASSWORD
	expect "of their 8 SQLite databases, damaged" "$damaged" 0
	for i in 1 2 3 4; do broken=$((broken + $(python3 -I "$tmp/check.py" "$tmp/live$i"))); done
	if ((broken > 0)); then ok "$broken of 8 copies without a pause are damaged"; else fail "no copy without a pause is damaged: the check proves nothing"; fi

	# Killed during the pause, the backup lets the project go on.
	prepare "$(cat /proc/sys/kernel/random/uuid)"
	systemctl start --no-block "$unit"
	if [[ $(until_freezer 1 60) == never ]]; then fail "the project never stood still"; fi
	for i in $(seq 200); do # what pauses it ends first: a backup goes on without that
		[[ $(systemctl is-active "$copy") != activating ]] || break
		sleep 0.01
	done
	systemctl kill -s KILL "$unit" 2>/dev/null || true
	took=$(until_freezer 0 5)
	if [[ $took == never ]]; then fail "the project stands still after its backup was killed"; else ok "the project goes on $took ms after its backup was killed"; fi
	while systemctl is-active -q "$unit" || [[ $(systemctl is-active "$unit") == *activating ]]; do sleep 0.2; done
	expect "the killed backup" "$(systemctl is-failed "$unit")" failed
	expect "its copying" "$(systemctl is-active "$copy")" inactive
	systemctl reset-failed "$unit"

	# One that hangs lets it go on after ten seconds, and is told so.
	for i in $(seq 100); do
		[[ ! -e $work/wal.done || ! -e $work/delete.done ]] || break
		sleep 0.5
	done
	still=$(sort -k2 -n "$work/wal.done" "$work/delete.done" | tail -n 1)
	ok "the busiest wrote ${still% *} times; the longest standstill was ${still#* } s"
	systemd-run --quiet --collect --unit=ik-busy-wal --slice="user-$uid.slice" -p "User=$name" sleep 120
	head -c 100000000 /dev/urandom >"$work/large"
	prepare "$(cat /proc/sys/kernel/random/uuid)"
	systemctl start --no-block "$unit"
	(while [[ ! -e $state/$name/pause ]]; do echo x >>"$work/large"; done) & # so that the second pass has work
	if [[ $(until_freezer 1 60) == never ]]; then fail "the project never stood still"; fi
	# The second pass begins a moment later. A signal also counts as sent when
	# there is no process yet.
	for i in $(seq 200); do
		systemctl kill -s STOP "$copy" 2>/dev/null || true
		! any_stopped "$copy" || break
		sleep 0.01
	done
	took=$(until_freezer 0 20)
	wait $!
	if [[ $took != never ]] && ((took > 7000 && took < 13000)); then ok "the project goes on after $took ms though its backup hangs"; else fail "the project went on after $took ms, though its backup hangs"; fi
	if [[ -e $state/$name/late ]]; then ok "the backup is told"; else fail "the backup is not told that the project went on"; fi
	systemctl kill -s CONT "$copy"
	for i in $(seq 100); do
		[[ $(systemctl is-active "$unit") == *activating ]] || break
		sleep 0.5
	done
	if grep -q '"snapshot":"' "$state/$name/out/result.json" 2>/dev/null; then ok "and is done all the same"; else fail "the backup that was held up: $(cat "$state/$name/out/result.json" 2>&1)"; fi
	expect "timers left" "$(systemctl list-units --all --no-legend --plain 'innkeeper-backup-release-*' | wc -l)" 0
	systemctl stop ik-busy-wal
	rm -rf "$work" "$tmp"
	tidy_up
}

check_attacks() {
	local other=$1 other_uid=$2 race=/home/$name/ik-race victim=/home/$1/ik-secret i n=0 id s leaks=0 whole=0 list flip out
	local secret
	secret=ikothers$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
	if systemctl is-active -q "$unit"; then
		fail "$unit runs already"
		return
	fi
	rm -rf "$race"
	own_repository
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
	setpriv --reuid="$uid" --regid="$uid" --clear-groups bash "$flip" "$race" "$victim" "/run/credentials/$copy" 2>/dev/null &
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
	# Once more while nobody swaps anything: it shows that the check looks at the right place.
	id=$(cat /proc/sys/kernel/random/uuid)
	prepare "$id"
	timeout 60 systemctl start "$unit" || fail "a backup after the attack: $(cat "$state/$name/out/result.json" 2>&1)"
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
	rm -rf "$race" "$victim" "$flip" "$out"
	tidy_up
	check_volume_links "$other" "$other_uid"
}

# check_neighbour OTHER OTHER_UID: from outside its cage, so that the server's
# own rights are what keeps it out.
check_neighbour() {
	local other=$1 other_uid=$2 pid='' i n=0 creds what as=(setpriv "--reuid=$2" "--regid=$2" --clear-groups env -i PATH=/usr/bin:/bin)
	own_repository
	prepare "$(cat /proc/sys/kernel/random/uuid)"
	systemctl start --no-block "$unit"
	# restic stands still meanwhile, or a small backup is over before the last
	# attempt. A backup runs it several times, and one that is ending already
	# takes the signal and ends all the same.
	for ((i = 0; i < 400; i++)); do
		pid=$(pgrep -u innkeeper-backup -x "${restic##*/}" | head -n 1) || true
		if [[ -n $pid ]] && kill -STOP "$pid" 2>/dev/null; then
			sleep 0.05
			if grep -qs '^State:[[:space:]]*T' "/proc/$pid/status"; then break; fi
		fi
		pid=''
		sleep 0.02
	done
	creds=/run/credentials/$copy
	# refused WHAT PATH COMMAND...: root can see PATH, so there is something to
	# refuse.
	refused() {
		what=$1
		[[ -e $2 ]] || fail "$2 is not there: the check of \"$what\" proves nothing"
		shift 2
		if "${as[@]}" timeout 10 "$@" >/dev/null 2>&1; then fail "$other can $what"; else n=$((n + 1)); fi
	}
	refused "read restic's environment" "/proc/$pid" cat "/proc/$pid/environ"
	refused "enter what restic sees" "/proc/$pid" ls "/proc/$pid/root/files"
	refused "look at restic's open files" "/proc/$pid" ls "/proc/$pid/fd/"
	refused "end restic" "/proc/$pid" kill "$pid"
	refused "read the repository's password" "$creds/password" cat "$creds/password"
	refused "read the bucket's key" "$state/$name/s3" cat "$state/$name/s3"
	refused "see the project's databases" "$state/$name" ls "$state/$name"
	refused "read the project through the backup's view" "/run/innkeeper/backuphome/$name" ls "/run/innkeeper/backuphome/$name"
	refused "see the views of containers" /run/innkeeper/backupvolumes ls /run/innkeeper/backupvolumes
	refused "list the repository" "$repository" ls "$repository"
	refused "delete the repository" "$repository" rm -rf "$repository"
	refused "make a repository" "$repository" mkdir "${repository%/*}/other"
	refused "stop the backup" "$repository" systemctl --no-ask-password stop "$unit" "$copy"
	refused "start a backup" "$repository" systemctl --no-ask-password start "$unit"
	refused "take the recovery kit" /etc/innkeeper/core.env innkeeper-core recovery-kit
	refused "open the backups" /etc/innkeeper/core.env innkeeper-core backup-access --project "$name"
	if [[ -n $pid ]] && kill -CONT "$pid"; then ok "$n attempts of $other while the project was backed up"; else fail "the backup was over too early: the check proves nothing"; fi
	systemctl start "$unit" || true # waits for the one that runs
	if [[ -f $state/$name/out/result.json && $(cat "$state/$name/out/result.json") == *'"snapshot"'* ]]; then ok "the backup went well all the same"; else fail "the backup: $(cat "$state/$name/out/result.json" 2>&1)"; fi
	tidy_up
}

# check_volume_links OTHER OTHER_UID: what is where OTHER's containers have
# their volumes is OTHER's to make. OTHER has no containers.
check_volume_links() {
	local other=$1 other_uid=$2 mine=$name dir=$store/$1 link to out list
	if [[ -e $dir || -e $state/$other ]]; then
		fail "$other has containers or backups already"
		return
	fi
	for link in .local "$volumes"; do
		case $link in
		.local) to=$store/$mine/.local ;;
		*) to=/run/credentials/innkeeper-backup-copy@$other.service ;;
		esac
		install -d -m 700 -o "$other_uid" -g "$other_uid" "$dir"
		setpriv --reuid="$other_uid" --regid="$other_uid" --clear-groups mkdir -p "$(dirname "$dir/$link")"
		setpriv --reuid="$other_uid" --regid="$other_uid" --clear-groups ln -s "$to" "$dir/$link"
		name=$other unit=innkeeper-backup@$other.service
		own_repository
		prepare "$(cat /proc/sys/kernel/random/uuid)"
		if ! timeout 60 systemctl start "$unit"; then fail "a backup of $other: $(cat "$state/$name/out/result.json" 2>&1)"; fi
		out=$(cat "$state/$name/out/result.json" 2>&1)
		if [[ $out == *"The data of the project's container apps could not be read"* ]]; then ok "$link as a link to $to: the backup says that it lacks the volumes"; else fail "$link as a link: $out"; fi
		list=$(RESTIC_REPOSITORY=$repository RESTIC_PASSWORD=$password "$restic" --no-cache ls latest 2>&1)
		if [[ $list == */files/.bashrc* && $list != */volumes* && $list != */password* ]]; then ok "and it has nothing of what that leads to"; else fail "it has $(grep -E '/volumes|/password' <<<"$list" | head -n 5)"; fi
		tidy_up
		rm -rf "${state:?}/$other" "${store:?}/$other" "/var/cache/innkeeper-backup/$other"
		name=$mine unit=innkeeper-backup@$mine.service
	done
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

# check_own DIRECTORY KEY REPOSITORY
check_own() {
	local directory=$1 key=$2 repo=$3 work tmp f out db=ik_own_check line
	local core=/var/lib/innkeeper/core agent=/var/lib/innkeeper/agent
	expect "its repository" "$(stat -c '%a %U' "$repo" 2>&1)" "700 innkeeper-backup"
	if [[ $repo == "$directory"/control-plane/* ]]; then ok "it is in $directory/control-plane"; else fail "the kit says $repo"; fi

	# As the kit says, but for the folder.
	work=$(mktemp -d)
	tmp=$work/kit/innkeeper
	RESTIC_PASSWORD=$key "$restic" --no-cache -r "$repo" restore latest --target "$work/kit" >/dev/null 2>"$work/said" || fail "restic: $(tail -n 2 "$work/said")"
	expect "what is in it" "$(ls -w 0 -m "$tmp" 2>&1)" "README.txt, agent, database.dump, etc, installation.json, kek, repositories.json"
	for f in "$core/kek:kek" "/etc/innkeeper/core.env:etc/core.env" "/etc/innkeeper/edge.env:etc/edge.env" "$agent/node.pem:agent/node.pem" "$agent/node.json:agent/node.json" "$agent/ca.crt:agent/ca.crt"; do
		if cmp -s "${f%%:*}" "$tmp/${f#*:}"; then ok "${f%%:*} came back"; else fail "${f%%:*} is not as in the backup"; fi
	done
	expect "the server's identity has" "$(ls -w 0 -m "$tmp/agent" 2>&1)" "ca.crt, node.json, node.pem"

	# The database, in another one, with the key that came with it.
	pg() { (cd / && runuser -u postgres -- "$@"); }
	pg dropdb --if-exists "$db" 2>/dev/null
	pg createdb --owner=innkeeper "$db"
	if pg pg_restore --no-owner --role=innkeeper --exit-on-error -d "$db" <"$tmp/database.dump" 2>"$work/said"; then ok "the database came back"; else fail "pg_restore: $(tail -n 2 "$work/said")"; fi
	line="SELECT string_agg(name || ' ' || id, ', ' ORDER BY id) FROM hosting_accounts"
	expect "its projects" "$(pg psql -X -q -At -d "$db" -c "$line")" "$(pg psql -X -q -At -d innkeeper -c "$line")"
	install -m 0600 -o innkeeper -g innkeeper "$tmp/kek" "$core/kek.check"
	out=$(cd / && runuser -u innkeeper -- innkeeper-core backup-access --project "$name" --key-file "$core/kek.check" --database-url "postgres:///$db?host=/run/postgresql" 2>/dev/null) || true
	rm -f "$core/kek.check"
	if [[ $out == *"RESTIC_PASSWORD='"* ]] && (
		eval "$out"
		"$restic" --no-cache snapshots
	) >/dev/null 2>&1; then ok "it opens the project's backups"; else fail "the database and the key that came back do not open the project's backups"; fi
	pg dropdb "$db"

	# Without Innkeeper, the list of repositories is enough.
	line=$(python3 -I - "$name" "$tmp/repositories.json" <<-'EOF'
		import json, sys
		for r in json.load(open(sys.argv[2]))["repositories"]:
		    if r["project"] == sys.argv[1]:
		        print(r["repository"], r["password"])
	EOF
	)
	if [[ -n $line ]] && RESTIC_REPOSITORY=${line% *} RESTIC_PASSWORD=${line##* } "$restic" --no-cache snapshots >/dev/null 2>&1; then
		ok "so does the list of repositories"
	else
		fail "the list of repositories does not open the project's backups: ${line% *}"
	fi

	for f in "$core/backup" "$state/.innkeeper/own" "$state/.innkeeper/task" "$state/.innkeeper/password" "$state/.innkeeper/s3"; do
		if [[ -e $f || -L $f ]]; then fail "$f stayed after the backup"; else ok "$f is gone"; fi
	done
	if journalctl -q -b --no-pager 2>/dev/null | grep -qF -- "$key"; then fail "the recovery key is in the journal"; else ok "the recovery key is not in the journal"; fi
	if pg pg_dump innkeeper | grep -qF -- "$key"; then fail "the recovery key is in the database"; else ok "nor in the database"; fi
	expect "the service's user" "$(systemctl show -p User --value innkeeper-backup-own.service)" innkeeper-backup
	expect "how it ended" "$(systemctl show -p Result --value innkeeper-backup-own.service)" success
	expect "its capabilities" "$(systemctl show -p CapabilityBoundingSet --value innkeeper-backup-own.service)" ""
	rm -rf -- "${work:?}"
}

case $action in
backup)
	(($# == 4)) || usage
	check_backup "$4"
	;;
backup-busy)
	(($# == 3)) || usage
	check_busy
	;;
backup-attacks)
	(($# == 5)) || usage
	[[ $4 =~ ^[a-z][a-z0-9]*$ && $5 =~ ^[0-9]+$ ]] || usage
	check_attacks "$4" "$5"
	;;
backup-neighbour)
	(($# == 5)) || usage
	[[ $4 =~ ^[a-z][a-z0-9]*$ && $5 =~ ^[0-9]+$ ]] || usage
	check_neighbour "$4" "$5"
	;;
backup-gone)
	(($# == 4)) || usage
	check_gone "$4"
	;;
backup-deleted)
	(($# == 4)) || usage
	# Also of those that are gone, such as what WHMCS has ended, as long as they can come back.
	line="SELECT DISTINCT b.account_id FROM backups b JOIN hosting_accounts a ON a.id = b.account_id JOIN backup_repositories r ON r.id = b.repository_id
		JOIN backup_places p ON p.id = r.place_id WHERE p.directory = '${4//\'/}' AND b.gone_at IS NULL AND b.state = 'succeeded' AND (a.removed_at IS NULL OR a.kept_until IS NOT NULL)"
	expect "the projects with backups in $4" "$(find "$4/projects" -mindepth 1 -maxdepth 1 -printf '%f\n' | sort | xargs)" "$(cd / && runuser -u postgres -- psql -X -q -At -d innkeeper -c "$line" | sort | xargs)"
	expect "backups of Innkeeper itself" "$(find "$4/control-plane" -mindepth 2 -maxdepth 2 -name config | wc -l)" 1
	if [[ -f $4/.innkeeper-backups ]]; then ok "$4 has its marker"; else fail "$4 has no marker"; fi
	;;
own-backup)
	(($# == 6)) || usage
	check_own "$4" "$5" "$6"
	;;
backup-place-away)
	(($# == 4)) || usage
	mv -T -- "$4" "$4.away" && mkdir -m 755 -- "$4"
	expect "$4" "$(ls -A "$4")" ""
	;;
backup-place-back)
	(($# == 4)) || usage
	# Nothing may have been written to the disk that the mount point is on.
	if rmdir -- "$4" && mv -T -- "$4.away" "$4"; then ok "$4 is back"; else fail "$4 is not empty: $(ls -lA "$4")"; fi
	;;
*) usage ;;
esac

if ((failures > 0)); then
	echo "$failures check(s) failed"
	exit 1
fi
