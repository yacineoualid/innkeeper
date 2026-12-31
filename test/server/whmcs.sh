#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks the module for WHMCS (ADR-0065), for the browser test of the server checks
# (docs/testing.md); account.sh runs it as root. None of WHMCS is in here: what stands in its place
# calls the module as their documentation for developers says (integrations/whmcs/tests/whmcs.php),
# with each PHP of the server that WHMCS supports, and as a user who has nothing.
#
#   whmcs.sh whmcs-start NAME UID KEY PLAN      packs the module, unpacks it as a host does, and has
#                                               WHMCS try the connection: also a wrong key, and
#                                               a certificate for another name
#   whmcs.sh whmcs-order NAME UID KEY DOMAIN    client 12 orders service 4711 with DOMAIN, whose
#                                               order comes five times at once
#   whmcs.sh whmcs-name NAME UID KEY            prints the project's name
#   whmcs.sh whmcs-click NAME UID KEY           prints the link that opens the panel for the client
#   whmcs.sh whmcs-paid NAME UID KEY DOMAIN     not paid, and paid: DOMAIN is closed, and open again
#   whmcs.sh whmcs-uses NAME UID KEY            what WHMCS writes down and shows
#   whmcs.sh whmcs-given NAME UID KEY           the project NAME was given to WHMCS, which finds it
#   whmcs.sh whmcs-attacks NAME UID KEY EMAIL   what a thief of the key cannot do, with the owner's
#                                               EMAIL; and that the key is written nowhere
#   whmcs.sh whmcs-end NAME UID KEY             the service ends, twice, and its project goes
#   whmcs.sh whmcs-over NAME UID KEY            KEY is good for nothing any more
#
# Never run it on a server that matters.
set -euo pipefail
export LC_ALL=C.UTF-8

