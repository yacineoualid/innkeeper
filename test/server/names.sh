#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks selling domains (ADR-0053), for the browser test of the server checks (docs/testing.md);
# account.sh runs it as root. The registrar is made up (test/registrars), and so is the registry:
# it is the one of dns.sh, whose dns-world comes first.
#
#   names.sh names-world NAME UID                  the made-up registrar answers, Innkeeper asks no
#                                                  other, and the made-up registry has .de, too
#   names.sh names-old NAME UID DOMAIN             the host has had DOMAIN at the registrar for years
#   names.sh names-there NAME UID DOMAIN SECONDS   within so many seconds, the registrar has DOMAIN,
#                                                  locked, with this server's name servers and the
#                                                  key of its DNS. Then the registry leads there, and
#                                                  a resolver believes what the server says of it
#   names.sh names-kept NAME UID WORD              WORD is written nowhere: the password for the registrar,
#                                                  or what somebody said of the site they plan
#   names.sh names-code NAME UID DOMAIN CODE       CODE is the one with which DOMAIN moves, and is
#                                                  written nowhere
#   names.sh names-attacks NAME UID DOMAIN         what a stranger cannot do: call what is not theirs,
#                                                  have DOMAIN, pay less for one, ask without end; and
#                                                  that nobody writes down what they look for
#   names.sh names-back NAME UID DOMAIN SECONDS    the withdrawal from an order with DOMAIN has waited
#                                                  for its day (shop.sh shop-day): within so many
#                                                  seconds the domain is with its registry again
#
# Never run it on a server that matters.
set -euo pipefail
export LC_ALL=C.UTF-8

panel=http://127.0.0.1:8443
registrar=http://127.0.0.1:12121
server=192.0.2.10
state=/var/tmp/ik-server-checks/dns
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
	sed -n '8,24p' "$0" >&2
	exit 2
}
[[ $EUID -eq 0 ]] || {
	echo "names.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
[[ $2 =~ ^[a-z][a-z0-9]*$ && $3 =~ ^[0-9]+$ ]] || usage
action=$1 domain=${4:-}
case $action in
names-old | names-there | names-code | names-attacks | names-back) [[ $domain =~ ^[a-z0-9-]+\.de$ ]] || usage ;;
esac

dump=$(mktemp) said=$(mktemp)
trap 'rm -f "$dump" "$said"' EXIT
# written WHAT WORD: WORD is neither in the database nor in a log
written() {
	(cd / && runuser -u innkeeper -- pg_dump -d innkeeper --data-only) >"$dump" 2>"$said" || {
		cat "$said" >&2
		exit 1
	}
	expect "$1 is not in the database" "$(grep -cF -- "$2" "$dump" || true)" 0
	expect "nor in the log of the control plane or the edge" "$(journalctl -u innkeeper-core -u innkeeper-edge --no-pager -q | grep -cF -- "$2" || true)" 0
}

# sql: runs what comes in, with :'domain'
sql() { (cd / && runuser -u innkeeper -- psql -d innkeeper -X -qAt -v ON_ERROR_STOP=1 -v domain="$domain" -1); }

# of EXPRESSION: something about the domain d, as the registrar has it. Nothing if it does not.
of() {
	curl -fs --noproxy '*' --max-time 10 "$registrar/made-up/domain?name=$domain" | python3 -I -c '
import base64, hashlib, json, struct, sys

def ds(d):
    """What the registry has of the key: its tag, algorithm and SHA-256."""
    k = d["Keys"][0]
    data = struct.pack("!HBB", k["Flags"], k["Protocol"], k["Algorithm"]) + base64.b64decode(k["PublicKey"])
    tag = sum(b if i % 2 else b << 8 for i, b in enumerate(data))
    name = b"".join(bytes([len(l)]) + l.encode() for l in d["Name"].split(".")) + b"\0"
    return tag + (tag >> 16) & 0xFFFF, k["Algorithm"], hashlib.sha256(name + data).hexdigest()

d = json.load(sys.stdin)
print(*eval(sys.argv[1]))' "$1" 2>/dev/null || true
}

