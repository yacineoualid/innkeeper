#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# A made-up old server with cPanel (ADR-0063), for the browser test of the server checks
# (docs/testing.md); account.sh runs it as root. It is a copy of this system in a network
# namespace: with an SSH server, homes, and programs with the names of cPanel's that answer
# as its public documentation says (test/cpmove makes them). Nobody of the project has cPanel.
#
#   source.sh source-plant NAME 0 DOMAIN [NAME DOMAIN]...   starts old.iktest with these accounts. The
#       homes of all but the first have traps
#   source.sh source-let NAME 0 LINE       puts a line, in base64, into root's authorized_keys there
#   source.sh source-fingerprint NAME 0    prints the fingerprint of its host key
#   source.sh source-later NAME 0 DOMAIN [NAME DOMAIN]...   there, some days go by
#   source.sh source-here NAME UID DOMAIN  the account is here, and nobody sees it yet
#   source.sh source-changed NAME UID DOMAIN     so is what changed there since
#   source.sh source-traps NAME UID DOMAIN OTHER the traps in its home got it nothing
#   source.sh source-live NAME UID DOMAIN  its sites and its job, once it is live
#   source.sh source-forgotten NAME UID    nothing is left of the way there, nor of what was packed
#   source.sh source-gone NAME UID         ends the old server
#
# Never run it on a server that matters.
set -euo pipefail
export LC_ALL=C.UTF-8

