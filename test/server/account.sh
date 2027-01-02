#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks a hosting account on the server, for the browser test of the
# server checks (docs/testing.md). Run it as root:
#
#   account.sh present NAME UID CPU MEMORY_MIB TASKS   the user, group, home and limits
#   account.sh cage NAME UID                            the account's commands run in its cage
#   account.sh start NAME UID                           start a process in the account's slice
#   account.sh limits NAME UID CPU MEMORY_MIB TASKS     the limits, applied to that process
#   account.sh absent NAME UID                          everything of the account is gone
#   account.sh site|links|unserved|webstack|php|attacks|file NAME UID ...  the account's sites: see site.sh
#   account.sh files-plant|files-check NAME UID ...  attacks on the file manager: see files.sh
#   account.sh mariadb|mariadb-attacks|postgres|postgres-attacks|tools|tool-users|databases-gone NAME ...  the account's databases: see database.sh
#   account.sh ssh-key|ssh NAME UID ...                 the account's SSH and SFTP: see ssh.sh
#   account.sh process|process-files|process-health|process-attacks|process-gone NAME UID ...  its web apps, workers and jobs: see process.sh
#   account.sh numbers-busy|numbers-visits|numbers-page NAME UID ...  something for its charts to show: see numbers.sh
#   account.sh container|container-files|container-attacks|container-gone|catalogue|catalogue-open|catalogue-gone NAME UID ...  its container app: see container.sh
#   account.sh wordpress-watch|wordpress|wordpress-shop|wordpress-gone NAME UID SITE ...  WordPress from the catalogue: see wordpress.sh
#   account.sh own-files NAME UID SITE DOMAIN  files that somebody brought for a new site: see ownfiles.sh
#   account.sh wordpress-age|wordpress-moved|wordpress-updated|wordpress-trap|wordpress-picky|wordpress-tried|wordpress-old|wordpress-off|wordpress-on|wordpress-ticket NAME UID SITE ...  changes to it: see wordpress-changes.sh
#   account.sh copy-before|copy-quiet|copy-work|copy-brought|copy-gone NAME UID SITE COPY ...  a copy of it: see wordpress-copy.sh
#   account.sh page-cache|page-cache-off NAME UID SITE DOMAIN ...  its pages kept for visitors: see page-cache.sh
#   account.sh files-break|files-mended|files-back|files-clean NAME UID SITE  harmful files in it: see harmful-files.sh
#   account.sh assistant-plant|assistant-kept|assistant-worker|assistant-desk|assistant-forgotten NAME UID SITE DOMAIN ...  what an AI gets to see: see assistant.sh
#   account.sh move-plant|move-closed|move-mail|move-live|move-hostile|move-reader|move-unread|move-secrets|move-gone NAME UID ...  accounts of cPanel that become projects: see move.sh
#   account.sh bring-key|bring-here|bring-emptied|bring-gone NAME UID ...  one that a customer brings: see move.sh
#   account.sh source-plant|source-let|source-fingerprint|source-later|source-here|source-changed|source-traps|source-live|source-visitors|source-tied|source-stays|source-led|source-orders|source-back|source-older|source-forgotten|source-gone|source-host|source-closed|source-moved NAME UID ...  accounts of a running server with cPanel: see source.sh
#   account.sh fetch-plant|fetch-same|fetch-changes|fetch-used|fetch-added|fetch-other|fetch-other-same|fetch-closed|fetch-gone NAME UID ...  mail that comes from other servers: see fetch.sh
#   account.sh ftp-off|ftp-programs|ftp-reads|ftp-attacks|ftp-busy|ftp-ended|ftp-refused|ftp-old|ftp-outside|ftp-guess|ftp-secrets NAME UID ...  FTP with encryption: see ftp.sh
#   account.sh whmcs-start|whmcs-order|whmcs-name|whmcs-click|whmcs-paid|whmcs-uses|whmcs-given|whmcs-attacks|whmcs-end|whmcs-over NAME UID ...  the module for WHMCS: see whmcs.sh
#   account.sh programs-listen|programs-heard|programs-host|programs-project|programs-attacks|programs-over NAME UID ...  programs of others, and webhooks: see programs.sh
#   account.sh rules-visits|rules-page|rules-told|rules-refused|rules-excepted|rules-off NAME UID SITE DOMAIN ...  its rules and the filter for attacks: see rules.sh
#   account.sh laravel|catalogue-attacks NAME UID SITE ...  Laravel from the catalogue, and attacks on what installs apps: see laravel.sh
#   account.sh hostile-plant|hostile-check|bucket-start|bucket-thief|bucket-back NAME UID ...  hostile projects, and a thief of backups: see thief.sh
#   account.sh backup|backup-busy|backup-attacks|backup-neighbour|backup-gone|backup-deleted NAME UID ...  the account's backups: see backup.sh
#   account.sh own-backup NAME UID DIRECTORY KEY REPOSITORY  the backup of Innkeeper itself, opened with the recovery kit: see backup.sh
#   account.sh backup-place-away|backup-place-back NAME UID DIRECTORY  the place for backups is away, and back: see backup.sh
#   account.sh mail|mail-line NAME UID ADDRESS ...    an email of the control plane's: see mail.sh
#   account.sh alert-break|alert-disk|alert-mend|watchdog-start|watchdog-called NAME UID ...  things to tell of, and a watchdog: see alerts.sh
#   account.sh outside-start|outside-reach|outside-wait|firewall-agent|firewall-flush|firewall-other-off|firewall-off NAME UID ...  the server as seen from outside: see firewall.sh
#   account.sh guard-fail|guard-forge|guard-attacks|guard-trust|guard-banned|guard-ends|guard-unban|wordpress-guess NAME UID ...  sign-ins that fail: see guard.sh
#   account.sh restore-change|restore-watch|restore-back|restore-beside|restore-swap|restore-app-change|restore-app-back|whole-before|whole-watch|whole-after NAME UID ...  backups put back: see restore.sh
#   account.sh dns-world|dns-lead|dns-says|dns-answers|dns-certificate|dns-signed|dns-unsigned|dns-copy|dns-copied|dns-attacks|dns-flood|dns-lost|dns-end NAME UID ...  the name server for the projects' domains: see dns.sh
#   account.sh post-world|post-early|post-in|post-full|post-programs|post-signed|post-first|post-forward|post-projects|post-spam|post-spammer|post-freed|post-reports|post-listed|post-webmail|post-arrived|post-settings|post-away|post-suspended|post-resumed|post-end NAME UID ...  the mail server for the projects' domains: see post.sh
#   account.sh suspended|resumed NAME UID ...  a project that somebody suspended: see suspend.sh
#   account.sh late-bill|late-stopped|late-runs NAME UID ...  a bill that nobody pays, and its project: see late.sh
#   account.sh sale-month|sale-due|sale-even NAME UID ...  a month passes for what somebody bought: see sale.sh
#   account.sh old-serve|old-mover|old-registered|old-card|old-forgotten NAME UID ...  a made-up WHMCS that is to be left: see oldbilling.sh
#   account.sh brand-pages|brand-pictures|brand-emails|brand-attacks|brand-stopped NAME UID ...  a second brand beside the installation's own: see brands.sh
#   account.sh reseller-attacks|reseller-held|reseller-site|reseller-sells|reseller-key NAME UID ...  what a reseller, a customer of theirs, and a program of theirs cannot do: see resellers.sh
#   account.sh names-world|names-old|names-there|names-kept|names-code|names-attacks|names-back NAME UID ...  the domains that are sold: see names.sh
#   account.sh support-world|support-tried|support-writes|support-answers|support-kept|support-attacks|support-forgotten|support-end NAME UID ...  the support desk: see support.sh
#   account.sh answers-world|answers-open|answers-there|answers-away|answers-attacks|answers-gone NAME UID ...  help pages and the status page: see answers.sh
#   account.sh shop-open|shop-pages|shop-site|shop-waits|shop-attacks|shop-reports|shop-shut|shop-day|shop-back NAME UID ...  the shop, and what was ordered there: see shop.sh
#   account.sh share-visitors|share-memory|share-limits|share-databases|share-neighbours|share-apart|share-mail NAME UID ...  one project cannot take the server from the others: see share.sh
#   account.sh server-kit|server-lost|server-back|server-refuses NAME UID ...  the server lost, and rebuilt from its backups: see rebuild.sh
#
# CPU is in percent. Each check prints "ok" or "FAIL" with what it found;
# the script exits 1 when any fails.
set -euo pipefail
export LC_ALL=C.UTF-8 # sort, and messages, alike on every system

