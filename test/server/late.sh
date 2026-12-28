#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Has time pass for a bill that nobody pays (ADR-0050), for the browser test of the server
# checks (docs/testing.md); account.sh runs it as root. Innkeeper suspends from Monday to
# Thursday only, weeks after a bill was due, and the test has to run on any day. So this
# writes to the database what the weeks would have done. What follows from it is real.
#
#   late.sh late-bill NAME UID NUMBER          the bill was due 26 days ago
#   late.sh late-stopped NAME UID NUMBER       the staff suspended the project NAME: now that is
#                                              so because the bill is not paid
#   late.sh late-runs NAME UID DOMAIN SECONDS  its site answers again within so many seconds
#
# Never run it on a server that matters.
set -euo pipefail
export LC_ALL=C.UTF-8

pebble_root=/var/tmp/ik-server-checks/acme/root.pem

ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	exit 1
}
usage() {
	sed -n '9,12p' "$0" >&2
	exit 2
}
[[ $EUID -eq 0 ]] || {
	echo "late.sh: run me as root" >&2
	exit 2
}
(($# >= 4)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage

# sql NUMBER: runs what comes in as one transaction, with :'number' and :'name'
sql() { (cd / && runuser -u innkeeper -- psql -d innkeeper -X -qAt -v ON_ERROR_STOP=1 -v number="$1" -v name="$name" -1); }

case $action in
late-bill)
	(($# == 4)) || usage
	[[ $4 =~ ^INV-[0-9-]+$ ]] || usage
	# Nothing in Innkeeper can change a bill that was issued, so its triggers rest for this.
	got=$(sql "$4" <<-'SQL'
		ALTER TABLE invoices DISABLE TRIGGER USER;
		UPDATE invoices SET issued_on = issued_on - (due_on - current_date + 26), issued_at = issued_at - make_interval(days => due_on - current_date + 26), due_at = due_at - make_interval(days => due_on - current_date + 26), due_on = current_date - 26
		WHERE number = :'number' RETURNING current_date - due_on;
		ALTER TABLE invoices ENABLE TRIGGER USER;
	SQL
	)
	if [[ $got == 26 ]]; then ok "the bill $4 was due 26 days ago"; else fail "the bill $4 was not changed: '$got'"; fi
	;;
late-stopped)
	(($# == 4)) || usage
	[[ $4 =~ ^INV-[0-9-]+$ ]] || usage
	got=$(sql "$4" <<-'SQL'
		UPDATE suspensions s SET kind = 'unpaid', by = NULL, reason = 'Invoice ' || :'number' || ' is not paid. The project goes on by itself as soon as it is.'
		FROM hosting_accounts a WHERE a.id = s.account_id AND a.name = :'name' AND a.removed_at IS NULL AND s.kind = 'staff';
		UPDATE hosting_accounts a SET suspended_for = s.reason FROM suspensions s WHERE s.account_id = a.id AND a.name = :'name' AND a.removed_at IS NULL;
		INSERT INTO late_projects (invoice_id, account_id) SELECT i.id, a.id FROM invoices i, hosting_accounts a WHERE i.number = :'number' AND a.name = :'name' AND a.removed_at IS NULL;
		UPDATE late_bills l SET suspended_on = current_date FROM invoices i WHERE i.id = l.invoice_id AND i.number = :'number' RETURNING 'suspended';
	SQL
	)
	if [[ $got == suspended ]]; then ok "$name is suspended for $4"; else fail "$name is not suspended for $4: '$got'"; fi
	;;
late-runs)
	(($# == 5)) || usage
	domain=$4 most=$5
	[[ $domain =~ ^[a-z0-9.-]+$ && $most =~ ^[0-9]+$ ]] || usage
	from=${EPOCHREALTIME/./}
	page() {
		curl -s --noproxy '*' --cacert "$pebble_root" --max-time 5 -o /dev/null -w '%{http_code}' --resolve "$domain:443:127.0.0.1" "https://$domain/" || true
	}
	until got=$(page) && [[ $got == 200 ]]; do
		(((${EPOCHREALTIME/./} - from) / 1000000 < most)) || fail "after $most seconds https://$domain/ still answers with $got"
		sleep 0.2
	done
	ok "https://$domain/ answers again, $(((${EPOCHREALTIME/./} - from) / 1000)) milliseconds after the test began to ask"
	;;
*) usage ;;
esac
