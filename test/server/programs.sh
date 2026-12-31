#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks programs of others and webhooks (ADR-0057), for the browser test of the server checks
# (docs/testing.md); account.sh runs it as root. It runs the programs in examples/, as somebody does
# who copied them.
#
#   programs.sh programs-listen NAME UID KEY SECRET     examples/programs/webhook.py listens in a
#                                                       network of its own, at
#                                                       https://program.iktest:9443
#   programs.sh programs-heard NAME UID SECONDS TEXT    within so many seconds, it has heard a line
#                                                       that has TEXT
#   programs.sh programs-host NAME UID KEY              a program of the host's: what its key may do
#                                                       and what not, a call that comes twice, the
#                                                       list of what happened, and a month's bills
#   programs.sh programs-project NAME UID KEY DOMAIN    a program for the project alone: it proves DOMAIN
#                                                       with a record, and may not remove it; a new
#                                                       version of an app, and nothing of others
#   programs.sh programs-attacks NAME UID KEY           what a stranger cannot do, and that the key is
#                                                       written nowhere
#   programs.sh programs-over NAME UID KEY              KEY is good for nothing any more, and the
#                                                       receiver goes
#
# Never run it on a server that matters.
set -euo pipefail
export LC_ALL=C.UTF-8

here=$(dirname "$(readlink -f "$0")")
examples=$here/../../examples/programs
panel=http://127.0.0.1:8443
nameserver=127.0.0.1 # where it always answers; the address of dns.sh is gone by now
network=ikprog
state=/var/tmp/ik-server-checks/programs
authority=/var/lib/ik-server-checks/mail # of mail.sh, which the server trusts since its installation
failures=0
ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
# expect WHAT GOT WANT
expect() {
	if [[ $2 == "$3" ]]; then ok "$1: ${2:0:200}"; else fail "$1: got '${2:0:400}', want '$3'"; fi
}
usage() {
	sed -n '8,23p' "$0" >&2
	exit 2
}
[[ $EUID -eq 0 ]] || {
	echo "programs.sh: run me as root" >&2
	exit 2
}
(($# >= 4)) || usage
[[ $2 =~ ^[a-z][a-z0-9]*$ && $3 =~ ^[0-9]+$ ]] || usage
action=$1 name=$2 key=$4

said=$(mktemp)
trap 'unlink "$said"' EXIT
# call KEY VERB PATH [JSON] [HEADER]: prints the status, and leaves the answer in $said
call() {
	curl -sS --noproxy '*' --max-time 30 -o "$said" -w '%{http_code}' -X "$2" "$panel/api/v1$3" ${1:+-H "Authorization: Bearer $1"} \
		${4:+-H 'Content-Type: application/json' --data-binary "$4"} ${5:+-H "$5"}
}
answer() { jq -r "$1" "$said"; }
sql() { (cd / && runuser -u innkeeper -- psql -d innkeeper -X -qAt -v ON_ERROR_STOP=1 -c "$1"); }
dump() { (cd / && runuser -u innkeeper -- pg_dump -d innkeeper); }
# copied PROGRAM ARGS: runs one of the examples with the key
copied() {
	local program=$1
	shift
	env -i PATH="$PATH" LC_ALL=C.UTF-8 INNKEEPER_URL="$panel" INNKEEPER_KEY="$key" no_proxy='*' ${CERTBOT_DOMAIN:+CERTBOT_DOMAIN="$CERTBOT_DOMAIN" CERTBOT_VALIDATION="$CERTBOT_VALIDATION"} "$examples/$program" "$@"
}
command -v jq >/dev/null || {
	if command -v apt-get >/dev/null; then
		DEBIAN_FRONTEND=noninteractive apt-get install -yq jq >/dev/null 2>&1
	else dnf install -yq jq >/dev/null 2>&1; fi
}

case $action in
programs-listen)
	(($# == 5)) || usage
	mkdir -p "$state"
	chmod 700 "$state"
	ip netns add "$network"
	ip link add ikprog0 type veth peer name world netns "$network"
	ip addr add 10.88.7.1/30 dev ikprog0
	ip link set ikprog0 up
	ip -n "$network" addr add 10.88.7.2/30 dev world
	ip -n "$network" link set world up
	ip -n "$network" link set lo up
	if ! grep -q ' program.iktest$' /etc/hosts; then
		echo "10.88.7.2 program.iktest" >>/etc/hosts
		sleep 6 # a Go program looks every five seconds whether that file changed
	fi
	openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -subj /CN=program.iktest -keyout "$state/key.pem" -out "$state/request.pem" 2>/dev/null
	openssl x509 -req -in "$state/request.pem" -CA "$authority/ca.pem" -CAkey "$authority/ca.key" -CAcreateserial -days 30 \
		-extfile <(printf 'subjectAltName=DNS:program.iktest\n') -out "$state/cert.pem" 2>/dev/null
	# The panel listens on this server alone, and the program is somewhere else.
	setsid python3 -I "$here/passon.py" out "$state/panel" 8443 >/dev/null 2>&1 </dev/null &
	echo $! >"$state/pids"
	setsid ip netns exec "$network" python3 -I "$here/passon.py" in "$state/panel" 8443 >/dev/null 2>&1 </dev/null &
	echo $! >>"$state/pids"
	setsid ip netns exec "$network" env -i PATH="$PATH" LC_ALL=C.UTF-8 no_proxy='*' INNKEEPER_URL="$panel" INNKEEPER_KEY="$key" WEBHOOK_SECRET="$5" \
		TLS_CERTIFICATE="$state/cert.pem" TLS_KEY="$state/key.pem" python3 -I "$examples/webhook.py" 9443 10.88.7.2 >"$state/heard" 2>&1 </dev/null &
	echo $! >>"$state/pids"
	for _ in {1..40}; do
		(exec 3<>/dev/tcp/10.88.7.2/9443) 2>/dev/null && break
		sleep 0.5
	done
	expect "the example program listens" "$(curl -s --noproxy '*' --max-time 5 --cacert "$authority/ca.pem" -o /dev/null -w '%{http_code}' -d '{}' https://program.iktest:9443/)" 401
	;;
programs-heard)
	(($# == 5)) || usage
	for ((i = 0; i < 2 * $4; i++)); do
		grep -qF -- "$5" "$state/heard" && break
		sleep 0.5
	done
	if grep -qF -- "$5" "$state/heard"; then ok "it has heard: $(grep -F -- "$5" "$state/heard" | tail -1)"; else fail "it never heard of $5: $(tail -5 "$state/heard")"; fi
	;;
programs-host)
	expect "a list" "$(call "$key" GET /customers) $(answer '.customers | type')" "200 array"
	expect "what is not ticked" "$(call "$key" GET /servers) $(answer .message)" '403 this program may not do that: it needs "see" for Servers'
	expect "what no key can do" "$(curl -sS --noproxy '*' -o "$said" -w '%{http_code}' -H "Authorization: Bearer $key" -H 'Content-Type: application/json' -H 'Connect-Protocol-Version: 1' -d '{}' "$panel/rpc/innkeeper.program.v1.ProgramService/ListPrograms") $(answer .code)" "403 permission_denied"
	# Two calls that are one.
	once="Idempotency-Key: programs-$RANDOM$RANDOM"
	new='{"name": "Made by a program", "ownerEmail": "owner@made-by-a-program.example"}'
	expect "a new customer" "$(call "$key" POST /customers "$new" "$once")" 200
	made=$(answer .customer.id)
	expect "the same call again" "$(call "$key" POST /customers "$new" "$once") $(answer .customer.id)" "200 $made"
	expect "which is there once" "$(sql "SELECT count(*) FROM organizations WHERE name = 'Made by a program'")" 1
	expect "something else with that key" "$(call "$key" POST /customers '{"name": "Another", "ownerEmail": "owner@another.example"}' "$once")" 422
	# What happened, from the last one on.
	for _ in {1..20}; do
		call "$key" GET '/events?most=1000' >/dev/null
		last=$(answer "[.events[] | select(.data.id == \"$made\")][0].id // empty")
		[[ -z $last ]] || break
		sleep 0.5
	done
	expect "the list has it" "$(answer "[.events[] | select(.data.id == \"$made\") | .type] | join(\" \")")" customer.created
	expect "away with them" "$(call "$key" DELETE "/customers/$made")" 200
	for _ in {1..20}; do
		call "$key" GET "/events?after=$last" >/dev/null
		[[ $(answer "[.events[].data.id | select(. == \"$made\")] | length") == 0 ]] || break
		sleep 0.5
	done
	expect "and what came after that" "$(answer "[.events[] | select(.data.id == \"$made\") | .type] | join(\" \")")" customer.removed
	expect "nothing of people is in it" "$(grep -c "Made by" "$said" || true)" 0
	# A month's bills, of which this server has written some. In the last hours of a month it is
	# the next one already where the host is, and some bills have that day.
	month=$(date -u +%Y-%m)
	copied bills.py "$month" >"$state/bills.csv"
	expect "the example writes a month's bills" "$(head -1 "$state/bills.csv")" number,date,kind,customer,currency,net,tax,gross,owed
	expect "all of them" "$(($(python3 -I -c 'import csv, sys; print(len(list(csv.reader(open(sys.argv[1])))))' "$state/bills.csv") - 1))" \
		"$(sql "SELECT count(*) FROM invoices WHERE number IS NOT NULL AND to_char(issued_on, 'YYYY-MM') = '$month'")"
	;;
programs-project)
	(($# == 5)) || usage
	domain=$5
	expect "it sees one project" "$(call "$key" GET /projects) $(answer '[.accounts[].name] | join(" ")')" "200 $name"
	project=$(answer .accounts[0].id)
	expect "and no bills" "$(call "$key" GET /bills)" 403
	other=$(sql "SELECT id FROM hosting_accounts WHERE id <> '$project' ORDER BY created_at LIMIT 1")
	if [[ -n $other ]]; then expect "nor somebody else's" "$(call "$key" GET "/projects/$other/apps")" 404; fi

	expect "it sees the domain" "$(call "$key" GET "/projects/$project/zones") $(answer '[.zones[].name] | join(" ")')" "200 $domain"
	zone=$(answer '.zones[0].id')
	word=$(head -c 30 /dev/urandom | base64 -w 0 | tr '+/' '-_')
	proof() { dig +short +time=3 +tries=2 "@$nameserver" "_acme-challenge.$domain" TXT; }
	CERTBOT_DOMAIN=$domain CERTBOT_VALIDATION=$word copied certificate.sh add
	expect "the name server has the record of the example" "$(proof)" "\"$word\""
	CERTBOT_DOMAIN=$domain CERTBOT_VALIDATION=$word copied certificate.sh remove
	for _ in {1..20}; do
		[[ -n $(proof) ]] || break
		sleep 1
	done
	expect "and then not any more" "$(proof)" ""
	expect "it may not remove the domain" "$(call "$key" DELETE "/zones/$zone")" 403

	# shellcheck disable=SC2016 # it is for the project's own shell
	expect "an app" "$(call "$key" POST "/projects/$project/apps" '{"kind": "PROCESS_KIND_WORKER", "name": "ikversion", "settings": {"command": "sleep infinity", "buildCommand": "echo a new version >> version.txt; echo built by $(id -un)"}}')" 200
	app=$(answer .process.id)
	for _ in {1..60}; do
		call "$key" GET "/projects/$project/apps" >/dev/null
		[[ $(answer ".processes[] | select(.id == \"$app\") | .state") == PROCESS_STATE_RUNNING ]] && break
		sleep 1
	done
	# systemd's own lines are in it, too.
	copied new-version.sh ikversion >"$state/build" 2>&1 || true
	expect "the example puts a new version online" "$(grep -xF "built by $name" "$state/build") $(tail -1 "$state/build")" "built by $name the new version is online"
	version=$(getent passwd "$name" | cut -d: -f6)/version.txt
	expect "in the project, once" "$(cat "$version")" "a new version"
	unlink "$version"
	expect "a build that fails" "$(call "$key" PATCH "/apps/$app" '{"settings": {"command": "sleep infinity", "buildCommand": "echo this is broken; exit 3"}}')" 200
	if copied new-version.sh ikversion >"$state/build" 2>&1; then fail "a broken build is online"; else expect "it says so" "$(grep -xF "this is broken" "$state/build") $(tail -1 "$state/build")" "this is broken the build failed: FAILED"; fi
	expect "away with it" "$(call "$key" DELETE "/apps/$app")" 200
	;;
programs-attacks)
	expect "without a key" "$(call "" GET /customers)" 401
	expect "with another one" "$(call "ikp_${key:5}x" GET /customers)" 401
	expect "with the key in the address" "$(call "" GET "/customers?key=$key")" 401
	expect "with the key as a cookie" "$(curl -sS --noproxy '*' -o /dev/null -w '%{http_code}' -H "Cookie: __Host-innkeeper=$key; Authorization=$key" "$panel/api/v1/customers")" 401
	expect "from the page of somebody else" "$(call "$key" POST /customers '{"name": "x"}' 'Origin: https://evil.example')" 403
	expect "a path that is none" "$(call "$key" GET /projects/../customers/%2e%2e)" 404
	expect "a method of the contract" "$(call "$key" GET /innkeeper.customer.v1.CustomerService/ListCustomers)" 404
	expect "more than 4 MB" "$(head -c 5000000 /dev/zero | tr '\0' x | curl -sS --noproxy '*' --max-time 30 -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $key" -H 'Content-Type: application/json' --data-binary @- "$panel/api/v1/customers")" 413
	expect "the description is for everybody" "$(call "" GET /openapi.json) $(answer .openapi)" "200 3.1.0"
	# Somebody without the secret says that something happened.
	forged() {
		curl -s --noproxy '*' --max-time 5 --cacert "$authority/ca.pem" -o /dev/null -w '%{http_code}' -H "webhook-id: x" -H "webhook-timestamp: $(date +%s)" -H "webhook-signature: v1,${1:-}" \
			-d '{"id":"x","type":"forged","data":{"id":"x"}}' https://program.iktest:9443/
	}
	expect "a forged event" "$(forged "$(head -c 32 /dev/urandom | base64 -w 0)") $(forged) $(grep -c forged "$state/heard" || true)" "401 401 0"
	# The key is in no log and not in the database, and the secrets are sealed.
	expect "the key in the journal" "$(journalctl -u 'innkeeper*' --since -2h -o cat | grep -cF "$key" || true)" 0
	expect "the key in the database" "$(dump | grep -cF "$key" || true)" 0
	expect "what is kept of it" "$(sql "SELECT count(*) FROM program_keys WHERE hash = sha256(convert_to('$key', 'UTF8'))")" 1
	expect "a secret in the database" "$(dump | grep -c whsec_ || true)" 0
	;;
programs-over)
	expect "the key does nothing" "$(call "$key" GET /customers)" 401
	while read -r pid; do kill "$pid" 2>/dev/null || true; done <"$state/pids"
	ip netns pids "$network" | xargs -r kill
	ip netns delete "$network"
	sed -i '/ program\.iktest$/d' /etc/hosts
	expect "the program is gone" "$(ip netns list | grep -c "^$network" || true)" 0
	;;
*) usage ;;
esac
((failures == 0))