state_dir=/run/ik-server-checks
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
	sed -n '7,37p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "account.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage
slice=user-$uid.slice
drop_in=/etc/systemd/system/$slice.d/50-innkeeper.conf
cgroup=/sys/fs/cgroup/user.slice/$slice
unit=ik-check-$name.service

# memory_high BYTES: 90% of the hard limit, rounded as the agent does.
memory_high() {
	# shellcheck disable=SC2017 # the agent's own order of operations
	echo $(($1 / 10 * 9))
}

# check_identity: the user, its group and its home, as the agent makes them.
check_identity() {
	local entry
	entry=$(getent passwd "$name" || true)
	if [[ -z $entry ]]; then
		fail "user $name: missing"
		return
	fi
	local _n _x u g _c home shell
	IFS=: read -r _n _x u g _c home shell <<<"$entry"
	expect "user $name UID" "$u" "$uid"
	expect "user $name GID" "$g" "$uid"
	expect "user $name home" "$home" "/home/$name"
	# The cage is the login shell, and the account is in the group that the
	# sshd drop-in matches (ADR-0024).
	expect "user $name shell" "$shell" /usr/libexec/innkeeper/ik-cage
	if id -nG "$name" | tr ' ' '\n' | grep -qx innkeeper-accounts; then
		ok "user $name is in innkeeper-accounts"
	else
		fail "user $name groups: $(id -nG "$name")"
	fi
	expect "group $name GID" "$(getent group "$name" | cut -d: -f3)" "$uid"
	# Homes have the web servers' group and mode 0710 (ADR-0017).
	local web
	web=$(getent group innkeeper-web | cut -d: -f3)
	[[ -n $web ]] || fail "the innkeeper-web group is missing"
	expect "home owner and mode" "$(stat -c '%u:%g %a' "/home/$name" 2>&1)" "$uid:$web 710"
}

