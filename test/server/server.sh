#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Server checks (docs/testing.md): install Innkeeper on a disposable server
# and check what only a real system shows. Run it as root from a checkout,
# with the deb or rpm packages from `make package` and their SHA256SUMS in
# DIST:
#
#   server.sh install DIST   preflight checks, install with test/server/setup.yaml,
#                            check the services and the firewall; prints the setup link
#   server.sh upgrade DIST   run the installer again; check that everything still runs
#   server.sh report         Markdown: the system, the services, their sandboxing, denials
#   server.sh logs DIR       copy the logs into DIR
#
# Never run it on a server that matters: it installs packages, PostgreSQL
# and the Innkeeper services, and the browser test then creates users.
set -euo pipefail

repo=$(cd "$(dirname "$0")/../.." && pwd)
installer=$repo/packaging/install/install.sh
state=/var/tmp/ik-server-checks
panel=http://127.0.0.1:8443

say() { printf 'server.sh: %s\n' "$*" >&2; }
die() {
	say "$*"
	exit 1
}
usage() {
	sed -n '9,13p' "$0" >&2
	exit 2
}

# services: the three services run and the panel answers.
services() {
	local s
	for s in postgresql innkeeper-core innkeeperd innkeeper-edge; do
		systemctl is-active --quiet "$s.service" || {
			systemctl status --no-pager "$s.service" >&2 || true
			die "$s is not running"
		}
	done
	curl -fsS --retry 10 --retry-delay 1 --retry-all-errors -o /dev/null "$panel/healthz" ||
		die "the panel does not answer at $panel/healthz"
	# The edge: its control socket answers, and HTTPS listens.
	curl -fsS --retry 5 --retry-delay 1 --retry-all-errors -o /dev/null \
		--unix-socket /run/innkeeper-edge/control.sock http://edge/status ||
		die "the edge's control socket does not answer"
	[[ -n $(ss -Hltn 'sport = :443') ]] || die "nothing listens on port 443"
	say "postgresql, innkeeper-core, innkeeperd and innkeeper-edge run; the panel and the edge answer."
}

# edge_settings: the control plane gave the edge, through the agent, the
# contact email for certificates from test/server/setup.yaml (ADR-0006).
edge_settings() {
	local want got=""
	want=$(sed -n 's/^ *acme_email: *//p' "$repo/test/server/setup.yaml")
	for _ in $(seq 60); do
		got=$(curl -fsS --unix-socket /run/innkeeper-edge/control.sock http://edge/settings 2>/dev/null |
			sed -n 's/.*"acme_email":"\([^"]*\)".*/\1/p')
		if [[ $got == "$want" ]]; then
			say "the edge has the contact email from setup"
			return 0
		fi
		sleep 1
	done
	die "the edge's contact email is '$got', not '$want' from setup"
}

# firewall: where a firewall runs, the installer opened the agent's port
# and the edge's (80 and 443, on the main server).
firewall() {
	local port ports=(8444 80 443)
	if systemctl is-active --quiet firewalld.service 2>/dev/null; then
		for port in "${ports[@]}"; do
			firewall-cmd --list-ports | tr ' ' '\n' | grep -qx "$port/tcp" ||
				die "firewalld runs, but $port/tcp is not open: $(firewall-cmd --list-ports)"
		done
		say "firewalld runs; ${ports[*]} (TCP) are open."
	elif command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q '^Status: active'; then
		for port in "${ports[@]}"; do
			ufw status | grep -qE "^$port/tcp +ALLOW" || die "ufw runs, but $port/tcp is not allowed: $(ufw status)"
		done
		say "ufw runs; ${ports[*]} (TCP) are allowed."
	else
		say "No firewall runs, so there was none to open."
	fi
}

cmd_install() {
	local dist=$1 link
	[[ -f $dist/SHA256SUMS ]] || die "$dist has no SHA256SUMS"
	mkdir -p "$state"
	say "Preflight checks"
	bash "$installer" --check >&2
	say "Installing from $dist"
	bash "$installer" --from "$dist" --config "$repo/test/server/setup.yaml" 2>&1 |
		tee "$state/install.log" >&2
	services
	firewall
	edge_settings
	link=$(grep -oE 'https?://[^ ]+/setup#token=[A-Za-z0-9_-]+' "$state/install.log" | tail -n 1)
	[[ -n $link ]] || die "the installer printed no setup link"
	printf '%s\n' "$link"
}

