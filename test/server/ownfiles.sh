#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks files of somebody's own that the panel brought into a new site
# (ADR-0081), for the browser test of the server checks (docs/testing.md);
# account.sh runs it for its action. Run it as root, after `server.sh pebble`:
#
#   ownfiles.sh own-files NAME UID SITE DOMAIN
#       a folder with public/index.php, public/style.css, .env and
#       src/hidden.php is there: PHP runs, visitors get to nothing that lay
#       beside the public folder, and the files are the project's
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail
export LC_ALL=C.UTF-8

pebble_root=/var/tmp/ik-server-checks/acme/root.pem
failures=0

ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
# expect WHAT GOT WANT
expect() {
	if [[ $2 == "$3" ]]; then ok "$1: $2"; else fail "$1: got '$2', want '$3'"; fi
}
usage() {
	sed -n '8,11p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "ownfiles.sh: run me as root" >&2
	exit 2
}
(($# == 5)) || usage
action=$1 name=$2 uid=$3 site=$4 domain=$5
[[ $action == own-files && $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ && $site =~ ^[a-z0-9][a-z0-9-]*$ ]] || usage
folder=/home/$name/sites/$site
public=$folder/public

# visit PATH: the page and its status, through the edge, as a visitor gets it
visit() {
	curl -s --noproxy '*' --path-as-is --cacert "$pebble_root" --max-time 20 -w ' %{http_code}' "https://$domain$1" | tr '\0\n' '  ' || true
}

out=$(visit /)
if [[ $out == *'PHP says 42'*' 200' ]]; then ok "https://$domain/ runs its PHP"; else fail "https://$domain/: ${out: -300}"; fi
out=$(visit /style.css)
if [[ $out == *'color: teal'*' 200' ]]; then ok "/style.css is there"; else fail "/style.css: ${out: -300}"; fi
for path in /.env /../.env /src/hidden.php /../src/hidden.php; do
	out=$(visit "$path")
	if [[ $out == *' 404' || $out == *' 403' || $out == *' 400' ]] && [[ $out != *s3cret* ]]; then
		ok "$path is for nobody: ${out: -3}"
	else
		fail "$path: ${out: -300}"
	fi
done

web=$(getent group innkeeper-web | cut -d: -f3)
expect "$public/index.php" "$(stat -c '%u:%g %a' "$public/index.php" 2>&1)" "$uid:$web 640"
expect "$folder/.env, which the web server cannot read" "$(stat -c '%u:%g %a' "$folder/.env" 2>&1)" "$uid:$uid 640"
expect "$folder/src/hidden.php" "$(stat -c '%u:%g %a' "$folder/src/hidden.php" 2>&1)" "$uid:$uid 640"
expect "a folder in it" "$(stat -c '%u:%g %a' "$public/img" 2>&1)" "$uid:$web 2750"
expect "what the browser's own folders have, and nobody brings" "$(find "$folder" -name .git -o -name .DS_Store | paste -sd' ')" ""
expect "what is left of the unpacking" "$(find "$folder" -name '.innkeeper-unpack-*' | paste -sd' ')" ""
expect "what is left of the upload" "$(find "/home/$name" -maxdepth 1 -name '.innkeeper-upload-*' | paste -sd' ')" ""
expect "programs that unpack" "$(systemctl list-units --all --plain --no-legend 'innkeeper-unpack-*' | paste -sd' ')" ""

((failures == 0)) || {
	echo "$failures checks failed" >&2
	exit 1
}
