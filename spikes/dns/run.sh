#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Which name server fits Innkeeper (ADR-0036)? On a test server as root, never
# on one with data:
#
#   run.sh pdns|knot
#
# It installs the server from its makers' packages, beside the system's own
# resolver, measures it with many zones, and floods it from a network beside it.
set -euo pipefail
export LC_ALL=C.UTF-8 DEBIAN_FRONTEND=noninteractive
here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=/dev/null
. /etc/os-release
which=$1
[[ $which == pdns || $which == knot ]] || exit 2
say() { printf '\n== %s\n' "$*"; }
rhel() { command -v dnf >/dev/null; }
refused() {
	command -v ausearch >/dev/null || return 0
	say "What SELinux refused"
	ausearch -m avc -ts boot 2>/dev/null | grep "$which" | sed 's/.*denied/denied/; s/pid=[0-9]* //; s/ino=[0-9]* //' | sort | uniq -c | head || true
}

if rhel; then
	dnf install -yq epel-release bind-utils nftables python3 >/dev/null 2>&1
else
	apt-get update -q >/dev/null
	apt-get install -yq --no-install-recommends curl ca-certificates gnupg bind9-dnsutils nftables python3 >/dev/null 2>&1
	# The package starts its service before it has settings.
	printf '#!/bin/sh\nexit 101\n' >/usr/sbin/policy-rc.d
	chmod 755 /usr/sbin/policy-rc.d
fi

# Another network: 10.99.1.0/24 is the victim's, 10.99.2.1 a resolver.
ip netns del ikworld 2>/dev/null || true
ip netns add ikworld
ip link add ikout type veth peer name ikin netns ikworld
ip addr add 10.99.0.1/16 dev ikout
ip link set ikout up
for a in 0.2 1.1 1.2 1.3 1.4 2.1; do ip -n ikworld addr add "10.99.$a/16" dev ikin; done
ip -n ikworld link set ikin up
ip -n ikworld link set lo up

say "$which from its makers, on $PRETTY_NAME"
if [[ $which == pdns ]]; then
	if rhel; then
		curl -fsS -o /etc/yum.repos.d/powerdns.repo https://repo.powerdns.com/repo-files/el-auth-51.repo
		dnf install -yq pdns pdns-backend-lmdb >/dev/null 2>&1
		conf=/etc/pdns/pdns.conf
	else
		curl -fsS -o /etc/apt/keyrings/pdns.asc https://repo.powerdns.com/FD380FBB-pub.asc
		echo "deb [signed-by=/etc/apt/keyrings/pdns.asc] https://repo.powerdns.com/ubuntu $VERSION_CODENAME-auth-51 main" >/etc/apt/sources.list.d/pdns.list
		printf 'Package: pdns-*\nPin: origin repo.powerdns.com\nPin-Priority: 600\n' >/etc/apt/preferences.d/pdns
		apt-get update -q >/dev/null
		apt-get install -yq --no-install-recommends pdns-server pdns-backend-lmdb >/dev/null 2>&1
		conf=/etc/powerdns/pdns.conf
	fi
	mkdir -p /etc/systemd/system/pdns.service.d
	printf '[Service]\nRuntimeDirectoryMode=0750\nStateDirectory=pdns\n' >/etc/systemd/system/pdns.service.d/50-innkeeper.conf
	cat >"$conf" <<-C
		launch=lmdb
		lmdb-filename=/var/lib/pdns/zones.lmdb
		local-address=127.0.0.1,10.99.0.1
		primary=yes
		api=yes
		api-key=k
		webserver=yes
		webserver-address=/run/pdns/api.sock
		security-poll-suffix=
		version-string=anonymous
	C
	ls -lZ "$conf" 2>/dev/null || ls -l "$conf"
	chown root:pdns "$conf"
	chmod 0640 "$conf"
	pdns_server --version 2>&1 | grep -o 'Authoritative Server [0-9.]*' || true
else
	if rhel; then
		dnf install -yq dnf-plugins-core >/dev/null 2>&1
		dnf copr enable -yq @cznic/knot-dns-latest >/dev/null 2>&1
		dnf install -yq knot >/dev/null 2>&1
	else
		curl -fsS -o /etc/apt/keyrings/knot.gpg https://pkg.labs.nic.cz/gpg
		echo "deb [signed-by=/etc/apt/keyrings/knot.gpg] https://pkg.labs.nic.cz/knot-dns $VERSION_CODENAME main" >/etc/apt/sources.list.d/knot.list
		apt-get update -q >/dev/null
		apt-get install -yq --no-install-recommends knot >/dev/null 2>&1
	fi
	mkdir -p /var/lib/knot/zones
	echo 'zone:' >/etc/knot/zones.conf
	cat >/etc/knot/knot.conf <<-C
		server:
		    rundir: "/run/knot"
		    user: knot:knot
		    listen: [ 127.0.0.1@53, 10.99.0.1@53 ]
		log:
		  - target: syslog
		    any: warning
		database:
		    storage: "/var/lib/knot"
		template:
		  - id: default
		    storage: "/var/lib/knot/zones"
		    file: "%s.zone"
		    zonefile-sync: -1
		    zonefile-load: difference-no-serial
		    journal-content: all
		    serial-policy: unixtime
		include: "/etc/knot/zones.conf"
	C
	chown -R knot:knot /var/lib/knot
	knotd --version
fi
ss -lnup 'sport = :53' | awk 'NR > 1 {print $4, $6}' | sort -u | xargs echo "Port 53 before:"
systemctl daemon-reload
systemctl enable --now "$which.service" >/dev/null 2>&1 || { journalctl -u "$which" -n 20 --no-pager -o cat; refused; exit 1; }
sleep 1
systemd-analyze security "$which.service" --no-pager | tail -n 1
if [[ $which == pdns ]]; then
	ls -l /run/pdns/api.sock
	runuser -u nobody -- curl -s -m 2 --unix-socket /run/pdns/api.sock http://x/ >/dev/null && echo "anybody reaches the API" || echo "nobody else reaches the API"
fi

say "Many zones"
(cd "$here" && python3 -I -c 'import sys; sys.path.insert(0, "."); sys.argv = ["measure.py", sys.argv[1]]; exec(open("measure.py").read())' "$which")

say "A flood in somebody else's name"
flood() { ip netns exec ikworld python3 -I "$here/flood.py" 10.99.0.1 "${SECONDS_EACH:-8}" "$1"; }
printf '%-24s ' "nobody floods:"; flood 0
printf '%-24s ' "without a limit:"; flood 20000
nft -f - <<-'N'
	table inet ikdns {
		set asked { type ipv4_addr; flags dynamic, timeout; timeout 10s; size 65535; }
		chain in {
			type filter hook input priority -5;
			udp dport 53 iifname != "lo" update @asked { ip saddr & 255.255.255.0 limit rate over 100/second burst 500 packets } counter drop
		}
	}
N
printf '%-24s ' "a limit in the kernel:"; flood 20000
nft delete table inet ikdns
if [[ $which == knot ]]; then
	sed -i 's/^template:/mod-rrl:\n  - id: default\n    rate-limit: 100\n    slip: 2\ntemplate:/; s/^    storage: "\/var\/lib\/knot\/zones"/&\n    global-module: mod-rrl\/default/' /etc/knot/knot.conf
	systemctl restart knot
	sleep 3
	printf '%-24s ' "its own limit:"; flood 20000
fi
journalctl -u "$which" --no-pager -o cat -p warning | sort | uniq -c | sort -rn | head -n 5
refused