cmd_upgrade() {
	local dist=$1
	say "Running the installer again"
	bash "$installer" --from "$dist" 2>&1 | tee "$state/upgrade.log" >&2
	grep -q 'Setup is done' "$state/upgrade.log" || die "the installer did not see the finished setup"
	grep -q 'already joined' "$state/upgrade.log" || die "the installer did not keep the agent's enrollment"
	services
	firewall
	edge_settings
}

cmd_report() {
	# shellcheck source=/dev/null
	. /etc/os-release
	printf '#### %s, kernel %s, %s CPUs, %s MiB\n\n' "$PRETTY_NAME" "$(uname -r)" "$(nproc)" \
		"$(awk '/^MemTotal:/ { print int($2 / 1024) }' /proc/meminfo)"
	printf '| Service | State | Exposure (systemd-analyze security) |\n|---|---|---|\n'
	local s exposure
	for s in innkeeper-core innkeeperd innkeeper-edge postgresql; do
		exposure=$({ systemd-analyze security --no-pager "$s.service" 2>/dev/null || true; } |
			sed -n 's/^→ Overall exposure level for [^:]*: //p' | tail -n 1)
		printf '| %s | %s | %s |\n' "$s" "$(systemctl is-active "$s.service" 2>/dev/null || true)" "${exposure:-n/a}"
	done
	printf '\n'
	printf -- '- Edge: %s\n' "$(curl -fsS --unix-socket /run/innkeeper-edge/control.sock http://edge/status 2>/dev/null ||
		echo "no answer")"
	if systemctl is-active --quiet firewalld.service 2>/dev/null; then
		printf -- '- Firewall: firewalld, open ports: %s\n' "$(firewall-cmd --list-ports)"
	elif command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q '^Status: active'; then
		printf -- '- Firewall: ufw, allowed: %s\n' "$(ufw status | awk '/ALLOW/ { print $1 }' | sort -u | tr '\n' ' ')"
	else
		printf -- '- Firewall: none running\n'
	fi
	if command -v getenforce >/dev/null 2>&1; then
		local denials
		denials=$(ausearch -m AVC,USER_AVC,SELINUX_ERR -ts boot -i 2>/dev/null | grep -c '^type=' || true)
		printf -- '- SELinux: %s, %s denial(s) since boot\n' "$(getenforce)" "$denials"
		if ((denials > 0)); then
			printf '\n```\n'
			ausearch -m AVC,USER_AVC,SELINUX_ERR -ts boot -i 2>/dev/null | grep '^type=' | head -n 40
			printf '```\n'
		fi
	fi
	if [[ -d /sys/kernel/security/apparmor ]]; then
		printf -- '- AppArmor profile of the cage: %s\n' \
			"$(grep -m1 '^innkeeper-cage ' /sys/kernel/security/apparmor/profiles 2>/dev/null || echo 'not loaded')"
		printf -- '- AppArmor denials since boot: %s\n' \
			"$(journalctl -k -b --no-pager 2>/dev/null | grep -c 'apparmor="DENIED"' || true)"
	fi
}

cmd_logs() {
	local dir=$1
	mkdir -p "$dir"
	journalctl -b --no-pager -u innkeeper-core -u innkeeperd -u innkeeper-edge -u 'postgresql*' >"$dir/journal.txt" 2>&1 || true
	cp /var/log/innkeeper-install.log "$dir/" 2>/dev/null || true
	cp "$state"/*.log "$dir/" 2>/dev/null || true
	if command -v ausearch >/dev/null 2>&1; then
		ausearch -m AVC,USER_AVC,SELINUX_ERR -ts boot -i >"$dir/selinux-denials.txt" 2>&1 || true
	fi
	chmod -R a+rX "$dir"
}

[[ $EUID -eq 0 ]] || die "run me as root on a disposable server"
case ${1:-} in
install | upgrade)
	(($# == 2)) || usage
	"cmd_$1" "$(cd "$2" && pwd)"
	;;
report)
	(($# == 1)) || usage
	cmd_report
	;;
logs)
	(($# == 2)) || usage
	cmd_logs "$2"
	;;
*) usage ;;
esac
