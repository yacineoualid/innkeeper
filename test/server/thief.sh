#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# What hostile projects and thieves do to backups (ADR-0028, decisions 8 and
# 9), for the browser test of the server checks (docs/testing.md); account.sh
# runs it for its actions. Run it as root:
#
#   thief.sh hostile-plant NAME UID SITE MARIADB_DATABASE POSTGRESQL_DATABASE
#       the project's databases get tables, columns and comments whose names
#       are commands, and SITE a file that says that it is a cache, before the
#       project is backed up
#   thief.sh hostile-check NAME UID SITE MARIADB_DATABASE POSTGRESQL_DATABASE
#       the databases, which were put back since or are copies, have them all,
#       and none of the commands was run. SITE is in the backup all the same
#   thief.sh bucket-start NAME UID
#       starts an S3 server (dist/tools/versitygw) at s3.innkeeper.test:7443,
#       with a bucket "keeps" that keeps old versions
#   thief.sh bucket-thief NAME UID
#       somebody who has the server's key deletes all that is in the bucket
#   thief.sh bucket-back NAME UID
#       its owner brings it back as it was before that
#
# The browser test has the bucket's address and key, too.
set -euo pipefail
export LC_ALL=C.UTF-8 # sort, and messages, alike on every system

state=/var/lib/ik-server-checks/s3
host=s3.innkeeper.test
port=7443
key_id=keeper
key='key-of-the-bucket-4711'
failures=0

say() { printf 'thief.sh: %s\n' "$*" >&2; }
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
	sed -n '8,24p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "thief.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage

sql() { mariadb --batch --skip-column-names --protocol=socket --user=root "$1"; }
psql_in() { (cd / && runuser -u postgres -- psql -X -q -At -v ON_ERROR_STOP=1 -p 5433 -d "$1"); }

# ran is what the commands would make.
ran=/tmp/ik-ran

