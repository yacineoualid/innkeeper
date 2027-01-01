#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# A second server for the browser test (docs/testing.md): a small virtual machine
# beside the one of vm.sh, which joins it as a name server (ADR-0036, decision 20).
# Run it where vm.sh runs. The first machine needs VM_LINK=52:54:00:00:36:01.
#
#   second.sh boot DIST     starts it, with the packages in DIST
#   second.sh ready         the main server gets an address at which others reach it
#   second.sh join TOKEN    installs the agent there and joins with the token
#   second.sh same DOMAIN   both name servers say the same of a domain, with the same
#                           key, and a resolver believes the second one, too
#   second.sh where         prints its address
#   second.sh address ADDRESS NAME
#                           somebody enters another address for a name server's name
#   second.sh stop          stops it
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1 when any
# fails.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
first_dir=${VM_DIR:-/var/tmp/ik-vm}
first_mac=52:54:00:00:36:01 second_mac=52:54:00:00:36:02
first_at=198.18.36.1 second_at=198.18.36.2
state=/var/tmp/ik-server-checks/dns
failures=0

ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
usage() {
	sed -n '9,18p' "$0" >&2
	exit 2
}

first() { "$here/vm.sh" ssh "$@"; }
second() { VM_DIR=$first_dir-second VM_SSH_PORT=2223 "$here/vm.sh" ssh "$@"; }

# give MACHINE MAC ADDRESS: the address on the network that both share.
give() {
	# shellcheck disable=SC2016 # the machine's shell fills it in
	"$1" 'card=$(ip -br link | awk -v m='"$2"' "\$3 == m {print \$1}"); nmcli device set "$card" managed no 2>/dev/null; ip addr replace '"$3"'/24 dev "$card"; ip link set "$card" up'
}

# As much memory as the installer wants, beside what AlmaLinux's kernel keeps.
boot() {
	mkdir -p "$first_dir-second"
	ln -f "$first_dir/base.qcow2" "$first_dir-second/base.qcow2"
	VM_DIR=$first_dir-second VM_SSH_PORT=2223 VM_LINK=$second_mac VM_MEMORY=2560 VM_CPUS=1 "$here/vm.sh" boot
	second hostnamectl set-hostname second.example.test
	VM_DIR=$first_dir-second VM_SSH_PORT=2223 "$here/vm.sh" push "$1/.." second
	give first "$first_mac" "$first_at"
	give second "$second_mac" "$second_at"
	second ping -c 1 -W 5 "$first_at" >/dev/null
	ok "a second machine is at $second_at"
}

# ready: the address goes into join tokens. The one in setup is not real.
ready() {
	first "sed -i '/^INNKEEPER_AGENT_ADDRESS=/d' /etc/innkeeper/core.env; echo INNKEEPER_AGENT_ADDRESS=$first_at:8444 >>/etc/innkeeper/core.env"
	first "systemctl restart innkeeper-core.service; for _ in \$(seq 60); do curl -ksf -o /dev/null http://127.0.0.1:8443/healthz && exit; sleep 1; done; exit 1"
	ok "other servers reach the main one at $first_at"
}

join() {
	if second "echo '$1' | bash /root/second/packaging/install/install.sh --from /root/second/dist --join -" >"$first_dir-second/join.log" 2>&1; then
		ok "it joined"
	else
		fail "it did not join: $(grep -A1 FAIL "$first_dir-second/join.log" || tail -5 "$first_dir-second/join.log")"
	fi
}

# answers MACHINE DOMAIN TYPE: what its name server says, asked from the first one. One that says nothing is
# no reason to stop here without a word: dig tells it, and same says so.
answers() { { first dig +short +time=2 +tries=1 "@$1" "$2" "$3" || true; } | sort; }

# tells: what the second machine has to say, for whoever reads that it does not answer.
tells() {
	second "journalctl -b -u innkeeperd.service -u pdns.service --no-pager -o cat | tail -n 40; systemctl --no-pager --failed; ps -eo etimes,args | grep -E '[d]nf|[a]pt-get|[p]dns_server'" 2>&1 | cut -c1-600 || true
}

same() {
	local domain=$1 main type a b until got
	# The main server's own address, as setup has it (setup.yaml).
	main=192.0.2.10
	until=$((SECONDS + 240)) # it installs PowerDNS first
	until [[ -n $(answers "$main" "$domain" SOA) && $(answers "$main" "$domain" SOA) == $(answers "$second_at" "$domain" SOA) ]]; do
		((SECONDS < until)) || break
		sleep 3
	done
	for type in SOA NS A MX DNSKEY; do
		a=$(answers "$main" "$domain" "$type") b=$(answers "$second_at" "$domain" "$type")
		if [[ $a == "$b" && $a != *"no servers"* && $a != *"timed out"* ]]; then ok "$type of $domain is the same at both: ${a//$'\n'/, }"; else fail "$type of $domain: $a at the first one, $b at the second"; fi
	done
	got=$(first "delv -a $state/anchor +root=$domain @$second_at www.$domain A" 2>&1 | grep -m 1 '^; ' || true)
	if [[ $got == *"fully validated"* && $got != *unsigned* ]]; then ok "a resolver believes the second one"; else fail "a resolver on the second one: ${got:-no signature}"; fi
	# The system's image may have a user of its own, with a home.
	got=$(second "systemctl is-active pdns.service innkeeperd.service; awk -F: '\$3 >= 100000 && \$3 < 200000 { print \$1 }' /etc/passwd; systemctl is-active innkeeper-edge.service" 2>&1 | xargs || true)
	if [[ $got == "active active inactive" ]]; then ok "it has no edge and no projects"; else fail "at the second one: $got"; fi
	((failures == 0)) || tells
}

address() {
	first sed -i "s/^at $2 .*/at $2 $1/" "$state/world"
	ok "$2 leads to $1 now"
}

(($# > 0)) || usage
action=$1
shift
case $action in
boot) [[ $# == 1 ]] || usage; boot "$1" ;;
ready) [[ $# == 0 ]] || usage; ready ;;
join) [[ $# == 1 && $1 == ikjoin_* ]] || usage; join "$1" ;;
same) [[ $# == 1 && $1 =~ ^[a-z0-9.-]+$ ]] || usage; same "$1" ;;
where) echo "$second_at" ;;
address) [[ $# == 2 && "$*" =~ ^[a-z0-9.:\ -]+$ ]] || usage; address "$@" ;;
stop) VM_DIR=$first_dir-second "$here/vm.sh" stop ;;
*) usage ;;
esac
((failures == 0))