# check_limits CPU MEMORY_MIB TASKS: the drop-in and what systemd read from it.
check_limits() {
	local cpu=$1 mem=$(($2 * 1048576)) tasks=$3 high
	high=$(memory_high "$mem")
	if [[ ! -f $drop_in ]]; then
		fail "drop-in $drop_in: missing"
		return
	fi
	local line
	for line in "CPUQuota=$cpu%" "MemoryHigh=$high" "MemoryMax=$mem" "MemorySwapMax=0" "TasksMax=$tasks"; do
		if grep -qx -- "$line" "$drop_in"; then ok "drop-in has $line"; else fail "drop-in lacks $line"; fi
	done
	local -A show
	local key value
	while IFS='=' read -r key value; do show[$key]=$value; done < <(
		systemctl show "$slice" -p MemoryHigh -p MemoryMax -p MemorySwapMax -p TasksMax -p FragmentPath -p DropInPaths
	)
	expect "systemd $slice MemoryHigh" "${show[MemoryHigh]:-}" "$high"
	expect "systemd $slice MemoryMax" "${show[MemoryMax]:-}" "$mem"
	expect "systemd $slice MemorySwapMax" "${show[MemorySwapMax]:-}" 0
	expect "systemd $slice TasksMax" "${show[TasksMax]:-}" "$tasks"
	if [[ " ${show[DropInPaths]:-} " == *" $drop_in "* ]]; then
		ok "systemd reads $drop_in"
	else
		fail "systemd does not read $drop_in (drop-ins: ${show[DropInPaths]:-none})"
	fi
}

# check_cgroup CPU MEMORY_MIB TASKS: the limits in force on the running slice.
check_cgroup() {
	local cpu=$1 mem=$(($2 * 1048576)) tasks=$3
	if [[ ! -d $cgroup ]]; then
		fail "cgroup $cgroup: missing"
		return
	fi
	# systemd's CPU period is 100 ms. The kernel keeps memory limits in
	# whole pages, rounded down.
	local page high
	page=$(getconf PAGESIZE)
	high=$(memory_high "$mem")
	expect "cgroup cpu.max" "$(<"$cgroup/cpu.max")" "$((cpu * 1000)) 100000"
	expect "cgroup memory.high" "$(<"$cgroup/memory.high")" "$((high / page * page))"
	expect "cgroup memory.max" "$(<"$cgroup/memory.max")" "$((mem / page * page))"
	expect "cgroup memory.swap.max" "$(<"$cgroup/memory.swap.max")" 0
	expect "cgroup pids.max" "$(<"$cgroup/pids.max")" "$tasks"
}

