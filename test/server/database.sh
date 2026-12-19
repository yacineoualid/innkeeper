#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks a hosting account's databases on the server, for the browser test
# of the server checks (docs/testing.md); account.sh runs it for its
# database actions. Run it as root, after `server.sh pebble`:
#
#   database.sh mariadb NAME UID SITE DOMAIN DB USER PASSWORD
#       MariaDB as Innkeeper installs it (ADR-0023), and the account's PHP
#       site writing to its database over the socket and loopback
#   database.sh mariadb-attacks NAME UID DB USER PASSWORD OTHER OTHER_DB
#       the account's user against another account's database, the server's
#       files and its own limits
#   database.sh mariadb-gone NAME UID
#       no database or user of the account is left
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail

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
	sed -n '9,18p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "database.sh: run me as root" >&2
	exit 2
}
(($# >= 2)) || usage
action=$1 name=$2
[[ $name =~ ^[a-z][a-z0-9]*$ ]] || usage

# root_sql SQL: run statements as MariaDB's root, over the socket.
root_sql() { mariadb --batch --raw --skip-column-names --protocol=socket --user=root -e "$1" 2>&1; }

# as_account CMD...: run a command as the account, as its processes would.
as_account() {
	(cd / && exec setpriv --reuid="$uid" --regid="$uid" --clear-groups \
		env -i PATH=/usr/bin:/bin "HOME=/home/$name" "$@")
}

# user_sql HOST SQL: run statements as the account's database user, from
# one of the account's processes; HOST is "" for the socket.
user_sql() {
	local host=$1 sql=$2
	local args=(--batch --skip-column-names "--user=$db_user" "--password=$db_password" -e "$sql")
	if [[ -n $host ]]; then args+=(--protocol=tcp "--host=$host"); else args+=(--protocol=socket); fi
	as_account mariadb "${args[@]}" 2>&1
}

check_names() {
	local v
	for v in "$@"; do
		[[ $v =~ ^[A-Za-z0-9_]+$ ]] || {
			echo "database.sh: $v is not a name or a generated password" >&2
			exit 2
		}
	done
}

# check_mariadb SITE DOMAIN: the server as Innkeeper set it up, and the PHP
# site using its database.
check_mariadb() {
	local site=$1 domain=$2 pub out listen
	expect "MariaDB's series" "$(mariadbd --version 2>&1 | grep -oE 'Ver [0-9]+\.[0-9]+' | cut -d' ' -f2)" 11.4
	if [[ -f /etc/apt/sources.list.d/innkeeper-mariadb.sources ]]; then
		expect "the package's origin" "$(apt-cache policy mariadb-server | grep -m1 -oE 'deb\.mariadb\.org/11\.4' || true)" deb.mariadb.org/11.4
	else
		expect "the package's vendor" "$(rpm -q --qf '%{VENDOR}' MariaDB-server 2>&1)" "MariaDB Foundation"
	fi
	expect "mariadb.service" "$(systemctl is-active mariadb.service 2>&1)" active
	# On loopback only (ADR-0023, decision 2).
	listen=$(ss -Hltn 'sport = :3306' | awk '{print $4}' | sort -u | tr '\n' ' ')
	expect "MariaDB listens on" "${listen% }" "127.0.0.1:3306"
	expect "settings" "$(root_sql 'SELECT @@secure_file_priv, @@local_infile + 0, @@skip_name_resolve + 0, @@have_symlink, @@bind_address' | tr '\t' ' ')" \
		"/var/lib/mysql-files/ 0 1 DISABLED 127.0.0.1"
	expect "root over the socket" "$(root_sql 'SELECT CURRENT_USER()')" "root@localhost"
	out=$(mariadb --protocol=tcp --host=127.0.0.1 --user=root -e 'SELECT 1' 2>&1 || true)
	if [[ $out == *"Access denied"* ]]; then ok "root over TCP without a password: refused"; else fail "root over TCP: $out"; fi
	expect "anonymous users" "$(root_sql "SELECT COUNT(*) FROM mysql.global_priv WHERE User = ''")" 0
	expect "the test database" "$(root_sql "SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name = 'test'")" 0
	expect "$db_user's hosts" "$(root_sql "SELECT GROUP_CONCAT(Host ORDER BY Host) FROM mysql.global_priv WHERE User = '$db_user'")" "127.0.0.1,localhost"
	# Grants name the database escaped, so _ matches only _.
	expect "$db_user's grants" "$(root_sql "SELECT GROUP_CONCAT(DISTINCT Db) FROM mysql.db WHERE User = '$db_user'")" "${db//_/\\_}"

	pub=/home/$name/sites/$site/public
	as_account sh -c "cat >'$pub/dbcheck.php'" <<-PHP || {
		<?php
		header('Content-Type: text/plain');
		foreach (['socket' => 'mysql:host=localhost;dbname=$db', 'tcp' => 'mysql:host=127.0.0.1;port=3306;dbname=$db'] as \$k => \$dsn) {
		    try {
		        \$p = new PDO(\$dsn, '$db_user', '$db_password', [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION]);
		        \$p->exec('CREATE TABLE IF NOT EXISTS ik_check (n int)');
		        \$p->exec('INSERT INTO ik_check VALUES (1)');
		        echo "\$k=" . \$p->query('SELECT COUNT(*) FROM ik_check')->fetchColumn() . "\n";
		    } catch (Throwable \$e) {
		        echo "\$k=error " . \$e->getMessage() . "\n";
		    }
		}
	PHP
		fail "the account could not write dbcheck.php"
		return
	}
	out=$(curl -sS --noproxy '*' --cacert "$pebble_root" -f --max-time 30 --retry 10 --retry-delay 2 --retry-all-errors "https://$domain/dbcheck.php" 2>&1) || true
	if [[ $out == *"socket=1"* && $out == *"tcp=2"* ]]; then
		ok "the PHP site wrote to $db over the socket and loopback"
	else
		fail "the PHP site and $db: $out"
	fi
	rm -f "$pub/dbcheck.php"
	expect "rows written" "$(root_sql "SELECT COUNT(*) FROM \`$db\`.ik_check")" 2
}

# check_mariadb_attacks OTHER OTHER_DB: the account's user against another
# account's database and the server.
check_mariadb_attacks() {
	local other=$1 other_db=$2 out i
	# The trap of ADR-0023's lab: written plainly, a grant on the account's
	# database would match the other's name.
	expect "'$other_db' LIKE '$db' (the trap is armed)" "$(root_sql "SELECT '$other_db' LIKE '$db'")" 1
	root_sql "CREATE TABLE IF NOT EXISTS \`$other_db\`.secret (s text); DELETE FROM \`$other_db\`.secret; INSERT INTO \`$other_db\`.secret VALUES ('other-secret')" >/dev/null
	expect "control: root reads $other's secret" "$(root_sql "SELECT s FROM \`$other_db\`.secret")" other-secret
	for host in "" 127.0.0.1; do
		out=$(user_sql "$host" "SELECT s FROM \`$other_db\`.secret" || true)
		if [[ $out == *"other-secret"* ]]; then fail "$db_user read $other_db ${host:-over the socket}"; else ok "$db_user cannot read $other_db ${host:-over the socket}"; fi
	done
	out=$(user_sql "" "SHOW DATABASES" || true)
	if [[ $out == *"$other_db"* || $out == *mysql* ]]; then fail "SHOW DATABASES lists: $out"; else ok "SHOW DATABASES lists only $db"; fi
	for sql in "SELECT COUNT(*) FROM mysql.global_priv" "CREATE DATABASE \`${name}_more\`" \
		"SELECT 1 INTO OUTFILE '/tmp/ik-dbcheck'" "LOAD DATA LOCAL INFILE '/etc/passwd' INTO TABLE \`$db\`.ik_check" \
		"GRANT SELECT ON \`$db\`.* TO '${other}_db'@'localhost'"; do
		out=$(user_sql "" "$sql" || true)
		if [[ $out == *ERROR* ]]; then ok "refused: $sql"; else fail "$sql: $out"; fi
	done
	expect "LOAD_FILE('/etc/passwd')" "$(user_sql "" "SELECT LOAD_FILE('/etc/passwd') IS NULL")" 1
	# The connection limit: 20 sessions, then a refusal.
	for ((i = 0; i < 20; i++)); do user_sql "" "SELECT SLEEP(8)" >/dev/null & done
	sleep 3
	out=$(user_sql "" "SELECT 1" || true)
	if [[ $out == *max_user_connections* ]]; then ok "the 21st connection is refused"; else fail "the 21st connection: $out"; fi
	wait
}

# check_gone: nothing of the account is left in MariaDB.
check_gone() {
	local dbs users
	dbs=$(root_sql "SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name LIKE '${name}\\_%'")
	users=$(root_sql "SELECT COUNT(*) FROM mysql.global_priv WHERE User LIKE '${name}\\_%'")
	expect "$name's databases" "$dbs" 0
	expect "$name's users" "$users" 0
}

case $action in
mariadb)
	(($# == 8)) || usage
	uid=$3 db=$6 db_user=$7 db_password=$8
	check_names "$uid" "$db" "$db_user" "$db_password"
	[[ -s $pebble_root ]] || {
		fail "no Pebble root at $pebble_root: run server.sh pebble first"
		exit 1
	}
	check_mariadb "$4" "$5"
	;;
mariadb-attacks)
	(($# == 8)) || usage
	uid=$3 db=$4 db_user=$5 db_password=$6
	check_names "$uid" "$db" "$db_user" "$db_password" "$7" "$8"
	check_mariadb_attacks "$7" "$8"
	;;
mariadb-gone)
	(($# == 3)) || usage
	check_gone
	;;
*) usage ;;
esac

if ((failures > 0)); then
	printf '%d check(s) failed.\n' "$failures"
	exit 1
fi
