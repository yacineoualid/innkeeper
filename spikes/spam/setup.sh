#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Installs Rspamd on a new Ubuntu 24.04 or AlmaLinux 9, as small as Innkeeper needs
# it: one process that does all the work, sockets in place of ports, and a Redis of
# its own. Run it as root, never on a server with data. DNS_SERVER is who answers
# Rspamd's questions, 127.0.0.53 unless you say otherwise.
set -euo pipefail

if command -v apt-get >/dev/null; then
	curl -fsS https://rspamd.com/apt-stable/gpg.key | gpg --dearmor --yes -o /etc/apt/keyrings/rspamd.gpg
	cat >/etc/apt/sources.list.d/rspamd.sources <<-Q
		Types: deb
		URIs: https://rspamd.com/apt-stable/
		Suites: noble
		Components: main
		Signed-By: /etc/apt/keyrings/rspamd.gpg
	Q
	apt-get update -q
	DEBIAN_FRONTEND=noninteractive apt-get install -yq --no-install-recommends rspamd redis-server
	systemctl disable --now redis-server
else
	dnf install -yq epel-release # libraries that Rspamd's makers do not have
	curl -fsS https://rspamd.com/rpm/rspamd.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-rspamd
	cat >/etc/yum.repos.d/rspamd.repo <<-Q
		[rspamd]
		name=Rspamd
		baseurl=https://rspamd.com/rpm-stable/centos-9/\$basearch/
		gpgcheck=1
		gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-rspamd
	Q
	dnf install -yq --setopt=install_weak_deps=False rspamd redis
fi

mkdir -p /etc/rspamd/local.d /etc/rspamd/override.d
cat >/etc/spike-redis.conf <<-C
	port 0
	unixsocket /run/spike-redis/redis.sock
	unixsocketperm 700
	dir /var/lib/spike-redis
	maxmemory 64mb
	maxmemory-policy volatile-ttl
	save 900 1
C
systemd-run --quiet --unit=spike-redis --uid=_rspamd --property=RuntimeDirectory=spike-redis --property=StateDirectory=spike-redis \
	"$(command -v redis-server)" /etc/spike-redis.conf
echo 'servers = "/run/spike-redis/redis.sock";' >/etc/rspamd/local.d/redis.conf
for w in normal proxy fuzzy; do echo 'enabled = false;' >"/etc/rspamd/local.d/worker-$w.inc"; done
echo 'bind_socket = "/run/rspamd/controller.sock mode=0660 owner=_rspamd group=_rspamd"; count = 1;' >/etc/rspamd/override.d/worker-controller.inc
echo 'enabled = false;' >/etc/rspamd/local.d/greylist.conf
echo "dns { nameserver = [\"${DNS_SERVER:-127.0.0.53}:53:1\"]; }" >/etc/rspamd/local.d/options.inc
rspamadm configtest
systemctl restart rspamd