# check_process: the process that start began still runs, in the slice.
check_process() {
	local want pid
	want=$(cat "$state_dir/$name.pid" 2>/dev/null || true)
	pid=$(systemctl show "$unit" -p MainPID --value 2>/dev/null || true)
	if [[ -z $want || $pid != "$want" ]]; then
		fail "process of $unit: got PID '${pid:-none}', want the one started, '${want:-none}'"
		return
	fi
	ok "process $pid still runs"
	expect "process $pid cgroup" "$(sed -n 's/^0:://p' "/proc/$pid/cgroup")" "/user.slice/$slice/$unit"
	expect "process $pid user" "$(stat -c %u "/proc/$pid")" "$uid"
}

# check_cage: commands that the account runs through the installed
# ik-cage see only what the cage shows (ADR-0005).
check_cage() {
	local launcher=/usr/libexec/innkeeper/ik-cage out key value
	if [[ ! -x $launcher ]]; then
		fail "$launcher: missing"
		return
	fi
	# shellcheck disable=SC2016 # expanded in the cage, not here
	out=$(cd / && setpriv --reuid="$uid" --regid="$uid" --clear-groups \
		env -i PATH=/usr/bin:/bin "HOME=/home/$name" "$launcher" -- /bin/sh -c '
		echo "uid=$(id -u)"
		echo "homes=$(ls -A /home | paste -sd, -)"
		echo "passwd=$(wc -l </etc/passwd)"
		if cat /etc/shadow >/dev/null 2>&1; then echo shadow=readable; else echo shadow=refused; fi
		if mkfifo /tmp/ik-check-fifo 2>/dev/null; then echo fifo=made; else echo fifo=refused; fi
		echo "procs=$(ls /proc | grep -c "^[0-9]")"' 2>&1) || true
	local -A seen=()
	while IFS='=' read -r key value; do
		if [[ $key =~ ^[a-z]+$ ]]; then seen[$key]=$value; fi
	done <<<"$out"
	local before=$failures
	expect "cage: user ID" "${seen[uid]:-}" "$uid"
	expect "cage: /home lists" "${seen[homes]:-}" "$name"
	expect "cage: /etc/passwd lines" "${seen[passwd]:-}" 3
	expect "cage: /etc/shadow" "${seen[shadow]:-}" refused
	expect "cage: mkfifo" "${seen[fifo]:-}" refused
	if [[ ${seen[procs]:-99} -le 6 ]]; then ok "cage: ${seen[procs]} processes visible"; else fail "cage: ${seen[procs]:-no} processes visible"; fi
	if ((failures > before)); then printf 'ik-cage printed:\n%s\n' "$out"; fi
}

case $action in
site | links | unserved | webstack | php | attacks | file)
	exec bash "$(dirname "$0")/site.sh" "$@"
	;;
mariadb | mariadb-attacks | postgres | postgres-attacks | tools | tool-users | databases-gone)
	exec bash "$(dirname "$0")/database.sh" "$@"
	;;
files-plant | files-check)
	exec bash "$(dirname "$0")/files.sh" "$@"
	;;
ssh-key | ssh)
	exec bash "$(dirname "$0")/ssh.sh" "$@"
	;;
process | process-files | process-health | process-attacks | process-gone)
	exec bash "$(dirname "$0")/process.sh" "$@"
	;;
numbers-busy | numbers-visits | numbers-page)
	exec bash "$(dirname "$0")/numbers.sh" "$@"
	;;
container | container-files | container-attacks | container-gone | catalogue | catalogue-open | catalogue-gone)
	exec bash "$(dirname "$0")/container.sh" "$@"
	;;
own-files)
	exec bash "$(dirname "$0")/ownfiles.sh" "$@"
	;;
