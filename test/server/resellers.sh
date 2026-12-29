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
	sed -n '7,15p' "$0" >&2
	exit 2
}
[[ $EUID -eq 0 ]] || {
	echo "resellers.sh: run me as root" >&2
	exit 2
}
(($# >= 4)) || usage
[[ $2 =~ ^[a-z][a-z0-9]*$ && $3 =~ ^[0-9]+$ && $4 =~ ^[a-z0-9.-]+$ ]] || usage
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
