#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks mail that comes from other servers over IMAP (ADR-0061), for the browser test of the
# server checks (docs/testing.md); account.sh runs it as root. The other servers run in a network
# namespace, with addresses that count as being on the internet: Innkeeper connects to no others.
#
#   fetch.sh fetch-plant NAME UID ADDRESS SECOND
#       starts imap.old.iktest, a Dovecot with the folders' names of cPanel, with 3,000 messages for
#       ADDRESS and a few for SECOND
#   fetch.sh fetch-same NAME UID ADDRESS       the mailbox here has exactly what the one there has
#   fetch.sh fetch-changes NAME UID ADDRESS    there, messages come, go, move, and get marks
#   fetch.sh fetch-used NAME UID ADDRESS       somebody uses the mailbox here, and there it goes on
#   fetch.sh fetch-added NAME UID ADDRESS      what is new came, and nothing here was changed
#   fetch.sh fetch-other NAME UID ADDRESS      fills cyrus.old.iktest, which is no Dovecot, where the
#       system has one; prints its name, or "none"
#   fetch.sh fetch-other-same NAME UID ADDRESS the mailbox here has exactly what that one has
#   fetch.sh fetch-closed NAME UID ADDRESS     the password is written nowhere, and nothing runs on
#   fetch.sh fetch-gone NAME UID               ends the other servers
#
# Never run it on a server that matters.
set -euo pipefail
export LC_ALL=C.UTF-8