wordpress-watch | wordpress | wordpress-shop | wordpress-gone)
	exec bash "$(dirname "$0")/wordpress.sh" "$@"
	;;
wordpress-age | wordpress-moved | wordpress-updated | wordpress-trap | wordpress-picky | wordpress-tried | wordpress-old | wordpress-off | wordpress-on | wordpress-ticket)
	exec bash "$(dirname "$0")/wordpress-changes.sh" "$@"
	;;
copy-before | copy-quiet | copy-work | copy-brought | copy-gone)
	exec bash "$(dirname "$0")/wordpress-copy.sh" "$@"
	;;
page-cache | page-cache-off)
	exec bash "$(dirname "$0")/page-cache.sh" "$@"
	;;
files-break | files-mended | files-back | files-clean)
	exec bash "$(dirname "$0")/harmful-files.sh" "$@"
	;;
pay-kept)
	exec bash "$(dirname "$0")/pay.sh" "$@"
	;;
late-bill | late-stopped | late-runs)
	exec bash "$(dirname "$0")/late.sh" "$@"
	;;
sale-month | sale-due | sale-even)
	exec bash "$(dirname "$0")/sale.sh" "$@"
	;;
old-serve | old-mover | old-registered | old-card | old-forgotten)
	exec bash "$(dirname "$0")/oldbilling.sh" "$@"
	;;
brand-pages | brand-pictures | brand-emails | brand-attacks | brand-stopped)
	exec bash "$(dirname "$0")/brands.sh" "$@"
	;;
reseller-attacks | reseller-held | reseller-site | reseller-sells | reseller-key)
	exec bash "$(dirname "$0")/resellers.sh" "$@"
	;;
names-world | names-old | names-there | names-kept | names-code | names-attacks | names-back)
	exec bash "$(dirname "$0")/names.sh" "$@"
	;;
support-world | support-tried | support-writes | support-answers | support-kept | support-attacks | support-forgotten | support-end)
	exec bash "$(dirname "$0")/support.sh" "$@"
	;;
answers-world | answers-open | answers-there | answers-away | answers-attacks | answers-gone)
	exec bash "$(dirname "$0")/answers.sh" "$@"
	;;
shop-open | shop-pages | shop-site | shop-waits | shop-attacks | shop-reports | shop-shut | shop-day | shop-back)
	exec bash "$(dirname "$0")/shop.sh" "$@"
	;;
move-plant | move-closed | move-mail | move-live | move-hostile | move-reader | move-unread | move-secrets | move-gone | bring-key | bring-here | bring-emptied | bring-gone)
	exec bash "$(dirname "$0")/move.sh" "$@"
	;;
source-plant | source-let | source-fingerprint | source-later | source-here | source-changed | source-traps | source-live | source-visitors | source-tied | source-stays | source-led | source-orders | source-back | source-older | source-forgotten | source-gone | source-host | source-closed | source-moved)
	exec bash "$(dirname "$0")/source.sh" "$@"
	;;
fetch-plant | fetch-same | fetch-changes | fetch-used | fetch-added | fetch-other | fetch-other-same | fetch-closed | fetch-gone)
	exec bash "$(dirname "$0")/fetch.sh" "$@"
	;;
ftp-off | ftp-programs | ftp-reads | ftp-attacks | ftp-busy | ftp-ended | ftp-refused | ftp-old | ftp-outside | ftp-guess | ftp-secrets)
	exec bash "$(dirname "$0")/ftp.sh" "$@"
	;;
programs-listen | programs-heard | programs-host | programs-project | programs-attacks | programs-over)
	exec bash "$(dirname "$0")/programs.sh" "$@"
	;;
whmcs-start | whmcs-order | whmcs-name | whmcs-click | whmcs-paid | whmcs-uses | whmcs-given | whmcs-attacks | whmcs-end | whmcs-over)
	exec bash "$(dirname "$0")/whmcs.sh" "$@"
	;;
assistant-plant | assistant-kept | assistant-worker | assistant-desk | assistant-forgotten)
	exec bash "$(dirname "$0")/assistant.sh" "$@"
	;;
rules-visits | rules-page | rules-told | rules-refused | rules-excepted | rules-off)
	exec bash "$(dirname "$0")/rules.sh" "$@"
	;;
