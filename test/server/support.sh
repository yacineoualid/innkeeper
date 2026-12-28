#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks the support desk (ADR-0054), for the browser test of the server checks
# (docs/testing.md); account.sh runs it as root. The mailbox is a real one on this server
# (post.sh), and customers write from far.iktest, in the network of dns.sh.
#
#   support.sh support-world NAME UID                    the control plane trusts the certificate of
#                                                        the server's own mail server, and far.iktest
#                                                        signs its emails
#   support.sh support-tried NAME UID ADDRESS            the relay got the email with which Innkeeper
#                                                        tries ADDRESS out: it goes into that mailbox
#   support.sh support-writes NAME UID ADDRESS FROM signed|forged SUBJECT TEXT
#                                                        FROM writes to ADDRESS, with a picture and a web
#                                                        page. Forged is without the signature
#   support.sh support-answers NAME UID ADDRESS FROM SUBJECT TEXT
#                                                        FROM answers the last email that they got with
#                                                        SUBJECT, signed, under another subject
#   support.sh support-kept NAME UID WORD                WORD is written nowhere in the open
#   support.sh support-attacks NAME UID TICKET           what a stranger cannot do
#   support.sh support-forgotten NAME UID                nothing secret of tickets is left
#   support.sh support-end NAME UID                      the control plane trusts as before
#
# Never run it on a server that matters.
set -euo pipefail
export LC_ALL=C.UTF-8

