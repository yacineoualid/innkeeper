#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks of the name server for the projects' domains (ADR-0036), for account.sh,
# which passes its own arguments on. Run it as root on the server:
#
#   dns.sh dns-world NAME UID
#       makes the rest of the internet's DNS (dnsworld.py) in a network beside the
#       server: a registry for the ending iktest, and a provider that has
#       moved.iktest. The server asks a resolver that knows both. The server gets
#       the address 192.0.2.10, as setup has it (setup.yaml)
#   dns.sh dns-lead NAME UID DOMAIN here|old|NAMESERVER...
#       somebody enters other name servers at the registrar
#   dns.sh dns-says NAME UID DOMAIN TYPE DATA
#       the old provider has one more record, for a name below iktest
#   dns.sh dns-answers NAME UID DOMAIN TYPE ANSWER...
#       what the server's name server says to another network: ANSWER is a line of
#       it, and "none" for a name without an answer
#   dns.sh dns-certificate NAME UID HOST SUBJECT TEXT
#       a visitor from the other network opens https://HOST/: the certificate is
#       for SUBJECT, and the page has TEXT
#   dns.sh dns-signed NAME UID DOMAIN
#       the registry gets the key that the zone itself says it has (CDS), as that of
#       .ch does, and what the server says is checked as a resolver does
#   dns.sh dns-unsigned NAME UID DOMAIN
#       the DS record is removed at the registrar
#   dns.sh dns-copy NAME UID DOMAIN KEY ALGORITHM SECRET
#       a name server of another make (NSD) copies the domain with this key, at
#       198.18.53.90 in the other network, and another one without a key does not
#   dns.sh dns-copied NAME UID DOMAIN
#       a change is at the copy within half a minute, with its signatures
#   dns.sh dns-attacks NAME UID DOMAIN
#       another network gets no copy of a zone, no other domain and no version, and
#       the project's user no way to the name server's socket, files and settings
#   dns.sh dns-flood NAME UID DOMAIN
#       a flood in another's name brings that one little, and others go on asking
#   dns.sh dns-lost NAME UID DOMAIN
#       the name server's files are lost: they are made again within two minutes
#   dns.sh dns-end NAME UID
#       takes the network away, and the server asks as it did before
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail
export LC_ALL=C.UTF-8