space=ik-old
host=imap.old.iktest
ip=11.22.33.44
cyrus=cyrus.old.iktest
cyrus_ip=11.22.33.45
work=/var/lib/ik-server-checks/fetch
copy=/var/lib/ik-server-checks/fetch-copy
box='old secret "4711" %u'\\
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
	sed -n '9,21p' "$0" >&2
	exit 2
}
[[ $EUID -eq 0 ]] || {
	echo "fetch.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage
for x in "${@:4}"; do [[ $x =~ ^[a-z0-9]+@[a-z0-9.-]+$ ]] || usage; done

core_sql() { (cd / && runuser -u innkeeper -- psql -d innkeeper -X -qAt -v ON_ERROR_STOP=1 -c "$1"); }
old() { doveadm -c "$work/dovecot.conf" "$@"; }
# unit runs a program in the other network, outside of what SELinux has for mail servers, as the
# folders are the check's. A shell starts it: nothing unconfined may begin with Dovecot's own file.
unit() {
	local label=() options=()
	while [[ ${1:-} == -* ]]; do
		options+=("$1")
		shift
	done
	if command -v getenforce >/dev/null && [[ $(getenforce) != Disabled ]]; then label=(-p SELinuxContext=system_u:system_r:unconfined_service_t:s0); fi
	systemd-run --quiet --collect "${label[@]}" -p "NetworkNamespacePath=/run/netns/$space" "${options[@]}" /bin/sh -c 'exec "$@"' sh "$@"
}
# listed ADDRESS [old]: a line for each message: its folder, number, marks, date, size, ID and subject
listed() {
	local config=()
	if [[ ${2:-} == old ]]; then config=(-c "$work/dovecot.conf"); fi
	doveadm "${config[@]}" -f tab fetch -u "$1" "mailbox uid flags date.received size.virtual hdr.message-id hdr.subject" ALL | tail -n +2 |
		sed 's/\\Recent//; s/ *\t/\t/g; s/^INBOX\.//' | awk -F'\t' 'BEGIN {OFS = FS} {gsub(/\./, "/", $1); print}' | sort
}
# subjects ADDRESS [old]: the subjects alone
subjects() { listed "$@" | cut -f7 | sort; }
# messages ADDRESS FOLDER SUBJECT...: brings messages there
messages() {
	local address=$1 folder=$2 s
	shift 2
	for s in "$@"; do printf 'From: x@example.org\r\nSubject: %s\r\n\r\nText of %s.\r\n' "$s" "$s" | old save -u "$address" -m "$folder"; done
}
# copy makes a copy of this system that nothing here sees: Ubuntu's Cyrus takes the place of Dovecot.
# Its files are in memory.
copy() {
	local d
	mkdir -p "$copy"
	mount -t tmpfs -o size=800m,mode=0755 ik-old "$copy"
	mkdir -p "$copy"/{root,upper,work}
	mount -t overlay ik-old -o "lowerdir=/,upperdir=$copy/upper,workdir=$copy/work" "$copy/root"
	for d in etc usr var; do
		if mountpoint -q "/$d"; then
			mkdir -p "$copy/upper-$d" "$copy/work-$d"
			mount -t overlay ik-old -o "lowerdir=/$d,upperdir=$copy/upper-$d,workdir=$copy/work-$d" "$copy/root/$d"
		fi
	done
	mount -t proc ik-old "$copy/root/proc"
	mount --rbind /dev "$copy/root/dev"
	mount --make-rslave "$copy/root/dev"
	mount -t tmpfs ik-old "$copy/root/run"
	mount -t tmpfs -o mode=1777 ik-old "$copy/root/tmp"
	cp --remove-destination "$(readlink -f /etc/resolv.conf)" "$copy/root/etc/resolv.conf"
	printf '#!/bin/sh\nexit 101\n' >"$copy/root/usr/sbin/policy-rc.d" # nothing begins in there by itself
	chmod 0755 "$copy/root/usr/sbin/policy-rc.d"
}
inside() { chroot "$copy/root" "$@"; }
# end ends the other servers, and removes what they had
end() {
	systemctl stop ik-old-dovecot ik-old-cyrus 2>/dev/null || true
	umount -R "$copy" 2>/dev/null || true
	ip netns del "$space" 2>/dev/null || true
	sed -i '/ \(imap\|cyrus\)\.old\.iktest$/d' /etc/hosts
	rm -rf /var/lib/ik-server-checks/fetch
}
certificate() {
	local ca=/var/lib/ik-server-checks/mail
	[[ -f $ca/ca.key ]] || {
		echo "fetch.sh: mail.sh relay did not run here: nobody trusts the old servers" >&2
		exit 1
	}
	openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -subj "/CN=$host" -keyout "$work/key.pem" -out "$work/csr" 2>/dev/null
	openssl x509 -req -in "$work/csr" -CA "$ca/ca.pem" -CAkey "$ca/ca.key" -CAcreateserial -days 30 \
		-extfile <(printf 'subjectAltName=DNS:%s,DNS:%s\n' "$host" "$cyrus") -out "$work/cert.pem" 2>/dev/null
}
network() {
	ip netns add "$space"
	ip link add ik-old0 type veth peer name eth0 netns "$space"
	ip addr add 11.22.33.1/24 dev ik-old0
	ip link set ik-old0 up
	ip -n "$space" addr add "$ip/24" dev eth0
	ip -n "$space" addr add "$cyrus_ip/24" dev eth0
	ip -n "$space" link set eth0 up
	ip -n "$space" link set lo up
	printf '%s %s\n%s %s\n' "$ip" "$host" "$cyrus_ip" "$cyrus" >>/etc/hosts
}
# fill FOLDER COUNT: a mailbox as a server has it that ran for years
fill() {
	setpriv --reuid=ik-old --regid=ik-old --clear-groups python3 -I - "$1" "$2" <<'P'
import os, random, sys

root, n = sys.argv[1], int(sys.argv[2])
random.seed(1)
folders = ["", ".Sent", ".Trash", ".Archive", ".Archive.2024", ".&ZeVnLIqe-", ".Gel&APY-scht", ".spam"]
for d in folders:
    for x in ("cur", "new", "tmp"):
        os.makedirs(os.path.join(root, d, x), exist_ok=True)
    if d:
        open(os.path.join(root, d, "maildirfolder"), "w").close()
with open(os.path.join(root, "subscriptions"), "w") as f:
    f.write("V\t2\n\nSent\nTrash\nArchive\nArchive\t2024\n")
for i in range(n):
    d = "" if i % 3 else random.choice(folders)
    known = "" if i % 50 == 0 else "Message-ID: <%d@example.org>\r\n" % i
    text = "From: a%d@example.org\r\nSubject: Message %d\r\nDate: Mon, 01 Dec 2025 10:00:00 +0000\r\n%s\r\n%s\r\n" % (i, i, known, "x" * random.choice([200, 2000, 9000]))
    at = 1700000000 + i * 60
    name = "%d.M%dP1.old,S=%d,W=%d:2,%s" % (at, i, len(text), len(text), ["", "S", "FS", "RS", "T"][i % 5])
    p = os.path.join(root, d, "cur", name)
    with open(p, "w", newline="") as f:
        f.write(text)
    os.utime(p, (at, at))
P
}
# on_cyrus fills, or lists, a mailbox there. Its own IMAP is the only way in.
on_cyrus() {
	ip netns exec "$space" python3 -I - "$cyrus" "$@" <<'P'
import imaplib, ssl, sys

host, user, password, what = sys.argv[1:5]
c = imaplib.IMAP4_SSL(host, ssl_context=ssl.create_default_context())
c.login(user, password)
if what == "fill":
    for f in ("INBOX.Sent", "INBOX.Alt", "INBOX.Alt.2020"):
        c.create(f)
    for i in range(400):
        text = b"From: x@example.org\r\nSubject: C %d\r\nMessage-ID: <c%d@example.org>\r\n\r\ntext of %d\r\n" % (i, i, i)
        c.append(("INBOX", "INBOX", "INBOX.Sent", "INBOX.Alt.2020")[i % 4], ("(\\Seen)", "", "(\\Seen \\Flagged)")[i % 3], imaplib.Time2Internaldate(1700000000 + i * 100), text)
else:
    for line in c.list()[1]:
        f = line.decode().split(' "." ')[1].strip('"')
        c.select('"%s"' % f, readonly=True)
        for x in c.uid("FETCH", "1:*", "(UID FLAGS BODY.PEEK[HEADER.FIELDS (SUBJECT)])")[1]:
            if isinstance(x, tuple):
                head = x[0].decode()
                marks = " ".join(sorted(m for m in head.split("FLAGS (")[1].split(")")[0].split() if m != "\\Recent"))
                print(f.replace("INBOX.", "").replace(".", "/"), head.split("UID ")[1].split(" ")[0], marks, x[1].decode().replace("Subject: ", "").strip(), sep="\t")
P
}

case "$action" in
fetch-plant)
	(($# == 5)) || usage
	end
	install -d -m 0755 "$work"
	id ik-old >/dev/null 2>&1 || useradd --system --no-create-home --shell /usr/sbin/nologin ik-old
	certificate
	network
	# A password with all that is hard to pass on.
	cat >"$work/dovecot.conf" <<-C
		base_dir = $work/run
		state_dir = $work/run
		instance_name = ik-old
		protocols = imap
		listen = $ip
		ssl = required
		ssl_cert = <$work/cert.pem
		ssl_key = <$work/key.pem
		log_path = $work/log
		first_valid_uid = 1
		first_valid_gid = 1
		mail_location = maildir:~/
		mail_home = $work/mail/%d/%n
		passdb {
		  driver = passwd-file
		  args = $work/passwords
		}
		userdb {
		  driver = static
		  args = uid=ik-old gid=ik-old
		}
		namespace inbox {
		  inbox = yes
		  separator = .
		  prefix = INBOX.
		}
	C
	: >"$work/passwords"
	for a in "$4" "$5"; do
		printf '%s:{PLAIN}%s\n' "$a" "$box" >>"$work/passwords"
		install -d -o ik-old -g ik-old -m 0700 "$work/mail" "$work/mail/${a#*@}" "$work/mail/${a#*@}/${a%@*}"
	done
	fill "$work/mail/${4#*@}/${4%@*}" 3000
	unit --unit=ik-old-dovecot dovecot -F -c "$work/dovecot.conf"
	for _ in $(seq 1 30); do
		old mailbox list -u "$5" >/dev/null 2>&1 && break
		sleep 1
	done
	messages "$5" INBOX "First of the second" "Second of the second"
	expect "messages of $4 at $host" "$(listed "$4" old | wc -l)" 3000
	;;
fetch-same)
	(($# == 4)) || usage
	listed "$4" old >"$work/there"
	listed "$4" >"$work/here"
	expect "lines that differ between $host and here, of $(wc -l <"$work/there")" "$(diff "$work/there" "$work/here" | grep -c '^[<>]' || true)" 0
	diff "$work/there" "$work/here" | head -5 || true
	expect "folders that programs show" "$(doveadm mailbox list -s -u "$4" | grep -c '^Archive/2024$')" 1
	expect "who can read the messages" "$(find "/home/.innkeeper/mail/$name" -mindepth 2 \( -path '*/cur/*' -o -path '*/new/*' \) -printf '%m %U\n' | sort -u | paste -sd,)" "600 $((900000000 + uid - 100000))"
	;;
fetch-changes)
	(($# == 4)) || usage
	old flags add -u "$4" '\Seen \Flagged' mailbox INBOX uid 10:20
	old expunge -u "$4" mailbox INBOX uid 30:40
	old move -u "$4" INBOX.Archive mailbox INBOX uid 50:60
	old mailbox create -u "$4" INBOX.New.Deep
	messages "$4" INBOX "Late 1" "Late 2"
	messages "$4" INBOX.New.Deep "Late 3"
	ok "changes at $host"
	;;
fetch-used)
	(($# == 4)) || usage
	printf 'Subject: Came here\n\nhere\n' | doveadm save -u "$4" -m INBOX
	expect "the number of a new message, 10,000 further on" "$(($(doveadm fetch -u "$4" uid mailbox INBOX subject "Came here" | sed 's/uid: //') > 10000))" 1
	doveadm expunge -u "$4" mailbox INBOX uid 1:5
	listed "$4" >"$work/used"
	messages "$4" INBOX "Later 1" "Later 2"
	old expunge -u "$4" mailbox INBOX uid 70:80
	old flags add -u "$4" '\Answered' mailbox INBOX uid 90:95
	;;
fetch-added)
	(($# == 4)) || usage
	listed "$4" >"$work/here"
	expect "messages here that were changed" "$(comm -23 "$work/used" "$work/here" | wc -l)" 0
	expect "messages that came" "$(comm -13 "$work/used" "$work/here" | cut -f7 | sort | paste -sd,)" "Later 1,Later 2"
	;;
fetch-other)
	(($# == 4)) || usage
	command -v apt-get >/dev/null || {
		echo none
		exit 0
	}
	copy
	inside env DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends cyrus-imapd sasl2-bin >"$work/apt.log" 2>&1 || {
		tail -5 "$work/apt.log" >&2
		exit 1
	}
	inside install -d -o cyrus -g mail -m 0750 /srv/cyrus{,/mail,/lib,/run}
	for f in key cert; do install -m 0644 "$work/$f.pem" "$copy/root/srv/cyrus/$f.pem"; done
	cat >"$copy/root/etc/imapd.conf" <<-C
		configdirectory: /srv/cyrus/lib
		defaultpartition: default
		partition-default: /srv/cyrus/mail
		sasl_pwcheck_method: auxprop
		sasl_auxprop_plugin: sasldb
		sasl_mech_list: PLAIN
		admins: cyrus
		altnamespace: no
		unixhierarchysep: no
		virtdomains: off
		autocreate_quota: 0
		autocreate_post: yes
		tls_server_cert: /srv/cyrus/cert.pem
		tls_server_key: /srv/cyrus/key.pem
		idlesocket: /srv/cyrus/run/idle
		notifysocket: /srv/cyrus/run/notify
		lmtpsocket: /srv/cyrus/run/lmtp
	C
	cat >"$copy/root/etc/cyrus.conf" <<-C
		START {
		  recover cmd="/usr/sbin/cyrus ctl_cyrusdb -r"
		}
		SERVICES {
		  imaps cmd="imapd -s -U 30" listen="$cyrus_ip:993" prefork=0 maxchild=20
		}
		EVENTS {
		}
	C
	printf '%s' "$box" | inside saslpasswd2 -p -c -u "$(hostname)" "${4%@*}"
	inside chown cyrus /etc/sasldb2
	unit --unit=ik-old-cyrus chroot "$copy/root" /usr/lib/cyrus/bin/master
	for _ in $(seq 1 30); do
		ip netns exec "$space" bash -c "exec 3<>/dev/tcp/$cyrus_ip/993" 2>/dev/null && break
		sleep 1
	done
	on_cyrus "${4%@*}" "$box" fill
	echo "$cyrus"
	;;
fetch-other-same)
	(($# == 4)) || usage
	on_cyrus "${4%@*}" "$box" list | sort >"$work/there"
	listed "$4" | cut -f1,2,3,7 >"$work/here"
	expect "messages at $cyrus" "$(wc -l <"$work/there")" 400
	expect "lines that differ between $cyrus and here" "$(diff "$work/there" "$work/here" | grep -c '^[<>]' || true)" 0
	diff "$work/there" "$work/here" | head -5 || true
	;;
fetch-closed)
	(($# == 4)) || usage
	expect "passwords that Innkeeper keeps for ${4}" "$(core_sql "SELECT count(*) FROM mail_fetches f JOIN mailboxes b ON b.id = f.mailbox_id JOIN mail_domains d ON d.id = b.domain_id WHERE b.name || '@' || d.name = '$4' AND f.password_sealed IS NOT NULL")" 0
	expect "what was fetched for it and is still there" "$(find "/home/.innkeeper/mail/$name" -maxdepth 1 -name '.fetch-*' -newer "$work/dovecot.conf" | while read -r d; do [[ $(core_sql "SELECT b.name || '@' || d.name FROM mailboxes b JOIN mail_domains d ON d.id = b.domain_id WHERE b.id = '${d##*.fetch-}'") == "$4" ]] && echo "$d"; done | wc -l)" 0
	expect "what still runs" "$(systemctl list-units 'innkeeper-mail-fetch*' --all --no-legend --plain | wc -l)" 0
	# As it is, or with its quotes marked, as in JSON and in settings.
	if grep -rqE 'old secret .{0,3}4711' /run/innkeeper* /var/lib/innkeeper* /etc/innkeeper /home/.innkeeper /tmp 2>/dev/null; then fail "the password is in a file"; else ok "the password is in no file"; fi
	if journalctl -q --since "3 hours ago" -o cat | grep -vF ik-server-checks | grep -qE 'old secret .{0,3}4711'; then fail "the password is in the log"; else ok "the password is not in the log"; fi
	;;
fetch-gone)
	end
	ok "the other servers are gone"
	;;
*) usage ;;
esac
((failures == 0)) || {
	echo "fetch.sh: $failures failed" >&2
	exit 1
}
