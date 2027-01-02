#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# The server's side of the check of updates from the console (ADR-0033,
# web/e2e/tests/exit.spec.ts), as root on a server that the exit check has set
# up. The releases are releases.sh's:
#
#   updates.sh start            serve DIST/releases of this checkout on the server
#                               itself, and have Innkeeper look there instead of at
#                               GitHub. That starts the control plane anew
#   updates.sh offer VERSION    this is the newest release from now on
#   updates.sh refuses          ik-update takes nothing but a newer version, and
#                               no settings that others can write; and it knows
#                               a list of known holes that somebody has changed
#   updates.sh check VERSION    all of Innkeeper runs in this version, the main
#                               server's own if VERSION is "before", with the
#                               database that belongs to it
set -euo pipefail
export LC_ALL=C.UTF-8

releases=$(cd "$(dirname "$0")/../.." && pwd)/dist/releases
updater=/usr/libexec/innkeeper/ik-update
settings=/etc/innkeeper/update.json
served=/var/tmp/ik-releases
port=9098
failures=0
say() { printf 'updates.sh: %s\n' "$*" >&2; }
ok() { printf '  ok    %s\n' "$*"; }
fail() {
	printf '  FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
usage() {
	sed -n '8,18p' "$0" >&2
	exit 2
}

start() {
	mkdir -p "$served/download"
	cp -r "$releases"/v* "$served/download/"
	cp -r "$releases/lists" "$served/"
	cp "$releases/keys.json" "$releases/version" "$served/"
	offer "$(<"$served/version")"
	systemd-run --quiet --unit=ik-releases --description="Releases for the server checks" \
		/usr/bin/python3 -m http.server --bind 127.0.0.1 --directory "$served" "$port"
	# Root's, as ik-update wants it.
	printf '{"releases": "http://127.0.0.1:%s/download", "keys": "%s/keys.json"}\n' "$port" "$served" >"$settings"
	chmod 0644 "$settings"
	sed -i '/^INNKEEPER_RELEASES_URL=/d' /etc/innkeeper/core.env
	echo "INNKEEPER_RELEASES_URL=http://127.0.0.1:$port" >>/etc/innkeeper/core.env
	systemctl restart innkeeper-core
	say "Innkeeper looks for releases at 127.0.0.1:$port"
}

offer() {
	printf '[{"tag_name": "v%s", "draft": false, "published_at": "2026-12-25T10:00:00Z"}]\n' "$1" >"$served/releases.new"
	mv "$served/releases.new" "$served/releases"
}

refuses() {
	local v said lists
	for v in 0.0.0-0 "$(<"$served/version")" latest ../../99.0.1 --help; do
		if said=$("$updater" start "$v" 2>&1); then fail "it began to install '$v'"; else ok "'$v': $said"; fi
	done
	if said=$(runuser -u innkeeper -- "$updater" start 99.0.1 2>&1); then fail "the control plane's user began an update"; else ok "the control plane's user: $said"; fi
	chmod 0664 "$settings"
	if said=$("$updater" verify "$served/download/v99.0.1" 99.0.1 2>&1); then fail "it took settings that a group can write"; else ok "settings that a group can write: $said"; fi
	chmod 0644 "$settings"
	if said=$("$updater" verify "$served/download/v99.0.1" 99.0.1 2>&1); then ok "99.0.1 is signed for its version"; else fail "99.0.1: $said"; fi
	if said=$("$updater" verify "$served/download/v99.0.2" 99.0.2 2>&1); then fail "it took the forged one"; else ok "99.0.2: $said"; fi
	# The control plane asks as its own user, in a folder of its own (ADR-0089).
	lists=$(mktemp -d)
	cp "$served"/lists/* "$lists/"
	chown -R innkeeper: "$lists"
	if said=$(runuser -u innkeeper -- "$updater" verify-holes "$lists" 2>&1); then ok "the list of known holes is signed"; else fail "the list of known holes: $said"; fi
	printf x >>"$lists/holes.json.gz"
	if said=$(runuser -u innkeeper -- "$updater" verify-holes "$lists" 2>&1); then fail "it took a list that somebody has changed"; else ok "a changed list: $said"; fi
	rm -r "$lists"
	mv "$settings" "$settings.away"
	if said=$("$updater" verify "$served/download/v99.0.1" 99.0.1 2>&1); then fail "Sigstore's keys fit our own signature"; else ok "with Sigstore's keys: $said"; fi
	mv "$settings.away" "$settings"
}

sql() { (cd / && runuser -u innkeeper -- psql -d innkeeper -qAtc "$1"); }

check() {
	local want=$1 v p s tables=1
	if [[ $want == before ]]; then
		want=$(<"$served/version")
		tables=0
	fi
	for p in innkeeper innkeeper-agent innkeeper-edge; do
		if command -v dpkg-query >/dev/null; then v=$(dpkg-query -W -f '${Version}' "$p"); else v=$(rpm -q --qf '%{VERSION}' "$p"); fi
		if [[ ${v/\~/-} == "$want" ]]; then ok "$p is of $v"; else fail "$p is of $v, not $want"; fi
	done
	for s in innkeeper-core innkeeperd innkeeper-edge; do
		if systemctl is-active --quiet "$s"; then ok "$s runs"; else fail "$s does not run"; fi
		if [[ $(readlink "/proc/$(systemctl show --property=MainPID --value "$s")/exe") == *deleted* ]]; then fail "$s runs an old program"; fi
	done
	if grep -q "\"agent\":\"$want\",\"control_plane\":\"$want\"" /var/lib/innkeeper/agent/connected.json; then
		ok "the agent and the control plane of $want talk to each other"
	else
		fail "they say $(</var/lib/innkeeper/agent/connected.json)"
	fi
	v=$(sql "SELECT count(*) FROM pg_tables WHERE tablename LIKE 'server_check%'")
	if [[ $v == "$tables" ]]; then ok "the database is as $want has it"; else fail "$v tables of other versions are in the database"; fi
	if [[ $(sql "SELECT count(*) FROM hosting_accounts") -ge 1 ]]; then ok "and has the project"; else fail "the project is gone"; fi
	if [[ -e /run/innkeeper-update/changing ]]; then fail "nobody may change anything"; else ok "people may change things again"; fi
	"$updater" status
}

case ${1:-} in
start)
	(($# == 1)) || usage
	start
	;;
offer)
	(($# == 2)) || usage
	offer "$2"
	;;
refuses)
	(($# == 1)) || usage
	refuses
	;;
check)
	(($# == 2)) || usage
	check "$2"
	;;
*) usage ;;
esac

if ((failures > 0)); then
	printf '%d check(s) failed.\n' "$failures"
	exit 1
fi
