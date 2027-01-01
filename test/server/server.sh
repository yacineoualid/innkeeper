#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Server checks (docs/testing.md): install Innkeeper on a disposable server
# and check what only a real system shows. Run it as root from a checkout,
# with the deb or rpm packages from `make package` and their SHA256SUMS in
# DIST:
#
#   server.sh install DIST   preflight checks, install with test/server/setup.yaml,
#                            check the services and the firewall; prints the setup link.
#                            A small relay takes the control plane's emails (mail.sh),
#                            and others stand for the tax offices (tradeworld.py), the
#                            payment service (test/stripe) and the registrars
#                            (test/registrars), these two if they are in DIST/tools
#   server.sh install-named DIST
#                            install a server whose panel has an address of its own, with
#                            a certificate from Pebble, for the exit check; prints the
#                            setup link
#   server.sh install-seller DIST
#                            the same, with the relay and the made-up payment service that
#                            install has, and with the DNS of dns.sh from the beginning, for the
#                            exit check of P3
#   server.sh trust          print the hash of the key with which Pebble signs, for the
#                            browser (IK_TRUST)
#   server.sh upgrade-named DIST
#                            run the installer again on that server
#   server.sh upgrade DIST   run the installer again; check that everything still runs
#   server.sh pebble TOOLS   before the browser test: the edge gets its certificates from
#                            Pebble, Let's Encrypt's test CA (TOOLS has its binary and
#                            pebble-certs/), and the browser test's site domains point here
#   server.sh acme TOOLS     the edge gets a certificate from Pebble and serves a backend
#   server.sh firewall       before the installation: turn the system's own firewall on
#                            (ufw or firewalld), with only SSH open
#   server.sh report         Markdown: the system, the services, their sandboxing, denials
#   server.sh logs DIR       copy the logs into DIR
#
# Never run it on a server that matters: it installs packages, PostgreSQL
# and the Innkeeper services, and the browser test then creates users.
set -euo pipefail
export LC_ALL=C.UTF-8 # sort, and messages, alike on every system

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
	sed -n '9,35p' "$0" >&2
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

# cmd_firewall: as many servers have it. The installer then opens its ports.
cmd_firewall() {
	if command -v dnf >/dev/null; then
		dnf install -y -q firewalld >&2
		systemctl enable --now firewalld.service
	else
		ufw allow OpenSSH >&2
		ufw default deny incoming >&2
		ufw --force enable >&2
	fi
	say "The firewall is on"
}

# trade_start: whom a shop depends on, made up (tradeworld.py), from before the
# installation. The control plane asks there in place of the real ones.
trade_port=14200
stripe_port=12111 # the browser loads the fields for the card from there, too
registrar_ports=(12121 12122)
trade_start() {
	local stripe=$1/tools/stripe registrars=$1/tools/registrars dir=/etc/systemd/system/innkeeper-core.service.d
	mkdir -p "$state/trade" "$dir"
	if [[ ! -f $state/trade.pid ]] || ! kill -0 "$(cat "$state/trade.pid")" 2>/dev/null; then
		setsid python3 -I "$repo/test/server/tradeworld.py" "$trade_port" "$state/trade" >"$state/trade.log" 2>&1 </dev/null &
		echo $! >"$state/trade.pid"
	fi
	printf '[Service]\nEnvironment=INNKEEPER_VIES_URL=http://127.0.0.1:%s/vies\nEnvironment=INNKEEPER_ECB_URL=http://127.0.0.1:%s/ecb\n' "$trade_port" "$trade_port" >"$dir/ik-checks.conf"
	if [[ -x $stripe ]]; then
		if [[ ! -f $state/stripe.pid ]] || ! kill -0 "$(cat "$state/stripe.pid")" 2>/dev/null; then
			setsid "$stripe" "127.0.0.1:$stripe_port" >"$state/stripe.log" 2>&1 </dev/null &
			echo $! >"$state/stripe.pid"
		fi
		printf 'Environment=INNKEEPER_STRIPE_URL=http://127.0.0.1:%s\n' "$stripe_port" >>"$dir/ik-checks.conf"
		[[ $(curl -sS --noproxy '*' --retry 20 --retry-delay 1 --retry-all-errors -o /dev/null -w '%{http_code}' "http://127.0.0.1:$stripe_port/v1/account") == 401 ]] ||
			die "the made-up payment service does not answer: $(tail -5 "$state/stripe.log")"
	fi
	if [[ -x $registrars ]]; then
		if [[ ! -f $state/registrars.pid ]] || ! kill -0 "$(cat "$state/registrars.pid")" 2>/dev/null; then
			setsid "$registrars" "${registrar_ports[@]/#/127.0.0.1:}" >"$state/registrars.log" 2>&1 </dev/null &
			echo $! >"$state/registrars.pid"
		fi
		printf 'Environment=INNKEEPER_OPENPROVIDER_URL=http://127.0.0.1:%s\nEnvironment=INNKEEPER_OPENSRS_URL=http://127.0.0.1:%s\n' "${registrar_ports[@]}" >>"$dir/ik-checks.conf"
		[[ $(curl -sS --noproxy '*' --retry 20 --retry-delay 1 --retry-all-errors -o /dev/null -w '%{http_code}' "http://127.0.0.1:${registrar_ports[0]}/made-up/domain?name=nobody.de") == 404 ]] ||
			die "the made-up registrars do not answer: $(tail -5 "$state/registrars.log")"
	fi
	curl -fsS --noproxy '*' --retry 20 --retry-delay 1 --retry-all-errors -o /dev/null -d '{"countryCode":"DE","vatNumber":"100"}' \
		"http://127.0.0.1:$trade_port/vies" || die "the made-up tax office does not answer: $(tail -5 "$state/trade.log")"
}