here=$(cd "$(dirname "$0")" && pwd)
panel=http://127.0.0.1:8443
state=/var/tmp/ik-server-checks/support
world=/var/tmp/ik-server-checks/dns/world
mails=/var/lib/ik-server-checks/mail/emails
pebble_root=/var/tmp/ik-server-checks/acme/root.pem
server=192.0.2.10 visitor=198.18.53.80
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
	sed -n '9,25p' "$0" >&2
	exit 2
}
[[ $EUID -eq 0 ]] || {
	echo "support.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
[[ $2 =~ ^[a-z][a-z0-9]*$ && $3 =~ ^[0-9]+$ ]] || usage
action=$1 name=$2 uid=$3
shift 3

# trust yes|no: whether the system trusts the authority of these checks, from which the mail
# server has its certificate. The control plane reads whom it trusts when it starts.
trust() {
	local at=/etc/pki/ca-trust/source/anchors/innkeeper-pebble.crt renew=update-ca-trust
	if command -v update-ca-certificates >/dev/null; then
		at=/usr/local/share/ca-certificates/innkeeper-pebble.crt renew=update-ca-certificates
	fi
	if [[ $1 == yes ]]; then install -m 0644 "$pebble_root" "$at"; else unlink "$at"; fi
	"$renew" >/dev/null 2>&1
	systemctl restart innkeeper-core.service
	local i
	for ((i = 0; i < 60; i++)); do
		curl -fs --noproxy '*' --max-time 5 -o /dev/null "$panel/" && break
		sleep 1
	done
	expect "the control plane" "$(systemctl is-active innkeeper-core.service)" active
}

# post ADDRESS FROM: brings what comes in, as another provider does
post() {
	local said
	said=$(ip netns exec ikdns python3 -I "$here/postworld.py" write "$visitor" "$server" "$2" "$1")
	expect "$2 writes to $1" "$said" taken
}
sign() { python3 -I "$here/postworld.py" signed far.iktest "$state/key.pem"; }

# last TO SUBJECT: the file with the last email to somebody whose subject begins so
last() {
	local f found="" i
	for ((i = 0; i < 60; i++)); do
		for f in "$mails"/*.txt; do
			if grep -qxF "To: $1" "$f" && grep -q "^Subject: " "$f" && [[ $(sed -n 's/^Subject: //p' "$f" | head -1) == "$2"* ]]; then found=$f; fi
		done
		[[ -z $found ]] || break
		sleep 1
	done
	[[ -n $found ]] || return 1
	printf '%s' "$found"
}

sql() { (cd / && runuser -u innkeeper -- psql -d innkeeper -X -qAt -v ON_ERROR_STOP=1 -c "$1"); }

# status SERVICE/METHOD JSON: what a stranger's call is answered with
status() {
	curl -sS --noproxy '*' --max-time 30 -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' -H 'Connect-Protocol-Version: 1' --data-binary "$2" "$panel/rpc/innkeeper.support.v1.$1"
}

case $action in
support-world)
	(($# == 0)) || usage
	mkdir -p "$state"
	chmod 700 "$state"
	openssl genrsa -out "$state/key.pem" 2048 2>/dev/null
	# The shop's part of the browser test has begun the DNS anew.
	bash "$here/post.sh" post-far "$name" "$uid"
	# And its part about mail has closed the mail server's ports.
	bash "$here/post.sh" post-ports "$name" "$uid" open
	sed -i '/^old s\._domainkey\.far\.iktest /d' "$world"
	echo "old s._domainkey.far.iktest TXT v=DKIM1; k=rsa; p=$(openssl rsa -in "$state/key.pem" -pubout -outform DER 2>/dev/null | base64 -w 0)" >>"$world"
	expect "the DNS has the key of far.iktest" "$(dig +short +time=3 s._domainkey.far.iktest TXT | grep -c 'v=DKIM1' || true)" 1
	# What is signed here is what the server's own check calls signed.
	expect "a signature fits it" "$(printf 'From: a@far.iktest\nSubject: x\n\nhello  you\n\n\n' | sign | python3 -I "$here/postworld.py" checked "$(dig +short +time=3 s._domainkey.far.iktest TXT)" 2>&1)" far.iktest
	trust yes
	;;
support-tried)
	(($# == 1)) || usage
	file=$(last "$1" "Innkeeper tries out this address") || {
		fail "the relay got no email to $1"
		exit 1
	}
	ok "the relay got the email to $1"
	doveadm save -u "$1" -m INBOX <"${file%.txt}.eml"
	;;
support-writes)
	(($# == 5)) || usage
	[[ $3 == signed || $3 == forged ]] || usage
	python3 -I - "$1" "$2" "$4" "$5" >"$state/message" <<-'P'
		import base64, sys
		from email.message import EmailMessage
		from email.utils import formatdate, make_msgid
		to, sender, subject, text = sys.argv[1:]
		m = EmailMessage()
		m["From"], m["To"], m["Subject"], m["Date"] = f"Olga Far <{sender}>", to, subject, formatdate()
		m["Message-ID"] = make_msgid(domain="far.iktest")
		m.set_content(text)
		dot = base64.b64decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
		m.add_attachment(dot, maintype="image", subtype="png", filename="screen.png")
		m.add_attachment(b"<!doctype html><script>alert(1)</script>", maintype="application", subtype="octet-stream", filename="page.html")
		sys.stdout.write(m.as_string())
	P
	if [[ $3 == signed ]]; then sign <"$state/message" >"$state/letter"; else cp "$state/message" "$state/letter"; fi
	post "$1" "$2" <"$state/letter"
	;;
support-answers)
	(($# == 4)) || usage
	file=$(last "$2" "$3") || {
		fail "$2 got no email '$3'"
		exit 1
	}
	id=$(sed -n 's/^Message-ID: //p' "$file" | head -1)
	printf 'From: Olga Far <%s>\nTo: %s\nSubject: Something else\nDate: %s\nMessage-ID: <%s@far.iktest>\nIn-Reply-To: %s\n\n%s\n\nOn Monday the support <%s> wrote:\n> All of what we wrote.\n' \
		"$2" "$1" "$(date -R)" "$(date +%s%N)" "$id" "$4" "$1" | sign >"$state/letter"
	post "$1" "$2" <"$state/letter"
	;;
support-kept)
	(($# == 1)) || usage
	[[ ${#1} -ge 8 ]] || usage
	dump=$(mktemp)
	trap 'unlink "$dump"' EXIT
	(cd / && runuser -u innkeeper -- pg_dump -d innkeeper --data-only) >"$dump"
	expect "it is not in the database" "$(grep -cF -- "$1" "$dump" || true)" 0
	expect "nor as bytes" "$(grep -cF -- "$(printf '%s' "$1" | od -An -v -tx1 | tr -d ' \n')" "$dump" || true)" 0
	expect "nor in the log of the control plane or the edge" "$(journalctl -u innkeeper-core -u innkeeper-edge --no-pager -q | grep -cF -- "$1" || true)" 0
	expect "nor in an email" "$(grep -lF -- "$1" "$mails"/*.txt | wc -l)" 0
	;;
support-attacks)
	(($# == 1)) || usage
	file=$(sql "SELECT id FROM ticket_files WHERE message_id IS NOT NULL LIMIT 1")
	[[ -n $file ]] || fail "there is no file"
	for call in DeskService/ListTickets DeskService/ReadTicketSecret MailboxService/ListSupportMailboxes MailboxService/ConnectSupportMailbox BesideService/AnswerTogether BesideService/JoinTickets HelpService/ListMyTickets HelpService/AskForHelp; do
		expect "a stranger cannot call $call" "$(status "$call" '{}')" 401
	done
	expect "nor read a ticket" "$(status DeskService/ReadTicket "{\"id\":\"$1\"}")" 401
	expect "nor one in the panel" "$(status HelpService/ReadMyTicket "{\"id\":\"$1\"}")" 401
	expect "nor have its file" "$(status TicketFileService/ReadTicketFile "{\"id\":\"$file\"}")" 401
	expect "nor send one" "$(status TicketFileService/AddTicketFile '{"name":"a.txt","size":1,"content":"eA=="}')" 401
	;;
support-forgotten)
	(($# == 0)) || usage
	expect "secrets in tickets" "$(sql 'SELECT count(*) FROM ticket_messages WHERE secret_sealed IS NOT NULL')" 0
	expect "that there was one is known" "$(sql 'SELECT count(*) FROM ticket_messages WHERE had_secret')" 1
	;;
support-end)
	(($# == 0)) || usage
	sed -i '/^old s\._domainkey\.far\.iktest /d' "$world"
	bash "$here/post.sh" post-ports "$name" "$uid" close
	trust no
	;;
*) usage ;;
esac
((failures == 0))
