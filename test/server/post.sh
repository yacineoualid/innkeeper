#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks of the mail server for the projects' domains (ADR-0037), for account.sh,
# which passes its own arguments on. Run it as root on the server, after
# `dns.sh dns-world`, whose network has the rest of the internet:
#
#   post.sh post-world NAME UID DOMAIN
#       a mail server at mail.DOMAIN, where the domain's mail was so far, which also
#       has far.iktest
#   post.sh post-early NAME UID DOMAIN
#       the domain's mail does not lead here yet: others hear "later", and what the
#       project's own programs send goes to the old provider
#   post.sh post-in NAME UID DOMAIN BOX PASSWORD
#       others write to BOX@DOMAIN, to BOX+shop@ and to info@, and all of it is in the
#       mailbox. nobody@ is refused, and so is who wants to send through here
#   post.sh post-full NAME UID DOMAIN BOX
#       a mailbox of 10 MiB takes mail until it is full, and then refuses it
#   post.sh post-programs NAME UID DOMAIN BOX PASSWORD
#       a mail program signs in with a certificate that it trusts, for IMAP, POP3 and
#       sending, moves and deletes, and cannot write as somebody else
#   post.sh post-signed NAME UID DOMAIN BOX PASSWORD
#       what the mailbox sends has a signature that fits the key in the domain's DNS,
#       and does not say from where it was sent
#   post.sh post-first NAME UID DOMAIN BOX PASSWORD
#       the first mail of a new domain: a message comes in, one goes out, and others see
#       from SPF, DKIM and DMARC that it is the domain's
#   post.sh post-forward NAME UID DOMAIN
#       info@ also leads to olga@far.iktest: it arrives there with a sender of this
#       server, to whom a report of failure finds its way back, but none with a false seal
#   post.sh post-projects NAME UID DOMAIN BOX PASSWORD
#       the project's own programs send without a password, a stranger's name is turned
#       round, and they get at nobody's mail, passwords and keys
#   post.sh post-attacks NAME UID DOMAIN BOX PASSWORD
#       a message that hides another one, questions for who is here, folders of others'
#       mailboxes, and the project's programs at the mail server's own doors
#   post.sh post-spam NAME UID DOMAIN BOX PASSWORD
#       spam and programs as attachments are refused, what looks like spam goes into
#       Junk and is not passed on, the mailbox does not take mail from pest.iktest and
#       always takes that of one@far.iktest, the spam filter learns from what is moved,
#       and without it mail still comes in
#   post.sh post-spammer NAME UID DOMAIN BOX PASSWORD
#       the project writes to 45 addresses that do not exist, and is stopped: what waits
#       is held back, the mailbox still sends, and mail still comes in
#   post.sh post-freed NAME UID DOMAIN sent|deleted
#       somebody let the project go: it sends again, and what was held back went on, or
#       is deleted
#   post.sh post-reports NAME UID DOMAIN
#       another provider's report about the domain is taken in, and nothing else that
#       comes to the address for reports
#   post.sh post-webmail NAME UID DOMAIN BOX PASSWORD
#       people sign in to webmail.DOMAIN with their password, and are stopped after ten
#       wrong ones. Their rules sort mail and answer it once, and send nothing on. What
#       runs in the project's webmail gets at nothing else on the server
#   post.sh post-arrived NAME UID SUBJECT FROM
#       a message arrived at the other provider, signed, from that address
#   post.sh post-listed NAME UID on|off
#       Spamhaus has the server's address on its list, or has it no longer
#   post.sh post-suspended NAME UID DOMAIN BOX PASSWORD
#       the project is suspended: nobody signs in to the mailbox, and mail comes in
#   post.sh post-resumed NAME UID DOMAIN BOX PASSWORD
#       it goes on, and what came meanwhile is there
#   post.sh post-far NAME UID
#       the DNS of dns.sh knows far.iktest again, once it has begun anew
#   post.sh post-unlisted NAME UID
#       no list of senders of spam has it; dns.sh begins with that
#   post.sh post-php NAME UID DOMAIN SITE-DOMAIN FOLDER
#       PHP's mail() works in the site whose files are in FOLDER
#   post.sh post-container NAME UID DOMAIN APP SERVICE
#       a container sends through the server, without a password
#   post.sh post-relay NAME UID DOMAIN
#       what the project sends goes through the relay of mail.sh, signed, and nobody
#       else finds the relay's password
#   post.sh post-guess NAME UID DOMAIN BOX
#       somebody who tries 30 passwords is banned from the ports for mail programs, and
#       can still bring mail
#   post.sh post-keep NAME UID DOMAIN BOX PASSWORD
#       the mailbox gets a folder with messages, read and labelled, before a backup
#   post.sh post-lose NAME UID DOMAIN BOX PASSWORD
#       the folder goes, a message moves to another one, and a new one comes
#   post.sh post-regained NAME UID DOMAIN BOX PASSWORD
#       what was lost is back, once each, and what came since is still there
#   post.sh post-whole NAME UID DOMAIN BOX PASSWORD
#       the project came back as a whole: mail programs know its mail again
#   post.sh post-settings NAME UID DOMAIN BOX
#       https://autoconfig.DOMAIN/ has the settings for mail programs, and a profile
#   post.sh post-away NAME UID DOMAIN BOX PASSWORD
#       the mailbox is gone: nobody signs in, mail to it is refused, and its folder is
#       put away
#   post.sh post-ports NAME UID open|close
#       the system's own firewall, if it runs, lets others reach the mail server
#   post.sh post-end NAME UID
#       the other mail server stops
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail
export LC_ALL=C.UTF-8