plant() {
	local site=/home/$name/sites/$1
	# As the project's own programs could, whose rights are enough for it.
	sql "$2" <<-SQL
		CREATE TABLE \`x\`\`; DROP DATABASE mysql; --x\` (a INT);
		INSERT INTO \`x\`\`; DROP DATABASE mysql; --x\` VALUES (1);
		CREATE TABLE \`n
		\\! touch $ran-1
		--n\` (\`c
		\\! touch $ran-2
		--c\` INT COMMENT 'x
		\\\\! touch $ran-3
		--x') COMMENT='*/
		\\\\! touch $ran-4
		--x';
	SQL
	psql_in "$3" <<-SQL
		SET ROLE "$3";
		CREATE TABLE "x""; DROP DATABASE postgres; --" (a int);
		CREATE TABLE "n
		\\! touch $ran-5
		--" (a int);
		COMMENT ON TABLE "x""; DROP DATABASE postgres; --" IS '
		\\! touch $ran-6
		';
	SQL
	printf 'Signature: 8a477f597d28d172789f06886806bc55\n' | setpriv --reuid="$uid" --regid="$uid" --clear-groups tee "$site/CACHEDIR.TAG" >/dev/null
	ok "$2, $3 and $site have what a hostile project may plant"
}

check() {
	local site=$1 found open
	expect "hostile tables in $2" "$(sql "$2" <<<'SHOW TABLES' | grep -cE 'DROP DATABASE|touch /tmp')" 2
	expect "hostile tables in $3" "$(psql_in "$3" <<<"SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tablename ~ 'DROP DATABASE|touch /tmp'")" 2
	expect "the database that they would drop" "$(sql mysql <<<"SHOW DATABASES LIKE 'mysql'")" mysql
	# A service may have a /tmp of its own.
	found=$(find /tmp /var/tmp -name "${ran##*/}-*" 2>/dev/null | tr '\n' ' ')
	if [[ -z $found ]]; then ok "none of the commands in names was run"; else fail "commands in names were run: $found"; fi
	open=$(setpriv --reuid=innkeeper --regid=innkeeper --init-groups env -C / innkeeper-core backup-access --project "$name" 2>/dev/null) || true
	found=$(eval "$open" && /opt/innkeeper/tools/restic-0.20.0 --no-cache ls latest "/files/sites/$site/public" 2>&1 | grep -c "^/files/sites/$site/public/") || true
	if ((found > 0)); then ok "the backup has $site, which says that it is a cache"; else fail "a file that says so keeps $site out of the backup"; fi
}

ask() { S3_URL="https://$host:$port/keeps" S3_KEY_ID=$key_id S3_KEY=$key python3 -I "$(dirname "$0")/s3.py" "$@"; }

start_bucket() {
	local ca=/var/lib/ik-server-checks/mail tools i # mail.sh made the CA, which the server trusts
	tools=$(cd "$(dirname "$0")/../.." && pwd)/dist/tools
	if systemctl is-active -q ik-s3; then
		say "the S3 server already runs"
		return
	fi
	install -d -m 700 "$state"
	install -d "$state/files" "$state/versions"
	install -m 755 "$tools/versitygw" "$state/versitygw" # the server may lose the tools' folder
	# SELinux lets systemd start no program that is labelled as data.
	if selinuxenabled 2>/dev/null; then chcon -t bin_t "$state/versitygw"; fi
	openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -subj "/CN=$host" -keyout "$state/key.pem" -out "$state/s3.csr" 2>/dev/null
	openssl x509 -req -in "$state/s3.csr" -CA "$ca/ca.pem" -CAkey "$ca/ca.key" -CAcreateserial -days 30 \
		-extfile <(printf 'subjectAltName=DNS:%s\n' "$host") -out "$state/cert.pem" 2>/dev/null
	if ! grep -q " $host" /etc/hosts; then
		echo "127.0.0.1 $host" >>/etc/hosts
		sleep 6 # a Go program looks every five seconds whether that file changed
	fi
	systemd-run --quiet --collect --unit=ik-s3 -p Restart=no --setenv="ROOT_ACCESS_KEY=$key_id" --setenv="ROOT_SECRET_KEY=$key" \
		"$state/versitygw" --port "127.0.0.1:$port" --cert "$state/cert.pem" --key "$state/key.pem" \
		posix --versioning-dir "$state/versions" "$state/files"
	for ((i = 0; i < 50; i++)); do
		if ask make 2>/dev/null; then
			ok "a bucket that keeps old versions, at $host:$port"
			return
		fi
		sleep 0.2
	done
	fail "the S3 server does not answer: $(journalctl -u ik-s3 -n 5 -o cat --no-pager)"
}

case $action in
hostile-plant)
	(($# == 6)) || usage
	plant "$4" "$5" "$6"
	;;
hostile-check)
	(($# == 6)) || usage
	check "$4" "$5" "$6"
	;;
bucket-start)
	start_bucket
	;;
bucket-thief)
	# A new place gets a backup of Innkeeper itself at once, beside the project's.
	n=0 still=0
	for ((i = 0; i < 90 && still < 5; i++)); do
		sleep 1
		was=$n n=$(ask count)
		if [[ $n == "$was" && $(systemctl show -p ActiveState --value innkeeper-backup-own.service) == inactive ]]; then still=$((still + 1)); else still=0; fi
	done
	if ((n >= 5)); then ok "the bucket has $n files"; else fail "the bucket has only $n files"; fi
	# Its times are whole seconds.
	sleep 2
	date +%s >"$state/before"
	sleep 1
	ask empty
	expect "files in the bucket, after a thief" "$(ask count)" 0
	echo "$n" >"$state/count"
	;;
bucket-back)
	ask back-to "$(cat "$state/before")"
	expect "files in the bucket, as it was before" "$(ask count)" "$(cat "$state/count")"
	;;
*) usage ;;
esac
if ((failures > 0)); then
	printf '%d check(s) failed\n' "$failures"
	exit 1
fi