# from is the address of whoever calls here, as each may call only so often.
from=127.0.0.5
# call SERVICE/METHOD JSON: what the control plane answers somebody who is not signed in: the
# status, a blank and the body
call() {
	curl -sS --noproxy '*' --interface "$from" --max-time 30 -o /dev/stdout -w '\n%{http_code}' -H 'Content-Type: application/json' -H 'Connect-Protocol-Version: 1' --data-binary "$2" "$panel/rpc/$1" |
		{ mapfile -t all; printf '%s %s\n' "${all[-1]}" "${all[*]:0:${#all[@]}-1}"; }
}
status() { call "$@" | cut -d' ' -f1; }
finds() { call innkeeper.shop.v1.ShopService/FindNames "{\"text\":\"$1\",\"language\":\"en\"}"; }

# within SECONDS WHAT COMMAND...: tries until the command says yes
within() {
	local most=$1 what=$2 began=$SECONDS
	shift 2
	until "$@"; do
		if ((SECONDS - began >= most)); then
			fail "$what: not within $most seconds"
			return 0
		fi
		sleep 1
	done
	ok "$what, after $((SECONDS - began)) seconds"
}

case $action in
names-world)
	(($# == 3)) || usage
	# With a password that is made up, too, nobody may ask the real one.
	systemctl show innkeeper-core.service -p Environment | grep -qF "INNKEEPER_OPENPROVIDER_URL=$registrar" || {
		echo "names.sh: the control plane would ask the real registrar" >&2
		exit 2
	}
	expect "the made-up registrar answers" "$(curl -s --noproxy '*' -o /dev/null -w '%{http_code}' "$registrar/made-up/domain?name=nobody.de")" 404
	grep -qx 'ending de' "$state/world" || echo 'ending de' >>"$state/world"
	expect "the registry for .de" "$(dig +short +time=3 de NS | xargs)" ns.registry.iktest.
	expect "a domain that nobody has" "$(dig +time=3 nobody.de A | grep -o 'status: [A-Z]*')" "status: NXDOMAIN"
	;;
names-old)
	(($# == 4)) || usage
	expect "$domain is in the account" "$(curl -s --noproxy '*' -o /dev/null -w '%{http_code}' -d "name=$domain" -d days=60 "$registrar/made-up/there")" 200
	;;
names-there)
	(($# == 5)) || usage
	[[ $5 =~ ^[0-9]+$ ]] || usage
	there() { [[ $(of '[d["State"]]') == active ]]; }
	within "$5" "the registrar has $domain" there
	locked() { [[ $(of '[d["Locked"]]') == True ]]; }
	within 60 "it is locked" locked
	expect "its name servers" "$(of 'd["NameServers"]')" "ns1.host.iktest ns2.host.iktest"
	keyed() { [[ $(of '[len(d["Keys"] or [])]') == 1 ]]; }
	# A minute later, if the name server did not have it yet when Innkeeper first looked.
	within 120 "it has the key of its DNS" keyed
	read -r tag algorithm hash <<<"$(of 'ds(d)')"
	sed -i "/^lead $domain /d; /^signed $domain /d" "$state/world"
	printf 'lead %s %s\nsigned %s %s %s 2 %s\n' "$domain" "$(of 'd["NameServers"]')" "$domain" "$tag" "$algorithm" "$hash" >>"$state/world"
	echo "trust-anchors { \"$domain.\" static-ds $tag $algorithm 2 \"$hash\"; };" >"$state/anchor-$domain"
	# Its records come once it is registered.
	leads() { [[ $(dig +short +time=3 "$domain" A) == "$server" ]]; }
	within 60 "the registry leads there, and it to the site" leads
	got=$(ip netns exec ikdns delv -a "$state/anchor-$domain" "+root=$domain" "@$server" "$domain" A 2>&1 | grep -m 1 '^; ' || true)
	expect "a resolver that knows the registry's key" "$got" "; fully validated"
	;;
names-kept)
	(($# == 4)) || usage
	written "what nobody has to know" "$4"
	;;
names-code)
	(($# == 5)) || usage
	[[ ${#5} -ge 8 ]] || usage
	expect "the registrar's code for $domain" "$(of '[d["Code"]]')" "$5"
	expect "it is locked" "$(of '[d["Locked"]]')" False
	written "the code" "$5"
	;;
names-attacks)
	(($# == 4)) || usage
	for method in SoldDomainService/ListSoldDomains SoldDomainService/GiveUnsoldDomain OwnDomainService/ListOwnDomains OwnDomainService/ReadMovingCode RegistrarService/ListRegistrars RegistrarService/ConnectRegistrar TldService/ListTlds; do
		expect "a stranger cannot call $method" "$(status "innkeeper.domain.v1.$method" '{}')" 401
	done
	idea=a-very-secret-idea-for-a-shop
	expect "somebody looks for a name" "$(finds "$idea.de" | grep -c DOMAIN_FREE_YES || true)" 1
	written "what they look for" "$idea"

	# order NAME CHANGE: orders hosting with a domain, as the page does, after a change to what it
	# sends, in Python
	order() {
		python3 -I - "${panel#http://}" "$from" "$1" "$2" <<-'PY'
			import http.client, json, sys
			panel, own, name, change = sys.argv[1:]
			def call(method, body):
			    c = http.client.HTTPConnection(panel, timeout=30, source_address=(own, 0))
			    c.request("POST", f"/rpc/innkeeper.shop.v1.ShopService/{method}", json.dumps(body), {"Content-Type": "application/json", "Connect-Protocol-Version": "1"})
			    answer = json.load(c.getresponse())
			    if "code" in answer:
			        print(method, answer["code"])
			        sys.exit()
			    return answer
			front = call("ReadShopfront", {"language": "en"})
			where = {"lines": ["Nowhere 1"], "postcode": "80331", "city": "München", "country": "DE"}
			what = {"priceId": front["goods"][0]["offers"][0]["priceId"], "language": "en", "buyer": {"name": "Mallory Maus", "email": "mallory@evil.example", "address": where}}
			alone = call("Quote", what)
			what["wish"] = {"name": name, "holder": {"firstName": "Mallory", "lastName": "Maus", "street": "Nowhere 1", "postcode": "80331", "city": "München", "country": "DE", "email": "mallory@evil.example", "phone": "+49 89 123456"}}
			q = call("Quote", what)
			order = {"what": what, "gross": q["gross"], "facts": q["facts"], "consents": q["consents"], "keepText": q.get("keepText", ""), "begins": "SITE_BEGINS_EMPTY"}
			exec(change)
			call("PlaceOrder", order)
			print("ordered")
		PY
	}
	bills() { sql <<<'SELECT count(*) FROM invoices'; }
	before=$(bills)
	expect "an order for a domain that somebody has here" "$(order "$domain" pass)" "PlaceOrder failed_precondition"
	expect "a domain for the price of the hosting alone" "$(order "$idea.de" 'order["gross"] = alone["gross"]')" "PlaceOrder aborted"
	expect "one without the holder's yes to the registrar's contract" "$(order "$idea.de" 'order["consents"] = alone["consents"]')" "PlaceOrder invalid_argument"
	expect "one with an ending that is not on sale" "$(order "$idea.zip" pass)" "PlaceOrder failed_precondition"
	expect "none of this is a bill" "$(bills)" "$before"

	# Whoever asks without end is held back, before the registrar closes the host's account.
	from=127.0.0.6
	for i in {1..60}; do finds "idea-$i.de" | cut -d' ' -f1; done | sort | uniq -c | xargs >"$dump"
	read -r answered _ held code <"$dump" || true
	if [[ ${code:-} == 429 ]] && ((answered <= 40 && held >= 20)); then ok "of 60 questions at once, $held are held back"; else fail "60 questions at once: $(cat "$dump")"; fi
	;;
names-back)
	(($# == 5)) || usage
	[[ $5 =~ ^[0-9]+$ ]] || usage
	gone() { [[ $(of '[d["State"]]') != active ]]; }
	within "$5" "$domain is with its registry again" gone
	sed -i "/^lead $domain /d; /^signed $domain /d" "$state/world"
	back() { [[ $(sql <<<"SELECT state FROM domains WHERE name = :'domain'") == ended ]]; }
	within 90 "Innkeeper has looked, and knows that" back
	;;
*) usage ;;
esac

if ((failures > 0)); then
	echo "$failures check(s) failed" >&2
	exit 1
fi
