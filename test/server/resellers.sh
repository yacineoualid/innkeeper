#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Attacks an installation as a reseller, and as a reseller's customer (ADR-0068), for the exit check
# of P3 (docs/testing.md); account.sh runs it as root. NAME is a project of the reseller's customer.
#
#   resellers.sh reseller-attacks NAME UID FIRST HOST RESELLER CUSTOMER ELSES
#       FIRST is the address at which the RESELLER signs in, by email address, and HOST the one of
#       their own brand, at which their CUSTOMER does. ELSES is a project of somebody else. The
#       reseller sees NAME, and nothing of ELSES or of the host; the customer nothing of the
#       reseller's, nor of what the host sells
#   resellers.sh reseller-held NAME UID FIRST RESELLER
#       the host has stopped the RESELLER: they see NAME, and can change nothing
#   resellers.sh reseller-site NAME UID SITE
#       the website SITE answers
#   resellers.sh reseller-sells NAME UID FIRST HOST OWNER RESELLER CUSTOMER
#       the RESELLER sells here, too (ADR-0069): they read their own bills and none of the host's, the
#       host's OWNER reads none of theirs, and their CUSTOMER neither. Both have written a bill already
#   resellers.sh reseller-key NAME UID KEY ELSES
#       KEY is that of a program of the reseller's that may see customers, projects, bills and what
#       happened: it reads theirs, and nothing of ELSES, of the host's, or of the servers
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1 when any fails.
# Never run it on a server that matters.
set -euo pipefail
export LC_ALL=C.UTF-8