laravel | catalogue-attacks)
	exec bash "$(dirname "$0")/laravel.sh" "$@"
	;;
backup | backup-busy | backup-attacks | backup-neighbour | backup-gone | backup-deleted | own-backup | backup-place-away | backup-place-back)
	exec bash "$(dirname "$0")/backup.sh" "$@"
	;;
mail | mail-line)
	exec bash "$(dirname "$0")/mail.sh" "$@"
	;;
guard-fail | guard-forge | guard-attacks | guard-trust | guard-banned | guard-ends | guard-unban | wordpress-guess)
	exec bash "$(dirname "$0")/guard.sh" "$@"
	;;
outside-start | outside-reach | outside-wait | firewall-agent | firewall-flush | firewall-other-off | firewall-off)
	exec bash "$(dirname "$0")/firewall.sh" "$@"
	;;
alert-break | alert-disk | alert-mend | watchdog-start | watchdog-called)
	exec bash "$(dirname "$0")/alerts.sh" "$@"
	;;
restore-change | restore-watch | restore-back | restore-beside | restore-swap | restore-app-change | restore-app-back | whole-before | whole-watch | whole-after)
	exec bash "$(dirname "$0")/restore.sh" "$@"
	;;
hostile-plant | hostile-check | bucket-start | bucket-thief | bucket-back)
	exec bash "$(dirname "$0")/thief.sh" "$@"
	;;
share-visitors | share-memory | share-limits | share-databases | share-neighbours | share-apart | share-mail)
	exec bash "$(dirname "$0")/share.sh" "$@"
	;;
post-world | post-early | post-in | post-full | post-programs | post-signed | post-first | post-forward | post-projects | post-attacks | post-spam | post-spammer | post-freed | post-reports | post-listed | post-webmail | post-arrived | post-php | post-container | post-relay | post-guess | post-keep | post-lose | post-regained | post-whole | post-settings | post-away | post-suspended | post-resumed | post-end)
	exec bash "$(dirname "$0")/post.sh" "$@"
	;;
dns-world | dns-lead | dns-says | dns-answers | dns-certificate | dns-signed | dns-unsigned | dns-copy | dns-copied | dns-attacks | dns-flood | dns-lost | dns-end)
	exec bash "$(dirname "$0")/dns.sh" "$@"
	;;
suspended | resumed)
	exec bash "$(dirname "$0")/suspend.sh" "$@"
	;;
server-kit | server-lost | server-back | server-refuses)
	exec bash "$(dirname "$0")/rebuild.sh" "$@"
	;;
cage)
	(($# == 3)) || usage
	check_cage
	;;
present)
	(($# == 6)) || usage
	check_identity
	check_limits "$4" "$5" "$6"
	;;
start)
	(($# == 3)) || usage
	systemctl reset-failed "$unit" 2>/dev/null || true
	systemd-run --quiet --unit="$unit" --slice="$slice" --uid="$uid" --gid="$uid" \
		--working-directory="/home/$name" sleep infinity
	mkdir -p "$state_dir"
	pid=$(systemctl show "$unit" -p MainPID --value)
	echo "$pid" >"$state_dir/$name.pid"
	expect "$unit" "$(systemctl is-active "$unit" || true)" active
	check_process
	;;
limits)
	(($# == 6)) || usage
	check_limits "$4" "$5" "$6"
	check_cgroup "$4" "$5" "$6"
	check_process
	;;
absent)
	(($# == 3)) || usage
	expect "user $name" "$(getent passwd "$name" || echo none)" none
	expect "user with UID $uid" "$(getent passwd "$uid" || echo none)" none
	expect "group $name" "$(getent group "$name" || echo none)" none
	expect "/home/$name" "$(test -e "/home/$name" && echo exists || echo none)" none
	expect "drop-ins of $slice" "$(test -e "${drop_in%/*}" && echo exists || echo none)" none
	expect "processes of UID $uid" "$(pgrep -u "$uid" | tr '\n' ' ' || true)" ""
	if systemctl is-active --quiet "$unit"; then fail "$unit: still active"; else ok "$unit: stopped"; fi
	rm -f "$state_dir/$name.pid"
	;;
*) usage ;;
esac

if ((failures > 0)); then
	printf '%d check(s) failed.\n' "$failures"
	exit 1
fi