here=$(cd "$(dirname "$0")" && pwd)
state=/var/tmp/ik-server-checks/dns
pebble_root=/var/tmp/ik-server-checks/acme/root.pem
# The server, as setup has it, and in the network beside it: the registry, the
# old provider, a visitor, a name server that copies, and the one in whose name others ask.
server=192.0.2.10 gateway=198.18.53.1 registry=198.18.53.54 provider=198.18.53.55 visitor=198.18.53.80 copy=198.18.53.90 victim=198.18.60
resolver=127.0.0.253
# The last file wins, and the machine may have one already.
resolved=/etc/systemd/resolved.conf.d/zz-ik-dns-checks.conf
failures=0

ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
die() {
	echo "dns.sh: $*" >&2
	exit 2
}
usage() {
	sed -n '7,43p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || die "run me as root"
(($# >= 3)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage

outside() { ip netns exec ikdns "$@"; }
as_project() { runuser -u "$name" -- "$@"; }

# asked TYPE NAME [MORE]: what the server's name server says to another network,
# one line for each record, sorted.
asked() {
	outside dig +short +time=3 +tries=2 -b "$visitor" "@$server" "$2" "$1" "${@:3}" 2>&1 | sort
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

wait_ready() { within 10 grep -q ready "$1" || die "the made-up DNS does not start: $(tail -5 "$1")"; }

restart_edge() {
	# The edge reads who resolves names when it starts. A server that is installed later has none.
	systemctl is-active -q innkeeper-edge.service || return 0
	systemctl restart innkeeper-edge.service
	within 30 test -S /run/innkeeper-edge/control.sock || die "the edge does not start again"
}

# port_53 open|close: Innkeeper leaves the system's own firewall alone where one runs
# (ADR-0029, decision 10), so whoever looks after the server opens the port there.
port_53() {
	local p
	if systemctl is-active -q firewalld.service; then
		for p in tcp udp; do
			firewall-cmd -q --permanent "--$([[ $1 == open ]] && echo add || echo remove)-port=53/$p"
		done
		firewall-cmd -q --reload
	elif command -v ufw >/dev/null && ufw status | grep -q '^Status: active'; then
		if [[ $1 == open ]]; then ufw allow 53 >/dev/null; else ufw delete allow 53 >/dev/null; fi
	fi
}

dns_world() {
	local upstream
	command -v dig >/dev/null || {
		if command -v apt-get >/dev/null; then
			DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300 install -yq bind9-dnsutils >/dev/null 2>&1
		else dnf install -yq bind-utils >/dev/null 2>&1; fi
	}
	mkdir -p "$state"
	cat >"$state/world" <<-W
		lead moved.iktest ns1.old.iktest ns2.old.iktest
		at ns1.host.iktest $server
		at ns2.host.iktest $server
		at host1.example.com $server
		old moved.iktest A $provider
		old moved.iktest MX 10 mail.moved.iktest
		old moved.iktest TXT v=spf1 mx -all
		old mail.moved.iktest A $provider
		old www.moved.iktest CNAME moved.iktest
		old _dmarc.moved.iktest TXT v=DMARC1; p=reject
	W
	ip netns add ikdns
	ip link add ikdns0 type veth peer name world netns ikdns
	ip addr add "$gateway/24" dev ikdns0
	ip addr add "$server/32" dev ikdns0
	ip link set ikdns0 up
	ip -n ikdns link set lo up
	for a in "$registry" "$provider" "$visitor" "$copy"; do ip -n ikdns addr add "$a/24" dev world; done
	for n in 1 2 3 4; do ip -n ikdns addr add "$victim.$n/24" dev world; done
	ip -n ikdns link set world up
	ip -n ikdns route add default via "$gateway"
	ip route add "$victim.0/24" dev ikdns0
	upstream=/etc/resolv.conf
	# That names systemd-resolved itself, which is to ask us.
	if systemctl is-active -q systemd-resolved.service; then upstream=/run/systemd/resolve/resolv.conf; fi
	upstream=$(awk '$1 == "nameserver" {print $2; exit}' "$upstream")
	setsid ip netns exec ikdns python3 -I "$here/dnsworld.py" others "$state/world" "$resolver" "$registry" "$provider" "$upstream" >"$state/others.log" 2>&1 </dev/null &
	echo $! >"$state/others.pid"
	# A service, like any that resolves names. What somebody starts over SSH stays in their
	# session, and customers' projects do not reach it there (ADR-0052, decision 18).
	# shellcheck disable=SC2016 # for that bash
	systemd-run --quiet --collect --unit=ik-resolver bash -c 'exec python3 -I "$1/dnsworld.py" resolver "${@:3}" >"$2" 2>&1' \
		resolver "$here" "$state/resolver.log" "$state/world" "$resolver" "$registry" "$provider" "$upstream"
	wait_ready "$state/others.log"
	wait_ready "$state/resolver.log"
	port_53 open
	if systemctl is-active -q systemd-resolved.service; then
		mkdir -p "${resolved%/*}"
		# Ours is the only one: it moves to another as soon as one is slow once, and
		# stays there, and the others say that there is no iktest.
		printf '[Resolve]\nDNS=\nDNS=%s\nDomains=\nDomains=~.\nCache=no\n' "$resolver" >"$resolved"
		systemctl restart systemd-resolved.service
	else
		cp -L /etc/resolv.conf "$state/resolv.conf"
		printf 'nameserver %s\n' "$resolver" >/etc/resolv.conf
	fi
	restart_edge
	local got
	got=$(dig +short +time=3 iktest NS)
	if [[ $got == ns.registry.iktest. ]]; then ok "the server's resolver knows the registry for iktest"; else fail "the server's resolver says of iktest: ${got:-nothing}"; fi
	got=$(dig +short +time=3 www.moved.iktest A | sort | xargs)
	if [[ $got == *"$provider"* || $got == "moved.iktest." ]]; then ok "moved.iktest is at its old provider"; else fail "www.moved.iktest leads to ${got:-nothing}"; fi
	# Nor do the lists of senders of spam of the real internet have a say about addresses of tests.
	bash "$here/post.sh" post-unlisted "$name" "$uid"
	got=$(dig +short +time=3 1.53.18.198.zen.spamhaus.org A)
	if [[ -z $got ]]; then ok "no list of senders of spam has an address of the checks"; else fail "Spamhaus has $gateway: $got"; fi
}

dns_lead() {
	(($# >= 2)) || usage
	local to="ns1.old.iktest ns2.old.iktest"
	[[ $2 == here ]] && to="ns1.host.iktest ns2.host.iktest"
	[[ $2 != *.* ]] || to="${*:2}"
	sed -i "s/^lead $1 .*/lead $1 $to/" "$state/world"
	ok "at the registry, $1 has the name servers $to"
	# What Innkeeper asks, in its order: who is the registry, where it is, and what it
	# says.
	local ending=${1##*.} got
	got=$(dig +short +time=3 "$ending" NS | xargs)
	[[ $got == ns.registry.iktest. ]] || {
		fail "the server's resolver says that $ending has: ${got:-nothing}"
		dig +time=3 "$ending" NS || true
		dig +short +time=3 . NS | head -3 || true
		resolvectl status --no-pager 2>/dev/null | head -30 || true
		cat /etc/resolv.conf
	}
	got=$(dig +short +time=3 ns.registry.iktest A | xargs)
	[[ $got == "$registry" ]] || fail "the server's resolver says that the registry is at: ${got:-nothing}"
	got=$(dig +norec +noall +answer +authority +time=3 "@$registry" "$1" NS | awk '$4 == "NS" {print $5}' | sort | xargs)
	[[ $got == "${to// /. }." ]] || fail "the registry says: ${got:-nothing}"
}

dns_says() {
	(($# == 3)) || usage
	[[ $1 =~ ^(\*\.)?[a-z0-9_.-]+\.iktest$ && $2 =~ ^(A|TXT)$ && $3 =~ ^[a-z0-9.]+$ ]] || usage
	local domain got
	domain=$(awk -F. '{print $(NF - 1) "." $NF}' <<<"$1")
	grep -q "^lead $domain " "$state/world" || echo "lead $domain ns1.old.iktest ns2.old.iktest" >>"$state/world"
	grep -qxF "old $1 $2 $3" "$state/world" || echo "old $1 $2 $3" >>"$state/world"
	got=$(dig +short +time=3 "$1" "$2" | tr -d '"')
	if [[ $got == "$3" ]]; then ok "$1 has a record $2: $3"; else fail "$2 of $1: ${got:-nothing}, want $3"; fi
}

dns_answers() {
	(($# >= 3)) || usage
	local domain=$1 type=$2 want got
	shift 2
	want=$(printf '%s\n' "$@" | sort)
	[[ $want == none ]] && want=""
	is() { got=$(asked "$type" "$domain") && [[ $got == "$want" ]]; }
	if within 60 is; then ok "$type of $domain: ${want//$'\n'/, }"; else fail "$type of $domain: ${got:-nothing}, want ${want:-nothing}"; fi
}

dns_certificate() {
	(($# == 3)) || usage
	local host=$1 subject=$2 text=$3 got=""
	look() {
		got=$(outside python3 -I - "$host" "$server" "$pebble_root" <<-'P'
			import http.client, socket, ssl, sys
			host, server, root = sys.argv[1:]
			c = ssl.create_default_context(cafile=root).wrap_socket(socket.create_connection((server, 443), 5), server_hostname=host)
			names = ",".join(n for _, n in c.getpeercert()["subjectAltName"])
			c.sendall(f"GET / HTTP/1.1\r\nHost: {host}\r\nConnection: close\r\n\r\n".encode())
			r = http.client.HTTPResponse(c); r.begin()
			print(names, r.status, r.read().decode(errors="replace"))
		P
		) 2>&1 && [[ $got == "$subject 200 "*"$text"* ]]
	}
	# The authority wants to see a record in the DNS first, which goes by way of
	# the control plane.
	if within 180 look; then ok "$host answers, with a certificate for $subject"; else fail "$host: ${got:0:300}, want a certificate for $subject and \"$text\""; fi
	gone() { got=$(asked TXT "_acme-challenge.${subject#\*.}") && [[ -z $got ]]; }
	if within 30 gone; then ok "the record for the certificate authority is gone"; else fail "the record for the certificate authority is still there: $got"; fi
}

# believed ADDRESS NAME TYPE: what a resolver makes of an answer that knows only the
# domain's key, such as "fully validated".
believed() {
	outside delv -a "$state/anchor" "+root=$domain" "@$1" "$2" "$3" 2>&1 | grep -m 1 '^; ' || true
}

validates() {
	local at=$1 n got
	for n in "$domain SOA" "www.$domain A" "nobody.shop.$domain A" "_none._tcp.$domain MX"; do
		got=$(believed "$at" "${n% *}" "${n#* }")
		if [[ $got == *"fully validated"* && $got != *unsigned* ]]; then ok "a resolver believes $at about $n"; else fail "a resolver on $n from $at: ${got:-no signature}"; fi
	done
}

dns_signed() {
	(($# == 1)) || usage
	local domain=$1 cds key
	has() { cds=$(asked CDS "$domain") && [[ $cds == [0-9]*" 13 2 "* ]]; }
	within 60 has || die "$domain does not say which key it has: $(asked CDS "$domain")"
	# dig writes long hashes in parts.
	read -r tag algorithm digest hash <<<"$cds"
	sed -i "/^signed $domain /d" "$state/world"
	echo "signed $domain $tag $algorithm $digest ${hash// /}" >>"$state/world"
	key=$(asked DNSKEY "$domain")
	read -r flags protocol algorithm public <<<"$key"
	echo "trust-anchors { \"$domain.\" static-key $flags $protocol $algorithm \"${public// /}\"; };" >"$state/anchor"
	if [[ $(wc -l <<<"$key") == 1 && $flags == 257 ]]; then ok "$domain has one key, which the registry knows now: $tag"; else fail "the keys of $domain: $key"; fi
	validates "$server"
}

dns_unsigned() {
	(($# == 1)) || usage
	sed -i "/^signed $1 /d" "$state/world"
	ok "the registry has no key for $1 any more"
}

dns_copy() {
	(($# == 4)) || usage
	local domain=$1 dir=$state/nsd got
	command -v nsd >/dev/null || {
		# It would take port 53 as soon as it is installed.
		systemctl mask nsd.service >/dev/null 2>&1
		if command -v apt-get >/dev/null; then
			DEBIAN_FRONTEND=noninteractive apt-get install -yq nsd >/dev/null 2>&1
		else dnf install -yq nsd >/dev/null 2>&1; fi
	}
	mkdir -p "$dir"
	cat >"$dir/nsd.conf" <<-C
		server:
		  ip-address: $copy
		  username: ""
		  chroot: ""
		  zonesdir: "$dir"
		  pidfile: "$dir/pid"
		  xfrdfile: "$dir/xfrd.state"
		  zonelistfile: "$dir/zone.list"
		  xfrdir: "$dir"
		  logfile: "$dir/log"
		  verbosity: 1
		remote-control:
		  control-enable: no
		key:
		  name: "$2"
		  algorithm: $3
		  secret: "$4"
		zone:
		  name: "$domain"
		  zonefile: "$domain.zone"
		  allow-notify: 0.0.0.0/0 $2
		  request-xfr: AXFR $server $2
	C
	setsid ip netns exec ikdns nsd -d -c "$dir/nsd.conf" >"$dir/out" 2>&1 </dev/null &
	echo $! >"$state/nsd.pid"
	same() { got=$(outside dig +short +time=2 +tries=1 "@$copy" "$domain" SOA) && [[ $got == *hostmaster* && $got == "$(asked SOA "$domain")" ]]; }
	if within 60 same; then ok "another make of name server has a copy of $domain"; else fail "the copy of $domain: ${got:-nothing}; $(tail -3 "$dir/log" | xargs)"; fi
	validates "$copy"
	got=$(outside dig +time=3 +tries=1 -b "$copy" "@$server" "$domain" AXFR 2>&1 || true)
	if [[ $got == *"Transfer failed"* ]]; then ok "without the key, it gets none"; else fail "a copy without the key: ${got:0:300}"; fi
}

dns_copied() {
	(($# == 1)) || usage
	local domain=$1 got want
	same() {
		want=$(asked SOA "$domain") && got=$(outside dig +short +time=2 +tries=1 "@$copy" "$domain" SOA) && [[ $got == *hostmaster* && $got == "$want" ]]
	}
	if within 30 same; then ok "the copy has the newest version"; else fail "the copy has ${got:-nothing}, want $want"; fi
	validates "$copy"
}

dns_attacks() {
	(($# == 1)) || usage
	local domain=$1 got f
	got=$(outside dig +time=3 +tries=1 -b "$visitor" "@$server" "$domain" AXFR 2>&1 || true)
	if [[ $got == *"Transfer failed"* ]]; then ok "another network gets no copy of the zone"; else fail "a copy of the zone: ${got:0:300}"; fi
	got=$(outside dig +time=3 +tries=1 -b "$visitor" "@$server" example.com A 2>&1 || true)
	if [[ $got == *"status: REFUSED"* && $got != *"ra;"* ]]; then ok "it does not answer for other domains"; else fail "asked for example.com: ${got:0:300}"; fi
	got=$(outside dig +short +time=3 +tries=1 -b "$visitor" "@$server" version.bind TXT CH 2>&1 || true)
	if [[ $got != *[0-9].[0-9]* ]]; then ok "it does not say which version it is"; else fail "its version: $got"; fi
	for f in /run/pdns/api.sock /run/pdns/pdns.controlsocket; do
		got=$(as_project python3 -I -c 'import socket,sys; s=socket.socket(socket.AF_UNIX); s.connect(sys.argv[1])' "$f" 2>&1 || true)
		if [[ $got == *PermissionError* ]]; then ok "the project does not reach $f"; else fail "the project at $f: ${got:-connected}"; fi
	done
	for f in /etc/powerdns/pdns.conf /etc/pdns/pdns.conf /var/lib/pdns/innkeeper.lmdb; do
		[[ -e $f ]] || continue
		if as_project cat "$f" >/dev/null 2>&1; then fail "the project reads $f"; else ok "the project does not read $f"; fi
	done
	got=$(outside python3 -I -c 'import socket,sys; s=socket.create_connection((sys.argv[1], 8081), 2)' "$server" 2>&1 || true)
	if [[ $got == *Error* ]]; then ok "the name server's API is at no port"; else fail "something answers at port 8081"; fi
	got=$(systemctl show -p User --value pdns.service)
	if [[ $got == pdns ]]; then ok "it runs as its own user"; else fail "it runs as ${got:-root}"; fi
}

dns_flood() {
	(($# == 1)) || usage
	local got sent back lost
	got=$(outside python3 -I - "$server" "$1" "$victim" "$visitor" <<-'P'
		import random, socket, struct, subprocess, sys, threading, time
		server, domain, victim, visitor = sys.argv[1:]
		def query(name, kind):
		    return struct.pack(">HHHHHH", random.randrange(65536), 0x0100, 1, 0, 0, 1) + b"".join(bytes([len(x)]) + x.encode() for x in name.split(".")) + b"\0" + struct.pack(">HH", kind, 1) + b"\0" + struct.pack(">HHIH", 41, 1232, 0x8000, 0)
		sent, back, stop = 0, 0, time.monotonic() + 8
		def attack(n):
		    global sent, back
		    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
		    s.bind((f"{victim}.{n}", 0)); s.setblocking(False)
		    q, start, k = query(domain, 16), time.monotonic(), 0
		    while (now := time.monotonic()) < stop:
		        while k < (now - start) * 2500:
		            try: s.sendto(q, (server, 53)); sent += len(q)
		            except OSError: pass
		            k += 1
		        try:
		            while True: back += len(s.recv(4096))
		        except OSError: time.sleep(0.001)
		threads = [threading.Thread(target=attack, args=(n,)) for n in (1, 2, 3, 4)]
		for t in threads: t.start()
		time.sleep(1)
		lost = asks = 0
		while time.monotonic() < stop - 1:
		    asks += 1
		    lost += subprocess.run(["dig", "+short", "+time=1", "+tries=1", "-b", visitor, "@" + server, domain, "SOA"], capture_output=True, text=True).stdout.count("hostmaster") != 1
		    time.sleep(0.05)
		tcp = subprocess.run(["dig", "+short", "+tcp", "+time=2", "+tries=1", "-b", victim + ".1", "@" + server, domain, "SOA"], capture_output=True, text=True).stdout.count("hostmaster")
		for t in threads: t.join()
		print(sent, back, lost, asks, tcp)
	P
	)
	read -r sent back lost asks tcp <<<"$got"
	if ((back * 4 < sent)); then ok "of $((sent / 1024)) KiB in another's name, $((back / 1024)) KiB come to them"; else fail "of $((sent / 1024)) KiB in another's name, $((back / 1024)) KiB come to them"; fi
	if ((lost * 50 <= asks && asks > 10)); then ok "another network lost $lost of $asks answers meanwhile"; else fail "another network lost $lost of $asks answers meanwhile"; fi
	if ((tcp == 1)); then ok "whoever is flooded still gets answers over TCP"; else fail "no answer over TCP for the one who is flooded"; fi
}

dns_lost() {
	(($# == 1)) || usage
	local before keys got
	before=$(asked SOA "$1") keys=$(asked DNSKEY "$1")
	# The agent writes them again at once when it happens to look just then.
	systemctl stop innkeeperd.service pdns.service
	mkdir -p "$state/lost"
	mv /var/lib/pdns/innkeeper.lmdb* "$state/lost/"
	systemctl start pdns.service
	got=$(asked SOA "$1")
	systemctl start innkeeperd.service
	if [[ $got != "$before" ]]; then ok "without its files, the name server knows nothing of $1"; else fail "the name server still answers for $1"; fi
	is() { [[ $(asked SOA "$1") == "$before" && $(asked DNSKEY "$1") == "$keys" ]]; }
	if within 150 is "$1"; then ok "the zones are there again, as they were${keys:+, signed with the same key}"; else fail "the name server says of $1: $(asked SOA "$1"), want $before"; fi
}

dns_end() {
	local p
	port_53 close
	if [[ -e $resolved ]]; then
		rm -f "$resolved"
		systemctl restart systemd-resolved.service
	elif [[ -e $state/resolv.conf ]]; then
		cat "$state/resolv.conf" >/etc/resolv.conf
	fi
	systemctl stop ik-resolver.service 2>/dev/null || true
	for p in others nsd; do
		if [[ -e $state/$p.pid ]]; then kill "$(cat "$state/$p.pid")" 2>/dev/null || true; fi
	done
	ip link del ikdns0 2>/dev/null || true
	ip netns del ikdns 2>/dev/null || true
	mv "$state" "$state.$(date +%s)"
	restart_edge
	ok "the server asks as it did before"
}

shift 3
case $action in
dns-world) dns_world ;;
dns-lead) dns_lead "$@" ;;
dns-says) dns_says "$@" ;;
dns-answers) dns_answers "$@" ;;
dns-certificate) dns_certificate "$@" ;;
dns-signed) dns_signed "$@" ;;
dns-unsigned) dns_unsigned "$@" ;;
dns-copy) dns_copy "$@" ;;
dns-copied) dns_copied "$@" ;;
dns-attacks) dns_attacks "$@" ;;
dns-flood) dns_flood "$@" ;;
dns-lost) dns_lost "$@" ;;
dns-end) dns_end ;;
*) usage ;;
esac
((failures == 0))