here=$(dirname "$(readlink -f "$0")")
source=$here/../..
panel=http://127.0.0.1:8443
state=/var/tmp/ik-server-checks/whmcs
authority=/var/lib/ik-server-checks/mail # of mail.sh, which the server trusts since its installation
pebble_root=/var/tmp/ik-server-checks/acme/root.pem
port=7446
failures=0
ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
# expect WHAT GOT WANT
expect() {
	if [[ $2 == "$3" ]]; then ok "$1: ${2:0:200}"; else fail "$1: got '${2:0:500}', want '$3'"; fi
}
# has WHAT GOT PART
has() {
	if [[ $2 == *"$3"* ]]; then ok "$1: ${2:0:240}"; else fail "$1: got '${2:0:500}', want '…$3…'"; fi
}
usage() {
	sed -n '9,25p' "$0" >&2
	exit 2
}
[[ $EUID -eq 0 ]] || {
	echo "whmcs.sh: run me as root" >&2
	exit 2
}
(($# >= 4)) || usage
[[ $2 =~ ^[a-z][a-z0-9]*$ && $3 =~ ^[0-9]+$ ]] || usage
action=$1 name=$2 key=$4

sql() { (cd / && runuser -u innkeeper -- psql -d innkeeper -X -qAt -v ON_ERROR_STOP=1 -c "$1"); }
dump() { (cd / && runuser -u innkeeper -- pg_dump -d innkeeper); }
within() {
	local until=$((SECONDS + $1))
	shift
	until "$@"; do
		((SECONDS < until)) || return 1
		sleep 1
	done
}
# phps: every PHP for the command line that is there, of those that WHMCS supports
phps() {
	local p
	for p in /usr/bin/php8.[2-4] /opt/remi/php8[2-4]/root/usr/bin/php; do
		# Not with a pipe: grep -q leaves at the first match, and PHP fails if it still writes then.
		if [[ -x $p ]] && "$p" -r 'exit(extension_loaded("curl") ? 0 : 1);'; then echo "$p"; fi
	done
}
php=$(phps | tail -1)
# whmcs FUNCTION [JSON [PHP]]: WHMCS calls a function of the module, with what it knows of the server
# and JSON besides. It prints what came of it, and keeps what WHMCS would write into its log.
whmcs() {
	local more=${2:-} out
	[[ -n $more ]] || more='{}'
	out=$(jq -nc --arg f "$1" --arg key "$key" --argjson port "$port" --argjson more "$more" \
		'{function: $f, params: ({serverid: 3, serverhostname: "panel.iktest", serverip: "127.0.0.1", serverport: $port, serversecure: true, serveraccesshash: $key} + $more)}' |
		(cd / && runuser -u nobody -- env -i PATH=/usr/bin:/bin no_proxy='*' "${3:-$php}" -d display_errors=stderr "$state/whmcs/tests/whmcs.php")) || {
		fail "$1 does not run"
		return 0
	}
	jq -c .log <<<"$out" >>"$state/log"
	printf '%s\n' "$out"
}
result() { jq -r '.result | if type == "string" then . else tojson end'; }
# service [JSON]: what WHMCS knows of service 4711
service() {
	local plan domain more=${1:-}
	[[ -n $more ]] || more='{}'
	plan=$(<"$state/plan") domain=$(cat "$state/domain" 2>/dev/null || true)
	jq -nc --arg plan "$plan" --arg domain "$domain" --arg user "$(cat "$state/name" 2>/dev/null || true)" --argjson more "$more" \
		'{serviceid: 4711, userid: 12, pid: 1, domain: $domain, username: $user, password: "x", configoption1: $plan, clientsdetails: {firstname: "John", lastname: "O&#039;Neill", companyname: "", email: "john@shoes.example"}} + $more'
}
# call VERB PATH [JSON]: the interface itself, with the key; prints the status and the message
call() {
	curl -sS --noproxy '*' --max-time 30 -w ' %{http_code}' -X "$1" "$panel/api/v1$2" -H "Authorization: Bearer $key" ${3:+-H 'Content-Type: application/json' --data-binary "$3"}
}
site() { curl -sS --noproxy '*' --cacert "$pebble_root" --max-time 20 -o /dev/null -w '%{http_code}' --resolve "$1:443:127.0.0.1" "https://$1/" 2>/dev/null || true; }

command -v jq >/dev/null || {
	if command -v apt-get >/dev/null; then
		DEBIAN_FRONTEND=noninteractive apt-get install -yq jq >/dev/null 2>&1
	else dnf install -yq jq >/dev/null 2>&1; fi
}

case $action in
whmcs-start)
	(($# == 5)) || usage
	mkdir -p "$state"
	[[ -z $(ls -A "$state") ]] || { fail "$state is there already"; exit 1; }
	chmod 755 "$state"
	printf '%s' "$5" >"$state/plan"
	openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -subj /CN=panel.iktest -keyout "$state/key.pem" -out "$state/request.pem" 2>/dev/null
	openssl x509 -req -in "$state/request.pem" -CA "$authority/ca.pem" -CAkey "$authority/ca.key" -CAcreateserial -days 30 \
		-extfile <(printf 'subjectAltName=DNS:panel.iktest\n') -out "$state/cert.pem" 2>/dev/null
	grep -q ' panel.iktest$' /etc/hosts || echo "127.0.0.1 panel.iktest" >>/etc/hosts
	setsid python3 -I "$here/whmcsworld.py" "$state/cert.pem" "$state/key.pem" "$port" >/dev/null 2>&1 </dev/null &
	echo $! >"$state/pid"
	within 20 bash -c "(exec 3<>/dev/tcp/127.0.0.1/$port) 2>/dev/null" || fail "the panel has no certificate"

	"$source/packaging/release/whmcs.sh" 0.0.1 "$state"
	mkdir -p "$state/whmcs/tests"
	(cd "$state/whmcs" && python3 -I -m zipfile -e ../innkeeper-whmcs-0.0.1.zip .)
	cp "$source/integrations/whmcs/tests/whmcs.php" "$state/whmcs/tests/"
	chmod -R a+rX "$state/whmcs"
	expect "the module is where WHMCS looks for it" "$(cd "$state/whmcs/modules/servers/innkeeper" && echo *)" "LICENSE clientarea.tpl innkeeper.php whmcs.json"

	[[ -n $php ]] || { fail "there is no PHP that WHMCS supports"; exit 1; }
	for p in $(phps); do
		expect "connected, with PHP $("$p" -r 'echo PHP_VERSION;')" "$(whmcs TestConnection '{}' "$p" | result)" '{"success":true,"error":""}'
	done
	has "with another key" "$(whmcs TestConnection "{\"serveraccesshash\": \"ikp_${key:5}x\"}" | result)" "this key is not good"
	has "with a certificate for another name" "$(whmcs TestConnection '{"serverhostname": "localhost"}' | result)" "does not answer: SSL"
	has "where there is no certificate at all" "$(whmcs TestConnection '{"serverport": 8443, "serversecure": false}' | result)" "does not answer"
	has "a plan that is not there" "$(whmcs CreateAccount "$(service '{"configoption1": "No such plan"}')" | result)" "These are the plans:"
	;;
whmcs-order)
	(($# == 5)) || usage
	printf '%s' "$5" >"$state/domain"
	for i in 1 2 3 4 5; do whmcs CreateAccount "$(service '{"username": "madeup"}')" >"$state/order$i" & done
	wait
	for i in 1 2 3 4 5; do expect "order $i" "$(result <"$state/order$i")" success; done
	expect "projects of service 4711" "$(sql "SELECT count(*) FROM elsewhere_services WHERE number = '4711'")" 1
	jq -r '.saved.Username' "$state/order1" | tr -d '\n' >"$state/name"
	made=$(<"$state/name")
	expect "WHMCS knows the project's name" "$made" "$(sql "SELECT a.name FROM elsewhere_services e JOIN hosting_accounts a ON a.id = e.project_id WHERE e.number = '4711'")"
	if within 90 id "$made" >/dev/null 2>&1; then ok "$(id "$made")"; else fail "there is no user $made"; fi
	expect "ordered once more" "$(whmcs CreateAccount "$(service)" | result)" success
	# The domain led here before anybody ordered it.
	has "what the staff of WHMCS read" "$(whmcs AdminServicesTabFields "$(service)" | result)" "_innkeeper.$5"
	;;
whmcs-name) cat "$state/name" ;;
whmcs-click)
	on=$(whmcs ServiceSingleSignOn "$(service)")
	jq -r '.result.redirectTo // .result.errorMsg' <<<"$on"
	;;
whmcs-paid)
	(($# == 5)) || usage
	is() { [[ $(site "$domain") == "$1" ]]; }
	domain=$5
	if within 120 is 200; then ok "https://$domain/ is there"; else fail "https://$domain/ answers $(site "$domain")"; fi
	expect "not paid" "$(whmcs SuspendAccount "$(service '{"suspendreason": "Overdue on Payment"}')" | result)" success
	if within 60 is 503; then ok "https://$domain/ is closed"; else fail "https://$domain/ answers $(site "$domain")"; fi
	expect "what the client reads in WHMCS" "$(whmcs ClientArea "$(service)" | jq -r '.result.vars.innkeeper_suspended_why')" "Overdue on Payment"
	expect "paid" "$(whmcs UnsuspendAccount "$(service)" | result)" success
	if within 90 is 200; then ok "https://$domain/ is open again"; else fail "https://$domain/ answers $(site "$domain")"; fi
	;;
whmcs-uses)
	measured() { [[ $(whmcs UsageUpdate | jq -c '[.written[] | select(.where.id == 4711) | .values.diskusage > 0]') == '[true]' ]]; }
	if [[ $(sql "SELECT count(*) FROM project_samples m JOIN hosting_accounts a ON a.id = m.account_id WHERE a.name = '$name' AND m.disk_used > 0") -gt 0 ]]; then
		if within 150 measured; then ok "WHMCS writes down how much space service 4711 uses"; else fail "written: $(whmcs UsageUpdate | jq -c .written)"; fi
	else
		ok "this server does not count what projects use"
		expect "WHMCS writes a line for service 4711" "$(whmcs UsageUpdate | jq -c '[.written[] | select(.where.id == 4711)] | length')" 1
	fi
	expect "it lists the project" "$(whmcs ListAccounts | jq -r '.result.accounts[] | select(.email == "john@shoes.example") | .username + " " + .status')" "$(<"$state/name") Active"
	;;
whmcs-given)
	theirs=$(sql "SELECT d.name FROM site_domains d JOIN sites s ON s.id = d.site_id JOIN hosting_accounts a ON a.id = s.account_id WHERE a.name = '$name' AND a.removed_at IS NULL AND d.name NOT LIKE 'www.%' ORDER BY 1 LIMIT 1")
	has "the project that was here before" "$(whmcs AdminServicesTabFields "$(service "{\"serviceid\": 9, \"username\": \"$name\", \"domain\": \"www.$theirs\"}")" | result)" ">$name</a>"
	expect "and nothing by its number alone" "$(whmcs AdminServicesTabFields "$(service '{"serviceid": 9, "username": "", "domain": ""}')" | result | grep -c 'there is no project for this service')" 1
	;;
whmcs-attacks)
	(($# == 5)) || usage
	has "all customers" "$(call GET /customers)" " 403"
	has "all projects" "$(call GET /projects)" " 403"
	has "the paths of another area" "$(call POST "/projects/$(sql "SELECT id FROM hosting_accounts WHERE name = '$name' AND removed_at IS NULL")/suspend" '{"reason": "x"}')" " 403"
	guess="{\"known\": {\"userName\": \"$name\", \"domain\": \"$(sql "SELECT d.name FROM site_domains d JOIN sites s ON s.id = d.site_id JOIN hosting_accounts a ON a.id = s.account_id WHERE a.name = '$name' LIMIT 1")\"}}"
	for what in suspend end; do has "$what a project that one guesses" "$(call POST "/elsewhere/services/666/$what" "$guess")" " 404"; done
	expect "nothing came of that" "$(sql "SELECT count(*) FROM elsewhere_services WHERE number = '666'")" 0
	# Somebody changes an address in WHMCS, and wants to be the owner of all this.
	has "the owner's address" "$(call PUT /elsewhere/services/667 "{\"plan\": \"$(<"$state/plan")\", \"client\": {\"number\": \"667\", \"name\": \"Thief\", \"email\": \"$5\"}}")" " 200"
	on=$(call POST /elsewhere/services/667/let-in "{\"client\": {\"number\": \"667\", \"name\": \"Thief\", \"email\": \"$5\"}}")
	has "a link for the owner" "$on" " 403"
	if [[ $on == *"token="* ]]; then fail "there is a link"; fi
	has "the module leads them to where one signs in" "$(whmcs ServiceSingleSignOn "$(service "{\"serviceid\": 667, \"userid\": 667, \"clientsdetails\": {\"firstname\": \"Thief\", \"email\": \"$5\"}}")" | result)" "https://panel.iktest:$port/sign-in"
	has "away with that" "$(call POST /elsewhere/services/667/end '{}')" " 200"
	# A link that is made up, and one that is late.
	enter() { curl -sS --noproxy '*' -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' -d "{\"token\": \"$1\"}" "$panel/rpc/innkeeper.identity.v1.AuthService/EnterByLink"; }
	expect "a link that is made up" "$(enter "$(head -c 32 /dev/urandom | base64 -w 0 | tr '+/' '-_' | tr -d =)")" 404
	late=$(whmcs ServiceSingleSignOn "$(service)" | jq -r .result.redirectTo)
	sleep 62
	expect "a link after a minute" "$(enter "${late#*token=}")" 404
	# Neither the key nor a link is written anywhere.
	expect "the key in the log of WHMCS" "$(grep -cF "$key" "$state/log" || true)" 0
	expect "what WHMCS would have shown of it" "$(jq -c '[.[] | select(.unmasked)]' "$state/log" | sort -u)" "[]"
	expect "links in the log of WHMCS" "$(grep -c 'token=' "$state/log" || true)" 0
	expect "the key in the journal" "$(journalctl -u 'innkeeper*' --since -2h -o cat | grep -cF "$key" || true)" 0
	expect "the key in the database" "$(dump | grep -cF "$key" || true)" 0
	# -e: a link's secret may begin with a dash, and is no option of grep's then.
	expect "the link in the database" "$(dump | grep -cF -e "${late#*token=}" || true)" 0
	;;
whmcs-end)
	made=$(<"$state/name")
	expect "ended" "$(whmcs TerminateAccount "$(service)" | result)" success
	expect "ended again" "$(whmcs TerminateAccount "$(service)" | result)" success
	gone() { [[ $(sql "SELECT count(*) FROM hosting_accounts WHERE name = '$made' AND removed_at IS NULL") == 0 ]] && ! id "$made" >/dev/null 2>&1; }
	if within 360 gone; then ok "$made is gone"; else fail "$made is still there: $(sql "SELECT leaving_since, removal_problem FROM hosting_accounts WHERE name = '$made'")"; fi
	has "what WHMCS says of it" "$(whmcs AdminServicesTabFields "$(service)" | result)" "there is no project for this service"
	expect "ended once more" "$(whmcs TerminateAccount "$(service)" | result)" success
	;;
whmcs-over)
	has "the key does nothing" "$(whmcs TestConnection | result)" "this key is not good"
	kill "$(<"$state/pid")" 2>/dev/null || true
	sed -i '/ panel\.iktest$/d' /etc/hosts
	mv "$state" "$state.$(date +%s)"
	;;
*) usage ;;
esac
((failures == 0))
