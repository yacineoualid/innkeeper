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
#   database.sh postgres NAME UID SITE DOMAIN DB USER PASSWORD
#       the sites' PostgreSQL cluster as Innkeeper sets it up, and the PHP
#       site writing to its database over the socket and loopback
#   database.sh postgres-attacks NAME UID DB USER PASSWORD OTHER_DB
#       the account's user against another account's database, the
#       control plane's cluster, the server's files and its own limits
#   database.sh tools NAME UID URL DB ENGINE
#       the database tool's sign-on through the edge with URL, the panel's
#       link with the ticket after its #, as a temporary user on DB, and
#       how the tools run; ENGINE is mariadb or postgres
#   database.sh tool-users NAME UID
#       prints how many temporary users of phpMyAdmin MariaDB has
#   database.sh databases-gone NAME UID
#       no database or user of the account is left, in either engine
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
	sed -n '8,27p' "$0" >&2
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
	# PHP's command line in the cage, as workers and scheduled jobs have it.
	# Its error output is apart: extensions such as snmp write there on their own.
	local php='' errors
	for php in /usr/bin/php[0-9].[0-9] /opt/remi/php[0-9][0-9]/root/usr/bin/php; do [[ ! -x $php ]] || break; done
	if [[ -x $php ]]; then
		errors=$(mktemp)
		out=$(cd / && as_account /usr/libexec/innkeeper/ik-cage -- "$php" -r "echo (new PDO('mysql:host=localhost;dbname=$db', '$db_user', '$db_password'))->query('SELECT COUNT(*) FROM ik_check')->fetchColumn();" 2>"$errors") || true
		[[ $out == 2 ]] || tail -n 5 "$errors"
		rm -f "$errors"
		expect "PHP's command line reaches it as localhost" "$out" 2
	else
		printf "skip  PHP's command line: it is not installed yet\n"
	fi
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

# root_psql SQL: run statements as postgres in the sites' cluster.
root_psql() { (cd / && runuser -u postgres -- psql -X -q -At -v ON_ERROR_STOP=1 -p 5433 -d "${2:-postgres}" -c "$1" 2>&1); }

# pg_user_sql HOST DB SQL: run statements as the account's database user,
# from one of the account's processes; HOST is the socket's directory or
# an address.
pg_user_sql() {
	as_account "PGPASSWORD=$db_password" psql -X -q -At -v ON_ERROR_STOP=1 -h "$1" -p 5433 -U "$db_user" -d "$2" -c "$3" 2>&1
}

