#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Updates Innkeeper on this server from one version to the next with the
# installer, and goes back by hand, as docs/admin/recovery.md says. Asks the
# edge and the control plane meanwhile (watch.py). For a server on which the
# older version is installed and which does not matter:
#
#   run.sh OLD NEW     two folders, each with a version's packages, their
#                      SHA256SUMS and its install.sh
set -uo pipefail
export LC_ALL=C.UTF-8
(($# == 2)) || {
	sed -n '5,11p' "$0" >&2
	exit 2
}
old=$1 new=$2 here=$(cd "$(dirname "$0")" && pwd)
apt=false
if command -v apt-get >/dev/null; then apt=true; fi

versions() {
	if $apt; then dpkg-query -W -f '${Package} ${Version}  ' 'innkeeper*'; else rpm -qa --qf '%{NAME} %{VERSION}  ' 'innkeeper*'; fi
	(cd / && printf 'database %s\n' "$(sudo -u innkeeper psql -d innkeeper -qAtc 'SELECT max(version_id) FROM goose_db_version')")
}
watch() {
	python3 "$here/watch.py" "$1" &
	watcher=$!
	sleep 1
}
ms() { echo $((($(date +%s%N) - began) / 1000000)); }

printf '== before: %s\n' "$(versions)"
watch 22
began=$(date +%s%N)
bash "$new/install.sh" --from "$new" >/root/up.log 2>&1
printf 'the installer: exit %s after %s ms\n' "$?" "$(ms)"
wait "$watcher"
printf '== after: %s\n' "$(versions)"
copy=$(find /var/lib/innkeeper/core/copies -name 'before-update-*' | sort | tail -n 1)
echo "the copy from before: $copy"

echo "== back: the packages of before"
watch 25
began=$(date +%s%N)
if $apt; then
	DEBIAN_FRONTEND=noninteractive apt-get install -yq --allow-downgrades "$old"/innkeeper*.deb >/root/down.log 2>&1
else
	rpm -Uvh --oldpackage "$old"/innkeeper*.rpm >/root/down.log 2>&1
fi
printf 'exit %s after %s ms\n' "$?" "$(ms)"
sleep 13 # it tries to start every 5 seconds
systemctl is-active innkeeper-core innkeeperd innkeeper-edge | xargs
journalctl -u innkeeper-core -n 60 -o cat --no-pager | grep -i 'newer version' | tail -n 1 | cut -c 1-240
find /var/lib/innkeeper/core/copies -type f | sort

echo "== back: the copy from before the update"
systemctl stop innkeeper-core
(cd / && sudo -u innkeeper psql -q innkeeper -c 'DROP OWNED BY CURRENT_USER' &&
	sudo -u innkeeper pg_restore --no-owner --exit-on-error -d innkeeper "$copy")
systemctl start innkeeper-core
wait "$watcher"
systemctl is-active innkeeper-core innkeeperd innkeeper-edge | xargs
printf '== back: %s\n' "$(versions)"
