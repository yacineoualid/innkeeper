#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# What it takes to back projects up every hour (see README.md).
#
#   hourly.sh PLACE PROJECTS FILES
#
# PLACE is a folder, bucket or server. RESTIC, S3 (versitygw), REST (rest-server)
# and LINE (cmd/line) are the programs; WORK is an empty folder on a real disk.
set -euo pipefail
place=$1 projects=$2 files=$3
work=${WORK:?} restic=${RESTIC:?}
export RESTIC_PASSWORD=x RESTIC_CACHE_DIR=$work/cache HOME=$work TMPDIR=$work
export AWS_ACCESS_KEY_ID=ik AWS_SECRET_ACCESS_KEY=secretsecret
programs=()
mkdir -p "$work"
trap 'for p in "${programs[@]}"; do kill "$p" 2>/dev/null || true; done' EXIT

case $place in
folder) base=$work/there ;;
bucket)
	mkdir -p "$work/s3"
	ROOT_ACCESS_KEY=ik ROOT_SECRET_KEY=secretsecret "${S3:?}" --port 127.0.0.1:21091 --access-log "$work/asked" posix "$work/s3" >"$work/s3.log" 2>&1 &
	programs+=($!)
	"${LINE:?}" --listen 127.0.0.1:21090 --to 127.0.0.1:21091 --trip "${TRIP:-20ms}" &
	programs+=($!)
	for _ in $(seq 50); do curl -s -o /dev/null http://127.0.0.1:21091/ && break; sleep 0.2; done
	curl -sS --aws-sigv4 aws:amz:us-east-1:s3 --user ik:secretsecret -X PUT http://127.0.0.1:21091/bucket
	base=s3:http://127.0.0.1:21090/bucket
	;;
server)
	mkdir -p "$work/rest"
	"${REST:?}" --listen 127.0.0.1:21091 --path "$work/rest" --no-auth --append-only --log "$work/asked" >"$work/rest.log" 2>&1 &
	programs+=($!)
	"${LINE:?}" --listen 127.0.0.1:21090 --to 127.0.0.1:21091 --trip "${TRIP:-20ms}" &
	programs+=($!)
	sleep 1
	base=rest:http://127.0.0.1:21090
	;;
*) echo "a folder, a bucket or a server" >&2; exit 2 ;;
esac

# A project: small files as those of WordPress, and some larger ones as its pictures.
python3 -I - "$work/homes" "$projects" "$files" <<'PY'
import os, random, sys
base, projects, files = sys.argv[1], int(sys.argv[2]), int(sys.argv[3])
r = random.Random(5)
words = [b"<?php function ", b"return $this->", b"if (isset(", b"echo esc_html(", b"foreach ($items as $item) "]
for p in range(projects):
    for i in range(files):
        d = f"{base}/p{p}/wp-content/d{i % 200}"
        os.makedirs(d, exist_ok=True)
        with open(f"{d}/f{i}", "wb") as f:
            if i % 20 == 0:
                f.write(r.randbytes(r.randrange(60_000, 300_000)))
            else:
                f.write(b"".join(r.choice(words) + b"%d;\n" % r.randrange(10**9) for _ in range(r.randrange(20, 500))))
    with open(f"{base}/p{p}/database.sql", "wb") as f:
        for i in range(60_000):
            f.write(b"INSERT INTO posts VALUES (%d, '%d', 'publish');\n" % (i, r.randrange(10**12)))
PY
echo "$projects projects, each with $files files and $(du -sm "$work/homes/p0" | cut -f1) MB, to a $place"

asked() { [ -f "$work/asked" ] && wc -l <"$work/asked" || echo 0; }
on() { RESTIC_REPOSITORY=$base/p$1 "$restic" "${@:2}"; }
save() { on "$1" backup --quiet --host "p$1" --group-by host "${@:2}" "$work/homes/p$1"; }
# As the agent does it at night: two passes, the first one's backup goes, old ones go, how large it is.
night() {
	save "$1" --tag first
	save "$1" --tag ours
	# A server that takes new ones only refuses these two.
	on "$1" forget --quiet --group-by '' --tag first --unsafe-allow-remove-all 2>/dev/null || true
	on "$1" forget --quiet --group-by '' --tag ours --keep-within 7d --keep-within-weekly 28d --keep-within-monthly 6m 2>/dev/null || true
	on "$1" stats --mode raw-data --quiet >/dev/null
}
hour() { save "$1" --tag ours --skip-if-unchanged; }
change() {
	for i in $(seq 1 40); do head -c 20000 /dev/urandom >"$work/homes/p$1/wp-content/d$i/new-$RANDOM"; done
	printf "INSERT INTO posts VALUES (0, 'new %s', 'publish');\n" "$RANDOM" "$RANDOM" >>"$work/homes/p$1/database.sql"
}
measure() { # WHAT AT-ONCE COMMAND
	local a b c d
	a=$(asked) b=$(date +%s%N) c=$(cut -d' ' -f14-17 /proc/$$/stat)
	export -f night hour save on; export base work restic
	seq 0 $((projects - 1)) | xargs -P "$2" -I{} bash -c "set -euo pipefail; $3 {}"
	d=$(cut -d' ' -f14-17 /proc/$$/stat)
	python3 -I -c '
import sys
a, b, t0, t1, n = map(int, sys.argv[2:7]); c = list(map(int, sys.argv[7].split())); d = list(map(int, sys.argv[8].split()))
print(f"  {sys.argv[1]:<44} {(t1 - t0) / 1e9 / n:6.2f} s each, {(sum(d) - sum(c)) / 100 / n:5.2f} s of a processor, {(b - a) / n:5.1f} requests")' "$1" "$a" "$(asked)" "$b" "$(date +%s%N)" "$projects" "$c" "$d"
}

for p in $(seq 0 $((projects - 1))); do on "$p" init --quiet; done
measure "the first backup" 1 save
measure "nothing changed, as at night" 1 night
measure "nothing changed, one pass" 1 hour
measure "nothing changed, one pass, four at once" 4 hour
for p in $(seq 0 $((projects - 1))); do change "$p"; done
measure "40 files and the database changed, one pass" 1 hour
for p in $(seq 0 $((projects - 1))); do change "$p"; done
measure "the same, as at night" 1 night
