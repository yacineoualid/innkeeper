#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Innkeeper installer (ADR-0014). Run it as root:
#
#   sudo bash install.sh                  the main server: control plane and agent
#   sudo bash install.sh --join TOKEN     a secondary server: the agent only
#   bash install.sh --check               only the preflight checks
#
# Run it again to upgrade: the data is kept. "bash install.sh --help" lists
# the options. Everything the package managers print goes to
# /var/log/innkeeper-install.log.
#
# Packages are checked against the release's SHA256SUMS, and SHA256SUMS
# against its signature (ADR-0015): by the Innkeeper that is installed already,
# or by cosign 3 or later.

set -euo pipefail
umask 022

readonly REPO="yacineoualid/innkeeper"
# Who signs releases (ADR-0015): this repository's release workflow, through
# GitHub's OIDC issuer.
readonly RELEASE_WORKFLOW="https://github.com/$REPO/.github/workflows/release.yml"
readonly RELEASE_ISSUER=https://token.actions.githubusercontent.com
# What checks signatures once Innkeeper is installed (ADR-0033).
readonly UPDATER=/usr/libexec/innkeeper/ik-update
readonly ENV_FILE=/etc/innkeeper/core.env
readonly EDGE_ENV_FILE=/etc/innkeeper/edge.env
readonly TLS_DIR=/etc/innkeeper/tls
readonly AGENT_DIR=/var/lib/innkeeper/agent
readonly LOG_FILE=/var/log/innkeeper-install.log
readonly DEFAULT_PANEL_PORT=8443
readonly AGENT_PORT=8444
readonly SMTP_PROBE_HOST=gmail-smtp-in.l.google.com
# A free service, not Innkeeper's, whose names lead to the address in them
# (ADR-0030, decision 2).
readonly NAME_ZONE=sslip.io

usage() {
	cat <<'EOF'
Innkeeper installer.

Usage:
  sudo bash install.sh [options]              Install or upgrade the main server
  sudo bash install.sh --join TOKEN [options] Add this server to an installation
  sudo bash install.sh --restore KIT [options]
                                              Rebuild a lost main server
  bash install.sh --check [options]           Run only the preflight checks

Main server:
  --domain NAME          The panel's address, such as panel.example.com. It must
                         lead to this server; the certificate comes by itself.
                         Without it, the panel gets a name of the free service
                         sslip.io, such as panel.203-0-113-5.sslip.io.
  --local                No address: the panel listens on 127.0.0.1:8443 only,
                         for an SSH tunnel
  --public-url URL       With a certificate of your own: the address people use,
                         such as https://panel.example.com:8443. The panel then
                         listens on that port itself.
  --tls-cert FILE        Certificate chain for the public URL's host name
  --tls-key FILE         Its private key
  --agent-address H:P    Address other servers dial to join, such as
                         203.0.113.10:8444. Defaults to this server's public
                         IPv4 address, or the panel's name.
  --config FILE          Answer the setup wizard's questions from a YAML file
                         (see setup.example.yaml)
  --s3-secret-file FILE  With --config: the S3 secret key for backups
  --ai-key-file FILE     With --config: the AI provider's API key
  --smtp-password-file FILE
                         With --config: the email relay's password

A lost main server, on a new one:
  --restore KIT          Install, then put Innkeeper and all its projects back
                         from the backups. KIT is the file with the recovery
                         kit. It shows what comes back, and asks.
  --backups PLACE        Where the backups are now, if that is not what the kit
                         says, such as the directory where their disk is mounted
  --s3-access-key ID     Access key of the bucket, if the kit's is gone
  --s3-secret-file FILE  Its secret key; without it, the installer asks
  --domain NAME          Another address for the panel. Passkeys belong to the
                         old one: the installer prints a link to make a new one
  --tls-cert, --tls-key  A new certificate for the panel, if you gave it one of
                         your own and that is gone
  --yes                  Do not ask

Secondary server:
  --join TOKEN           Join token from Servers in the main installation's
                         console; "-" reads it from standard input. Installs
                         only the agent and stops a control plane found here.
  --force                Leave the installation this server joined before.
                         Remove the server there first.

Both:
  --from DIR             Install the deb or rpm packages in DIR instead of
                         downloading them from the latest GitHub release;
                         checked against DIR/SHA256SUMS when it is there
  --version VERSION      Download this release, such as v0.1.0
  --unsupported-os       Go on with an operating system other than Ubuntu
                         24.04 or AlmaLinux 9
  --check                Run the preflight checks only, then stop
  -h, --help             Show this help
EOF
}

# --- Options -----------------------------------------------------------------

check_only=false
mode=main # main, join, or agent (an upgrade of a server that joined elsewhere)
join_token=""
from_dir=""
release=""
domain=""
local_only=false
public_url=""
tls_cert=""
tls_key=""
agent_address=""
config_file=""
s3_secret_file=""
ai_key_file=""
smtp_password_file=""
restore_kit=""
backups_at=""
s3_access_key=""
yes=false
unsupported_os=false
force=false
panel_port=$DEFAULT_PANEL_PORT

die() {
	printf 'install.sh: %s\n' "$*" >&2
	exit 1
}

usage_error() {
	printf 'install.sh: %s\nRun "bash install.sh --help" for the options.\n' "$*" >&2
	exit 2
}

# readable FILE OPTION fails unless FILE is a readable regular file.
readable() {
	[[ -f $1 && -r $1 ]] || usage_error "$2: cannot read $1"
}