here=$(cd "$(dirname "$0")" && pwd)
state=/var/tmp/ik-server-checks/post
world=/var/tmp/ik-server-checks/dns/world
pebble_root=/var/tmp/ik-server-checks/acme/root.pem
# As in dns.sh.
server=192.0.2.10 provider=198.18.53.55 visitor=198.18.53.80 copy=198.18.53.90 away=198.18.53.99
host=host1.example.com
ports="25 465 587 993 995"
# How the mailbox was before a backup, and before its project went.
kept=/var/tmp/ik-server-checks/post-kept whole=/var/tmp/ik-server-checks/post-whole
failures=0

ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
die() {
	echo "post.sh: $*" >&2
	exit 2
}
usage() {
	sed -n '9,93p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || die "run me as root"
(($# >= 3)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage

outside() { ip netns exec ikdns "$@"; }
as_project() { runuser -u "$name" -- "$@"; }
post() { python3 -I "$here/postworld.py" "$@"; }

# message FROM TO SUBJECT: a small message.
message() { printf 'From: <%s>\nTo: <%s>\nSubject: %s\n\nHello from the checks.\n' "$1" "$2" "$3"; }

# writes FROM TO SUBJECT: somebody in the other network brings a message, and what
# the server says to that.
writes() { message "$@" | outside python3 -I "$here/postworld.py" write "$visitor" "$server" "$1" "$2"; }

# program USER PASSWORD ACTION...: a mail program, which trusts the edge's authority.
program() {
	local user=$1 password=$2
	shift 2
	post program "$host" "$pebble_root" "$user" "$password" "$@"
}

says() {
	local what=$1 want=$2 got=$3
	# shellcheck disable=SC2053 # want is a pattern
	if [[ $got == $want ]]; then ok "$what: ${got:0:160}"; else fail "$what: ${got:0:400}, want $want"; fi
}

# within SECONDS COMMAND...: waits until a command succeeds.
within() {
	local until=$((SECONDS + $1))
	shift
	until "$@" >/dev/null 2>&1; do
		((SECONDS < until)) || return 1
		sleep 1
	done
}

# got SUBJECT: what the other mail server got with this subject, as JSON; nothing if
# it did not.
got() { grep -lF "Subject: $1\\r" "$state"/*.json 2>/dev/null | head -1 | xargs -r cat; }

field() { python3 -I -c 'import json,sys; v=json.load(sys.stdin)[sys.argv[1]]; print(v if isinstance(v,str) else " ".join(v), end="")' "$1"; }

arrived() { [[ -n $(got "$1") ]]; }

# ports_of_mail open|close: as port_53 in dns.sh.
ports_of_mail() {
	local p
	if systemctl is-active -q firewalld.service; then
		for p in $ports; do
			firewall-cmd -q --permanent "--$([[ $1 == open ]] && echo add || echo remove)-port=$p/tcp"
		done
		firewall-cmd -q --reload
	elif command -v ufw >/dev/null && ufw status | grep -q '^Status: active'; then
		for p in $ports; do
			if [[ $1 == open ]]; then ufw allow "$p/tcp" >/dev/null; else ufw delete allow "$p/tcp" >/dev/null; fi
		done
	fi
}

# no_lists: the lists of senders of spam know nobody. The addresses here are for tests, and
# Spamhaus itself has them as some from which no mail should come. They are not asked, from
# before there is any mail.
no_lists() {
	mkdir -p /etc/unbound/innkeeper.d
	printf 'server:\n' >/etc/unbound/innkeeper.d/listed.conf
	printf '  local-zone: "%s." static\n' zen.spamhaus.org bl.spamcop.net psbl.surriel.com >>/etc/unbound/innkeeper.d/listed.conf
}

# post_far: the DNS of dns.sh knows far.iktest, from where others write, and away.iktest. It has
# forgotten them if it began anew.
post_far() {
	grep -q '^lead far.iktest ' "$world" || cat >>"$world" <<-W
		lead far.iktest ns1.old.iktest ns2.old.iktest
		old far.iktest MX 10 mail.far.iktest
		old mail.far.iktest A $provider
		old far.iktest A $visitor
		lead away.iktest ns1.old.iktest ns2.old.iktest
		old away.iktest MX 10 mail.away.iktest
		old mail.away.iktest A $away
		old far.iktest TXT v=spf1 ip4:$visitor -all
		back $visitor far.iktest
	W
}

post_world() {
	(($# == 1)) || usage
	mkdir -p "$state"
	chmod 700 "$state"
	post_far
	# The spam filter asks the DNS of the real internet itself. It has to know that
	# far.iktest is a proper sender, and where this server is.
	mkdir -p /etc/unbound/innkeeper.d
	cat >/etc/unbound/innkeeper.d/iktest.conf <<-C
		server:
		  do-not-query-localhost: no
		forward-zone:
		  name: "iktest."
		  forward-addr: 127.0.0.253
		forward-zone:
		  name: "$host."
		  forward-addr: 127.0.0.253
		forward-zone:
		  name: "53.18.198.in-addr.arpa."
		  forward-addr: 127.0.0.253
	C
	systemctl try-restart innkeeper-spam-dns.service || true
	setsid ip netns exec ikdns python3 -I "$here/postworld.py" listen "$provider" "mail.$1" "$state" >"$state/log" 2>&1 </dev/null &
	echo $! >"$state/pid"
	if within 20 grep -q ready "$state/log"; then ok "another mail server is at $provider"; else fail "the other mail server: $(cat "$state/log")"; fi
	ports_of_mail open
	local unit
	for unit in innkeeper-mail postfix dovecot; do
		says "$unit" active "$(systemctl is-active "$unit.service" || true)"
	done
}

post_early() {
	(($# == 1)) || usage
	says "others write to anna@$1" "451 *please come again" "$(writes x@far.iktest "anna@$1" early)"
	as_project python3 -I - "$1" <<-'P' || true
		import smtplib, sys
		d = sys.argv[1]
		smtplib.SMTP("127.0.0.1", 25).sendmail(f"shop@{d}", f"anna@{d}", f"From: shop@{d}\r\nSubject: from the site\r\n\r\nhi\r\n")
	P
	if within 30 arrived "from the site"; then ok "what the site sends goes to where the domain's mail is"; else fail "what the site sends did not reach the old provider: $(mailq | tail -5)"; fi
}

post_in() {
	(($# == 3)) || usage
	local domain=$1 box=$2 password=$3 before after to
	before=$(program "$box@$domain" "$password" count INBOX)
	for to in "$box@$domain" "${box^^}+Shop@$domain" "info@$domain"; do
		says "others write to $to" taken "$(writes x@far.iktest "$to" "in")"
	done
	says "others write to nobody" "550 *" "$(writes x@far.iktest "nobody@$domain" "in")"
	says "a stranger wants to send through here" "554 *Relay access denied" "$(writes x@far.iktest y@far.iktest relay)"
	says "a stranger writes as $box, to somebody else" "554 *" "$(writes "$box@$domain" y@far.iktest relay)"
	says "to whoever looks after the server" taken "$(writes x@far.iktest "abuse@$domain" "in")"
	there() { after=$(program "$box@$domain" "$password" count INBOX) && [[ $after == $((before + 3)) ]]; }
	if within 30 there; then ok "all three are in the mailbox"; else fail "the mailbox has ${after:-nothing}, want $((before + 3))"; fi
}

post_full() {
	(($# == 2)) || usage
	local answer="" i
	for ((i = 0; i < 4; i++)); do
		answer=$({
			printf 'From: <x@far.iktest>\nSubject: large\n\n'
			head -c 4500000 /dev/zero | tr '\0' x | fold -w 76
		} | outside python3 -I "$here/postworld.py" write "$visitor" "$server" x@far.iktest "$2@$1")
		[[ $answer == taken ]] || break
		sleep 2
	done
	says "the fourth large message, or an earlier one" "552 5.2.2 *This mailbox is full" "$answer"
	says "all of 60 MB" "552 5.3.4 *" "$({
		printf 'From: <x@far.iktest>\nSubject: larger\n\n'
		head -c 60000000 /dev/zero | tr '\0' x | fold -w 76
	} | outside python3 -I "$here/postworld.py" write "$visitor" "$server" x@far.iktest "abuse@$1")"
}

post_programs() {
	(($# == 3)) || usage
	local domain=$1 user="$2@$1" password=$3 all
	signs_in() { all=$(program "$user" "$password" count INBOX pop) && [[ $all =~ ^[0-9]+$'\n'[0-9]+$ ]]; }
	# The edge gets the certificate from its authority.
	if within 120 signs_in; then ok "IMAP and POP3, with a certificate for $host: ${all//$'\n'/ and } messages"; else fail "$user cannot sign in: ${all:-nothing} $(program "$user" "$password" count INBOX 2>&1 | tail -1)"; fi
	says "in capitals" "[0-9]*" "$(program "${user^^}" "$password" count INBOX)"
	says "a wrong password" "refused: *" "$(program "$user" "not the password" count INBOX)"
	says "put, move, count and delete" "OK OK 1 0 0" "$(printf 'Subject: kept\n\nto keep' | program "$user" "$password" put Drafts move Drafts Archive count Archive delete Archive count Archive count Drafts | xargs)"
	says "over port 465" taken "$(message "$user" olga@far.iktest "by 465" | program "$user" "$password" send 465 "$user" olga@far.iktest)"
	says "over port 587" taken "$(message "$user" olga@far.iktest "by 587" | program "$user" "$password" send 587 "$user" olga@far.iktest)"
	says "as info@, which leads to it" taken "$(message "info@$domain" olga@far.iktest "as info" | program "$user" "$password" send 465 "info@$domain" olga@far.iktest)"
	says "as somebody else" "refused: 553 *" "$(message "other@$domain" olga@far.iktest forged | program "$user" "$password" send 465 "other@$domain" olga@far.iktest)"
	says "with somebody else's name in the message" "refused: 550 *" "$(message boss@far.iktest olga@far.iktest forged | program "$user" "$password" send 465 "$user" olga@far.iktest)"
	says "without encryption" "*not*" "$(outside python3 -I -c "
import smtplib
s = smtplib.SMTP('$server', 587); s.ehlo()
print('AUTH offered' if s.has_extn('auth') else 'AUTH not offered', s.docmd('AUTH PLAIN AGEAYg==')[0])" 2>&1 | tail -1)"
	local s
	for s in "by 465" "by 587" "as info"; do
		if within 30 arrived "$s"; then ok "\"$s\" arrived"; else fail "\"$s\" did not arrive"; fi
	done
}

# came_in USER: how many messages have come in while the project was suspended.
came_in() { doveadm search -u "$1" mailbox INBOX subject "while suspended" 2>/dev/null | wc -l; }

post_suspended() {
	(($# == 3)) || usage
	local user="$2@$1" password=$3 before
	says "signing in to $user" "refused: *" "$(program "$user" "$password" count INBOX)"
	says "sending from it" "refused: *" "$(message "$user" olga@far.iktest "while suspended" | program "$user" "$password" send 465 "$user" olga@far.iktest)"
	local page
	page=$(curl -sS --noproxy '*' --cacert "$pebble_root" --max-time 20 -w ' %{http_code}' --resolve "webmail.$1:443:127.0.0.1" "https://webmail.$1/" 2>&1 | tr '\n' ' ') || true
	says "webmail.$1" "*not available* 503" "$page"
	before=$(came_in "$user")
	says "others write to $user" taken "$(writes x@far.iktest "$user" "while suspended")"
	came() { [[ $(came_in "$user") == $((before + 1)) ]]; }
	if within 60 came; then ok "it is in the mailbox"; else fail "it did not come: $(mailq | tail -5)"; fi
}

post_resumed() {
	(($# == 3)) || usage
	local user="$2@$1" password=$3
	signs_in() { [[ $(program "$user" "$password" count INBOX) =~ ^[1-9][0-9]*$ ]]; }
	if within 60 signs_in; then ok "$user signs in again"; else fail "signing in to $user: $(program "$user" "$password" count INBOX)"; fi
	if (($(came_in "$user") > 0)); then ok "what came meanwhile is there"; else fail "what came meanwhile is not there"; fi
	says "sending from it" taken "$(message "$user" olga@far.iktest "after all" | program "$user" "$password" send 465 "$user" olga@far.iktest)"
	if within 30 arrived "after all"; then ok "it arrived"; else fail "it did not arrive: $(mailq | tail -5)"; fi
}

post_signed() {
	(($# == 3)) || usage
	local domain=$1 user="$2@$1" password=$3 selector key text
	says "a message" taken "$(message "$user" olga@far.iktest signed | program "$user" "$password" send 465 "$user" olga@far.iktest)"
	within 30 arrived signed || fail "it did not arrive"
	text=$(got signed | field message)
	selector=$(tr -d '\r' <<<"$text" | tr '\n' ' ' | sed -n 's/.*[; ]s=\([a-z0-9]*\);.*/\1/p')
	key=$(outside dig +short +time=3 -b "$visitor" "@$server" "$selector._domainkey.$domain" TXT)
	says "its signature, by the key $selector in the DNS" "$domain" "$(got signed | field message | post checked "$key" 2>&1)"
	says "and once somebody changed it" "the message was changed" "$(got signed | field message | sed 's/^Hello/Hallo/' | post checked "$key" 2>&1)"
	if grep -q "Received: from\|127\.0\.0\.1\|\[$server\]" <<<"$text"; then fail "it says from where it was sent: $(grep Received <<<"$text")"; else ok "it does not say from where it was sent"; fi
}

post_forward() {
	(($# == 1)) || usage
	local from
	says "others write to info@$1" taken "$(writes x@far.iktest "info@$1" forwarded)"
	within 30 arrived forwarded || fail "it did not arrive at olga@far.iktest"
	from=$(got forwarded | field from)
	says "its sender now" "SRS0=*=far.iktest=x@$host" "$from"
	says "a report of failure" taken "$(writes "" "$from" failure)"
	if within 30 arrived failure; then says "it goes back to" x@far.iktest "$(got failure | field to)"; else fail "it did not find the way back"; fi
	says "one with a false seal" "550 *" "$(writes "" "SRS0=aaaa${from#SRS0=????}" failure)"
}

post_projects() {
	(($# == 3)) || usage
	local domain=$1 user="$2@$1" password=$3 text p out
	out=$(as_project python3 -I - "$domain" "$user" <<-'P'
		import smtplib, sys
		d, box = sys.argv[1:]
		def go(what, port, sender, to, head):
		    s = smtplib.SMTP("127.0.0.1", port)
		    try: s.sendmail(sender, to, f"{head}\r\nSubject: {what}\r\n\r\nhi\r\n"); print(what, "taken")
		    except smtplib.SMTPException as e: print(what, "refused")
		go("contact form", 25, f"shop@{d}", box, 'From: "Carla Guest" <carla@gmail.example>')
		go("as a stranger", 587, "carla@gmail.example", "olga@far.iktest", "From: carla@gmail.example")
		go("back door", 10027, "carla@gmail.example", "olga@far.iktest", "From: carla@gmail.example")
	P
	)
	says "the project's programs" "contact form taken as a stranger taken back door refused" "$(xargs <<<"$out")"
	# In the cage, sendmail is Innkeeper's.
	out=$(cd / && printf 'To: olga@far.iktest\nBcc: hidden@far.iktest\nSubject: by sendmail\n\nhi\n.\nstill here\n' |
		setpriv --reuid="$uid" --regid="$uid" --clear-groups env -i PATH=/usr/bin:/bin "HOME=/home/$name" \
			/usr/libexec/innkeeper/ik-cage -- /usr/sbin/sendmail -t -i 2>&1) || out="exit $?: $out"
	says "sendmail in the cage" "" "$out"
	within 30 arrived "by sendmail" || fail "what sendmail sent did not arrive"
	says "it is to" "hidden@far.iktest olga@far.iktest" "$(got "by sendmail" | field to)"
	text=$(got "by sendmail" | field message | tr -d '\r')
	if [[ $text == *"@$domain"*"still here"* && $text != *hidden* ]]; then ok "and is from the project, without the hidden address"; else fail "it is: $text"; fi
	came() { text=$(program "$user" "$password" read INBOX "Subject: contact form") && [[ -n $text ]]; }
	within 30 came || fail "the contact form did not arrive"
	text=$(tr -d '\r' <<<"$text")
	says "it is from" "From: \"Carla Guest via $domain\" <shop@$domain>" "$(grep '^From: ' <<<"$text")"
	says "an answer goes to" 'Reply-To: "Carla Guest" <carla@gmail.example>' "$(grep '^Reply-To: ' <<<"$text")"
	within 30 arrived "as a stranger" || fail "what it sent as a stranger did not arrive"
	says "the other one's sender" "*@$domain" "$(got "as a stranger" | field from)"
	for p in "/home/.innkeeper/mail/$name" /home/.innkeeper/mail /etc/innkeeper/mail/known.json /etc/innkeeper/mail/tls/key.pem /etc/dovecot/innkeeper/users \
		/etc/dovecot/innkeeper/passwords.1 /etc/postfix/innkeeper-relay /var/spool/postfix/innkeeper /var/spool/postfix/private /var/spool/postfix/active; do
		[[ -e $p ]] || fail "$p is not there"
		if as_project ls "$p"/ >/dev/null 2>&1 || as_project cat "$p" >/dev/null 2>&1; then fail "the project reads $p"; else ok "the project does not read $p"; fi
	done
	says "sendmail of the system" "*not allowed to submit mail" "$(as_project /usr/sbin/sendmail root </dev/null 2>&1 | tail -1)"
	says "who the mail belongs to" "7?? $((900000000 + uid - 100000))" "$(stat -c '%a %u' "/home/.innkeeper/mail/$name")"
}

post_attacks() {
	(($# == 3)) || usage
	local domain=$1 user="$2@$1" password=$3 out s text open=""
	out=$(outside python3 -I - "$visitor" "$server" "$user" <<-'P' 2>&1
		import socket, sys
		at, server, to = sys.argv[1:]
		c = socket.create_connection((server, 25), 30, (at, 0)); f = c.makefile("rb")
		def said():
		    while (l := f.readline().decode()) and l[3:4] == "-": pass
		    return l.strip()
		def say(text): c.sendall(text.encode()); return said()
		said(); say("EHLO far.iktest\r\n"); print("vrfy", say(f"VRFY {to}\r\n")[:3], "expn", say("EXPN info\r\n")[:3])
		say("MAIL FROM:<x@far.iktest>\r\n"); say(f"RCPT TO:<{to}>\r\n"); say("DATA\r\n")
		c.sendall(f"From: <x@far.iktest>\r\nTo: <{to}>\r\nSubject: outer\r\n\r\nhi\n.\r\nMAIL FROM:<boss@far.iktest>\r\nRCPT TO:<{to}>\r\nDATA\r\nSubject: smuggled\r\n\r\nhi\r\n.\r\n".encode())
		print("as one message", said()[:3])
	P
	) || true
	says "who asks for names, or hides a message in another one" "vrfy 502 expn 50? as one message 250" "$(xargs <<<"$out")"
	came() { text=$(program "$user" "$password" read INBOX "Subject: smuggled") && [[ -n $text ]]; }
	within 30 came || fail "the message did not come"
	says "the hidden one is a text in the other" "outer" "$(tr -d '\r' <<<"$text" | sed -n 's/^Subject: //p' | head -1)"
	for s in ../../../../../etc ../"$2" '../../../cur' '~root/x'; do
		out=$(program "$user" "$password" count "$s" 2>&1 | tail -1) || true
		[[ $out =~ ^[0-9]+$ ]] && fail "the folder $s opens: $out"
	done
	ok "a mail program finds only the folders of its mailbox"
	# Without the program that knows who may what, nothing is let through, and nothing
	# is lost.
	systemctl stop innkeeper-mail.service
	says "without ik-mail, others hear" "4*" "$(writes x@far.iktest "$user" unseen)"
	out=$(message "shop@$domain" olga@far.iktest unseen | as_project /usr/libexec/innkeeper/sendmail -i olga@far.iktest 2>&1) && fail "a project sends without it"
	says "and so does a project" "*does not take it: 4*" "$out"
	systemctl start innkeeper-mail.service
	works() { [[ $(writes x@far.iktest "$user" "seen again") == taken ]]; }
	if within 30 works; then ok "with it, mail comes in again"; else fail "with it, mail does not come in again: $(writes x@far.iktest "$user" "seen again")"; fi
	# The doors of the mail server's own programs.
	while read -r s; do
		as_project python3 -I -c 'import socket,sys; socket.socket(socket.AF_UNIX).connect(sys.argv[1])' "$s" 2>/dev/null && open+=" $s"
	done < <(find /run/dovecot /var/spool/postfix -type s ! -name dns-client 2>/dev/null)
	says "the sockets that are open to the project" "" "$open"
	says "who writes to whom" "*not allowed*" "$(as_project postqueue -p 2>&1 | tail -1)"
	says "and sending what waits" "*not allowed*" "$(as_project postqueue -f 2>&1 | tail -1)"
}

# filter_knows: how much the spam filter learned: spam and good messages.
filter_knows() {
	curl -fsS --max-time 10 --unix-socket /run/rspamd/innkeeper.sock http://rspamd/stat |
		python3 -I -c 'import json,sys; s={f["symbol"]: f["revision"] for f in json.load(sys.stdin)["statfiles"]}; print(s["BAYES_SPAM"], s["BAYES_HAM"])'
}

# believed ADDRESS: what another provider makes of the message "signed", which ADDRESS sent
# from here. The spam filter asks as anybody would: it finds the records in the DNS, and knows
# nothing else of the domain.
believed() {
	local got_from said
	for got_from in "$server" "$visitor"; do
		said=$(got signed | field message | curl -fsS --max-time 30 --unix-socket /run/rspamd/innkeeper.sock --data-binary @- \
			-H "IP: $got_from" -H "Helo: $host" -H "Hostname: $host" -H "From: $1" -H "Rcpt: olga@far.iktest" http://rspamd/checkv2 |
			python3 -I -c 'import json,sys; s = json.load(sys.stdin)["symbols"]; print(*(n for n in ("R_SPF_ALLOW", "R_DKIM_ALLOW", "DMARC_POLICY_ALLOW") if n in s))') || true
		if [[ $got_from == "$server" ]]; then
			says "SPF, DKIM and DMARC of a message from here" "R_SPF_ALLOW R_DKIM_ALLOW DMARC_POLICY_ALLOW" "$said"
		else says "of the same one from another server, but for its signature" "R_DKIM_ALLOW DMARC_POLICY_ALLOW" "$said"; fi
	done
}

post_first() {
	(($# == 3)) || usage
	local user="$2@$1" before
	before=$(program "$user" "$3" count INBOX)
	# For some seconds after the domain's mail was let in, others are asked to come again.
	# shellcheck disable=SC2317 # within calls it
	comes() { [[ $(writes x@far.iktest "$user" "first") == taken ]]; }
	if within 60 comes; then ok "others write to $user"; else fail "others write to $user: $(writes x@far.iktest "$user" "first")"; fi
	came() { [[ $(program "$user" "$3" count INBOX) == $((before + 1)) ]]; }
	if within 60 came "$@"; then ok "it is in the mailbox"; else fail "it did not come: $(mailq | tail -5)"; fi
	post_signed "$@"
	# It may still be installed. If a mirror of the system's packages fails, the
	# agent tries again a minute later.
	within 240 filter_knows || fail "the spam filter does not answer: $(journalctl -u rspamd -n 5 --no-pager) $(journalctl -u innkeeperd --no-pager | grep 'the spam filter is not as it should be' | tail -1)"
	believed "$user"
}

post_spam() {
	(($# == 3)) || usage
	local domain=$1 to="$2@$1" password=$3 run=$RANDOM unit begun before after rule=/etc/rspamd/rspamd.local.lua
	for unit in rspamd innkeeper-spam-store innkeeper-spam-dns; do
		if within 180 systemctl is-active -q "$unit.service"; then ok "$unit runs"; else fail "$unit: $(systemctl is-active "$unit.service") $(journalctl -u innkeeperd -n 200 --no-pager | grep -i spam | tail -3)"; fi
	done
	within 60 filter_knows || fail "the spam filter does not answer: $(journalctl -u rspamd -n 5 --no-pager)"
	count() { program "$to" "$password" count "$1"; }
	# has FOLDER NUMBER: waits until the folder has as many messages.
	has() {
		# shellcheck disable=SC2317 # within calls it
		has_now() { [[ $(count "$1") == "$2" ]]; }
		if within 20 has_now "$1" "$2"; then ok "$1 has $2"; else fail "$1 has $(count "$1"), want $2"; fi
	}
	# The filter learns nothing from a few words.
	brings() {
		local at=${4:-$visitor}
		printf 'From: <%s>\nTo: <%s>\nSubject: %s\n\nDear customer, the summer offers of our bakery are here: fresh rolls, bread with walnuts, and cakes for every birthday in your family. Number %s\n' "$1" "$2" "$3" "$RANDOM" |
			outside python3 -I "$here/postworld.py" write "$at" "$server" "$1" "$2"
	}
	# With a rule of our own, a message looks like spam as much as we want.
	cat >"$rule" <<-'C'
		config['regexp']['IK_LOOKS_LIKE_SPAM'] = { re = 'Subject=/ik looks like spam/H', score = 9.0, group = 'ik' }
		config['regexp']['IK_LOOKS_GOOD'] = { re = 'Subject=/ik looks good/H', score = -20.0, group = 'ik' }
	C
	systemctl restart rspamd.service
	within 60 filter_knows || fail "the spam filter does not come back: $(journalctl -u rspamd -n 5 --no-pager)"
	# shellcheck disable=SC2016 # the test message of all spam filters
	says "a message that all spam filters know" "550 5.7.1 *looks like spam, and was not delivered*" "$(printf 'From: <x@far.iktest>\nTo: <%s>\nSubject: test\n\nXJS*C4JDBQADN1.NSBN3*2IDNEN*GTUBE-STANDARD-ANTI-UBE-TEST-EMAIL*C.34X\n' "$to" | outside python3 -I "$here/postworld.py" write "$visitor" "$server" x@far.iktest "$to")"
	says "a program" "550 5.7.1 Programs (.exe) are not taken*" "$(python3 -I -c '
import email.message, sys
m = email.message.EmailMessage()
m["From"], m["To"], m["Subject"] = "x@far.iktest", sys.argv[1], "ik looks good"
m.set_content("Your invoice")
m.add_attachment(b"MZ" + bytes(3000), maintype="application", subtype="octet-stream", filename="invoice.pdf.exe")
sys.stdout.buffer.write(m.as_bytes())' "$to" | outside python3 -I "$here/postworld.py" write "$visitor" "$server" x@far.iktest "$to")"
	says "somebody whom the mailbox does not want" "550 5.7.1 *does not take mail from this sender" "$(brings x@news.pest.iktest "$to" "ik looks good $run")"

	program "$to" "$password" delete Junk >/dev/null 2>&1 || true
	before=$(count INBOX)
	says "what looks like spam" taken "$(brings x@far.iktest "$to" "ik looks like spam $run")"
	has Junk 1
	says "what looks good" taken "$(brings x@far.iktest "$to" "ik looks good $run")"
	has INBOX $((before + 1))
	says "why" "*X-Innkeeper-Spam: ? IK_LOOKS_LIKE_SPAM*" "$(program "$to" "$password" read Junk X-Innkeeper-Spam | tr -d '\r' | tr '\n' ' ')"
	# info@ leads to the mailbox and to olga@far.iktest.
	says "what looks like spam, to info@" taken "$(brings x@far.iktest "info@$domain" "ik looks like spam $run")"
	says "what looks good, to info@" taken "$(brings x@far.iktest "info@$domain" "ik looks good to olga $run")"
	has Junk 2
	if within 30 arrived "ik looks good to olga $run"; then ok "what looks good goes on to olga@far.iktest"; else fail "what looks good did not reach olga@far.iktest"; fi
	# one@far.iktest always comes in, if it is proven by the domain's SPF record.
	before=$(count INBOX)
	says "somebody who always comes in" taken "$(brings one@far.iktest "$to" "ik looks like spam $run")"
	has INBOX $((before + 1))
	says "somebody else in that name" "550 5.7.1 *looks like spam*" "$(brings one@far.iktest "$to" "ik looks like spam $run" "$copy")"
	if arrived "ik looks like spam $run"; then fail "spam went on to olga@far.iktest"; else ok "spam does not"; fi

	# Moved out of Junk it is good, into it spam, and thrown away neither.
	begun=$(date +%s)
	taught() { journalctl -u innkeeper-mail --since "@$begun" -o cat --no-pager | grep -c "\"a message is learned\".*\"as\":\"$1\"" || true; }
	before=$(filter_knows)
	program "$to" "$password" make Moved move Junk Moved >/dev/null
	says "learned as good and as spam, once two are moved out of Junk" "2 0" "$(taught good) $(taught spam)"
	program "$to" "$password" move Moved Junk >/dev/null
	says "once they are moved back" "2 2" "$(taught good) $(taught spam)"
	program "$to" "$password" move Junk Trash >/dev/null
	says "once they are thrown away" "2 2" "$(taught good) $(taught spam)"
	if as_project curl -s --max-time 5 --unix-socket /run/rspamd/innkeeper.sock http://rspamd/stat >/dev/null; then fail "$name gets at the spam filter"; else ok "$name does not get at the spam filter"; fi
	# The door for that is open to everybody, and the kernel says who it is.
	as_project python3 -I -c '
import socket, sys
s = socket.socket(socket.AF_UNIX); s.settimeout(10); s.connect("/run/innkeeper-mail/learn")
s.sendall(f"VERSION\tscript\t4\t0\n-\nspam\n{sys.argv[1]}\n\nSubject: ik looks good\n\nfresh rolls, bread with walnuts, and cakes for every birthday in your family\n".encode())
s.shutdown(socket.SHUT_WR); s.recv(10)' "$to" || true
	says "$name wants to teach for the mailbox" "2 2" "$(taught good) $(taught spam)"
	# It counts once a minute.
	# shellcheck disable=SC2317 # within calls it
	knows_more() { after=$(filter_knows) && ((${after% *} >= ${before% *} + 2)); }
	if within 90 knows_more; then ok "the spam filter knows two more, now $after"; else fail "the spam filter knew $before, and knows ${after:-nothing}"; fi

	systemctl stop rspamd.service
	before=$(count INBOX)
	says "without the spam filter" taken "$(brings x@far.iktest "$to" "ik looks like spam $run")"
	has INBOX $((before + 1))
	mv "$rule" "$state/rspamd.local.lua"
	systemctl start rspamd.service
	within 60 filter_knows || fail "the spam filter does not come back"

	believed "$to"
}

# queued ADDRESS: in which of Postfix's queues the message to this address is.
queued() { postqueue -j | python3 -I -c 'import json,sys
for l in sys.stdin:
    m = json.loads(l)
    if any(r["address"] == sys.argv[1] for r in m["recipients"]): print(m["queue_name"])' "$1"; }

post_spammer() {
	(($# == 3)) || usage
	local domain=$1 user="$2@$1" password=$3 out="" i
	sends() { message "$name@$domain" "$1" "from the project" | as_project /usr/libexec/innkeeper/sendmail -i "$1" 2>&1; }
	sends waits@away.iktest >/dev/null || fail "the project cannot send"
	# shellcheck disable=SC2317 # within calls it
	waits() { [[ $(queued waits@away.iktest) == deferred ]]; }
	if within 60 waits; then ok "a message waits for a server that is away"; else fail "the message to a server that is away is in the queue ${out:-$(queued waits@away.iktest)}"; fi
	for ((i = 0; i < 45; i++)); do sends "nobody$i@far.iktest" >/dev/null || break; done
	ok "the project wrote to $i addresses that do not exist"
	# shellcheck disable=SC2317 # within calls it
	stopped() { ! out=$(sends olga@far.iktest) && [[ $out == *"554 5.7.1 $name cannot send mail for now"* ]]; }
	if within 60 stopped; then ok "it is stopped: $out"; else fail "it can still send: ${out:-nothing is said}; $(journalctl -u innkeeperd -n 50 --no-pager | grep -i spammer | tail -2)"; fi
	# shellcheck disable=SC2317 # within calls it
	held() { [[ $(queued waits@away.iktest) == hold ]]; }
	if within 60 held; then ok "what waited is held back"; else fail "what waited is in the queue $(queued waits@away.iktest)"; fi
	says "the mailbox still sends" taken "$(message "$user" olga@far.iktest "not stopped" | program "$user" "$password" send 465 "$user" olga@far.iktest)"
	says "and mail still comes in" taken "$(writes x@far.iktest "$user" "not stopped")"
}

post_freed() {
	(($# == 2)) || usage
	local out=""
	# shellcheck disable=SC2317 # within calls it
	sends() { out=$(message "$name@$1" olga@far.iktest "free again" | as_project /usr/libexec/innkeeper/sendmail -i olga@far.iktest 2>&1); }
	if within 60 sends "$1" && within 30 arrived "free again"; then ok "the project sends again"; else fail "the project still cannot send: $out"; fi
	case $2 in
	deleted) says "what was held back" "" "$(queued waits@away.iktest)" ;;
	sent) says "what was held back" "[!h]*" "$(queued waits@away.iktest)" ;;
	esac
	postqueue -j | python3 -I -c 'import json,sys
for l in sys.stdin:
    m = json.loads(l)
    if any(r["address"] == "waits@away.iktest" for r in m["recipients"]): print(m["queue_id"])' | xargs -r -n1 postsuper -d >/dev/null 2>&1 || true
}

post_reports() {
	(($# == 1)) || usage
	local domain=$1 to="mail-reports@$1"
	# report FROM CLIENT brings one about the domain's mail of yesterday.
	report() { post report "$1" "$domain" "$server" "$copy" | outside python3 -I "$here/postworld.py" write "$2" "$server" "$1" "$to"; }
	says "a report" taken "$(report x@far.iktest "$visitor")"
	says "one from somebody who does not prove who they are" "550 5.7.1 Reports are taken only from *" \
		"$(report x@far.iktest "$copy")"
	says "a letter to there" "550 5.7.1 This address takes reports about $domain only*" "$(writes x@far.iktest "$to" "hello")"
	says "reports that are kept" 1 "$(find /var/lib/innkeeper-mail/reports/ -name '*.json' | wc -l)"
	as_project ls /var/lib/innkeeper-mail/ >/dev/null 2>&1 && fail "the project can read others' reports"
	return 0
}

post_webmail() {
	(($# == 3)) || usage
	local domain=$1 user="$2@$1" password=$3 unit="innkeeper-php-innkeeper-webmail-$name.service" id=$((910000000 + uid - 100000)) pid out i
	browses() { outside python3 -I "$here/postworld.py" webmail "$server" "webmail.$domain" "$pebble_root" "$user" "$@"; }
	signs_in() { out=$(browses "$password") && [[ $out == "in "[0-9]* ]]; }
	if within 120 signs_in; then ok "signing in to webmail: $out messages"; else fail "signing in to webmail: ${out:-nothing}; $(journalctl -t innkeeper-webmail -n 5 --no-pager | tail -3)"; fi

	program "$user" "$password" drop "IK bills" >/dev/null || true
	says "rules that sort and answer" "OK *" "$(printf '%s\n' 'require ["fileinto", "mailbox", "vacation"];' 'if header :contains "subject" "ik bill" { fileinto :create "IK bills"; stop; }' \
		'if header :contains "subject" "ik away" { vacation :days 1 :subject "ik I am away" "Until Monday."; }' | post rules "$user" "$password")"
	says "a message to be sorted" taken "$(writes x@far.iktest "$user" "ik bill")"
	sorted() { [[ $(program "$user" "$password" count "IK bills") == 1 ]]; }
	if within 30 sorted; then ok "it is in its folder"; else fail "it is not in its folder: $(journalctl -u dovecot -n 5 --no-pager | tail -3)"; fi
	says "a message to be answered" taken "$(writes x@far.iktest "$user" "ik away 1")"
	if within 30 arrived "ik I am away"; then says "the answer has no sender, so that nobody answers it" "" "$(got "ik I am away" | field from)"; else fail "no answer came: $(journalctl -u dovecot -u innkeeper-mail -n 8 --no-pager | tail -5)"; fi
	says "another one from there" taken "$(writes x@far.iktest "$user" "ik away 2")"
	sleep 3
	says "answers to both" 1 "$(grep -lF "Subject: ik I am away" "$state"/*.json | wc -l)"
	says "a rule that sends mail on" "OK *" "$(printf 'redirect "olga@far.iktest";\n' | post rules "$user" "$password")"
	says "a message that would go on" taken "$(writes x@far.iktest "$user" "ik goes on")"
	sleep 3
	if arrived "ik goes on"; then fail "a rule sent a message on"; else ok "it did not go on"; fi
	says "a rule that refuses mail" "NO *" "$(printf 'require "reject"; reject "no";\n' | post rules "$user" "$password")"
	says "no rules any longer" "OK *" "$(printf 'keep;\n' | post rules "$user" "$password")"
	program "$user" "$password" drop "IK bills" >/dev/null || true
	signs_in || true
	says "what webmail shows" "in [1-9]*" "$out"

	# What somebody could do who broke into the project's webmail.
	pid=$(systemctl show -p MainPID --value "$unit")
	inside() { nsenter -t "$pid" -m setpriv --reuid="$id" --regid="$id" --clear-groups --no-new-privs "$@" 2>/dev/null; }
	says "the user of the project's webmail" "$id" "$(awk '/^Uid:/ { print $2 }' "/proc/$pid/status")"
	says "webmail reads its own settings" "*boxes*" "$(inside cat "/etc/innkeeper/webmail/$name.json")"
	says "what else it reads of the server's settings" "/etc/innkeeper/php/innkeeper-webmail-$name.conf /etc/innkeeper/webmail/$name.json" \
		"$(inside find /etc/innkeeper /etc/dovecot/innkeeper /etc/postfix/innkeeper /etc/shadow -type f -readable | sort | xargs)"
	says "what it reads of projects" "" "$(inside find /home /root /var/backups/innkeeper /var/log/innkeeper -mindepth 1 -type f -readable | head -3 | xargs)"
	says "what it sees of Innkeeper's files" "/var/lib/innkeeper/webmail /var/lib/innkeeper/webmail/$name" "$(inside find /var/lib/innkeeper -mindepth 1 -maxdepth 2 | sort | xargs)"
	says "the sockets that it could speak to" "" "$(inside find /run -type s -writable -not -path '/run/systemd/journal/*' -not -path /run/systemd/notify | xargs)"
	if inside touch /usr/share/innkeeper/webmail/roundcube/x; then fail "webmail writes to its own code"; else ok "webmail does not write to its own code"; fi
	reaches() { setpriv --reuid="$id" --regid="$id" --clear-groups python3 -I -c 'import socket,sys; socket.create_connection((sys.argv[1], int(sys.argv[2])), 3)' "$@" >/dev/null 2>&1; }
	if reaches 127.0.0.1 143; then ok "webmail reaches the mailboxes"; else fail "webmail does not reach the mailboxes"; fi
	for out in 25 80 443 993 3306 5432 8443; do
		if reaches 127.0.0.1 "$out"; then fail "webmail reaches port $out of the server"; else ok "webmail does not reach port $out"; fi
	done
	for out in 143 4190 10587; do
		if as_project python3 -I -c 'import socket,sys; socket.create_connection(("127.0.0.1", int(sys.argv[1])), 3)' "$out" >/dev/null 2>&1; then fail "the project reaches webmail's port $out"; else ok "the project does not reach webmail's port $out"; fi
	done
	if reaches "$provider" 25; then fail "webmail reaches other servers"; else ok "webmail does not reach other servers"; fi
	systemctl stop "$unit" 2>/dev/null
	if signs_in; then ok "it starts again with its next visitor"; else fail "it does not start again: $out"; fi

	# Ten wrong passwords stop an address, for five minutes.
	out=$(browses wrong1 wrong2 wrong3 wrong4 wrong5 wrong6 wrong7 wrong8 wrong9 wrong10 "$password" | xargs)
	says "ten wrong passwords, and the right one" "401 401 401 401 401 401 401 401 401 401 429" "$out"
	i=$(date +%s)
	says "somebody else then" "OK *" "$(printf 'keep;\n' | post rules "$user" "$password")"
	says "and does not wait" "[0-3] seconds" "$(($(date +%s) - i)) seconds"
}

post_arrived() {
	(($# == 2)) || usage
	if within 60 arrived "$1"; then says "\"$1\" arrived from" "$2" "$(got "$1" | field from)"; else fail "\"$1\" did not arrive: $(postqueue -p | tail -5 | xargs)"; return; fi
	says "and it is signed" "*DKIM-Signature:*" "$(got "$1" | field message | xargs -d '\n')"
}

post_listed() {
	(($# == 1)) || usage
	sed -i '/^listed /d' "$world"
	case $1 in
	on)
		echo "listed $server zen.spamhaus.org 127.0.0.2" >>"$world"
		cat >/etc/unbound/innkeeper.d/listed.conf <<-C
			forward-zone:
			  name: "zen.spamhaus.org."
			  forward-addr: 127.0.0.253
		C
		;;
	off) no_lists ;;
	*) usage ;;
	esac
	systemctl try-restart innkeeper-spam-dns.service
	# The agent asks half a minute after its start.
	systemctl restart innkeeperd.service
	ok "Spamhaus has the server on its list: $1"
}

post_php() {
	(($# == 3)) || usage
	local domain=$1 site=$2 file="$3/mail-check.php" out
	as_project tee "$file" >/dev/null <<-PHP
		<?php echo mail("olga@far.iktest", "by PHP", "hi", "From: Shop <shop@$domain>\r\nReply-To: carla@gmail.example", "-fbounce@$domain") ? "sent" : "failed";
	PHP
	out=$(curl -fsS --noproxy '*' --max-time 60 --cacert "$pebble_root" --resolve "$site:443:127.0.0.1" "https://$site/mail-check.php" 2>&1) || true
	as_project rm -f "$file"
	says "PHP's mail()" sent "$out"
	within 30 arrived "by PHP" || fail "it did not arrive"
	says "its sender" "bounce@$domain" "$(got "by PHP" | field from)"
	says "it is from" "From: Shop <shop@$domain>" "$(got "by PHP" | field message | tr -d '\r' | grep '^From: ')"
}

post_container() {
	(($# == 3)) || usage
	local out
	# shellcheck disable=SC2016 # the container's shell
	out=$(bash "$here/container.sh" container-run "$name" "$uid" "$2" "$3" sh -c '
		{ sleep 2; for l in "EHLO app" "MAIL FROM:<app@$1>" "RCPT TO:<olga@far.iktest>" DATA; do printf "%s\r\n" "$l"; sleep 1; done
		printf "From: app@%s\r\nSubject: by a container\r\n\r\nhi\r\n.\r\n" "$1"; sleep 2; printf "QUIT\r\n"; sleep 1; } | nc -w 10 host.containers.internal 25' sh "$1" 2>&1 | tr -d '\r' | xargs) || true
	says "a container" "220 *250 2.0.0 Ok: queued*" "$out"
	if within 30 arrived "by a container"; then says "its sender" "app@$1" "$(got "by a container" | field from)"; else fail "it did not arrive"; fi
}

post_relay() {
	(($# == 1)) || usage
	local there=/var/lib/ik-server-checks/mail/emails p text subject="by the relay $RANDOM"
	at_relay() { text=$(grep -lxF "Subject: $subject" "$there"/*.txt 2>/dev/null | head -1 | xargs -r cat) && [[ -n $text ]]; }
	# The mail server hears of the settings within some seconds.
	within 60 grep -q "^relayhost = \[mail.innkeeper.test\]:2587" /etc/postfix/main.cf || fail "Postfix does not know the relay: $(grep relayhost /etc/postfix/main.cf)"
	within 30 systemctl is-active -q postfix.service || fail "Postfix does not run"
	sleep 3
	message "shop@$1" olga@far.iktest "$subject" | as_project /usr/libexec/innkeeper/sendmail -i olga@far.iktest || fail "the server does not take it"
	if within 60 at_relay; then ok "what the project sent went through the relay"; else fail "it did not come to the relay: $(mailq | tail -5)"; fi
	if [[ $text == *"DKIM-Signature: "*"d=$1"* ]]; then ok "with a signature for $1"; else fail "without a signature for $1: $text"; fi
	p=/etc/postfix/innkeeper-relay
	says "who reads the password" "600 root" "$(stat -c '%a %U' "$p")"
	grep -q pw-of-the-relay "$p" || fail "the password is not in $p"
	if postconf -n | grep -q pw-of-the-relay || journalctl -q -b --no-pager | grep -q pw-of-the-relay; then fail "the password is in the open"; else ok "the password is in no other place"; fi
}

post_guess() {
	(($# == 2)) || usage
	local user="$2@$1" got
	reaches() { outside python3 -I -c "import socket,sys; socket.create_connection(('$server', int(sys.argv[1])), 5, ('$visitor', 0))" "$1" 2>/dev/null; }
	reaches 993 || fail "$visitor does not reach port 993 to begin with"
	got=$(outside python3 -I - "$visitor" "$server" "$user" <<-'P'
		import concurrent.futures, imaplib, smtplib, ssl, sys
		at, server, user = sys.argv[1:]
		c = ssl._create_unverified_context()
		class From(imaplib.IMAP4_SSL):
		    def _create_socket(self, timeout):
		        import socket
		        return c.wrap_socket(socket.create_connection((server, 993), 30, (at, 0)))
		def imap(n):
		    s = From(server, 993, ssl_context=c); wrong = 0
		    for i in range(3):
		        try: s.login(user, f"guess {n} {i}")
		        except imaplib.IMAP4.error: wrong += 1
		    s.shutdown(); return wrong
		def smtp(n):
		    s = smtplib.SMTP_SSL(server, 465, context=c, timeout=60, source_address=(at, 0)); s.ehlo()
		    try: s.login(user, f"guess {n}"); return 0
		    except smtplib.SMTPException: return 1
		with concurrent.futures.ThreadPoolExecutor(9) as p:
		    a, b = [p.submit(imap, n) for n in range(9)], [p.submit(smtp, n) for n in range(6)]
		    print(sum(f.result() for f in a), sum(f.result() for f in b))
	P
	) || true
	says "wrong passwords over IMAP and for sending" "27 *" "$got"
	bash "$here/guard.sh" guard-banned "$name" "$uid" "$visitor" yes 60 || failures=$((failures + 1))
	if reaches 993; then fail "$visitor still reaches port 993"; else ok "$visitor does not reach port 993 any more"; fi
	if reaches 465; then fail "$visitor still reaches port 465"; else ok "nor port 465"; fi
	says "it brings mail all the same" taken "$(writes x@far.iktest "$user" "from the banned")"
	bash "$here/guard.sh" guard-unban "$name" "$uid" "$visitor" || failures=$((failures + 1))
	bash "$here/guard.sh" guard-banned "$name" "$uid" "$visitor" no 90 || failures=$((failures + 1))
}

# Folders' names have letters that are written otherwise on the way: Old/Entwürfe.
old='Old/Entw&APw-rfe'

post_keep() {
	(($# == 3)) || usage
	local user="$2@$1" i
	program "$user" "$3" make "$old"
	for i in 1 2 3; do message x@far.iktest "$user" "kept $i" | program "$user" "$3" put "$old" >/dev/null; done
	message x@far.iktest "$user" "moves" | program "$user" "$3" put INBOX >/dev/null
	program "$user" "$3" mark "$old"
	says "it has a rule" "OK *" "$(printf 'keep; # ik kept\n' | post rules "$user" "$3")"
	says "the folder with an ü" "3 Later Seen" "$(program "$user" "$3" count "$old" marks "$old" | xargs -d '\n')"
	program "$user" "$3" number "$old" count INBOX >"$kept"
	cat "$kept"
}

post_lose() {
	(($# == 3)) || usage
	local user="$2@$1"
	says "the folder goes" OK "$(program "$user" "$3" drop "$old")"
	says "all messages move" OK "$(program "$user" "$3" make Later move INBOX Later)"
	message x@far.iktest "$user" "since then" | program "$user" "$3" put INBOX >/dev/null
	says "and one came" 1 "$(program "$user" "$3" count INBOX)"
}

post_regained() {
	(($# == 3)) || usage
	local user="$2@$1"
	says "the folder is back, and read" "3 Seen" "$(program "$user" "$3" count "$old" marks "$old" | xargs -d '\n')"
	says "it is shown again" "*$old*" "$(program "$user" "$3" shown)"
	says "what was moved is not there twice, and what came is there" "1 $(sed -n 2p "$kept")" "$(program "$user" "$3" count INBOX count Later | xargs)"
	if as_project ls /home/.innkeeper/mail/"$name"/ >/dev/null 2>&1; then fail "the project reads the mail"; else ok "the project does not read the mail"; fi
	says "nothing is left of it" "" "$(find "/home/.innkeeper/mail/$name" -maxdepth 1 -name '.restore-*')"
	says "whose the messages are" "$((900000000 + uid - 100000))" "$(find "/home/.innkeeper/mail/$name" -mindepth 1 -printf '%U\n' | sort -u | xargs)"
	program "$user" "$3" number "$old" marks "$old" count Later shown >"$whole"
}

post_whole() {
	(($# == 3)) || usage
	local user="$2@$1" got
	got() { got=$(program "$user" "$3" number "$old") && [[ $got == *' '* ]]; }
	within 120 got "$@" || true
	says "mail programs know the folder and its messages again" "$(head -1 "$whole")" "$got"
	says "it has its rule again" "*ik kept*" "$(cat "/home/.innkeeper/mail/$name"/*/own-rules.active 2>&1)"
	says "and what it had in webmail" "/var/lib/innkeeper/webmail/$name/boxes/*.sqlite" "$(grep -lF "$user" "/var/lib/innkeeper/webmail/$name/boxes"/*.sqlite 2>&1 | head -1)"
	says "and all that is read and labelled" "$(tail -n +2 "$whole" | xargs -d '\n')" "$(program "$user" "$3" marks "$old" count Later shown | xargs -d '\n')"
}

post_settings() {
	(($# == 2)) || usage
	local domain=$1 user="$2@$1" page
	fetch() {
		page=$(outside curl -fsS --noproxy '*' --max-time 10 --cacert "$pebble_root" --resolve "autoconfig.$domain:443:$server" "https://autoconfig.$domain$1" 2>&1)
	}
	if within 120 fetch "/mail/config-v1.1.xml?emailaddress=$user"; then says "Thunderbird finds" "*<hostname>$host</hostname>*<port>993</port>*" "${page//$'\n'/ }"; else fail "no settings at autoconfig.$domain: $page"; fi
	fetch "/profile?address=$user" || fail "no profile: $page"
	says "an iPhone gets a profile for" "*<string>$user</string>*<string>$host</string>*" "${page//$'\n'/ }"
	fetch / || fail "no page: $page"
	says "and people a page" "*Your mailbox at $domain*" "${page//$'\n'/ }"
}

post_away() {
	(($# == 3)) || usage
	local domain=$1 user="$2@$1" password=$3 answer
	refused() { answer=$(writes x@far.iktest "$user" gone) && [[ $answer == 550* ]]; }
	if within 60 refused; then ok "mail to $user: $answer"; else fail "mail to $user, which is gone: $answer"; fi
	says "signing in" "refused: *" "$(program "$user" "$password" count INBOX)"
	if compgen -G "/home/.innkeeper/mail/$name/.gone-*" >/dev/null; then ok "its folder is put away"; else fail "its folder is not put away: $(ls -A "/home/.innkeeper/mail/$name")"; fi
}

post_end() {
	ports_of_mail close
	if [[ -e $state/pid ]]; then kill "$(cat "$state/pid")" 2>/dev/null || true; fi
	mv "$state" "$state.$(date +%s)"
	rm -f /etc/unbound/innkeeper.d/iktest.conf
	systemctl try-restart innkeeper-spam-dns.service || true
	ok "the other mail server is away"
}

shift 3
case $action in
post-world) post_world "$@" ;;
post-early) post_early "$@" ;;
post-in) post_in "$@" ;;
post-full) post_full "$@" ;;
post-programs) post_programs "$@" ;;
post-signed) post_signed "$@" ;;
post-first) post_first "$@" ;;
post-suspended) post_suspended "$@" ;;
post-resumed) post_resumed "$@" ;;
post-forward) post_forward "$@" ;;
post-projects) post_projects "$@" ;;
post-attacks) post_attacks "$@" ;;
post-spam) post_spam "$@" ;;
post-spammer) post_spammer "$@" ;;
post-freed) post_freed "$@" ;;
post-reports) post_reports "$@" ;;
post-listed) post_listed "$@" ;;
post-unlisted) no_lists ;;
post-far) post_far ;;
post-webmail) post_webmail "$@" ;;
post-arrived) post_arrived "$@" ;;
post-php) post_php "$@" ;;
post-container) post_container "$@" ;;
post-relay) post_relay "$@" ;;
post-guess) post_guess "$@" ;;
post-keep) post_keep "$@" ;;
post-lose) post_lose "$@" ;;
post-regained) post_regained "$@" ;;
post-whole) post_whole "$@" ;;
post-settings) post_settings "$@" ;;
post-away) post_away "$@" ;;
post-ports)
	[[ $# -eq 1 && ($1 == open || $1 == close) ]] || usage
	ports_of_mail "$1"
	;;
post-end) post_end ;;
*) usage ;;
esac
((failures == 0))
