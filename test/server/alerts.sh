#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Breaks things on the server that Innkeeper has to tell of (ADR-0029), for the
# browser test of the server checks (docs/testing.md); account.sh runs it. Run
# it as root:
#
#   alerts.sh alert-break NAME UID SITE DOMAIN
#       a PHP site answers 500, to its first visitors as well
#   alerts.sh alert-disk NAME UID
#       a small disk of its own at /mnt/ik-small, 92% full
#   alerts.sh alert-mend NAME UID SITE DOMAIN
#       both are well again
#   alerts.sh watchdog-start NAME UID
#       a watchdog at http://127.0.0.1:7998/ping/4711
#   alerts.sh watchdog-called NAME UID
#       it was called since, and with nothing but its address
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail
export LC_ALL=C.UTF-8 # sort, and messages, alike on every system

pebble_root=/var/tmp/ik-server-checks/acme/root.pem
state=/var/lib/ik-server-checks/alerts
small=/mnt/ik-small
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

[[ $EUID -eq 0 ]] || {
	echo "alerts.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage

# front_page DOMAIN: the status of a site's first page.
front_page() {
	curl -sS --noproxy '*' --cacert "$pebble_root" --max-time 20 -o /dev/null -w '%{http_code}' "https://$1/" 2>&1 || true
}

case $action in
alert-break)
	(($# == 5)) || usage
	root=/home/$name/sites/$4/public
	[[ ! -e $root/index.php ]] || mv "$root/index.php" "$root/index.php.ik-kept"
	printf '<?php http_response_code(500);\n' >"$root/index.php"
	chown "$uid:$uid" "$root/index.php"
	chmod 0644 "$root/index.php"
	# PHP looks at a changed file again after two seconds.
	sleep 3
	for _ in 1 2 3 4 5 6 7 8; do got=$(front_page "$5"); done
	if [[ $got == 500 ]]; then ok "$5 answers 500"; else fail "$5 answers $got"; fi
	;;
alert-disk)
	# A server has the tools for one of the two: that of its own disks.
	if command -v mkfs.ext4 >/dev/null; then
		truncate -s 64M /var/tmp/ik-small.img
		mkfs.ext4 -q -F /var/tmp/ik-small.img
	else
		truncate -s 320M /var/tmp/ik-small.img # the least that XFS takes
		mkfs.xfs -q -f /var/tmp/ik-small.img
	fi
	mkdir -p "$small"
	mount -o loop /var/tmp/ik-small.img "$small"
	# As df counts: what is kept for root is neither used nor free.
	read -r used free < <(df --output=used,avail -B1 "$small" | tail -1)
	fallocate -l $(((used + free) * 92 / 100 - used)) "$small/full"
	ok "$small is full: $(df --output=pcent "$small" | tail -1 | tr -d ' ')"
	;;
alert-mend)
	(($# == 5)) || usage
	root=/home/$name/sites/$4/public
	rm -f "$small/full"
	if [[ -e $root/index.php.ik-kept ]]; then mv "$root/index.php.ik-kept" "$root/index.php"; else rm -f "${root:?}/index.php"; fi
	sleep 3
	got=$(front_page "$5")
	if [[ $got =~ ^[234] ]]; then ok "$5 answers $got"; else fail "$5 answers $got"; fi
	;;
watchdog-start)
	mkdir -p "$state"
	systemd-run --quiet --collect --unit=ik-watchdog python3 -I -c '
import http.server, sys
class Watchdog(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        with open(sys.argv[1], "a") as f:
            print(self.command, self.path, self.headers.get("Content-Length", "0"), file=f)
        self.send_response(200 if self.path == "/ping/4711" else 404)
        self.end_headers()
http.server.HTTPServer(("127.0.0.1", 7998), Watchdog).serve_forever()
' "$state/calls"
	for _ in $(seq 20); do
		curl -s --noproxy '*' -o /dev/null http://127.0.0.1:7998/started && break
		sleep 0.5
	done
	: >"$state/calls"
	ok "a watchdog listens at http://127.0.0.1:7998/ping/4711"
	;;
watchdog-called)
	n=0
	# It is called every minute.
	for _ in $(seq 80); do
		n=$(grep -cxF "GET /ping/4711 0" "$state/calls" || true)
		((n < 2)) || break
		sleep 1
	done
	if ((n >= 2)); then ok "the watchdog was called $n times"; else fail "the watchdog was called $n times: $(<"$state/calls")"; fi
	;;
*) usage ;;
esac

if ((failures > 0)); then
	printf '%d check(s) failed\n' "$failures"
	exit 1
fi