space=ik-source
ip=11.22.44.44
host=old.iktest
top=/var/lib/ik-server-checks/source
root=$top/root
here=$(dirname "$(readlink -f "$0")")
agent=/var/lib/innkeeper/agent
failures=0
ok() { printf 'ok    %s\n' "$*"; }
fail() {
	printf 'FAIL  %s\n' "$*"
	failures=$((failures + 1))
}
# expect WHAT GOT WANT
expect() {
	if [[ $2 == "$3" ]]; then ok "$1: ${2:0:200}"; else fail "$1: got '${2:0:400}', want '$3'"; fi
}
# has WHAT GOT PART
has() {
	if [[ $2 == *"$3"* ]]; then ok "$1: $3"; else fail "$1: got '${2:0:400}', want '$3' in it"; fi
}
usage() {
	sed -n '10,20p' "$0" >&2
	exit 2
}
[[ $EUID -eq 0 ]] || {
	echo "source.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage

cpmove=$(find "$here/../../dist" /root/ik/dist -maxdepth 2 -path '*/tools/cpmove' 2>/dev/null | head -1)
root_sql() { mariadb --batch --raw --skip-column-names --protocol=socket --user=root -e "$1" 2>&1; }
core_sql() { (cd / && runuser -u innkeeper -- psql -d innkeeper -X -qAt -v ON_ERROR_STOP=1 -c "$1"); }
# mail USER ACTION...: a mail program signs in with the password that everybody has over there
mail() {
	local user=$1
	shift
	python3 -I "$here/postworld.py" program 127.0.0.1 - "$user" Winter-Morning-7 "$@" 2>&1 | paste -sd' '
}
# counted ADDRESS N: whether a mailbox has N messages, after a while
counted() {
	local out=
	for _ in $(seq 1 60); do
		out=$(mail "$1" count INBOX || true)
		[[ $out == "$2" ]] && break
		sleep 2
	done
	expect "messages of $1, with the old password" "$out" "$2"
}
# visit DOMAIN PATH: prints what comes, and the status. Whoever signed the certificate: it is from the
# old server, and move.sh looks at those.
visit() {
	curl -sk --noproxy '*' --max-time 20 -w ' %{http_code}' --resolve "$1:443:127.0.0.1" "https://$1$2" | tr '\n' ' '
}
# awaited DOMAIN PATH STATUS: what comes once it answers with STATUS
awaited() {
	local out=
	for _ in $(seq 1 45); do
		out=$(visit "$1" "$2" || true)
		[[ $out == *" $3" ]] && break
		sleep 2
	done
	printf '%s' "$out"
}
# same: whether the files of its sites are what they are there, but for the paths in .htaccess files
same() {
	expect "how its sites' files differ from those there" "$(diff -rq --no-dereference -x .htaccess "$root/home2/$name/public_html" "/home/$name/public_html" 2>&1 | head -5 | paste -sd';')" ""
	expect "whose the files are that are not the project's" "$(find "/home/$name" -xdev ! -uid "$uid" -printf '%P %u\n' | head -5 | paste -sd' ')" ""
}
# homes: every file over there, with when it was written. That of a folder changes with what is in it.
homes() { (cd "$root" && find home home2 ! -type d -printf '%P %y %U %m %s %T@ %l\n' | sort); }


end() {
	systemctl stop ik-source-sshd 2>/dev/null || true
	umount -R "$root" 2>/dev/null || true
	umount "$top" 2>/dev/null || true
	ip netns del "$space" 2>/dev/null || true
	sed -i '/ old\.iktest$/d' /etc/hosts
}
# copy makes a copy of this system that nothing here sees. Its files are in memory.
copy() {
	local d
	mkdir -p "$top"
	mount -t tmpfs -o size=4g,mode=0755 ik-source "$top"
	mkdir -p "$root" "$top"/{upper,work}
	mount -t overlay ik-source -o "lowerdir=/,upperdir=$top/upper,workdir=$top/work" "$root"
	for d in etc usr var; do
		if mountpoint -q "/$d"; then
			mkdir -p "$top/upper-$d" "$top/work-$d"
			mount -t overlay ik-source -o "lowerdir=/$d,upperdir=$top/upper-$d,workdir=$top/work-$d" "$root/$d"
		fi
	done
	mount -t proc ik-source "$root/proc"
	mount --rbind /dev "$root/dev"
	mount --make-rslave "$root/dev"
	for d in run home; do mount -t tmpfs -o size=4g,mode=755 ik-source "$root/$d"; done
	mount -t tmpfs -o mode=1777 ik-source "$root/tmp"
	mkdir -p "$root/run/sshd" "$root/home2"
}
network() {
	ip netns add "$space"
	ip link add ik-source0 type veth peer name eth0 netns "$space"
	ip addr add 11.22.44.1/24 dev ik-source0
	ip link set ik-source0 up
	ip -n "$space" addr add "$ip/24" dev eth0
	ip -n "$space" link set eth0 up
	ip -n "$space" link set lo up
	printf '%s %s\n' "$ip" "$host" >>/etc/hosts
}

case $action in
source-plant)
	(($# >= 4)) || usage
	[[ -x $cpmove ]] || {
		fail "the program that makes accounts up is not in dist/tools"
		exit 1
	}
	end
	copy
	"$cpmove" server "$root" now "$name" "${@:4}"
	homes >"$top/before"
	rm -rf "$root/root/.ssh"
	install -d -m 0700 "$root/root/.ssh"
	rm -f "$root"/etc/ssh/old_*
	ssh-keygen -q -t ed25519 -N '' -f "$root/etc/ssh/old_ed25519"
	ssh-keygen -q -t rsa -N '' -f "$root/etc/ssh/old_rsa"
	cat >"$root/etc/ssh/old.conf" <<-C
		ListenAddress $ip
		HostKey /etc/ssh/old_rsa
		HostKey /etc/ssh/old_ed25519
		PermitRootLogin prohibit-password
		PasswordAuthentication no
		KbdInteractiveAuthentication no
		UsePAM no
		PidFile none
	C
	echo 'echo "Welcome to the old server"' >"$root/root/.bashrc" # some hosts have that
	network
	label=()
	if command -v getenforce >/dev/null && [[ $(getenforce) != Disabled ]]; then label=(-p SELinuxContext=system_u:system_r:unconfined_service_t:s0); fi
	# Without /sys, it does not see SELinux. Otherwise sshd wants to have each session in the domain
	# of whoever signs in, which only the system's own sshd may.
	systemd-run --quiet --collect --unit=ik-source-sshd "${label[@]}" -p MountAPIVFS=no -p "NetworkNamespacePath=/run/netns/$space" -p "RootDirectory=$root" \
		/bin/sh -c 'exec /usr/sbin/sshd -D -e -f /etc/ssh/old.conf'
	for _ in $(seq 50); do
		if timeout 1 bash -c "exec 3<>/dev/tcp/$ip/22" 2>/dev/null; then break; fi
		sleep 0.2
	done
	ssh-keyscan -t ed25519 "$ip" 2>/dev/null | grep -q ed25519 || {
		journalctl -u ik-source-sshd --no-pager | tail -20 >&2
		exit 1
	}
	echo "$host"
	;;
source-let)
	(($# == 4)) || usage
	base64 -d <<<"$4" >"$root/root/.ssh/authorized_keys"
	echo >>"$root/root/.ssh/authorized_keys"
	chmod 600 "$root/root/.ssh/authorized_keys"
	;;
source-fingerprint)
	chroot "$root" ssh-keygen -lf /etc/ssh/old_ed25519.pub
	;;
source-later)
	(($# >= 4)) || usage
	"$cpmove" server "$root" later "$name" "${@:4}"
	homes >"$top/before"
	;;
source-here)
	(($# == 4)) || usage
	domain=$4
	same
	for x in mail etc logs .cpanel; do
		[[ -e /home/$name/$x ]] && fail "/home/$name/$x came along"
	done
	has "https://$domain/ is closed to visitors" "$(awaited "$domain" / 503)" " 503"
	expect "guests in its database" "$(root_sql "SELECT COUNT(*) FROM ${name}_shop.guests")" 500
	expect "guests in its other database" "$(root_sql "SELECT COUNT(*) FROM \`${name}_Old-1\`.guests")" 3
	counted "info@$domain" 3
	expect "their marks" "$(mail "info@$domain" marks INBOX)" "Flagged Seen"
	expect "messages of bert@$domain" "$(mail "bert@$domain" count INBOX)" 1
	if [[ -e /home/$name/cron.log ]]; then fail "its job ran before anybody said so"; else ok "its job waits"; fi
	expect "what is left of the way of its files" "$(find "/home/$name" -maxdepth 1 -name '.innkeeper-*' | paste -sd' ')" ""
	;;
source-changed)
	(($# == 4)) || usage
	domain=$4
	same
	expect "a file that is new there" "$(cat "/home/$name/public_html/later.txt" 2>&1)" "came later"
	if [[ -e /home/$name/public_html/old.phtml ]]; then fail "a file that is gone there is still here"; else ok "a file that is gone there is gone here"; fi
	expect "guests in its database" "$(root_sql "SELECT COUNT(*) FROM ${name}_shop.guests")" 507
	expect "guests in a database that is new" "$(root_sql "SELECT COUNT(*) FROM ${name}_later.guests")" 2
	expect "users who may use it" "$(root_sql "SELECT COUNT(DISTINCT GRANTEE) FROM information_schema.SCHEMA_PRIVILEGES WHERE GRANTEE LIKE '''${name}\_%''@''localhost''' AND TABLE_SCHEMA LIKE '${name}%later'")" 1
	counted "info@$domain" 5
	counted "newcomer@$domain" 1
	has "https://later-$domain/, which is closed, too" "$(awaited "later-$domain" / 503)" " 503"
	expect "events of what is new" "$(core_sql "SELECT string_agg(DISTINCT action, ' ' ORDER BY action) FROM audit_events WHERE action IN ('hosting.site_created', 'mail.mailbox_created', 'hosting.database_created') AND details->>'project' = '$name' AND concat_ws(' ', details->>'name', details->>'address') ~ 'later|newcomer'")" "hosting.database_created hosting.site_created mail.mailbox_created"
	;;
source-traps)
	(($# == 5)) || usage
	domain=$4 other=$5
	for x in public_html/passwd.txt:/etc/passwd "public_html/others:/home2/$other" loot:/etc up:../../../../etc; do
		expect "${x%%:*}, a link still" "$(readlink "/home/$name/${x%%:*}")" "${x#*:}"
	done
	expect "pipes, devices and rights that came along" "$(find "/home/$name" -xdev \( -type b -o -type c -o -type p -o -perm /6000 -type f \) | paste -sd' ')" ""
	if [[ -e /home/$name/closed.txt ]]; then fail "a file came that only root may read there"; else ok "what only root may read there did not come"; fi
	expect "a file with an odd name" "$(cat "/home/$name/public_html/"a*another.txt 2>&1)" "an odd name"
	# But for the one that Dovecot makes for its automatic answer.
	expect "links in its mail" "$(find "/home/.innkeeper/mail/$name" ! -type f ! -type d ! -lname own-rules/webmail.sieve -printf '%P -> %l\n' | paste -sd,)" ""
	expect "what is not its own in its mail" "$(find "/home/.innkeeper/mail/$name" -mindepth 1 ! -uid "$((900000000 + uid - 100000))" | wc -l)" 0
	for x in /passwd.txt /others/public_html/config.php; do
		out=$(visit "$domain" "$x" || true)
		if [[ $out == *root:x:* || $out == *DB_PASSWORD* || $out == *" 200" ]]; then fail "https://$domain$x: $out"; else ok "https://$domain$x: ${out: -4}"; fi
	done
	;;
source-live)
	(($# == 4)) || usage
	domain=$4
	for d in "$domain" "blog.$domain"; do
		has "https://$d/" "$(awaited "$d" / 200)" "<h1>$d</h1><p>PHP 8</p> 200"
	done
	has "a site that is new" "$(awaited "later-$domain" / 200)" "PHP 8</p> 200"
	has "a page that needs the database, with the old password and the old path" "$(visit "$domain" /guests.php || true)" "<li>Guest 507 of ${name}_shop</li>"
	for _ in $(seq 1 90); do
		[[ -s /home/$name/cron.log ]] && break
		sleep 1
	done
	expect "its job, with PHP" "$(head -1 "/home/$name/cron.log" 2>/dev/null)" "8 token-of-$name"
	;;
source-forgotten)
	expect "keys for old servers" "$(find "$agent/old-servers" -type f 2>/dev/null | wc -l)" 0
	expect "what is left of accounts that were packed" "$(find "$agent" \( -name 'account.tar*' -o -name home.tar -o -name home.json \) 2>/dev/null | paste -sd' ')" ""
	expect "folders of ours over there" "$(find "$root/home" "$root/home2" "$root/tmp" "$root/root" -maxdepth 1 -name 'innkeeper-????????-????????' | paste -sd' ')" ""
	expect "what is different in the homes over there" "$(homes | diff "$top/before" - | head -5 | paste -sd';')" ""
	expect "what cPanel was asked for" "$(awk '{print ($1 == "whmapi1" ? $NF : $1)}' "$root/usr/local/cpanel/made-up/asked" | sort -u | paste -sd' ')" "get_domain_info listaccts listpkgs php_get_vhost_versions pkgacct"
	for secret in "it's a secret of $name" "nobody knows $name" "token-of-$name" "says $name"; do
		out=$(grep -rlF --exclude=desired.json -- "$secret" /var/lib/innkeeper/moves "$agent" 2>/dev/null | paste -sd' ') || true
		expect "files of the server with '$secret'" "$out" ""
		expect "'$secret' in the journal" "$(journalctl -u 'innkeeper*' --since -2h -o cat | grep -cF -- "$secret" || true)" 0
	done
	;;
source-gone)
	end
	;;
*) usage ;;
esac
((failures == 0))