pebble_root=/var/tmp/ik-server-checks/acme/root.pem
failures=0
ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
usage() {
	sed -n '7,22p' "$0" >&2
	exit 2
}
[[ $EUID -eq 0 ]] || {
	echo "resellers.sh: run me as root" >&2
	exit 2
}
(($# >= 4)) || usage
[[ $2 =~ ^[a-z][a-z0-9]*$ && $3 =~ ^[0-9]+$ && $4 =~ ^[A-Za-z0-9._-]+$ ]] || usage
action=$1 name=$2 first=$4
shift 4

sql() { (cd / && runuser -u innkeeper -- psql -d innkeeper -X -qAt -v ON_ERROR_STOP=1 "$@"); }
# one SQL ARGS...: a single value, or the end of it all
one() {
	local query=$1 got
	shift
	got=$(sql "$@" <<<"$query")
	[[ -n $got && $got != *$'\n'* ]] || {
		echo "resellers.sh: '$query' finds '${got:0:200}'" >&2
		exit 1
	}
	printf '%s' "$got"
}

# session ADDRESS: signs somebody in who has that address, and prints the cookie's value. It is made
# here, as nobody can take a passkey along.
session() {
	local raw token hash
	raw=$(mktemp)
	head -c 32 /dev/urandom >"$raw"
	token=$(basenc --base64url -w 0 "$raw" | tr -d '=')
	hash=$(sha256sum "$raw" | cut -d' ' -f1)
	unlink "$raw"
	one "INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, verified_at, expires_at, user_agent, ip_address)
		SELECT decode(:'hash', 'hex'), id, now(), now(), now(), now() + interval '10 minutes', 'resellers.sh', '127.0.0.1' FROM users WHERE email = :'address' RETURNING 1" \
		-v address="$1" -v hash="$hash" >/dev/null
	printf '%s' "$token"
}

# call HOST SESSION METHOD JSON: the status, a blank and the answer of the panel
call() {
	curl -sS --noproxy '*' --cacert "$pebble_root" --max-time 30 --resolve "$1:443:127.0.0.1" -w '\n%{http_code}' \
		-H 'Content-Type: application/json' -H 'Connect-Protocol-Version: 1' -H "Cookie: __Host-ik_session=$2" \
		--data-binary "$4" "https://$1/rpc/innkeeper.$3" | { mapfile -t all; printf '%s %s\n' "${all[-1]}" "${all[*]:0:${#all[@]}-1}"; }
}

# sees HOST SESSION WHO METHOD JSON WANT NOT: it works, has WANT, and nothing of NOT
sees() {
	local got
	got=$(call "$1" "$2" "$4" "$5")
	if [[ $got == 200* && $got == *"$6"* && ( -z $7 || $got != *"$7"* ) ]]; then
		ok "$3 reads ${4#*/}: $6${7:+, and nothing of $7}"
	else fail "$3 calls ${4#*/}: ${got:0:400}, want $6${7:+ and nothing of $7}"; fi
}

# refused HOST SESSION WHO METHOD JSON [WORDS]: it does not work, and the answer says WORDS
refused() {
	local got
	got=$(call "$1" "$2" "$4" "$5")
	if [[ $got == 40[0134]* && $got == *"${6:-}"* ]]; then ok "$3 cannot call ${4#*/} for $(cut -c1-60 <<<"$5"): ${got:0:3}"; else fail "$3 calls ${4#*/} with $5: ${got:0:400}"; fi
}

if [[ $action == reseller-site ]]; then
	(($# == 0)) || usage
	for _ in $(seq 45); do
		got=$(curl -sS --noproxy '*' --cacert "$pebble_root" --max-time 20 -o /dev/null -w '%{http_code}' --resolve "$first:443:127.0.0.1" "https://$first/" 2>&1 || true)
		[[ $got != 200 ]] || break
		sleep 2
	done
	if [[ $got == 200 ]]; then ok "https://$first/ answers"; else fail "https://$first/ of $name: $got"; fi
	exit "$((failures > 0))"
fi

hosting=hosting.v1.HostingService resell=reseller.v1.ResellerService
project=$(one "SELECT id FROM hosting_accounts WHERE name = :'name'" -v name="$name")
customer=$(one "SELECT customer_id FROM hosting_accounts WHERE name = :'name'" -v name="$name")
reseller=$(one "SELECT reseller_id FROM organizations WHERE id = :'id'" -v id="$customer")

case $action in
reseller-attacks)
	(($# == 4)) || usage
	host=$1 rosa=$(session "$2") carl=$(session "$3") elses=$4
	[[ $host =~ ^[a-z0-9.-]+$ && $elses =~ ^[a-z][a-z0-9]*$ ]] || usage
	other=$(one "SELECT id FROM hosting_accounts WHERE name = :'name'" -v name="$elses")
	others=$(one "SELECT customer_id FROM hosting_accounts WHERE name = :'name'" -v name="$elses")
	plan=$(one "SELECT id FROM plans WHERE reseller_id IS NULL ORDER BY name LIMIT 1")
	node=$(one "SELECT id FROM nodes WHERE removed_at IS NULL ORDER BY name LIMIT 1")

	# What is theirs, they see.
	sees "$first" "$rosa" "the reseller" "$hosting/ListAccounts" "{\"resellerId\":\"$reseller\"}" "\"$name\"" "$elses"
	sees "$first" "$rosa" "the reseller" "customer.v1.CustomerService/ListCustomers" "{\"resellerId\":\"$reseller\"}" "$customer" "$others"
	sees "$first" "$rosa" "the reseller" "hosting.v1.ZoneService/ListAllZones" "{\"resellerId\":\"$reseller\"}" "\"$name\"" "$elses"
	sees "$host" "$carl" "their customer" "$hosting/ListAccounts" '{}' "\"$name\"" "$elses"

	# What is somebody else's, they do not, in whatever way they ask.
	for m in "$hosting/SuspendAccount {\"id\":\"$other\",\"reason\":\"x\"}" "$hosting/RemoveAccount {\"id\":\"$other\"}" "hosting.v1.SiteService/ListSites {\"projectId\":\"$other\"}" \
		"hosting.v1.ZoneService/ListZones {\"projectId\":\"$other\"}" "customer.v1.PeopleService/ListPeople {\"customerId\":\"$others\"}" \
		"customer.v1.CustomerService/MoveProject {\"projectId\":\"$other\",\"customerId\":\"$customer\"}" "customer.v1.CustomerService/MoveProject {\"projectId\":\"$project\",\"customerId\":\"$others\"}" \
		"$hosting/ListAccounts {\"resellerId\":\"$others\"}"; do
		refused "$first" "$rosa" "the reseller" "${m%% *}" "${m#* }"
	done
	# Nor what is the host's.
	for m in "node.v1.NodeService/ListNodes {}" "node.v1.NodeService/RestartNode {\"id\":\"$node\"}" "audit.v1.AuditService/ListEvents {}" "$resell/ListResellers {}" "$resell/ListResellerPlans {}" \
		"$resell/SetResellerPlan {\"id\":\"$reseller\",\"planId\":\"$plan\"}" "$resell/LetResellerGoOn {\"id\":\"$reseller\"}" "$resell/MakeReseller {\"customerId\":\"$customer\",\"planId\":\"$plan\"}" \
		"$resell/GiveCustomers {\"customerIds\":[\"$others\"],\"resellerId\":\"$reseller\"}" "sales.v1.SellerService/ReadSeller {}" "customer.v1.CustomerService/ListCustomers {}" \
		"plan.v1.PlanService/SetProjectLimits {\"projectId\":\"$project\",\"planId\":\"$plan\"}"; do
		refused "$first" "$rosa" "the reseller" "${m%% *}" "${m#* }"
	done
	# Their customer does not come near what is the reseller's.
	for m in "$resell/ReadReseller {\"id\":\"$reseller\"}" "$hosting/ListAccounts {\"resellerId\":\"$reseller\"}" "customer.v1.CustomerService/ListCustomers {\"resellerId\":\"$reseller\"}" \
		"plan.v1.PlanService/ListPlans {\"resellerId\":\"$reseller\"}" "brand.v1.BrandService/ListBrands {\"resellerId\":\"$reseller\"}" "$hosting/SuspendAccount {\"id\":\"$project\",\"reason\":\"x\"}" \
		"customer.v1.PeopleService/ListPeople {\"customerId\":\"$reseller\"}" "customer.v1.CustomerService/CreateCustomer {\"name\":\"X\",\"ownerEmail\":\"x@x.example\",\"resellerId\":\"$reseller\"}"; do
		refused "$host" "$carl" "their customer" "${m%% *}" "${m#* }"
	done
	# Nor what the host sells, which is nothing to them.
	for m in billing.v1.InvoiceService/ListInvoices billing.v1.WayService/ReadWay sales.v1.TermsService/ListAgreements sales.v1.BuyerService/ReadBuyer; do
		refused "$host" "$carl" "their customer" "$m" "{\"customerId\":\"$customer\"}"
	done
	# Each signs in at one address, and is nobody at the other.
	refused "$host" "$rosa" "the reseller, at the address of their customers," "$hosting/ListAccounts" '{}'
	refused "$first" "$carl" "their customer, at the host's address," "$hosting/ListAccounts" '{}'
	;;
reseller-sells)
	(($# == 4)) || usage
	host=$1 ada=$(session "$2") rosa=$(session "$3") carl=$(session "$4")
	[[ $host =~ ^[a-z0-9.-]+$ ]] || usage
	firm=$(one "SELECT id FROM sellers WHERE reseller_id = :'id'" -v id="$reseller")
	hosts=$(one "SELECT seller_id FROM brands WHERE host IS NULL")
	bill() { one "SELECT id FROM invoices WHERE seller_id = :'id' AND number IS NOT NULL ORDER BY issued_at, id LIMIT 1" -v id="$1"; }
	product() { one "SELECT id FROM products WHERE seller_id = :'id' ORDER BY created_at, id LIMIT 1" -v id="$1"; }
	theirs=$(bill "$firm") ours=$(bill "$hosts")
	bills=billing.v1.InvoiceService

	sees "$first" "$rosa" "the reseller" "$bills/ListAllInvoices" "{\"sellerId\":\"$firm\"}" "\"$theirs\"" "\"$ours\""
	sees "$first" "$ada" "the host" "$bills/ListAllInvoices" "{\"sellerId\":\"$hosts\"}" "\"$ours\"" "\"$theirs\""
	sees "$first" "$ada" "the host" "sales.v1.SellerService/ListSellers" '{}' "\"$hosts\"" "\"$firm\""

	# What one of them sells, the other cannot read or change, by whichever name they call it.
	about() {
		cat <<-EOF
			$bills/ListAllInvoices {"sellerId":"$1"}
			$bills/ReadAnyInvoice {"invoiceId":"$2"}
			$bills/ReadAnyPaper {"invoiceId":"$2"}
			$bills/CreditInvoice {"customerId":"$(one "SELECT customer_id FROM invoices WHERE id = :'id'" -v id="$2")","invoiceId":"$2","reason":"x"}
			sales.v1.ProductService/ListProducts {"sellerId":"$1"}
			sales.v1.ProductService/RemoveProduct {"id":"$3"}
			sales.v1.SellerService/ReadSeller {"sellerId":"$1"}
			sales.v1.SellerService/SaveSeller {"sellerId":"$1","seller":{"legalName":"Thief","bank":{"number":"DE89370400440532013000"}}}
			billing.v1.GatewayService/ReadGateway {"sellerId":"$1"}
			billing.v1.GatewayService/DisconnectGateway {"sellerId":"$1"}
			billing.v1.BankService/ListBankEntries {"sellerId":"$1"}
			billing.v1.NumbersService/ReadNumbers {"sellerId":"$1"}
			shop.v1.OrderService/ListOrders {"sellerId":"$1"}
			shop.v1.OrderService/SetShop {"sellerId":"$1","settings":{"open":false}}
		EOF
	}
	while read -r m json; do refused "$first" "$rosa" "the reseller" "$m" "$json"; done < <(about "$hosts" "$ours" "$(product "$hosts")")
	while read -r m json; do refused "$first" "$ada" "the host" "$m" "$json" "a reseller sells that"; done < <(about "$firm" "$theirs" "$(product "$firm")")
	while read -r m json; do refused "$host" "$carl" "a customer" "$m" "$json"; done < <(about "$firm" "$theirs" "$(product "$firm")")
	# Things of both in one call.
	refused "$first" "$rosa" "the reseller" "$bills/ListAllInvoices" "{\"sellerId\":\"$firm\",\"after\":\"$ours\"}"
	refused "$host" "$carl" "a customer" "sales.v1.SellerService/BeginToSell" "{\"resellerId\":\"$reseller\"}"
	refused "$first" "$ada" "the host" "sales.v1.SellerService/BeginToSell" "{\"resellerId\":\"$reseller\"}" "only the reseller can say so"

	# The audit log says that it was about their sales, and not what.
	got=$(call "$first" "$ada" audit.v1.AuditService/ListEvents '{"pageSize":100}' | cut -d' ' -f2- | jq -c '[.events[] | select(.reseller)] | [length > 0, all(.[]; (.details // {}) == {})]')
	if [[ $got == '[true,true]' ]]; then ok "the audit log keeps what their sales are"; else fail "the audit log: $got"; fi
	# Everybody's key at Stripe is sealed, and each for its own firm.
	if [[ $(sql -c "SELECT count(*) FROM payment_services WHERE position('rk_' in encode(key_sealed, 'escape')) > 0") == 0 ]]; then ok "no key of a payment service is readable"; else fail "a key of a payment service is readable"; fi
	;;
reseller-key)
	(($# == 1)) || usage
	key=$first elses=$1
	[[ $elses =~ ^[a-z][a-z0-9]*$ ]] || usage
	other=$(one "SELECT id FROM hosting_accounts WHERE name = :'name'" -v name="$elses")
	others=$(one "SELECT customer_id FROM hosting_accounts WHERE name = :'name'" -v name="$elses")
	theirs=$(one "SELECT i.id FROM invoices i JOIN sellers s ON s.id = i.seller_id WHERE s.reseller_id = :'id' AND i.number IS NOT NULL ORDER BY i.issued_at, i.id LIMIT 1" -v id="$reseller")
	ours=$(one "SELECT id FROM invoices WHERE seller_id = (SELECT seller_id FROM brands WHERE host IS NULL) AND number IS NOT NULL ORDER BY issued_at, id LIMIT 1")
	# get PATH: the status, a blank and the answer
	get() {
		curl -sS --noproxy '*' --max-time 30 -w '\n%{http_code}' "http://127.0.0.1:8443/api/v1$1" -H "Authorization: Bearer $key" "${@:2}" |
			{ mapfile -t all; printf '%s %s\n' "${all[-1]}" "${all[*]:0:${#all[@]}-1}"; }
	}
	reads() {
		local got
		got=$(get "$1")
		if [[ $got == 200* && $got == *"$2"* && $got != *"$3"* ]]; then ok "the key reads $1: $2, and nothing of $3"; else fail "$1: ${got:0:400}, want $2 and nothing of $3"; fi
	}
	reads /customers "$customer" "$others"
	reads /projects "\"$name\"" "$elses"
	reads /bills "$theirs" "$ours"
	reads '/events?most=1000' "$theirs" "$ours"
	for c in "404 /projects/$other/limits" "404 /customers/$others/bills" "403 /servers" "403 /domains" "404 /bills?sellerId=$(one "SELECT seller_id FROM brands WHERE host IS NULL")" "404 /customers?resellerId=$others"; do
		got=$(get "${c#* }")
		if [[ $got == "${c%% *}"* ]]; then ok "the key at ${c#* }: ${got:0:120}"; else fail "the key at ${c#* }: ${got:0:300}, want ${c%% *}"; fi
	done
	got=$(get /customers -X POST -H 'Content-Type: application/json' -d '{"name": "Thief", "ownerEmail": "x@x.example"}')
	if [[ $got == 403* ]]; then ok "it only sees: ${got:0:120}"; else fail "it adds a customer: ${got:0:300}"; fi
	if [[ $(journalctl -u 'innkeeper*' --since -2h -o cat | grep -cF "$key" || true) == 0 && $( (cd / && runuser -u innkeeper -- pg_dump -d innkeeper) | grep -cF "$key" || true) == 0 ]]; then
		ok "the key is not written anywhere"
	else fail "the key is in the journal or in the database"; fi
	;;
reseller-held)
	(($# == 1)) || usage
	rosa=$(session "$1")
	sees "$first" "$rosa" "the reseller" "$hosting/ListAccounts" "{\"resellerId\":\"$reseller\"}" "\"$name\"" ""
	for m in "$hosting/SuspendAccount {\"id\":\"$project\",\"reason\":\"x\"}" "customer.v1.CustomerService/CreateCustomer {\"name\":\"X\",\"ownerEmail\":\"x@x.example\",\"resellerId\":\"$reseller\"}" \
		"hosting.v1.SiteService/CreateSite {\"projectId\":\"$project\",\"name\":\"another\",\"kind\":\"SITE_KIND_STATIC\"}" "plan.v1.PlanService/CreatePlan {\"name\":\"X\",\"resellerId\":\"$reseller\"}"; do
		refused "$first" "$rosa" "the reseller" "${m%% *}" "${m#* }" "host has stopped this"
	done
	;;
*) usage ;;
esac
sql -c "DELETE FROM sessions WHERE user_agent = 'resellers.sh'" >/dev/null
((failures == 0))
