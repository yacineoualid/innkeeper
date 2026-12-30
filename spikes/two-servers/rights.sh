#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Whether somebody who may only write into one database can write into another
# one by way of MariaDB's log (see README.md). WORK is a new folder.
set -euo pipefail
work=${WORK:?}
mkdir -m 755 "$work"
chown mysql "$work"
as() { setpriv --reuid=mysql --regid=mysql --clear-groups "$@"; }
trap 'for n in a b; do mariadb-admin --no-defaults -uroot -S "$work/$n.sock" shutdown 2>/dev/null || true; done; wait; rm -rf "${work:?}"' EXIT
port=21400
for n in a b; do
	as mariadb-install-db --no-defaults --datadir="$work/$n" --auth-root-authentication-method=normal --skip-test-db >/dev/null 2>&1
	as mariadbd --no-defaults --datadir="$work/$n" --socket="$work/$n.sock" --pid-file="$work/$n.pid" --log-error="$work/$n.log" \
		--port=$port --bind-address=127.0.0.1 --server-id=$port --log-bin=changes --binlog-format=ROW 2>/dev/null &
	port=$((port + 1))
done
on() { mariadb --no-defaults -uroot -S "$work/$1.sock" -Ne "$2"; }
for n in a b; do
	for _ in $(seq 60); do on $n 'SELECT 1' >/dev/null 2>&1 && break; sleep 0.25; done
	on $n "CREATE DATABASE shop; CREATE TABLE shop.t (what text); CREATE DATABASE other; CREATE TABLE other.t (what text)"
done
on a "RESET MASTER; INSERT INTO shop.t VALUES ('mine'); INSERT INTO other.t VALUES ('slipped in')"

try() { # WHAT GRANT [OPTIONS]
	on b "DROP USER IF EXISTS mover; CREATE USER mover IDENTIFIED BY 'x'; GRANT ALL ON shop.* TO mover; DELETE FROM shop.t; DELETE FROM other.t"
	[ -z "$2" ] || on b "GRANT $2 ON *.* TO mover"
	mariadb-binlog --no-defaults "${@:3}" "$work/a/changes.000001" | mariadb --no-defaults -umover -px -S "$work/b.sock" shop >/dev/null 2>&1 || true
	echo "$1 | this shop's: $(on b 'SELECT count(*) FROM shop.t') | another project's: $(on b 'SELECT count(*) FROM other.t')"
}
try "rights on one database" ""
try "the same, and to replay the log" "BINLOG REPLAY"
try "the same, and the new server picks out" "BINLOG REPLAY" --database=shop