parse_args() {
	local arg
	while (($#)); do
		arg=$1
		shift
		# --option=value is the same as --option value.
		if [[ $arg == --*=* ]]; then
			set -- "${arg#*=}" "$@"
			arg=${arg%%=*}
		fi
		case $arg in
		-h | --help)
			usage
			exit 0
			;;
		--check) check_only=true ;;
		--unsupported-os) unsupported_os=true ;;
		--force) force=true ;;
		--yes) yes=true ;;
		--local) local_only=true ;;
		--join | --domain | --restore | --backups | --s3-access-key | --from | --version | --public-url | --tls-cert | --tls-key | --agent-address | \
			--config | --s3-secret-file | --ai-key-file | --smtp-password-file)
			if (($# == 0)) || [[ -z $1 ]]; then usage_error "$arg needs a value"; fi
			case $arg in
			--join) join_token=$1 mode=join ;;
			--domain) domain=$1 ;;
			--restore) restore_kit=$1 ;;
			--backups) backups_at=$1 ;;
			--s3-access-key) s3_access_key=$1 ;;
			--from) from_dir=$1 ;;
			--version) release=$1 ;;
			--public-url) public_url=$1 ;;
			--tls-cert) tls_cert=$1 ;;
			--tls-key) tls_key=$1 ;;
			--agent-address) agent_address=$1 ;;
			--config) config_file=$1 ;;
			--s3-secret-file) s3_secret_file=$1 ;;
			--ai-key-file) ai_key_file=$1 ;;
			--smtp-password-file) smtp_password_file=$1 ;;
			esac
			shift
			;;
		*) usage_error "unknown option $arg" ;;
		esac
	done

	if [[ $mode == join ]]; then
		local opt var
		for opt in restore:restore_kit domain:domain public-url:public_url tls-cert:tls_cert tls-key:tls_key agent-address:agent_address \
			config:config_file s3-secret-file:s3_secret_file ai-key-file:ai_key_file \
			smtp-password-file:smtp_password_file; do
			var=${opt#*:}
			[[ -z ${!var} ]] || usage_error "--${opt%%:*} is for the main server, not with --join"
		done
		if $local_only; then usage_error "--local is for the main server, not with --join"; fi
		if [[ $join_token == - ]]; then
			IFS= read -r join_token || true
		fi
		# Copying may add spaces or line breaks; the agent ignores them too.
		join_token=${join_token//[[:space:]]/}
		[[ $join_token =~ ^ikjoin_[A-Za-z0-9_-]+$ ]] ||
			usage_error "this is not a join token: copy it again from Servers in the main installation's console"
	elif $force; then
		usage_error "--force goes with --join"
	fi
	if [[ -n $restore_kit ]]; then
		readable "$restore_kit" --restore
		# The settings are the backup's, and passkeys work under its address only.
		if $local_only; then usage_error "--local is not for --restore: the settings come from the backup"; fi
		local opt var
		for opt in public-url:public_url agent-address:agent_address config:config_file; do
			var=${opt#*:}
			[[ -z ${!var} ]] || usage_error "--${opt%%:*} is not for --restore: the settings come from the backup"
		done
	elif [[ -n $backups_at ]]; then
		usage_error "--backups goes with --restore"
	elif [[ -n $s3_access_key ]]; then
		usage_error "--s3-access-key goes with --restore"
	elif $yes; then
		usage_error "--yes goes with --restore"
	fi

	if [[ -n $from_dir ]]; then
		[[ -d $from_dir ]] || usage_error "--from: $from_dir is not a directory"
		from_dir=$(cd "$from_dir" && pwd)
		[[ -z $release ]] || usage_error "--version downloads a release; leave it out with --from"
	fi
	if [[ -n $release ]]; then
		[[ $release =~ ^v?[0-9]+\.[0-9]+\.[0-9]+([.~+-][0-9A-Za-z.~+-]*)?$ ]] ||
			usage_error "--version: $release is not a version such as v0.1.0"
		release=v${release#v}
	fi

	if [[ -n $domain ]]; then
		domain=$(tr '[:upper:]' '[:lower:]' <<<"${domain%.}")
		[[ $domain =~ ^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$ && ! $domain =~ ^[0-9.]+$ ]] ||
			usage_error "--domain: $domain is not a name such as panel.example.com; leave out https:// and the port"
		[[ -z $public_url && -z $tls_cert && -z $tls_key ]] ||
			usage_error "--domain gets its certificate by itself: leave out --public-url, --tls-cert and --tls-key"
	fi
	if $local_only; then
		[[ -z $domain && -z $public_url && -z $tls_cert && -z $tls_key ]] || usage_error "--local is for a panel without an address"
	fi

	# A host name, an IPv4 address or an IPv6 one in brackets, and a port.
	local url_re='^https?://[]A-Za-z0-9.:[-]+(/[A-Za-z0-9._~/-]*)?$' address_re='^[]A-Za-z0-9.:[-]+:[0-9]+$'
	if [[ -n $public_url ]]; then
		[[ $public_url =~ $url_re ]] ||
			usage_error "--public-url: $public_url is not a URL such as https://panel.example.com:8443"
		public_url=${public_url%/}
	fi
	if [[ -n $tls_cert || -n $tls_key ]]; then
		[[ -n $tls_cert && -n $tls_key ]] || usage_error "--tls-cert and --tls-key go together"
		readable "$tls_cert" --tls-cert
		readable "$tls_key" --tls-key
	fi
	if [[ -n $tls_cert && -z $restore_kit ]]; then
		[[ $public_url == https://* ]] || usage_error "--tls-cert needs --public-url https://…, the name on the certificate"
		# The panel itself listens on the URL's port, and it runs without the
		# right to use ports below 1024. The edge has 443.
		local hostport=${public_url#https://}
		hostport=${hostport%%/*}
		if [[ $hostport =~ :([0-9]+)$ ]]; then
			panel_port=${BASH_REMATCH[1]}
		else
			panel_port=443
		fi
		((10#$panel_port >= 1024 && 10#$panel_port <= 65535)) ||
			usage_error "--public-url: with a certificate of your own, the panel listens on a port of its own above 1024: use a URL such as https://${hostport%:*}:8443, or --domain ${hostport%:*} for port 443"
		((10#$panel_port != AGENT_PORT)) || usage_error "--public-url: port $AGENT_PORT is the agents' port; use another, such as 8443"
	elif [[ $public_url == http://* && ! $public_url =~ ^http://(localhost|127\.0\.0\.1)(:[0-9]+)?$ ]]; then
		usage_error "--public-url: plain http works only on localhost; use --domain, or https:// with --tls-cert and --tls-key"
	fi
	if [[ -n $agent_address ]]; then
		[[ $agent_address =~ $address_re ]] ||
			usage_error "--agent-address: $agent_address is not host:port, such as 203.0.113.10:8444"
	fi
	if [[ -n $config_file ]]; then
		readable "$config_file" --config
	fi
	local secret
	for secret in s3_secret_file ai_key_file smtp_password_file; do
		if [[ -n ${!secret} ]]; then
			[[ -n $config_file || $secret == s3_secret_file && -n $restore_kit ]] || usage_error "--${secret//_/-} goes with --config"
			readable "${!secret}" "--${secret//_/-}"
		fi
	done
}

# --- Preflight checks --------------------------------------------------------

# Tests point the checks at a fake system with INNKEEPER_INSTALL_TEST_ROOT;
# it is honoured only with --check, which changes nothing.
root=""
failures=0
warnings=0
os_name="This operating system"
pkg="" # apt or dnf
arch=""
rpm_arch=""
public_ip=""
joined_address=""

pass() { printf '  pass  %s\n' "$1"; }

warn() {
	printf '  warn  %s\n' "$1"
	if (($# > 1)); then printf '        %s\n' "$2"; fi
	warnings=$((warnings + 1))
}

fail() {
	printf '  FAIL  %s\n' "$1"
	if (($# > 1)); then printf '        %s\n' "$2"; fi
	failures=$((failures + 1))
}

# gib KIB prints a size in KiB as GiB with one decimal.
gib() { awk -v k="$1" 'BEGIN { printf "%.1f", k / 1048576 }'; }

os_value() {
	sed -n "s/^$1=//p" "$root/etc/os-release" | head -n 1 | sed "s/^[\"']//; s/[\"']\$//"
}

check_root() {
	if [[ $(id -u) == 0 ]]; then
		pass "Running as root"
	else
		fail "Not running as root." "Run it with sudo: sudo bash install.sh"
	fi
}

check_os() {
	if [[ ! -r $root/etc/os-release ]]; then
		fail "Cannot tell the operating system: /etc/os-release is missing."
		return
	fi
	local id version like
	id=$(os_value ID)
	version=$(os_value VERSION_ID)
	like=" $(os_value ID_LIKE) "
	os_name=$(os_value PRETTY_NAME)
	os_name=${os_name:-$id $version}
	case $id:$version in
	ubuntu:24.04)
		pkg=apt
		pass "$os_name"
		return
		;;
	almalinux:9 | almalinux:9.*)
		pkg=dnf
		pass "$os_name"
		return
		;;
	esac
	if [[ $id == debian || $like == *" debian "* || $like == *" ubuntu "* ]]; then
		pkg=apt
	elif [[ $like == *" rhel "* || $like == *" fedora "* ]]; then
		pkg=dnf
	fi
	if ! $unsupported_os; then
		fail "$os_name is not supported." "Innkeeper supports Ubuntu 24.04 and AlmaLinux 9. To try anyway, add --unsupported-os."
	elif [[ -z $pkg ]]; then
		fail "$os_name has neither apt nor dnf, so the installer cannot install packages."
	else
		warn "$os_name is not supported; going on because of --unsupported-os."
	fi
}

check_arch() {
	local machine
	machine=$(uname -m)
	case $machine in
	x86_64 | amd64) arch=amd64 rpm_arch=x86_64 ;;
	aarch64 | arm64) arch=arm64 rpm_arch=aarch64 ;;
	*)
		fail "The $machine processor is not supported." "Innkeeper runs on x86_64 and arm64."
		return
		;;
	esac
	pass "Processor $machine"
}

check_systemd() {
	if [[ -d $root/run/systemd/system ]]; then
		pass "systemd is running"
	else
		fail "systemd is not running." "Innkeeper runs its services with systemd."
	fi
	if [[ -f $root/sys/fs/cgroup/cgroup.controllers ]]; then
		pass "cgroup v2"
	else
		fail "The server does not use cgroup v2." "Innkeeper limits hosting accounts with cgroup v2, the default of current distributions."
	fi
}

check_memory() {
	local kib
	kib=$(awk '/^MemTotal:/ { print $2 }' "$root/proc/meminfo" 2>/dev/null || true)
	if [[ ! $kib =~ ^[0-9]+$ ]]; then
		warn "Cannot tell how much memory this server has."
		return
	fi
	# Thresholds leave room for the memory the kernel keeps for itself, so a
	# server sold with 2 GB passes.
	if ((kib < 1835008)); then
		fail "$(gib "$kib") GiB of memory: Innkeeper needs at least 2 GB."
	elif ((kib < 3670016)); then
		warn "$(gib "$kib") GiB of memory: 4 GB or more is recommended."
	else
		pass "$(gib "$kib") GiB of memory"
	fi
}

# check_disk: an install needs room for the packages and for what the server
# will hold. An upgrade needs it for the packages only: a server whose disk
# fills up must still get its updates.
check_disk() {
	local path line avail mount seen=" " installed=false
	if [[ -f $root$AGENT_DIR/node.json ]]; then installed=true; fi
	for path in / /var; do
		line=$(df -Pk -- "$path" 2>/dev/null | awk 'NR == 2 { print $2, $4, $6 }') || true
		read -r _ avail mount <<<"$line"
		if [[ ! $avail =~ ^[0-9]+$ ]]; then
			warn "Cannot tell the free space on $path."
			continue
		fi
		[[ $seen != *" $mount "* ]] || continue
		seen+="$mount "
		if $installed && ((avail < 1048576)); then
			fail "$(gib "$avail") GiB free on $mount: an upgrade needs at least 1 GB."
		elif $installed && ((avail < 10485760)); then
			warn "$(gib "$avail") GiB free on $mount: 10 GB or more is recommended."
		elif ((avail < 10485760)); then
			fail "$(gib "$avail") GiB free on $mount: Innkeeper needs at least 10 GB."
		else
			pass "$(gib "$avail") GiB free on $mount"
		fi
	done

	local home=/home
	[[ -d $root/home ]] || home=/
	line=$(df -Pk -- "$home" 2>/dev/null | awk 'NR == 2 { print $2 }') || true
	if [[ $line =~ ^[0-9]+$ ]] && ((line < 36700160)); then
		warn "The disk holding $home has $(gib "$line") GiB: 40 GB or more is recommended for hosting."
	fi
	local fs
	fs=$(findmnt -n -o FSTYPE -T "$home" 2>/dev/null || true)
	case $fs in
	ext4 | xfs) pass "$home is on $fs" ;;
	"") warn "Cannot tell the file system of $home." ;;
	*) warn "$home is on $fs." "Innkeeper's disk quotas for hosting accounts need ext4 or XFS." ;;
	esac
}

check_panels() {
	local entry found=false
	for entry in "cPanel:/usr/local/cpanel" "Plesk:/usr/local/psa" "DirectAdmin:/usr/local/directadmin" \
		"Webmin:/etc/webmin" "HestiaCP:/usr/local/hestia" "CyberPanel:/usr/local/CyberCP" \
		"ISPConfig:/usr/local/ispconfig"; do
		if [[ -e $root${entry#*:} ]]; then
			fail "${entry%%:*} is installed (${entry#*:})." "Innkeeper needs a server without another control panel."
			found=true
		fi
	done
	$found || pass "No other control panel"
}

# port_users PORT prints the programs listening on TCP PORT, if any.
port_users() {
	local out names
	out=$(ss -Hltnp "sport = :$1" 2>/dev/null || true)
	[[ -n $out ]] || return 0
	names=$(grep -o '(("[^"]*"' <<<"$out" | sed 's/^(("//; s/"$//' | sort -u | paste -sd, - || true)
	printf '%s\n' "${names:-another program}"
}

check_ports() {
	if ! command -v ss >/dev/null 2>&1; then
		warn "Cannot check which ports are in use: ss is not installed."
		return
	fi
	local port users
	if [[ $mode == main ]]; then
		for port in "$panel_port" "$AGENT_PORT"; do
			users=$(port_users "$port")
			if [[ -z $users ]]; then
				pass "Port $port is free"
			elif [[ $users == innkeeper-core ]]; then
				pass "Port $port is used by Innkeeper"
			else
				fail "Port $port is in use by $users." "The control plane needs ports $panel_port and $AGENT_PORT."
			fi
		done
	fi
	# The main server runs the edge on 80 and 443 (ADR-0006).
	for port in 80 443; do
		users=$(port_users "$port")
		if [[ -z $users ]]; then
			if [[ $mode == main ]]; then pass "Port $port is free"; fi
		elif [[ $users == innkeeper-edge ]]; then
			pass "Port $port is used by Innkeeper's edge"
		elif [[ $mode == main ]]; then
			fail "Port $port is in use by $users." "Innkeeper's edge serves the sites on ports 80 and 443: stop $users, or use a server without another web server."
		else
			warn "Port $port is in use by $users." "The web server role will need it."
		fi
	done
}

check_hostname() {
	local name
	name=$(hostname -f 2>/dev/null || hostname)
	if [[ $name == *.* && $name != *.localdomain && $name != *.local && $name != localhost.* ]]; then
		pass "Host name $name"
	else
		warn "The host name $name is not a fully qualified domain name." \
			"Set one before you install, such as: hostnamectl set-hostname host1.example.com"
	fi
}

check_clock() {
	if [[ $(timedatectl show -p NTPSynchronized --value 2>/dev/null || true) == yes ]]; then
		pass "The clock is synchronised"
	else
		warn "The clock is not synchronised." "Turn on time synchronisation: timedatectl set-ntp true"
	fi
}

# is_public_ipv4 ADDRESS succeeds for a public IPv4 address: not private,
# shared (CGNAT), link-local, loopback, documentation or multicast.
is_public_ipv4() {
	[[ $1 =~ ^([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})$ ]] || return 1
	local a=$((10#${BASH_REMATCH[1]})) b=$((10#${BASH_REMATCH[2]})) c=$((10#${BASH_REMATCH[3]}))
	if ((a == 0 || a == 10 || a == 127 || a >= 224)) ||
		((a == 100 && b >= 64 && b <= 127)) ||
		((a == 169 && b == 254)) ||
		((a == 172 && b >= 16 && b <= 31)) ||
		((a == 192 && b == 168)) ||
		((a == 192 && b == 0 && (c == 0 || c == 2))) ||
		((a == 198 && (b == 18 || b == 19))) ||
		((a == 198 && b == 51 && c == 100)) ||
		((a == 203 && b == 0 && c == 113)); then
		return 1
	fi
	return 0
}

check_network() {
	local ip
	for ip in $(ip -o -4 addr show scope global 2>/dev/null | awk '{ sub(/\/.*/, "", $4); print $4 }'); do
		if is_public_ipv4 "$ip"; then
			public_ip=$ip
			break
		fi
	done
	if [[ -n $public_ip ]]; then
		pass "Public address $public_ip"
	else
		warn "No public IPv4 address: this server seems to be behind NAT." \
			"Forward the ports people and servers use to it, and give the public address in setup."
	fi
	if timeout 8 bash -c "exec 3<>/dev/tcp/$SMTP_PROBE_HOST/25" 2>/dev/null; then
		pass "Outbound port 25 is open"
	else
		warn "Outbound port 25 seems blocked." "Mail to other servers will not leave. Ask your provider to open it."
	fi
}

# check_domain says whether the panel's name leads here. Nothing is installed
# before it leads somewhere: each failed attempt at a certificate counts, and
# Let's Encrypt allows five an hour.
check_domain() {
	[[ -n $domain && $mode == main ]] || return 0
	local found own address elsewhere=()
	found=$(getent ahosts "$domain" 2>/dev/null | awk '{ print $1 }' | sort -u || true)
	if [[ -z $found ]]; then
		address=${public_ip:-"with this server's public IPv4 address"}
		fail "$domain leads nowhere yet." \
			"Add this record at your DNS provider, and run the installer again once it works:  $domain  A  $address"
		return
	fi
	own=$(ip -o addr show scope global 2>/dev/null | awk '{ sub(/\/.*/, "", $4); print $4 }' || true)
	for address in $found; do
		grep -qxF -- "$address" <<<"$own" || elsewhere+=("$address")
	done
	if ((${#elsewhere[@]} == 0)); then
		pass "$domain leads to this server"
	else
		warn "$domain leads to ${elsewhere[*]}, which this server does not have." \
			"That is right behind NAT or a proxy that passes ports 80 and 443 on. Otherwise there will be no certificate."
	fi
}

# check_agent looks for an agent that joined before, which decides what an
# install does: an upgrade of a secondary server, or a join elsewhere. An
# agent that joined over loopback, or on a server whose control plane is
# enabled, joined this server's own installation. --join disables the
# control plane, so running the installer again then upgrades the agent only.
check_agent() {
	local file=$root$AGENT_DIR/node.json
	[[ -f $file ]] || return 0
	joined_address=$(sed -n 's/.*"address": *"\([^"]*\)".*/\1/p' "$file" | head -n 1)
	local own=false
	case $joined_address in
	127.0.0.1:* | localhost:* | "[::1]:"*) own=true ;;
	esac
	if [[ -e $root/etc/systemd/system/multi-user.target.wants/innkeeper-core.service ]]; then own=true; fi
	case $mode in
	main)
		if ! $own && [[ -n $restore_kit ]]; then
			fail "This server is part of the installation at $joined_address." \
				"Rebuild a lost server on a new one, or remove this one there first and delete $AGENT_DIR."
		elif ! $own; then
			mode=agent
			pass "This server joined the installation at $joined_address: only its agent is upgraded"
		fi
		;;
	join)
		if $own; then
			pass "The agent leaves this server's own control plane to join the new installation"
		elif $force; then
			warn "This server leaves the installation at $joined_address because of --force." \
				"Remove it from that installation's Servers page if you have not."
		else
			fail "This server has already joined the installation at $joined_address." \
				"To move it, remove it there, then run the installer again with --join TOKEN --force."
		fi
		;;
	esac
}

preflight() {
	if $check_only && [[ -n ${INNKEEPER_INSTALL_TEST_ROOT:-} ]]; then
		root=$INNKEEPER_INSTALL_TEST_ROOT
	fi
	printf 'Checking this server\n'
	check_root
	check_os
	check_arch
	check_systemd
	check_memory
	check_disk
	check_panels
	check_agent
	check_ports
	check_hostname
	check_clock
	check_network
	check_domain
	printf '\n%d failure(s), %d warning(s).\n' "$failures" "$warnings"
}

# --- Installing --------------------------------------------------------------

temporary=() # files and directories removed on exit
cleanup() {
	if ((${#temporary[@]})); then rm -rf -- "${temporary[@]}"; fi
}
trap cleanup EXIT

say() { printf '%s\n' "$*"; }

step() {
	printf '\n==> %s\n' "$*"
	printf '\n==> %s\n' "$*" >>"$LOG_FILE"
}

# run COMMAND... runs a command with its output in the log, and shows the end
# of the log if it fails. Never pass a secret as an argument: it is logged.
# What the command writes to 3 is shown.
run() {
	printf '+ %s\n' "$*" >>"$LOG_FILE"
	if ! "$@" 3>&1 >>"$LOG_FILE" 2>&1; then
		printf '\nFailed: %s\nThe last lines of %s:\n' "$*" "$LOG_FILE" >&2
		tail -n 20 "$LOG_FILE" >&2
		exit 1
	fi
}

# apt_run ARGS... runs apt-get. It waits while another one works: a new server
# updates itself in its first minutes. The option does so for one of apt's
# locks only. What apt says is looked for, so it must be in English.
apt_run() {
	local out end=$((SECONDS + 600)) told=false
	until out=$(env -u LC_ALL "LANG=${LC_ALL:-${LANG:-}}" LC_MESSAGES=C DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=l \
		apt-get -o DPkg::Lock::Timeout=600 "$@" 2>&1 3>&-); do
		if [[ $out != *"Could not get lock"* ]] || ((SECONDS >= end)); then
			printf '%s\n' "$out"
			return 1
		fi
		$told || say "Another program installs packages, such as this server's own updates. Waiting for it, for ten minutes at most." >&3
		told=true
		sleep 5
	done
	printf '%s\n' "$out"
}

apt_updated=false
apt_get() {
	if ! $apt_updated; then
		apt_run -q update || true # an old list may still do
		apt_updated=true
	fi
	apt_run -y -q -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold "$@"
}

# as USER COMMAND... runs a command as another user, from a directory they
# can read.
as() {
	local user=$1
	shift
	(cd / && runuser -u "$user" -- "$@")
}

# env_get KEY [FILE] prints a setting of core.env, or of FILE.
env_get() {
	local file=${2:-$ENV_FILE}
	[[ -f $file ]] || return 0
	sed -n "s/^[[:space:]]*$1=//p" "$file" | tail -n 1 | sed "s/^[\"']//; s/[\"']\$//"
}

# env_set KEY VALUE [FILE] sets KEY in core.env, or in FILE, replacing an
# earlier value.
settings_changed=false
env_set() {
	local tmp file=${3:-$ENV_FILE}
	if [[ $(env_get "$1" "$file") != "$2" ]]; then settings_changed=true; fi
	tmp=$(mktemp "$file.XXXXXX")
	awk -v k="$1" -v v="$2" '
		$0 ~ "^[[:space:]]*" k "=" { if (!done) print k "=" v; done = 1; next }
		{ print }
		END { if (!done) print k "=" v }
	' "$file" >"$tmp"
	chown --reference="$file" "$tmp"
	chmod --reference="$file" "$tmp"
	mv -f "$tmp" "$file"
}

# edge_panel HOST has the edge serve the panel at HOST from its next start;
# empty for nowhere.
edge_panel() {
	if [[ $(env_get INNKEEPER_EDGE_PANEL "$EDGE_ENV_FILE") != "$1" ]]; then
		env_set INNKEEPER_EDGE_PANEL "$1" "$EDGE_ENV_FILE"
	fi
}

install_postgres() {
	local url
	url=$(env_get INNKEEPER_DATABASE_URL)
	if [[ -n $url && $url != "postgres:///innkeeper?host=/run/postgresql" ]]; then
		step "PostgreSQL: using the database set in $ENV_FILE"
		return
	fi
	step "PostgreSQL"
	case $pkg in
	apt) run apt_get install postgresql ;;
	dnf)
		if ! rpm -q postgresql-server >/dev/null 2>&1; then
			run dnf -y -q module reset postgresql
			run dnf -y -q module enable postgresql:16
			run dnf -y -q install postgresql-server
		fi
		if [[ ! -f /var/lib/pgsql/data/PG_VERSION ]]; then
			run postgresql-setup --initdb
		fi
		;;
	esac
	run systemctl enable --now postgresql.service
	local i
	for ((i = 0; i < 30; i++)); do
		if as postgres psql -qtAc 'SELECT 1' >/dev/null 2>&1; then break; fi
		sleep 1
	done
	# The innkeeper system user reaches its database over the local socket
	# with peer authentication, so no password is stored.
	if [[ $(as postgres psql -qtAc "SELECT 1 FROM pg_roles WHERE rolname = 'innkeeper'") != 1 ]]; then
		run as postgres psql -q -v ON_ERROR_STOP=1 -c 'CREATE ROLE innkeeper LOGIN'
		say "Created the innkeeper database role."
	fi
	if [[ $(as postgres psql -qtAc "SELECT 1 FROM pg_database WHERE datname = 'innkeeper'") != 1 ]]; then
		run as postgres createdb --owner innkeeper innkeeper
		say "Created the innkeeper database."
	fi
}

# fetch_packages NAME... sets packages to the files of the named packages,
# from --from or from the GitHub release, checked against its SHA256SUMS and
# its signature (ADR-0015).
packages=()
fetch_packages() {
	local name patterns=() pattern
	for name in "$@"; do
		case $pkg in
		apt) patterns+=("${name}_[0-9]*_${arch}.deb") ;;
		dnf) patterns+=("${name}-[0-9]*.${rpm_arch}.rpm") ;;
		esac
	done
	packages=()

	if [[ -n $from_dir ]]; then
		local matches
		for pattern in "${patterns[@]}"; do
			shopt -s nullglob
			# shellcheck disable=SC2206 # the pattern is meant to expand
			matches=("$from_dir"/$pattern)
			shopt -u nullglob
			case ${#matches[@]} in
			0) die "--from: no package like $pattern in $from_dir" ;;
			1) packages+=("${matches[0]}") ;;
			*) die "--from: several packages like $pattern in $from_dir; keep one" ;;
			esac
		done
		if [[ -f $from_dir/SHA256SUMS ]]; then
			verify_signature "$from_dir"
			check_sums "$from_dir" "${packages[@]##*/}"
		else
			say "$from_dir has no SHA256SUMS, so the packages were not checked."
		fi
		return
	fi

	local base="https://github.com/$REPO/releases/latest/download"
	if [[ -n $release ]]; then base="https://github.com/$REPO/releases/download/$release"; fi
	ensure_curl
	local work_dir
	work_dir=$(mktemp -d)
	temporary+=("$work_dir")
	chmod 0755 "$work_dir" # apt reads local packages as its own user
	say "Downloading from $base"
	run curl -fsSL --proto '=https' --tlsv1.2 --retry 3 -o "$work_dir/SHA256SUMS" "$base/SHA256SUMS"
	verify_signature "$work_dir" "$base"
	local sum file names=()
	for pattern in "${patterns[@]}"; do
		file=""
		while read -r sum name; do
			name=${name#\*}
			# shellcheck disable=SC2053 # the pattern is meant to match
			if [[ $name == $pattern && $name != */* && $sum =~ ^[0-9a-f]{64}$ ]]; then
				file=$name
				break
			fi
		done <"$work_dir/SHA256SUMS"
		[[ -n $file ]] || die "the release has no package like $pattern"
		run curl -fsSL --proto '=https' --tlsv1.2 --retry 3 -o "$work_dir/$file" "$base/$file"
		packages+=("$work_dir/$file")
		names+=("$file")
	done
	check_sums "$work_dir" "${names[@]}"
}

# verify_signature DIR [URL] checks DIR/SHA256SUMS against its Sigstore
# bundle, downloaded from URL or found in DIR, with the Innkeeper that is
# installed already or with cosign 3 or later. The bundle must show that the
# release workflow of this repository signed it, at the tag given with
# --version or at any release tag. A missing bundle is fine only for files
# given with --from.
verify_signature() {
	local dir=$1 base=${2:-} major bundle
	if [[ ! -x $UPDATER ]]; then
		if ! command -v cosign >/dev/null 2>&1; then
			say "cosign is not installed, so the signature of SHA256SUMS was not checked:"
			say "the checksums show that the packages are complete, not who built them."
			return 0
		fi
		major=$(cosign version 2>/dev/null | sed -n 's/^GitVersion: *v\{0,1\}\([0-9][0-9]*\)\..*/\1/p' | head -n 1)
		if [[ -z $major ]] || ((major < 3)); then
			say "Checking the signature of SHA256SUMS needs cosign 3 or later; this one is older, so it was not checked."
			return 0
		fi
	fi
	bundle=$dir/SHA256SUMS.sigstore.json
	if [[ -n $base ]]; then
		curl -fsSL --proto '=https' --tlsv1.2 --retry 3 -o "$bundle" "$base/SHA256SUMS.sigstore.json" 2>>"$LOG_FILE" ||
			die "the release has no signature (SHA256SUMS.sigstore.json); nothing was installed"
	elif [[ ! -f $bundle ]]; then
		say "$dir has no SHA256SUMS.sigstore.json, so the signature was not checked."
		return 0
	fi
	local check=("$UPDATER" verify "$dir" ${release:+"${release#v}"})
	if [[ ! -x $UPDATER ]]; then
		check=(cosign verify-blob "$dir/SHA256SUMS" --bundle "$bundle" --certificate-oidc-issuer "$RELEASE_ISSUER")
		if [[ -n $release ]]; then
			check+=(--certificate-identity "$RELEASE_WORKFLOW@refs/tags/$release")
		else
			check+=(--certificate-identity-regexp "^${RELEASE_WORKFLOW//./\\.}@refs/tags/v[0-9]+\\.[0-9]+\\.[0-9]+(-[0-9A-Za-z.-]+)?\$")
		fi
	fi
	printf '+ %s\n' "${check[*]}" >>"$LOG_FILE"
	"${check[@]}" >>"$LOG_FILE" 2>&1 ||
		die "the signature of SHA256SUMS is not from Innkeeper's release workflow; nothing was installed (details in $LOG_FILE)"
	say "Checked the signature: Innkeeper's release workflow signed SHA256SUMS."
}

# check_sums DIR NAME... checks the named files in DIR against DIR/SHA256SUMS.
check_sums() {
	local dir=$1 sums name sum listed found
	shift
	sums=$(mktemp)
	temporary+=("$sums")
	for name in "$@"; do
		found=""
		while read -r sum listed; do
			if [[ ${listed#\*} == "$name" && $sum =~ ^[0-9a-f]{64}$ ]]; then
				found=$sum
				break
			fi
		done <"$dir/SHA256SUMS"
		[[ -n $found ]] || die "SHA256SUMS lists no $name; nothing was installed"
		printf '%s  %s\n' "$found" "$name" >>"$sums"
	done
	(cd "$dir" && sha256sum --quiet -c "$sums") >>"$LOG_FILE" 2>&1 ||
		die "the packages do not match SHA256SUMS; nothing was installed"
	say "Checked the packages against SHA256SUMS."
}

ensure_curl() {
	command -v curl >/dev/null 2>&1 && return 0
	case $pkg in
	apt) run apt_get install curl ca-certificates ;;
	dnf) run dnf -y -q install curl ;;
	esac
}

install_packages() {
	step "Packages: $*"
	fetch_packages "$@"
	case $pkg in
	apt) run apt_get install "${packages[@]}" ;;
	dnf) run dnf -y -q install "${packages[@]}" ;;
	esac
	say "Installed $(printf '%s ' "${packages[@]##*/}")"
}

open_ports() {
	if systemctl is-active --quiet firewalld.service 2>/dev/null; then
		local port
		for port in "$@"; do run firewall-cmd --quiet --permanent --add-port="$port/tcp"; done
		run firewall-cmd --quiet --reload
		say "Opened TCP ports $* in firewalld."
	elif command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q '^Status: active'; then
		local port
		for port in "$@"; do run ufw allow "$port/tcp"; done
		say "Opened TCP ports $* in ufw."
	fi
}

configure_core() {
	step "Control plane settings"
	if [[ -n $public_url ]]; then
		env_set INNKEEPER_PUBLIC_URL "$public_url"
		edge_panel ""
		say "Public URL: $public_url"
	elif $local_only && [[ -n $(env_get INNKEEPER_PUBLIC_URL) ]]; then
		die "--local: the panel has the address $(env_get INNKEEPER_PUBLIC_URL) already, and passkeys belong to it. To take it away, empty INNKEEPER_PUBLIC_URL in $ENV_FILE."
	fi
	if [[ -n $tls_cert ]]; then
		install -d -m 0750 -o root -g innkeeper "$TLS_DIR"
		# The service reads them as the innkeeper user.
		if [[ $(realpath -- "$tls_cert") != "$TLS_DIR/panel.crt" ]]; then
			install -m 0644 -o root -g innkeeper -- "$tls_cert" "$TLS_DIR/panel.crt"
			settings_changed=true
		fi
		if [[ $(realpath -- "$tls_key") != "$TLS_DIR/panel.key" ]]; then
			install -m 0640 -o root -g innkeeper -- "$tls_key" "$TLS_DIR/panel.key"
		fi
		env_set INNKEEPER_TLS_CERT "$TLS_DIR/panel.crt"
		env_set INNKEEPER_TLS_KEY "$TLS_DIR/panel.key"
		env_set INNKEEPER_LISTEN ":$panel_port"
		say "TLS: the panel listens on port $panel_port with the certificate in $TLS_DIR."
	fi
	if [[ -n $agent_address ]]; then
		env_set INNKEEPER_AGENT_ADDRESS "$agent_address"
	elif [[ -z $(env_get INNKEEPER_AGENT_ADDRESS) && -z $(env_get INNKEEPER_PUBLIC_URL) && -n $public_ip ]]; then
		# Without it, join tokens would point other servers at localhost, or at
		# the panel's name, which may lead to a proxy.
		env_set INNKEEPER_AGENT_ADDRESS "$public_ip:$AGENT_PORT"
	fi
	local address
	address=$(env_get INNKEEPER_AGENT_ADDRESS)
	if [[ -n $address ]]; then say "Other servers join through $address."; fi
	if [[ -n $(env_get INNKEEPER_TLS_CERT) ]]; then
		open_ports "$panel_port" "$AGENT_PORT"
	else
		open_ports "$AGENT_PORT"
	fi
}

start_core() {
	step "Starting the control plane"
	run systemctl daemon-reload
	run systemctl enable innkeeper-core.service
	if fresh innkeeper-core.service "$core_began"; then wait_core; else restart_core; fi
}

# began SERVICE prints when a service was started, as a number.
began() { systemctl show --property=ExecMainStartTimestampMonotonic --value "$1" 2>/dev/null || true; }

# fresh SERVICE BEGAN succeeds if a service that was started at BEGAN runs with
# the new program and all its settings: a package restarts its own.
fresh() {
	! $settings_changed && systemctl is-active --quiet "$1" && [[ $(began "$1") != "$2" ]]
}

restart_core() {
	run systemctl restart innkeeper-core.service
	wait_core
}

wait_core() {
	local i
	for ((i = 0; i < 60; i++)); do
		if [[ -n $(ss -Hltn "sport = :$AGENT_PORT" 2>/dev/null) ]]; then
			say "innkeeper-core is running."
			return
		fi
		if ! systemctl is-active --quiet innkeeper-core.service; then break; fi
		sleep 1
	done
	printf '\ninnkeeper-core did not start. Its last log lines:\n' >&2
	journalctl -u innkeeper-core.service -n 30 --no-pager >&2 || true
	exit 1
}

start_edge() {
	step "Starting the edge"
	run systemctl daemon-reload
	run systemctl enable innkeeper-edge.service
	# Once is enough: visitors notice.
	if fresh innkeeper-edge.service "$edge_began"; then wait_edge; else restart_edge; fi
	say "innkeeper-edge is running on ports 80 and 443."
	open_ports 80 443
}

restart_edge() {
	run systemctl restart innkeeper-edge.service
	wait_edge
}

wait_edge() {
	local i
	for ((i = 0; i < 30; i++)); do
		if [[ -n $(ss -Hltn "sport = :443" 2>/dev/null) ]]; then return; fi
		if ! systemctl is-active --quiet innkeeper-edge.service; then break; fi
		sleep 1
	done
	printf '\ninnkeeper-edge did not start. Its last log lines:\n' >&2
	journalctl -u innkeeper-edge.service -n 30 --no-pager >&2 || true
	exit 1
}

# set_up succeeds if somebody has set the installation up: there are passkeys.
set_up() {
	! as innkeeper innkeeper-core setup-url >/dev/null 2>&1
}

# automatic_name prints the name that leads to this server without a domain.
automatic_name() { printf 'panel.%s.%s' "${public_ip//./-}" "$NAME_ZONE"; }

# get_certificate HOST has the edge get a certificate for the panel's name, and
# succeeds once it serves the panel there and this system trusts it. Otherwise
# it sets why. It gives up at the first refusal: Let's Encrypt allows five
# failures an hour, and an attempt can take three of them.
get_certificate() {
	local host=$1 began pid refused
	began=$(date +%s)
	curl -fsS --noproxy '*' --max-time 120 --resolve "$host:443:127.0.0.1" -o /dev/null "https://$host/healthz" 2>>"$LOG_FILE" &
	pid=$!
	while kill -0 "$pid" 2>/dev/null; do
		sleep 1
		refused=$(journalctl -u innkeeper-edge.service --since "@$began" -o cat --no-pager 2>/dev/null |
			grep -F '"msg":"could not get certificate from issuer"' | grep -F "\"identifier\":\"$host\"" | tail -n 1 || true)
		if [[ -n $refused ]]; then
			kill "$pid" 2>/dev/null || true
			wait "$pid" 2>/dev/null || true
			why=$(sed 's/.*"error":"//; s/"}$//; s/\\"/"/g; s/^HTTP [0-9]* urn:[^ ]* - //; s/ (ca=[^)]*)$//' <<<"$refused")
			printf '%s\n' "$refused" >>"$LOG_FILE"
			return 1
		fi
	done
	if wait "$pid"; then return 0; fi
	why="it did not come within two minutes; $LOG_FILE and journalctl -u innkeeper-edge may say why"
	return 1
}

# panel_address gives the panel a name of its own, which the edge serves over
# HTTPS (ADR-0030): --domain, or one of the free service. The certificate comes
# first, and only then the address: a certificate shows that the name leads here
# and that the ports are open.
address_changed=false
no_address="" # why the panel has none
panel_address() {
	[[ -z $public_url ]] || return 0
	local host=$domain have automatic=false
	have=$(env_get INNKEEPER_PUBLIC_URL)
	if [[ -z $host ]]; then
		if [[ $have == "https://panel."*".$NAME_ZONE" && -n $public_ip && $have != "https://$(automatic_name)" ]]; then
			say "The panel's name $have led to another address: this server's is $public_ip."
		elif $local_only || [[ -n $have ]] || set_up; then
			return 0
		fi
		if [[ -z $public_ip ]]; then
			no_address="This server has no public IPv4 address of its own, so it gets no name by itself."
			return 0
		fi
		host=$(automatic_name)
		automatic=true
	fi
	step "The panel's address: https://$host"
	local before
	before=$(env_get INNKEEPER_EDGE_PANEL "$EDGE_ENV_FILE")
	if [[ $have == "https://$host" && $before == "$host" ]]; then
		say "The panel has it already."
		return 0
	fi
	if $automatic; then
		say "$NAME_ZONE is a free service whose names lead to the address in them. It is not"
		say "Innkeeper's: whoever runs it could lead the name elsewhere. With a domain of"
		say "your own, run the installer again with --domain, best before you go on."
	fi
	ensure_curl
	edge_panel "$host"
	restart_edge
	say "Getting a certificate. This can take a minute."
	local why=""
	if ! get_certificate "$host"; then
		edge_panel "$before"
		restart_edge
		no_address="There is no certificate for $host: ${why%.}. Let's Encrypt must reach this server on ports 80 and 443: look at your provider's firewall too."
		say "$no_address"
		return 0
	fi
	env_set INNKEEPER_PUBLIC_URL "https://$host"
	local key
	for key in INNKEEPER_TLS_CERT INNKEEPER_TLS_KEY INNKEEPER_LISTEN; do
		# From when the panel had a certificate of its own.
		if [[ -n $(env_get "$key") ]]; then env_set "$key" ""; fi
	done
	address_changed=true
	restart_core
}

# print_owner_link prints a link that makes a passkey for a new address.
print_owner_link() {
	local link
	link=$(as innkeeper innkeeper-core recovery-url --owner 2>>"$LOG_FILE") || die "cannot make a link for the owner; see $LOG_FILE"
	say "Passkeys belong to an address, and the panel has a new one. Open this link to"
	say "make a passkey there. It is the first owner's, and works once, within an hour:"
	say ""
	say "  $link"
	say ""
	say "For everybody else, make such a link on this server:"
	say ""
	say "  sudo -u innkeeper innkeeper-core recovery-url --email ADDRESS"
}

join_local_agent() {
	step "Joining this server's agent"
	if [[ -f $AGENT_DIR/node.json ]]; then
		say "This server's agent has already joined; it was upgraded."
		return
	fi
	# Over loopback, so the join works before DNS points at this server. The
	# token is a secret: it goes through a pipe, never an argument or the log.
	local token
	token=$(as innkeeper innkeeper-core join-token --roles all --agent-address "127.0.0.1:$AGENT_PORT" 2>>"$LOG_FILE") ||
		die "cannot make a join token for this server; see $LOG_FILE"
	printf '%s\n' "$token" | innkeeperd join - || die "this server's agent could not join"
}

apply_config() {
	[[ -n $config_file ]] || return 0
	step "Setup answers from $config_file"
	# Copies that the innkeeper user can read, removed afterwards.
	local dir
	dir=$(mktemp -d)
	temporary+=("$dir")
	chgrp innkeeper "$dir"
	chmod 0750 "$dir"
	install -m 0640 -o root -g innkeeper -- "$config_file" "$dir/setup.yaml"
	local args=(--file "$dir/setup.yaml")
	if [[ -n $s3_secret_file ]]; then
		install -m 0640 -o root -g innkeeper -- "$s3_secret_file" "$dir/s3-secret"
		args+=(--s3-secret-file "$dir/s3-secret")
	fi
	if [[ -n $ai_key_file ]]; then
		install -m 0640 -o root -g innkeeper -- "$ai_key_file" "$dir/ai-key"
		args+=(--ai-key-file "$dir/ai-key")
	fi
	if [[ -n $smtp_password_file ]]; then
		install -m 0640 -o root -g innkeeper -- "$smtp_password_file" "$dir/smtp-password"
		args+=(--smtp-password-file "$dir/smtp-password")
	fi
	as innkeeper innkeeper-core setup-answers "${args[@]}" ||
		die "the setup answers were not stored; fix $config_file and run the installer again"
}

print_setup_link() {
	step "Setup"
	local base err link status=0
	base=$(env_get INNKEEPER_PUBLIC_URL)
	base=${base:-http://localhost:$DEFAULT_PANEL_PORT}
	err=$(mktemp)
	temporary+=("$err")
	link=$(as innkeeper innkeeper-core setup-url 2>"$err") || status=$?
	if ((status != 0)); then
		if grep -q "already has an administrator" "$err"; then
			if $address_changed; then
				print_owner_link
			else
				say "Setup is done. Sign in at $base/"
				[[ -z $no_address ]] || say "$no_address"
			fi
			return
		fi
		cat "$err" >&2
		die "cannot make a setup link"
	fi
	say "Open this link to create the first administrator. It works once, within a day:"
	say ""
	say "  $link"
	say ""
	if command -v qrencode >/dev/null 2>&1; then
		qrencode -t ANSIUTF8 -- "$link"
	fi
	if [[ $base != http://localhost* ]]; then
		[[ -z $no_address ]] || say "$no_address"
	else
		cat <<EOF
The panel has no address: it listens on this server's 127.0.0.1:$DEFAULT_PANEL_PORT only.
${no_address:+$no_address
}To open the link from your computer, make a tunnel first, then open the link there:

  ssh -L $DEFAULT_PANEL_PORT:localhost:$DEFAULT_PANEL_PORT root@${public_ip:-this-server}

Passkeys made on localhost do not work under a name later. To give the panel an
address from the start, run the installer again with --domain, such as
--domain panel.example.com, before you open the link.
EOF
	fi
}

# restore_core puts Innkeeper back from its backup, instead of setting it up.
restore_core() {
	step "Putting Innkeeper back from its backup"
	local args=(--kit "$restore_kit" --detach)
	if [[ -n $backups_at ]]; then args+=(--repository "$backups_at"); fi
	if [[ -n $s3_access_key ]]; then args+=(--s3-access-key "$s3_access_key"); fi
	if [[ -n $s3_secret_file ]]; then args+=(--s3-secret-file "$s3_secret_file"); fi
	if [[ -n $tls_cert ]]; then args+=(--panel-cert "$tls_cert" --panel-key "$tls_key"); fi
	if $yes; then args+=(--yes); fi
	innkeeper-core restore "${args[@]}" ||
		die "Innkeeper was not put back. It is installed: once that is mended, run this again, or \"innkeeper-core restore --kit $restore_kit\""
	local ports=("$AGENT_PORT") listen
	listen=$(env_get INNKEEPER_LISTEN)
	if [[ -n $(env_get INNKEEPER_TLS_CERT) ]]; then ports+=("${listen##*:}"); fi
	step "Firewall"
	open_ports "${ports[@]}"
	start_edge
	panel_address
	step "The projects"
	innkeeper-core restore --follow
	if $address_changed; then
		step "The panel's new address"
		print_owner_link
	elif [[ -n $no_address ]]; then
		step "The panel's address"
		say "$no_address"
		say "Once that is mended, run the installer again${domain:+ with --domain $domain}."
	fi
}

core_began="" edge_began="" # when they were started before
install_main() {
	install_postgres
	core_began=$(began innkeeper-core.service)
	edge_began=$(began innkeeper-edge.service)
	install_packages innkeeper-agent innkeeper-edge innkeeper
	if [[ -n $restore_kit ]]; then
		restore_core
		return
	fi
	configure_core
	start_core
	start_edge
	panel_address
	join_local_agent
	apply_config
	print_setup_link
}

install_join() {
	if systemctl is-enabled --quiet innkeeper-core.service 2>/dev/null ||
		systemctl is-active --quiet innkeeper-core.service 2>/dev/null; then
		step "Stopping the control plane on this server"
		run systemctl disable --now innkeeper-core.service
		say "Stopped innkeeper-core: this server is a secondary server now."
		say "Its data stays; remove the innkeeper package and its database if you do not need them."
	fi
	install_packages innkeeper-agent
	step "Joining the installation"
	# The checks stopped a server that joined another installation, unless
	# --force; one that joined its own control plane leaves it.
	local args=()
	if [[ -n $joined_address ]]; then args+=(--force); fi
	printf '%s\n' "$join_token" | innkeeperd join "${args[@]}" - || die "this server could not join"
	say "Done. The server appears on the Servers page of the main installation."
}

main() {
	parse_args "$@"
	printf 'Innkeeper installer\n\n'
	preflight
	if $check_only; then
		((failures == 0)) || exit 1
		exit 0
	fi
	((failures == 0)) || die "fix the failures above, then run the installer again"

	touch "$LOG_FILE"
	chmod 0600 "$LOG_FILE"
	printf '\nInnkeeper installer, %s, mode %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$mode" >>"$LOG_FILE"
	case $mode in
	main) install_main ;;
	join) install_join ;;
	agent)
		install_packages innkeeper-agent
		say "Upgraded the agent; it stays joined to $joined_address."
		;;
	esac
	printf '\nThe log of this install is in %s.\n' "$LOG_FILE"
}

main "$@"
