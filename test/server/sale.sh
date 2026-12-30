#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Has a month pass for what somebody bought, for the exit check of P3 (docs/testing.md);
# account.sh runs it as root. Innkeeper goes by the server's clock, which nothing here may
# change. So this writes to the database that the first month is over. What follows from it is
# real: the next bill, and the card that is refused.
#
#   sale.sh sale-month NAME UID   what the project NAME belongs to was bought a month ago, and
#                                 is paid up to yesterday. For the seller it is noon from now
#                                 on, as no money is taken at night
#   sale.sh sale-due NAME UID NUMBER
#                                 the bill was written two weeks ago, and is to be paid today
#   sale.sh sale-even NAME UID    all sides of the ledger are zero together, and what
#                                 customers owe is what is open on their bills
#
# Never run it on a server that matters.
set -euo pipefail
export LC_ALL=C.UTF-8

ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	exit 1
}
usage() {
	sed -n '9,16p' "$0" >&2
	exit 2
}
[[ $EUID -eq 0 ]] || {
	echo "sale.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
action=$1 name=$2 uid=$3 number=${4:-}
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage

# sql: runs what comes in as one transaction, with :'name', :'number' and :'zone'
sql() { (cd / && runuser -u innkeeper -- psql -d innkeeper -X -qAt -v ON_ERROR_STOP=1 -v name="$name" -v number="$number" -v zone="$zone" -1); }
# noon: the time zone in which it is noon of the same day. Etc/GMT-3 is three hours ahead of UTC.
noon() {
	local hour=$((12 - 10#$(date -u +%H)))
	if ((hour > 0)); then echo "Etc/GMT-$hour"; elif ((hour < 0)); then echo "Etc/GMT+$((-hour))"; else echo Etc/UTC; fi
}
zone=$(noon)

case $action in
sale-month)
	(($# == 3)) || usage
	# Nothing in Innkeeper can change a bill that was issued, so its triggers rest for this.
	got=$(sql <<-'SQL'
		ALTER TABLE invoices DISABLE TRIGGER USER;
		ALTER TABLE invoice_lines DISABLE TRIGGER USER;
		CREATE TEMPORARY TABLE bought ON COMMIT DROP AS
		SELECT s.id FROM subscriptions s JOIN hosting_accounts a ON a.subscription_id = s.id
		WHERE a.name = :'name' AND a.removed_at IS NULL AND s.ended_at IS NULL AND s.billed_to >= current_date;
		UPDATE billing_settings SET time_zone = :'zone';
		UPDATE invoices i SET issued_on = i.issued_on - (s.billed_to - current_date + 1), issued_at = i.issued_at - make_interval(days => s.billed_to - current_date + 1),
			due_on = i.due_on - (s.billed_to - current_date + 1), due_at = i.due_at - make_interval(days => s.billed_to - current_date + 1)
		FROM invoice_lines l JOIN subscriptions s ON s.id = l.subscription_id
		WHERE l.invoice_id = i.id AND s.id IN (SELECT id FROM bought);
		UPDATE invoice_lines l SET period_from = l.period_from - (s.billed_to - current_date + 1), period_to = l.period_to - (s.billed_to - current_date + 1)
		FROM subscriptions s WHERE s.id = l.subscription_id AND s.id IN (SELECT id FROM bought);
		UPDATE subscriptions s SET started_at = s.started_at - make_interval(days => s.billed_to - current_date + 1), billed_to = current_date - 1
		WHERE s.id IN (SELECT id FROM bought) RETURNING 'a month ago';
		ALTER TABLE invoice_lines ENABLE TRIGGER USER;
		ALTER TABLE invoices ENABLE TRIGGER USER;
	SQL
	)
	if [[ $got == "a month ago" ]]; then ok "$name was bought a month ago"; else fail "no month passed for $name: '$got'"; fi
	;;
sale-due)
	(($# == 4)) || usage
	[[ $number =~ ^INV-[0-9-]+$ ]] || usage
	got=$(sql <<-'SQL'
		ALTER TABLE invoices DISABLE TRIGGER USER;
		UPDATE invoices SET issued_on = issued_on - (due_on - current_date), issued_at = issued_at - make_interval(days => due_on - current_date),
			due_at = due_at - make_interval(days => due_on - current_date), due_on = current_date
		WHERE number = :'number' RETURNING 'today';
		ALTER TABLE invoices ENABLE TRIGGER USER;
	SQL
	)
	if [[ $got == today ]]; then ok "the bill $number is to be paid today"; else fail "the bill $number was not changed: '$got'"; fi
	;;
sale-even)
	(($# == 3)) || usage
	got=$(sql <<<"SELECT count(*) FROM (SELECT currency FROM ledger_entries GROUP BY currency HAVING sum(amount) <> 0) x")
	if [[ $got == 0 ]]; then ok "all sides of the ledger are zero together"; else fail "in $got currencies, the sides of the ledger are not zero together"; fi
	got=$(sql <<<"SELECT count(*) FROM (SELECT invoice_id FROM ledger_entries WHERE account = 'receivable' GROUP BY invoice_id HAVING sum(amount) <> 0) x")
	if [[ $got == 0 ]]; then ok "every bill is paid, in the ledger too"; else fail "$got bills are open in the ledger"; fi
	;;
*) usage ;;
esac
