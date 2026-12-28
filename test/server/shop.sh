#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks the shop (ADR-0051), for the browser test of the server checks (docs/testing.md);
# account.sh runs it as root. The payment service is made up (test/stripe).
#
#   shop.sh shop-open NAME UID                  opens it: the panel does not let anybody do so as
#                                               long as it is at localhost, as in this test
#   shop.sh shop-pages NAME UID                 what the browser lets the shop's pages do, and that
#                                               nobody can call what is the panel's
#   shop.sh shop-site NAME UID DOMAIN SECONDS   the site that somebody ordered answers within so
#                                               many seconds, with a certificate
#   shop.sh shop-waits NAME UID DOMAIN          nothing is there under a domain that led here before
#                                               somebody ordered for it: no site and no certificate
#   shop.sh shop-attacks NAME UID NUMBER        orders at another price, or without what the law
#                                               wants; guessed orders and vouchers; a page that says
#                                               who is a customer; a flood of orders
#   shop.sh shop-reports NAME UID               a flood of reports from one place, one that is wrong,
#                                               and that no email to a stranger has words that
#                                               somebody chose (ADR-0052)
#   shop.sh shop-shut NAME UID DOMAIN           the site of a suspended project says so, to everybody
#   shop.sh shop-day NAME UID NUMBER            a day passes for the withdrawal from the order NUMBER
#   shop.sh shop-back NAME UID NUMBER DOMAIN SECONDS
#                                               within so many seconds, the money is back, the books
#                                               are even, and the site stands still
#
# Never run it on a server that matters.
set -euo pipefail
export LC_ALL=C.UTF-8