# check_postgres SITE DOMAIN: the sites' cluster as Innkeeper set it up,
# and the PHP site using its database.
check_postgres() {
	local site=$1 domain=$2 pub out listen unit=postgresql@16-sites.service
	[[ -f /etc/systemd/system/postgresql-sites.service ]] && unit=postgresql-sites.service
	expect "$unit" "$(systemctl is-active "$unit" 2>&1)" active
	expect "the sites' cluster's major version" "$(root_psql 'SHOW server_version_num' | cut -c1-2)" 16
	# On loopback only (ADR-0023, decision 2).
	listen=$(ss -Hltn 'sport = :5433' | awk '{print $4}' | sort -u | grep -vE '^(127\.0\.0\.1|\[::1\]):5433$' || true)
	expect "addresses other than loopback" "${listen:-none}" none
	expect "password_encryption" "$(root_psql 'SHOW password_encryption')" scram-sha-256
	expect "PUBLIC's grants on postgres and template1" \
		"$(root_psql "SELECT COUNT(*) FROM pg_database d CROSS JOIN LATERAL aclexplode(d.datacl) a WHERE a.grantee = 0 AND d.datname IN ('postgres', 'template1')")" 0
	expect "$db's owner" "$(root_psql "SELECT pg_get_userbyid(datdba) || ' ' || (SELECT rolcanlogin FROM pg_roles WHERE rolname = '$db') FROM pg_database WHERE datname = '$db'")" "$db false"
	expect "$db_user" "$(root_psql "SELECT rolcanlogin || ' ' || rolconnlimit || ' ' || (rolsuper OR rolcreatedb OR rolcreaterole) FROM pg_roles WHERE rolname = '$db_user'")" "true 20 false"
	out=$(as_account "PGPASSWORD=$db_password" psql -X -At -h /run/postgresql -p 5432 -U "$db_user" -d postgres -c 'SELECT 1' 2>&1 || true)
	if [[ $out == *FATAL* ]]; then ok "the control plane's cluster refuses $db_user"; else fail "the control plane's cluster: $out"; fi

	pub=/home/$name/sites/$site/public
	as_account sh -c "cat >'$pub/pgcheck.php'" <<-PHP || {
		<?php
		header('Content-Type: text/plain');
		foreach (['socket' => 'pgsql:host=/run/postgresql;port=5433;dbname=$db', 'tcp' => 'pgsql:host=127.0.0.1;port=5433;dbname=$db'] as \$k => \$dsn) {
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
		fail "the account could not write pgcheck.php"
		return
	}
	out=$(curl -sS --noproxy '*' --cacert "$pebble_root" -f --max-time 30 --retry 10 --retry-delay 2 --retry-all-errors "https://$domain/pgcheck.php" 2>&1) || true
	if [[ $out == *"socket=1"* && $out == *"tcp=2"* ]]; then
		ok "the PHP site wrote to $db over the socket and loopback"
	else
		fail "the PHP site and $db: $out"
	fi
	rm -f "$pub/pgcheck.php"
	# The user's sessions become the database's owner, so what it makes is
	# the database's.
	expect "ik_check's owner" "$(root_psql "SELECT tableowner || ' ' || (SELECT COUNT(*) FROM ik_check) FROM pg_tables WHERE tablename = 'ik_check'" "$db")" "$db 2"
}

# check_postgres_attacks OTHER_DB: the account's user against another
# account's database and the server.
check_postgres_attacks() {
	local other_db=$1 out i sql
	root_psql "CREATE TABLE IF NOT EXISTS secret (s text); DELETE FROM secret; INSERT INTO secret VALUES ('other-secret')" "$other_db" >/dev/null
	expect "control: postgres reads $other_db's secret" "$(root_psql 'SELECT s FROM secret' "$other_db")" other-secret
	for host in /run/postgresql 127.0.0.1; do
		for target in "$other_db" postgres template1; do
			out=$(pg_user_sql "$host" "$target" "SELECT 1" || true)
			if [[ $out == *FATAL* ]]; then ok "$db_user cannot connect to $target ($host)"; else fail "$db_user connected to $target ($host): $out"; fi
		done
	done
	for sql in "SET ROLE \"$other_db\"" "SET ROLE postgres" "COPY (SELECT 1) TO '/tmp/ik-pgcheck'" \
		"COPY ik_check FROM PROGRAM 'id'" "SELECT pg_read_file('/etc/passwd')" "CREATE DATABASE \"${name}_more\"" \
		"CREATE ROLE \"${name}_more\"" "ALTER ROLE \"$db_user\" SUPERUSER" "ALTER ROLE \"$db_user\" CONNECTION LIMIT -1"; do
		out=$(pg_user_sql /run/postgresql "$db" "$sql" || true)
		if [[ $out == *ERROR* ]]; then ok "refused: $sql"; else fail "$sql: $out"; fi
	done
	# A known gap (ADR-0023): the catalogue lists every database's name.
	out=$(pg_user_sql /run/postgresql "$db" "SELECT COUNT(*) FROM pg_database WHERE datname = '$other_db'" || true)
	ok "known gap: $db_user sees $other_db's name in pg_database ($out)"
	# The connection limit: 20 sessions, then a refusal.
	for ((i = 0; i < 20; i++)); do pg_user_sql /run/postgresql "$db" "SELECT pg_sleep(8)" >/dev/null & done
	sleep 3
	out=$(pg_user_sql /run/postgresql "$db" "SELECT 1" || true)
	if [[ $out == *"too many connections"* ]]; then ok "the 21st connection is refused"; else fail "the 21st connection: $out"; fi
	wait
}

# tool_curl JAR ARGS...: a request to the database tools' host, through
# the edge, keeping cookies in JAR as a browser would.
tool_curl() {
	local jar=$1
	shift
	curl -sS --noproxy '*' --cacert "$pebble_root" --max-time 30 -c "$jar" -b "$jar" "$@" 2>&1
}

# tool_status JAR URL [ARGS...]: the HTTP status of a request to the tools.
tool_status() {
	local jar=$1 url=$2
	shift 2
	tool_curl "$jar" -o /dev/null -w '%{http_code}' "$@" "$url"
}

# check_owner: a view made in phpMyAdmin keeps working once its temporary
# user is gone, as the database's owner takes it over (ADR-0028, decision 8).
check_owner() {
	local old="'ik_tmp_1700000000_00000000000000aa'@'localhost'" owner="ik_own_$db" i out
	expect "$owner is locked" "$(root_sql "SELECT JSON_VALUE(Priv, '$.account_locked') FROM mysql.global_priv WHERE User = '$owner'")" 1
	expect "$owner's grants" "$(root_sql "SELECT GROUP_CONCAT(Db) FROM mysql.db WHERE User = '$owner'")" "${db//_/\\_}"
	out=$(mariadb --user="$owner" -e 'SELECT 1' 2>&1 || true)
	if [[ $out == *"ERROR 1698"* || $out == *"ERROR 1045"* || $out == *"ERROR 4151"* ]]; then ok "nobody signs in as $owner"; else fail "signing in as $owner: $out"; fi
	# One whose hour ended long ago: the agent looks every minute.
	out=$(root_sql "CREATE USER $old; GRANT ALL PRIVILEGES ON \`${db//_/\\_}\`.* TO $old; CREATE OR REPLACE DEFINER=$old VIEW \`$db\`.ik_view AS SELECT 'still here' AS v")
	[[ -z $out ]] || fail "make a view as a tool's user: $out"
	for ((i = 0; i < 80; i++)); do
		[[ $(root_sql "SELECT COUNT(*) FROM mysql.global_priv WHERE User = 'ik_tmp_1700000000_00000000000000aa'") == 0 ]] && break
		sleep 1
	done
	expect "the view's owner once its maker is gone" "$(root_sql "SELECT DEFINER FROM information_schema.VIEWS WHERE TABLE_SCHEMA = '$db' AND TABLE_NAME = 'ik_view'")" "$owner@localhost"
	expect "the view" "$(root_sql "SELECT v FROM \`$db\`.ik_view")" "still here"
	root_sql "DROP VIEW \`$db\`.ik_view"
}

# check_tools URL ENGINE: the tool's sign-on through the edge, as the
# panel's new tab walks it (ADR-0023, decision 7), and how the tools run.
check_tools() {
	local url=$1 engine=$2 host tool ticket page base want out code tmp signed fresh p sum
	local tools=/usr/share/innkeeper/dbtools data=/var/lib/innkeeper/dbtools unit=innkeeper-php-innkeeper-dbtools.service
	if [[ ! $url =~ ^https://(db\.[0-9]+-[0-9]+-[0-9]+-[0-9]+\.sslip\.io)/(phpmyadmin|adminer)/signon\.php#([A-Za-z0-9_-]{43})$ ]]; then
		fail "the tool's URL: $url"
		return
	fi
	host=${BASH_REMATCH[1]} tool=${BASH_REMATCH[2]} ticket=${BASH_REMATCH[3]}
	page=https://$host/$tool/signon.php base=https://$host/$tool
	want=phpmyadmin
	[[ $engine == postgres ]] && want=adminer
	expect "$engine's tool" "$tool" "$want"
	signed=$(mktemp) fresh=$(mktemp)

	# The page the panel's tab opens: its script posts the ticket from the
	# URL's #, which the browser never sent. The edge may still be getting
	# the host's certificate.
	out=$(tool_curl "$fresh" -D - -f --retry 10 --retry-delay 3 --retry-all-errors "$page")
	if [[ $out == *innkeeper-signon.js* ]]; then ok "the sign-on page"; else fail "the sign-on page: ${out:0:300}"; fi
	if [[ ${out,,} == *"content-security-policy: default-src 'none'; script-src 'self';"* ]]; then
		ok "the sign-on page's CSP"
	else
		fail "the sign-on page's CSP: $(grep -i '^content-security-policy' <<<"$out")"
	fi

	# The ticket signs in once, as a temporary user, to the account's
	# databases of the engine.
	out=$(tool_curl "$signed" -L -d "ticket=$ticket" -w '\n%{http_code} %{url_effective}' "$page")
	code=${out##*$'\n'}
	tmp=$(grep -oE 'ik_tmp_[0-9]{10}_[0-9a-f]{16}' <<<"$out" | head -1 || true)
	if [[ $code == "200 "* && -n $tmp && $out == *"$db"* ]]; then
		ok "the ticket signed in to $db as $tmp"
	else
		fail "the ticket: $code, ${tmp:-no temporary user}: $(tail -c 300 <<<"${out%$'\n'*}")"
	fi
	sum=$(printf %s "$ticket" | sha256sum | cut -d' ' -f1)
	if [[ ! -e /run/innkeeper/dbtools/tickets/$sum ]]; then ok "the tool took the ticket's file"; else fail "the ticket's file stayed"; fi
	expect "the ticket a second time" "$(tool_status "$fresh" "$page" -d "ticket=$ticket")" 403
	if [[ -n $tmp ]]; then
		if [[ $engine == postgres ]]; then
			expect "$tmp's roles" "$(root_psql "SELECT string_agg(r.rolname, ',' ORDER BY r.rolname) FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.roleid JOIN pg_roles u ON u.oid = m.member WHERE u.rolname = '$tmp'")" "$db"
			expect "$tmp's expiry and limit" "$(root_psql "SELECT rolvaliduntil BETWEEN now() + interval '50 minutes' AND now() + interval '1 hour', rolconnlimit FROM pg_roles WHERE rolname = '$tmp'")" "t|10"
		else
			expect "$tmp's hosts" "$(root_sql "SELECT GROUP_CONCAT(Host) FROM mysql.global_priv WHERE User = '$tmp'")" localhost
			expect "$tmp's grants" "$(root_sql "SELECT GROUP_CONCAT(DISTINCT Db) FROM mysql.db WHERE User = '$tmp'")" "${db//_/\\_}"
			expect "$tmp's connection limit" "$(root_sql "SELECT max_user_connections FROM mysql.user WHERE User = '$tmp'")" 10
		fi
	fi

	[[ $engine == mariadb ]] && check_owner

	# What only the tool includes is never served, and nothing works
	# without a sign-on.
	if [[ $tool == phpmyadmin ]]; then
		for p in config.inc.php libraries/classes/Config.php vendor/autoload.php composer.json .innkeeper-release; do
			expect "$tool/$p" "$(tool_status "$fresh" "$base/$p")" 403
		done
		expect "$tool/setup/" "$(tool_status "$fresh" "$base/setup/")" 404
		expect "$tool without a sign-on" "$(tool_status "$fresh" "$base/index.php")" 302
	else
		for p in adminer.php innkeeper.php .innkeeper-release; do
			expect "$tool/$p" "$(tool_status "$fresh" "$base/$p")" 403
		done
		out=$(tool_curl "$fresh" "$base/")
		if [[ $out == *"Open Adminer from Innkeeper's panel"* && $out != *ik_tmp_* ]]; then
			ok "$tool without a sign-on shows no login form"
		else
			fail "$tool without a sign-on: $(grep -m1 -o '<title>[^<]*' <<<"$out")"
		fi
		expect "$tool as $tmp without its session" "$(tool_status "$fresh" "$base/?pgsql=127.0.0.1:5433&username=$tmp&db=$db")" 403
		# Signed in, the tool reaches no other server, driver or user.
		expect "$tool to the control plane's cluster" "$(tool_status "$signed" "$base/?pgsql=127.0.0.1:5432&username=$tmp")" 403
		expect "$tool to MariaDB" "$(tool_status "$signed" "$base/?server=localhost&username=$tmp")" 403
		expect "$tool as postgres" "$(tool_status "$signed" "$base/?pgsql=127.0.0.1:5433&username=postgres")" 403
	fi

	# The tools run as their own user, away from accounts' homes, from
	# pinned releases that only root can change.
	expect "the tools' PHP user" "$(systemctl show -p User --value "$unit")" innkeeper-dbtools
	expect "the tools' PHP ProtectHome" "$(systemctl show -p ProtectHome --value "$unit")" yes
	expect "innkeeper-dbtools's groups" "$(id -nG innkeeper-dbtools)" innkeeper-dbtools
	out=$(setpriv --reuid="$(id -u innkeeper-dbtools)" --regid="$(id -g innkeeper-dbtools)" --init-groups ls "/home/$name" 2>&1) || true
	if [[ $out == *"Permission denied"* ]]; then ok "innkeeper-dbtools cannot read /home/$name"; else fail "innkeeper-dbtools reads /home/$name: $out"; fi
	expect "$tools/$tool" "$(stat -c '%a %U %G' "$tools/$tool")" "755 root root"
	expect "$tools/phpmyadmin/config.inc.php" "$(stat -c '%a %U %G' "$tools/phpmyadmin/config.inc.php")" "640 root innkeeper-dbtools"
	expect "$data" "$(stat -c '%a %U %G' "$data")" "711 root root"
	expect "$data/phpmyadmin-secret" "$(stat -c '%a %U %G' "$data/phpmyadmin-secret")" "600 root root"
	expect "$data/sessions" "$(stat -c '%a %U %G' "$data/sessions")" "700 innkeeper-dbtools innkeeper-dbtools"
	expect "/run/innkeeper/dbtools/tickets" "$(stat -c '%a %U %G' /run/innkeeper/dbtools/tickets)" "700 innkeeper-dbtools innkeeper-dbtools"
	expect "phpMyAdmin's release" "$(cut -d' ' -f1 "$tools/phpmyadmin/.innkeeper-release")" 5.2.3
	expect "Adminer's release" "$(cut -d' ' -f1 "$tools/adminer/.innkeeper-release")" 6.3.3
	if [[ ! -e $tools/phpmyadmin/setup ]]; then ok "phpMyAdmin's setup pages are not installed"; else fail "phpMyAdmin's setup pages are installed"; fi
	rm -f "$signed" "$fresh"
}

# check_gone: nothing of the account is left in either engine.
check_gone() {
	if command -v mariadb >/dev/null && systemctl is-active -q mariadb.service; then
		expect "$name's MariaDB databases" "$(root_sql "SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name LIKE '${name}\\_%'")" 0
		expect "$name's MariaDB users" "$(root_sql "SELECT COUNT(*) FROM mysql.global_priv WHERE User LIKE '${name}\\_%' OR User LIKE 'ik\\_own\\_${name}\\_%'")" 0
	fi
	if [[ -f /var/lib/postgresql/16/sites/PG_VERSION || -f /var/lib/pgsql/sites/PG_VERSION ]]; then
		expect "$name's PostgreSQL databases" "$(root_psql "SELECT COUNT(*) FROM pg_database WHERE datname LIKE '${name}\\_%'")" 0
		expect "$name's PostgreSQL roles" "$(root_psql "SELECT COUNT(*) FROM pg_roles WHERE rolname LIKE '${name}\\_%'")" 0
	fi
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
postgres)
	(($# == 8)) || usage
	uid=$3 db=$6 db_user=$7 db_password=$8
	check_names "$uid" "$db" "$db_user" "$db_password"
	[[ -s $pebble_root ]] || {
		fail "no Pebble root at $pebble_root: run server.sh pebble first"
		exit 1
	}
	check_postgres "$4" "$5"
	;;
postgres-attacks)
	(($# == 7)) || usage
	uid=$3 db=$4 db_user=$5 db_password=$6
	check_names "$uid" "$db" "$db_user" "$db_password" "$7"
	check_postgres_attacks "$7"
	;;
tools)
	(($# == 6)) || usage
	uid=$3 db=$5
	check_names "$uid" "$db"
	[[ $6 == mariadb || $6 == postgres ]] || usage
	[[ -s $pebble_root ]] || {
		fail "no Pebble root at $pebble_root: run server.sh pebble first"
		exit 1
	}
	check_tools "$4" "$6"
	;;
tool-users)
	(($# == 3)) || usage
	root_sql "SELECT COUNT(DISTINCT User) FROM mysql.global_priv WHERE User LIKE 'ik\\_tmp\\_%'"
	;;
databases-gone)
	(($# == 3)) || usage
	check_gone
	;;
*) usage ;;
esac

if ((failures > 0)); then
	printf '%d check(s) failed.\n' "$failures"
	exit 1
fi