cmd_install() {
	local dist=$1 link
	[[ -f $dist/SHA256SUMS ]] || die "$dist has no SHA256SUMS"
	mkdir -p "$state"
	trade_start "$dist"
	# First: a restart before there is an administrator makes a new setup link.
	bash "$repo/test/server/mail.sh" relay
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

# cmd_install_named: a new server whose panel gets an address of its own, as
# somebody installs it who has a domain (ADR-0030). Pebble is the authority for
# certificates, from before the installation. It prints the setup link. The
# other names are those of the exit check's sites.
panel_host=panel.innkeeper.test
cmd_install_named() {
	local dist=$1 link
	mkdir -p "$state"
	names_here "$panel_host" {press,lara,hello,shelf}.innkeeper.test
	names_here host1.example.com # the server's own, once it has mail
	pebble_run "$dist/tools"
	printf 'INNKEEPER_EDGE_ACME_DIRECTORY=https://localhost:14000/dir\nINNKEEPER_EDGE_ACME_ROOT=%s\n' "$pebble_ca" >/etc/innkeeper/edge.env
	named_install --from "$dist" --domain "$panel_host" 2>&1 | tee "$state/install.log" >&2
	services
	link=$(grep -oE 'https://[^ ]+/setup#token=[A-Za-z0-9_-]+' "$state/install.log" | tail -n 1)
	[[ $link == "https://$panel_host/setup#token="* ]] || die "the installer printed no setup link at https://$panel_host"
	printf '%s\n' "$link"
}

# cmd_install_seller: a new server for somebody who wants to sell. What a host gets from others
# before that is there: a relay, an account at a payment service, and a domain. The DNS comes
# first, as Pebble reads who resolves names, and notices only some seconds later that it is
# another. A certificate that is refused for that is asked for again after a minute.
cmd_install_seller() {
	mkdir -p "$state"
	trade_start "$1"
	bash "$repo/test/server/mail.sh" relay
	bash "$repo/test/server/dns.sh" dns-world nobody 1 >&2
	cmd_install_named "$1"
}

# named_install ARGS: the installer, on a server that trusts Pebble's root.
named_install() {
	local system=/etc/ssl/certs/ca-certificates.crt
	[[ -f $system ]] || system=/etc/pki/tls/certs/ca-bundle.crt
	cat "$system" "$acme/root.pem" >"$acme/bundle.pem"
	CURL_CA_BUNDLE=$acme/bundle.pem bash "$installer" "$@"
}

# cmd_trust: what the browser of the exit check needs to trust Pebble's
# certificates: Chromium takes the hash of a key in the chain.
cmd_trust() {
	openssl x509 -in "$acme/intermediate.pem" -noout -pubkey | openssl pkey -pubin -outform der |
		openssl dgst -sha256 -binary | base64
}

cmd_upgrade_named() {
	local dist=$1
	say "Running the installer again"
	named_install --from "$dist" 2>&1 | tee "$state/upgrade.log" >&2
	grep -qF "Setup is done. Sign in at https://$panel_host/" "$state/upgrade.log" ||
		die "the installer did not keep the panel's address"
	grep -q 'already joined' "$state/upgrade.log" || die "the installer did not keep the agent's enrollment"
	services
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

# Pebble, Let's Encrypt's test CA, and the edge pointed at it. Pebble
# makes a new root at each start; $acme/root.pem is the running one's, which
# test/server/site.sh trusts.
acme=$state/acme
sock=/run/innkeeper-edge/control.sock

# pebble_run TOOLS: start Pebble unless it runs. Its own certificate's CA goes
# to $pebble_ca, for the edge.
pebble_ca=/etc/innkeeper/pebble.minica.pem
pebble_run() {
	local tools=$1 root=$pebble_ca
	mkdir -p "$acme" "${root%/*}"
	if [[ -f $acme/pebble.pid ]] && kill -0 "$(cat "$acme/pebble.pid")" 2>/dev/null; then
		say "Pebble already runs"
	else
		install -m 0644 "$tools/pebble-certs/pebble.minica.pem" "$root"
		# Pebble validates on the edge's ports, not its defaults (5002, 5001).
		cat >"$acme/pebble.json" <<-EOF
			{"pebble": {"listenAddress": "127.0.0.1:14000", "managementListenAddress": "127.0.0.1:15000",
			 "certificate": "$tools/pebble-certs/cert.pem", "privateKey": "$tools/pebble-certs/key.pem",
			 "httpPort": 80, "tlsPort": 443, "ocspResponderURL": "", "externalAccountBindingRequired": false}}
		EOF
		# No random waits and no refused nonces: the checks want one quick run.
		PEBBLE_VA_NOSLEEP=1 PEBBLE_WFE_NONCEREJECT=0 setsid "$tools/pebble" -config "$acme/pebble.json" \
			>"$acme/pebble.log" 2>&1 </dev/null &
		echo $! >"$acme/pebble.pid"
		curl -fsS --noproxy '*' --retry 20 --retry-delay 1 --retry-all-errors --cacert "$root" -o /dev/null \
			https://localhost:14000/dir || die "Pebble does not answer: $(tail -5 "$acme/pebble.log")"
		curl -fsS --noproxy '*' --cacert "$root" https://localhost:15000/roots/0 >"$acme/root.pem"
		curl -fsS --noproxy '*' --cacert "$root" https://localhost:15000/intermediates/0 >"$acme/intermediate.pem"
	fi
}

# pebble_start TOOLS: start Pebble unless it runs, and point the edge at it.
pebble_start() {
	local env=/etc/innkeeper/edge.env
	pebble_run "$1"
	if ! grep -qx 'INNKEEPER_EDGE_ACME_DIRECTORY=https://localhost:14000/dir' "$env"; then
		say "Pointing the edge at Pebble"
		sed -i '/^INNKEEPER_EDGE_ACME_\(DIRECTORY\|ROOT\)=/d' "$env"
		printf 'INNKEEPER_EDGE_ACME_DIRECTORY=https://localhost:14000/dir\nINNKEEPER_EDGE_ACME_ROOT=%s\n' "$pebble_ca" >>"$env"
		systemctl restart innkeeper-edge.service
	fi
	curl -fsS --retry 10 --retry-delay 1 --retry-all-errors -o /dev/null --unix-socket "$sock" http://edge/status ||
		die "the edge did not come back"
}

# cmd_pebble: before the browser test. The edge gets its certificates from
# Pebble, and the domains of the browser test's site point at this server:
# the public IPv4 address from setup.yaml goes on the loopback interface and
# /etc/hosts maps the domains to it, so the panel's DNS check finds them
# pointing here and Pebble's challenges reach the edge. The database tools'
# host (ADR-0023) is the address's sslip.io name, mapped here too, as the
# documentation address does not resolve to this server.
public_ipv4() {
	local ipv4
	ipv4=$(sed -n 's/^ *public_ipv4: *//p' "$repo/test/server/setup.yaml")
	[[ -n $ipv4 ]] || die "setup.yaml has no public_ipv4"
	printf '%s' "$ipv4"
}

# names_here NAME...: the names point at this server, at the public IPv4
# address from setup.yaml.
names_here() {
	local ipv4
	ipv4=$(public_ipv4)
	ip -4 addr show dev lo | grep -q " $ipv4/" || ip addr add "$ipv4/32" dev lo
	grep -qF " ${*: -1}" /etc/hosts || echo "$ipv4 $*" >>/etc/hosts
}

site_hosts=(blog.innkeeper.test www.blog.innkeeper.test shop.innkeeper.test app.innkeeper.test box.innkeeper.test stats.innkeeper.test press.innkeeper.test lara.innkeeper.test noise.innkeeper.test first.innkeeper.test shoes.innkeeper.test goods.innkeeper.test pages.innkeeper.test host1.example.com)
cmd_pebble() {
	local tools=$1 ipv4 hosts
	ipv4=$(public_ipv4)
	hosts=("${site_hosts[@]}" "db.${ipv4//./-}.sslip.io")
	names_here "${hosts[@]}"
	pebble_start "$tools"
	ssh_ready
	say "the edge gets certificates from Pebble; ${hosts[*]} point at $ipv4, on this server"
}

# ssh_ready: OpenSSH's server runs, for the browser test's SSH and SFTP
# checks (ADR-0024). Servers have it; a CI runner may not.
ssh_ready() {
	local u
	if [[ ! -x /usr/sbin/sshd ]]; then
		say "Installing OpenSSH's server"
		if command -v apt-get >/dev/null; then
			DEBIAN_FRONTEND=noninteractive apt-get install -yq openssh-server >/dev/null
		else
			dnf install -yq openssh-server >/dev/null
		fi
	fi
	# Newer ones, such as AlmaLinux's, turn an address away for a while after a
	# sign-in that failed. The checks fail on purpose, and go on from there.
	if sshd -T 2>/dev/null | grep -qi '^persourcepenalties '; then
		echo 'PerSourcePenaltyExemptList 127.0.0.1,198.51.100.0/29' >/etc/ssh/sshd_config.d/05-ik-checks.conf
		systemctl try-reload-or-restart sshd.service ssh.service 2>/dev/null || true
	fi
	for u in ssh.socket ssh.service sshd.service; do
		systemctl is-active -q "$u" 2>/dev/null && return 0
	done
	for u in ssh.socket sshd.service ssh.service; do
		systemctl enable --now "$u" >/dev/null 2>&1 && return 0
	done
	die "OpenSSH's server does not start"
}

# cmd_acme: the installed edge, under its sandbox (and SELinux), gets a
# certificate from Pebble for a host in its routing table, through a real
# ACME challenge on port 80 or 443, and serves the host over HTTPS; a host
# not in the table gets none. It replaces the edge's routing table, and the
# edge keeps Pebble as its CA afterwards: run this after the browser test.
acme_host=site.innkeeper.test
acme_other=other.innkeeper.test
cmd_acme() {
	local tools=$1 w=$acme body issuer code status
	pebble_start "$tools"
	mkdir -p "$w/site"
	grep -q " $acme_host" /etc/hosts || echo "127.0.0.1 $acme_host $acme_other" >>/etc/hosts
	echo "hello from $acme_host" >"$w/site/index.html"
	setsid python3 -m http.server 8099 --bind 127.0.0.1 --directory "$w/site" >"$w/site.log" 2>&1 </dev/null &
	echo $! >"$w/site.pid"
	curl -fsS -X PUT --unix-socket "$sock" http://edge/routes \
		-d "[{\"host\":\"$acme_host\",\"backend\":\"127.0.0.1:8099\"}]" || die "the edge refused the route"

	say "Asking the edge for https://$acme_host/"
	body=$(curl -fsS --noproxy '*' --max-time 60 --retry 5 --retry-delay 2 --retry-all-errors \
		--resolve "$acme_host:443:127.0.0.1" --cacert "$w/root.pem" "https://$acme_host/") || {
		journalctl -u innkeeper-edge -n 30 --no-pager >&2
		die "no answer over HTTPS for $acme_host: $(tail -5 "$w/pebble.log")"
	}
	[[ $body == "hello from $acme_host" ]] || die "$acme_host answered '$body'"
	issuer=$(openssl s_client -connect 127.0.0.1:443 -servername "$acme_host" </dev/null 2>/dev/null |
		openssl x509 -noout -issuer 2>/dev/null | sed 's/^issuer= *//')
	if curl -fsS --noproxy '*' --max-time 20 --resolve "$acme_other:443:127.0.0.1" --cacert "$w/root.pem" \
		-o /dev/null "https://$acme_other/" 2>/dev/null; then
		die "$acme_other, which is not in the routing table, got a certificate"
	fi
	code=$(curl -sS --noproxy '*' -o /dev/null -w '%{http_code} %{redirect_url}' --resolve "$acme_host:80:127.0.0.1" \
		"http://$acme_host/")
	[[ $code == "308 https://$acme_host/" ]] || die "plain HTTP answered '$code', not a redirect to HTTPS"
	status=$(curl -fsS --unix-socket "$sock" http://edge/status)
	say "the edge serves $acme_host over HTTPS with a certificate from Pebble ($issuer); $acme_other got none"
	printf -- '- ACME with Pebble: %s served over HTTPS, certificate issued by %s; %s refused; plain HTTP redirected. Edge: %s\n' \
		"$acme_host" "$issuer" "$acme_other" "$status" >"$state/acme.md"

	kill "$(cat "$w/pebble.pid")" "$(cat "$w/site.pid")" 2>/dev/null || true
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
	if [[ -f $state/acme.md ]]; then cat "$state/acme.md"; fi
	if systemctl is-active --quiet firewalld.service 2>/dev/null; then
		printf -- '- Firewall: firewalld, open ports: %s\n' "$(firewall-cmd --list-ports)"
	elif command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q '^Status: active'; then
		printf -- '- Firewall: ufw, allowed: %s\n' "$(ufw status | awk '/ALLOW/ { print $1 }' | sort -u | tr '\n' ' ')"
	else
		printf -- '- Firewall: none running\n'
	fi
	if command -v getenforce >/dev/null 2>&1; then
		local list
		list=$(denials)
		printf -- '- SELinux: %s, %s kind(s) of denials since the server exists\n' "$(getenforce)" "$(grep -c . <<<"$list" || true)"
		# shellcheck disable=SC2016 # the backquotes are Markdown's
		if [[ -n $list ]]; then printf '\n```\n%s\n```\n' "$(head -n 40 <<<"$list")"; fi
	fi
	if [[ -d /sys/kernel/security/apparmor ]]; then
		printf -- '- AppArmor profile of the cage: %s\n' \
			"$(grep -m1 '^innkeeper-cage ' /sys/kernel/security/apparmor/profiles 2>/dev/null || echo 'not loaded')"
		printf -- '- AppArmor denials since boot: %s\n' \
			"$(journalctl -k -b --no-pager 2>/dev/null | grep -c 'apparmor="DENIED"' || true)"
	fi
}

# denials: what SELinux refused, each kind once, with how often. ausearch found
# nothing on GitHub's machines, whatever the log had.
denials() {
	[[ -f /var/log/audit/audit.log ]] || return 0
	grep -hE 'avc: +denied|^type=SELINUX_ERR' /var/log/audit/audit.log |
		sed -E 's/^type=([A-Z_]+) msg=audit\([^)]*\): */\1 /; s/ (pid|ino|dev|path)=("[^"]*"|[^ ]*)//g' |
		sort | uniq -c | sort -rn || true
}

cmd_logs() {
	local dir=$1
	mkdir -p "$dir"
	journalctl -b --no-pager -u innkeeper-core -u innkeeperd -u innkeeper-edge -u 'postgresql*' >"$dir/journal.txt" 2>&1 || true
	# All the rest too, such as the services of backups, sites and apps.
	journalctl -b --no-pager | gzip >"$dir/journal-all.txt.gz" || true
	cp /var/log/innkeeper-install.log "$dir/" 2>/dev/null || true
	cp "$state"/*.log "$dir/" 2>/dev/null || true
	# What the package manager waited for, and what runs now.
	cp /var/log/dnf*.log /var/log/apt/history.log /var/log/apt/term.log "$dir/" 2>/dev/null || true
	ps -eo pid,etimes,stat,args --sort=-etimes >"$dir/processes.txt" 2>&1 || true
	denials >"$dir/selinux-denials.txt"
	chmod -R a+rX "$dir"
}

[[ $EUID -eq 0 ]] || die "run me as root on a disposable server"
case ${1:-} in
install | install-named | install-seller | upgrade | upgrade-named | pebble | acme)
	(($# == 2)) || usage
	"cmd_${1//-/_}" "$(cd "$2" && pwd)"
	;;
trust | report | firewall)
	(($# == 1)) || usage
	"cmd_$1"
	;;
logs)
	(($# == 2)) || usage
	cmd_logs "$2"
	;;
*) usage ;;
esac