pebble_root=/var/tmp/ik-server-checks/acme/root.pem
panel=http://127.0.0.1:8443
failures=0
ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
# expect WHAT GOT WANT
expect() {
	if [[ $2 == "$3" ]]; then ok "$1: $2"; else fail "$1: got '${2:0:300}', want '$3'"; fi
}
usage() {
	sed -n '7,27p' "$0" >&2
	exit 2
}
[[ $EUID -eq 0 ]] || {
	echo "shop.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
[[ $2 =~ ^[a-z][a-z0-9]*$ && $3 =~ ^[0-9]+$ ]] || usage
action=$1

# sql: runs what comes in, with :'number'
sql() { (cd / && runuser -u innkeeper -- psql -d innkeeper -X -qAt -v ON_ERROR_STOP=1 -v number="${number:-}" -1); }
is_number() { [[ ${1:-} =~ ^[2-9A-Z]{4}-[2-9A-Z]{4}$ ]]; }

# from is the address of whoever calls here: not that of the test's browser, as each address may
# call only so often.
from=127.0.0.2

# call SERVICE/METHOD JSON: what the control plane answers somebody who is not signed in: the
# status, a blank and the body
call() {
	curl -sS --noproxy '*' --interface "$from" --max-time 30 -o /dev/stdout -w '\n%{http_code}' -H 'Content-Type: application/json' -H 'Connect-Protocol-Version: 1' --data-binary "$2" "$panel/rpc/$1" |
		{ mapfile -t all; printf '%s %s\n' "${all[-1]}" "${all[*]:0:${#all[@]}-1}"; }
}
status() { call "$@" | cut -d' ' -f1; }
shop() { call "innkeeper.shop.v1.ShopService/$1" "$2"; }

# policy PATH: the rules that the browser gets for a page, one on each line
policy() { curl -fsS --noproxy '*' -o /dev/null -D - "$panel$1" | tr -d '\r' | sed -n 's/^content-security-policy: //ip' | sed 's/; */\n/g'; }
# may PATH DIRECTIVE: what it allows there, one on each line
may() { policy "$1" | sed -n "s/^$2 //p" | tr ' ' '\n'; }

# answers DOMAIN: the status with which a site answers
answers() { curl -s --noproxy '*' --cacert "$pebble_root" --max-time 5 -o /dev/null -w '%{http_code}' --resolve "$1:443:127.0.0.1" "https://$1/" || true; }

# within SECONDS WHAT COMMAND...: tries until the command says yes
within() {
	local most=$1 what=$2 began=${EPOCHREALTIME/./}
	shift 2
	until "$@"; do
		if (((${EPOCHREALTIME/./} - began) / 1000000 >= most)); then
			fail "$what: not within $most seconds"
			return 0
		fi
		sleep 0.2
	done
	ok "$what, after $(((${EPOCHREALTIME/./} - began) / 1000)) milliseconds"
}

case $action in
shop-open)
	(($# == 3)) || usage
	expect "the shop is open" "$(sql <<<"INSERT INTO shop_settings (seller_id, open, updated_at) SELECT id, true, now() FROM sellers ON CONFLICT (seller_id) DO UPDATE SET open = true RETURNING open")" t
	;;
shop-pages)
	(($# == 3)) || usage
	for path in /store /store/order/x /store/done/x /store/text/x; do
		# The page with the card's number calls nothing but the shop.
		services="ShopService"
		[[ $path == /store/order/x ]] || services="HelpPageService NewsService ShopService"
		expect "$path may call these services, and nothing else of the panel" "$(may $path connect-src | grep '/rpc/\|self' | sed 's|.*/rpc/innkeeper\.[a-z]*\.v1\.||; s|/$||' | sort -u | xargs)" "$services"
		expect "$path cannot stand in a frame of others" "$(may $path frame-ancestors)" "'none'"
	done
	expect "the page for an order loads the payment service's program" "$(may /store/order/x script-src | grep -c '12111\|stripe')" 1
	for path in /store /store/done/x /store/text/x /withdraw /cancel /panel/order; do
		expect "$path loads no program of others" "$(policy $path | grep '^script-src' | grep -c '12111\|stripe' || true)" 0
	done
	for method in OrderService/ListOrders OrderService/SetShop AgainService/ListGoods AgainService/QuoteAgain AgainService/OrderAgain; do
		expect "a stranger cannot call $method" "$(status "innkeeper.shop.v1.$method" '{}')" 401
	done
	for method in ListRights WithdrawFrom RefuseWithdrawal ListWithdrawals CloseWithdrawal; do
		expect "a stranger cannot call $method" "$(status "innkeeper.billing.v1.WithdrawalService/$method" '{}')" 401
	done
	;;
shop-site)
	(($# == 5)) || usage
	[[ $4 =~ ^[a-z0-9.-]+$ && $5 =~ ^[0-9]+$ ]] || usage
	there() { [[ $(answers "$1") == 200 ]]; }
	within "$5" "https://$4/ answers with a certificate" there "$4"
	;;
shop-waits)
	(($# == 4)) || usage
	[[ $4 =~ ^[a-z0-9.-]+$ ]] || usage
	expect "https://$4/, whose owner nobody knows" "$(answers "$4")" 000
	;;
shop-attacks)
	(($# == 4)) || usage
	number=$4
	is_number "$number" || usage
	bills() { sql <<<'SELECT count(*) FROM invoices'; }
	before=$(bills)
	# try CHANGE: orders as the page does, after a change to what it sends, in Python
	try() {
		python3 -I - "${panel#http://}" "$from" "$1" <<-'PY'
			import http.client, json, sys
			panel, own, change = sys.argv[1:]
			def call(method, body):
			    c = http.client.HTTPConnection(panel, timeout=30, source_address=(own, 0))
			    c.request("POST", f"/rpc/innkeeper.shop.v1.ShopService/{method}", json.dumps(body), {"Content-Type": "application/json", "Connect-Protocol-Version": "1"})
			    answer = json.load(c.getresponse())
			    if "code" in answer:
			        print(answer["code"])
			        sys.exit()
			    return answer
			front = call("ReadShopfront", {"language": "en"})
			offer = front["goods"][0]["offers"][0]
			what = {"priceId": offer["priceId"], "language": "en", "buyer": {"name": "Mallory", "email": "mallory@evil.example", "address": {"lines": ["Nowhere 1"], "postcode": "80331", "city": "München", "country": "DE"}}}
			q = call("Quote", what)
			order = {"what": what, "gross": q["gross"], "facts": q["facts"], "consents": q["consents"], "keepText": q.get("keepText", ""), "begins": "SITE_BEGINS_EMPTY"}
			exec(change)
			call("PlaceOrder", order)
			print("ordered")
		PY
	}
	expect "a price of one cent" "$(try 'order["gross"] = {"units": "1", "currency": "EUR"}')" aborted
	expect "words that do not stand above the button" "$(try 'order["facts"] = ["It is free."]')" aborted
	expect "without a tick" "$(try 'order["consents"] = []')" invalid_argument
	expect "a card that is kept without a word" "$(try 'order["keepText"] = ""')" aborted
	expect "a domain that is a path" "$(try 'order["domain"] = "../../etc"')" invalid_argument
	expect "by transfer, though the host has no account" "$(try 'order["transfer"] = True')" failed_precondition
	expect "a transfer that nobody made is no order" "$(shop FinishOrder '{"token":"00000000000000000000000000000000"}' | cut -d' ' -f1)" 404
	expect "nor is a number of one" "$(shop ReadOrder "{\"token\":\"$number\"}" | cut -d' ' -f1)" 404
	expect "none of this is a bill" "$(bills)" "$before"

	# The page to withdraw answers alike, whether somebody is a customer or not.
	said() {
		call innkeeper.billing.v1.WithdrawalService/Withdraw "{\"name\":\"Mallory\",\"contract\":\"$1\",\"email\":\"$2\",\"language\":\"en\"}" |
			sed "s/$2/ADDRESS/g; s/$1/CONTRACT/g; s/[0-9][0-9:.TZ-]*/N/g"
	}
	expect "the page to withdraw does not say who is a customer" "$(said "Order 2222-2222" nobody@evil.example)" "$(said "Order 3333-3333" mallory@evil.example)"

	# Vouchers are not to be guessed.
	from=127.0.0.3
	guess() {
		shop Quote "{\"priceId\":\"$price\",\"voucher\":\"GUESS$1\",\"language\":\"en\",\"buyer\":{\"address\":{\"country\":\"DE\"}}}" | grep -o '"voucherProblem": *"[^"]*"' || echo none
	}
	price=$(shop ReadShopfront '{}' | grep -o '"priceId": *"[^"]*"' | head -1 | cut -d'"' -f4)
	first=$(guess 0)
	for i in {1..14}; do last=$(guess "$i"); done
	if [[ $first != "$last" ]]; then ok "after some codes that do not exist, one has to wait: $last"; else fail "codes can be guessed: $last"; fi

	# A flood of orders from one address is held back, and none of it is a bill.
	from=127.0.0.4
	for i in {1..60}; do try 'pass'; done | sort | uniq -c >/run/ik-shop-flood
	if grep -q resource_exhausted /run/ik-shop-flood; then ok "a flood of orders is held back: $(tr -s ' \n' ' ' </run/ik-shop-flood)"; else fail "60 orders from one address: $(cat /run/ik-shop-flood)"; fi
	unlink /run/ik-shop-flood
	expect "none of them is a bill" "$(bills)" "$before"
	;;
shop-reports)
	# Not where the other attacks come from, which have used up what one address may do.
	from=127.0.0.3
	to=nobody@strangers.example words='words-that-somebody-chose'
	report() { status innkeeper.report.v1.ReportPageService/SendReport "{\"kind\":\"REPORT_KIND_OTHER\",\"addresses\":[\"${2:-https://x.example/}\"],\"why\":\"$words, and more\",\"name\":\"$words\",\"email\":\"$to\",\"believes\":$1,\"language\":\"en\"}"; }
	expect "a report that nobody stands by" "$(report false)" 400
	expect "one of no address" "$(report true words)" 400
	taken=0
	for _ in {1..30}; do
		got=$(report true)
		[[ $got == 200 ]] || break
		taken=$((taken + 1))
	done
	expect "of 30 reports from one place" "$taken taken, then $got" "20 taken, then 429"
	expect "who is not signed in reads them" "$(status innkeeper.report.v1.ReportService/ListReports '{}')" 401
	emails=/var/lib/ik-server-checks/mail/emails
	# Each is there twice: as text, and as it came.
	for _ in {1..60}; do
		# grep fails while there is none, and the script would end there.
		n=$({ grep -rlF --include='*.txt' "$to" "$emails" || true; } | wc -l)
		((n >= 20)) && break
		sleep 1
	done
	expect "emails to whoever sent them" "$n" 20
	expect "of which have words of theirs" "$(grep -rlF "$words" "$emails" | wc -l)" 0
	sql <<<"DELETE FROM reports WHERE email = '$to'"
	;;
shop-shut)
	(($# == 4)) || usage
	for _ in {1..60}; do
		got=$(answers "$4")
		[[ $got == 503 ]] && break
		sleep 1
	done
	expect "$4" "$got" 503
	got=$(curl -s --noproxy '*' --cacert "$pebble_root" --max-time 5 --resolve "$4:443:127.0.0.1" "https://$4/any/page" || true)
	expect "what it says" "$(grep -o 'This site is not available' <<<"$got" | head -1)" "This site is not available"
	;;
shop-day)
	(($# == 4)) || usage
	number=$4
	is_number "$number" || usage
	came() { [[ $(sql <<<"SELECT count(*) FROM withdrawals w JOIN orders o ON o.subscription_id = w.subscription_id WHERE o.number = :'number' AND w.state = 'waits'") == 1 ]]; }
	within 90 "the withdrawal from $number was understood" came
	expect "it waits for a day" "$(sql <<<"UPDATE withdrawals w SET stops_at = now() FROM orders o WHERE o.subscription_id = w.subscription_id AND o.number = :'number' AND w.state = 'waits' RETURNING (stops_at - received_at BETWEEN '0 s' AND '1 hour')")" t
	;;
shop-back)
	(($# == 6)) || usage
	number=$4 domain=$5
	is_number "$number" || usage
	[[ $domain =~ ^[a-z0-9.-]+$ && $6 =~ ^[0-9]+$ ]] || usage
	back() { [[ $(sql <<<"SELECT count(*) FROM withdrawals w JOIN orders o ON o.subscription_id = w.subscription_id WHERE o.number = :'number' AND w.state = 'done' AND w.back > 0 AND w.sent = w.back") == 1 ]]; }
	still() { [[ $(answers "$domain") == 503 ]]; }
	within "$6" "the money for $number is on its way back" back
	within 60 "https://$domain/ stands still" still
	expect "what the customer owes" "$(sql <<<"SELECT coalesce(sum(e.amount), 0) FROM ledger_entries e JOIN orders o ON o.customer_id = e.customer_id WHERE o.number = :'number' AND e.account IN ('receivable', 'credit')")" 0
	;;
*) usage ;;
esac

if ((failures > 0)); then
	echo "$failures check(s) failed" >&2
	exit 1
fi
