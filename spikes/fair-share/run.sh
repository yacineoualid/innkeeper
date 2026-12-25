#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# What the kernel, the databases and the network offer for a fair share
# (ADR-0035). On a test server as root, never on one with data:
#
#   run.sh db|memory|disk|network
#
# ika takes all it can get, ikb is the neighbour whose times are taken.
set -euo pipefail
export LC_ALL=C.UTF-8 DEBIAN_FRONTEND=noninteractive
here=$(cd "$(dirname "$0")" && pwd)
. /etc/os-release
a=199981 b=199982 seconds=${PROBE_SECONDS:-8}
say() { printf '\n== %s\n' "$*"; }
row() { printf '%-52s ' "$1"; }

packages() {
	if command -v dnf >/dev/null; then dnf install -yq "$@" >/dev/null 2>&1; else
		apt-get update -q >/dev/null
		apt-get install -yq --no-install-recommends "$@" >/dev/null 2>&1
	fi
}
rhel() { command -v dnf >/dev/null; }

people() {
	for u in "ika $a" "ikb $b"; do
		read -r name uid <<<"$u"
		id "$name" >/dev/null 2>&1 || { groupadd -g "$uid" "$name"; useradd -u "$uid" -g "$uid" -m "$name"; }
		limits "$uid"
	done
}
# limits UID [LINE...]: a project's slice as the agent makes it, and more
limits() {
	local d=/etc/systemd/system/user-$1.slice.d
	mkdir -p "$d"
	{
		printf '[Slice]\nCPUQuota=100%%\nMemoryHigh=966367641\nMemoryMax=1073741824\nMemorySwapMax=0\nTasksMax=100\n'
		printf '%s\n' "${@:2}"
	} >"$d/50-innkeeper.conf"
	systemctl daemon-reload
}
# as NAME UNIT COMMAND...: runs in the project's slice, in the background
as() {
	local uid
	uid=$(id -u "$1")
	systemd-run --quiet --collect --unit="$2" --slice="user-$uid.slice" --uid="$uid" --gid="$uid" --working-directory="/home/$1" "${@:3}"
}
quiet() { systemctl stop "$@" 2>/dev/null || true; }
probe() { systemd-run --quiet --collect --pipe --wait --slice="user-$b.slice" --uid=$b --gid=$b --working-directory=/home/ikb python3 /opt/fair/probe.py "$@" 2>&1; }

databases() {
	if rhel; then
		dnf module enable -yq mariadb:10.11 postgresql:16 >/dev/null 2>&1
		packages mariadb-server postgresql-server python3-PyMySQL python3-psycopg2
		[[ -e /var/lib/pgsql/data/PG_VERSION ]] || postgresql-setup --initdb >/dev/null
		sed -i '1i host all all 127.0.0.1/32 scram-sha-256' /var/lib/pgsql/data/pg_hba.conf
		sed -i '1i local all postgres trust' /var/lib/pgsql/data/pg_hba.conf
		grep -q "^password_encryption" /var/lib/pgsql/data/postgresql.conf || echo "password_encryption = scram-sha-256" >>/var/lib/pgsql/data/postgresql.conf
		pg=postgresql.service
	else
		packages mariadb-server postgresql python3-pymysql python3-psycopg2
		sed -i '1i local all postgres trust' /etc/postgresql/16/main/pg_hba.conf
		pg=postgresql@16-main.service
	fi
	systemctl restart mariadb "$pg"
	for u in ika ikb; do
		mariadb -e "CREATE DATABASE IF NOT EXISTS $u; CREATE USER IF NOT EXISTS $u@localhost IDENTIFIED BY 'x'; GRANT ALL ON $u.* TO $u@localhost;
			CREATE TABLE IF NOT EXISTS $u.t (id INT PRIMARY KEY, v INT NOT NULL) SELECT seq AS id, seq * 7 % 20011 AS v FROM mysql.seq_1_to_20000"
		psql -qU postgres -h /var/run/postgresql -c "CREATE ROLE $u LOGIN PASSWORD 'x'" -c "CREATE DATABASE $u OWNER $u"
		psql -qU postgres -h /var/run/postgresql -d "$u" -c "CREATE TABLE t AS SELECT g AS id, g * 7 % 20011 AS v FROM generate_series(1, 20000) g" -c "ALTER TABLE t ADD PRIMARY KEY (id), OWNER TO $u" -c "ANALYZE t"
	done
	# Without a wish about the processor, systemd does not give a service a share
	# of its own, and nothing below it can have one.
	for u in mariadb.service "$pg"; do
		mkdir -p "/etc/systemd/system/$u.d"; printf '[Service]\nCPUWeight=100\n' >"/etc/systemd/system/$u.d/50-share.conf"
	done
	before=$(systemctl show -P MainPID mariadb); systemctl daemon-reload
	[[ $(systemctl show -P MainPID mariadb) == "$before" ]] && echo "the services run on, with: $(cat "/sys/fs/cgroup$(systemctl show -P ControlGroup mariadb)/cgroup.controllers")"
	mariadb --version | cut -c1-60
	psql --version
}

db() {
	databases
	for kind in mysql pg; do
		unit=mariadb.service
		[[ $kind == mysql ]] || unit=$pg
		say "$kind"
		row "alone, asks"; probe $kind "$seconds"
		row "alone, writes"; probe $kind "$seconds" write

		as ika noise-ika python3 /opt/fair/noise.py $kind 16 read; sleep 3
		row "A asks 16 long questions at once: B asks"; probe $kind "$seconds"
		row "  B writes"; probe $kind "$seconds" write
		quiet noise-ika; enough $kind

		if [[ $kind == mysql ]]; then mariadb -e "GRANT USAGE ON *.* TO ika@localhost WITH MAX_USER_CONNECTIONS 4"; else psql -qU postgres -h /var/run/postgresql -c "ALTER ROLE ika CONNECTION LIMIT 4"; fi
		as ika noise-ika python3 /opt/fair/noise.py $kind 16 read; sleep 3
		row "A may have 4 connections: B asks"; probe $kind "$seconds"
		quiet noise-ika; enough $kind
		if [[ $kind == mysql ]]; then mariadb -e "GRANT USAGE ON *.* TO ika@localhost WITH MAX_USER_CONNECTIONS 0"; else psql -qU postgres -h /var/run/postgresql -c "ALTER ROLE ika CONNECTION LIMIT -1"; fi

		for share in "100 max" "10 max" "100 100"; do
			read -r weight most <<<"$share"
			systemd-run --quiet --collect --unit=share python3 -u /opt/fair/share.py $kind "$unit" "$weight" "$most"; sleep 1
			as ika noise-ika python3 /opt/fair/noise.py $kind 16 read; sleep 3
			row "A's in a group, weight $weight, at most $most %: B asks"; probe $kind "$seconds"
			row "  B writes"; probe $kind "$seconds" write
			quiet noise-ika; enough $kind; quiet share
		done
		journalctl -u share --no-pager -o cat | grep -v "^ready\|Started\|Stopp\|Deact\|Consumed" | sort | uniq -c | sort -rn | head -4

		as ika noise-ika python3 /opt/fair/noise.py $kind 4 write; sleep 3
		row "A changes all rows, 4 at once: B writes"; probe $kind "$seconds" write
		quiet noise-ika; enough $kind
		systemd-run --quiet --collect --unit=share python3 -u /opt/fair/share.py $kind "$unit" 100 100; sleep 1
		as ika noise-ika python3 /opt/fair/noise.py $kind 4 write; sleep 3
		row "  in a group, at most 100 %: B writes"; probe $kind "$seconds" write
		row "  B asks"; probe $kind "$seconds"
		quiet noise-ika; enough $kind; quiet share

		g=/sys/fs/cgroup$(systemctl show -P ControlGroup "$unit")/ik-ika
		systemctl daemon-reload; [[ -d $g ]] && echo "the group is there after a daemon-reload: $(cat "$g/cgroup.type"), $(cat "$g/cpu.weight")"
		systemctl restart "$unit" && echo "$unit starts again: $(systemctl is-active "$unit")"
		[[ -d $g ]] || echo "and the group is gone with the restart"
	done
	say "SELinux"; { getenforce && ausearch -m avc -ts boot 2>/dev/null | grep -c denied; } 2>/dev/null || true
}
# enough KIND: ends what ika's questions still do
enough() {
	if [[ $1 == mysql ]]; then
		mariadb -N -e "SELECT CONCAT('KILL ', ID, ';') FROM information_schema.PROCESSLIST WHERE USER = 'ika'" | mariadb -f 2>/dev/null || true
	else
		psql -qAtU postgres -h /var/run/postgresql -c "SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity WHERE usename = 'ika'" >/dev/null
	fi
	sleep 2
}

memory() {
	databases
	free -m | sed -n 1,2p
	printf '[mariadb]\ninnodb_buffer_pool_size = 900M\n' >"$(rhel && echo /etc/my.cnf.d/z.cnf || echo /etc/mysql/mariadb.conf.d/99-z.cnf)"
	systemctl restart mariadb
	mariadb -e "CREATE TABLE ikb.big (id INT PRIMARY KEY, x CHAR(200) NOT NULL) SELECT seq AS id, REPEAT('x', 200) AS x FROM mysql.seq_1_to_2500000; SELECT COUNT(*) FROM ikb.big WHERE x LIKE '%y'" >/dev/null
	cat >/opt/fair/hog.py <<-'P'
		import time
		keep = []
		for i in range(220):
		    keep.append(bytearray(b"x" * (4 << 20)))
		    time.sleep(0.01)
		time.sleep(3600)
	P
	for i in 1 2 3 4 5; do
		uid=$((199990 + i))
		id "ikm$i" >/dev/null 2>&1 || { groupadd -g $uid "ikm$i"; useradd -u $uid -g $uid -m "ikm$i"; }
		limits $uid
	done
	row "alone"; probe mysql "$seconds"
	for cap in none 1536; do
		if [[ $cap == none ]]; then say "five projects of 1 GiB each use 880 MiB, on $(free -m | awk '/Mem/{print $2}') MiB"; else
			most=$(($(free -m | awk '/Mem/{print $2}') - cap))
			mkdir -p /etc/systemd/system/user.slice.d; printf '[Slice]\nMemoryMax=%sM\n' $most >/etc/systemd/system/user.slice.d/50-innkeeper.conf; systemctl daemon-reload
			say "the same, and all projects together may have $most MiB"
		fi
		since=$(date '+%F %T'); pid=$(systemctl show -P MainPID mariadb)
		for i in 1 2 3 4 5; do
			systemd-run --quiet --collect --unit="hog$i" --slice="user-$((199990 + i)).slice" --uid=$((199990 + i)) -p Restart=always -p RestartSec=1 python3 /opt/fair/hog.py
		done
		sleep 8
		row "B asks"; probe mysql 20
		for i in 1 2 3 4 5; do quiet "hog$i"; done
		journalctl -k --since "$since" --no-pager -o cat | grep -oE "Killed process [0-9]+ \([^)]*\)" | sed 's/[0-9]\+ //' | sort | uniq -c || echo "nothing was killed"
		if [[ $(systemctl show -P MainPID mariadb) == "$pid" ]]; then echo "MariaDB ran on"; else echo "MariaDB WAS KILLED: $(systemctl is-active mariadb)"; systemctl start mariadb; fi
		systemctl is-active "$pg"
		sleep 3
	done
}

disk() {
	packages fio
	databases
	dev=$(findmnt -no SOURCE -T /home); echo "$dev $(findmnt -no FSTYPE -T /home)"; lsblk -dno NAME,ROTA,SCHED
	cat >/opt/fair/a.fio <<-'F'
		[global]
		directory=/home/ika
		time_based
		runtime=3600
		size=512M
	F
	jobs_read="--name=r --rw=randread --bs=4k --direct=1 --ioengine=libaio --iodepth=64 --numjobs=4"
	jobs_sync="--name=s --rw=randwrite --bs=4k --fsync=1 --ioengine=psync --numjobs=8"
	jobs_flood="--name=w --rw=write --bs=1M --ioengine=psync --numjobs=2"
	row "alone, a file written and synced"; probe disk "$seconds"
	row "alone, MariaDB writes"; probe mysql "$seconds" write
	for how in none limits weight; do
		case $how in
		none) say "no limits on the disk" ;;
		limits) say "at most 1024 reads and writes a second, and 50 MB"; limits $a "IOReadIOPSMax=/home 1024" "IOWriteIOPSMax=/home 1024" "IOReadBandwidthMax=/home 50M" "IOWriteBandwidthMax=/home 50M" ;;
		weight)
			limits $a "IOWeight=10"
			majmin=$(lsblk -dno MAJ:MIN "/dev/$(lsblk -no PKNAME "$(findmnt -no SOURCE -T /home)" | head -1)" | tr -d ' ')
			echo "$majmin enable=1 ctrl=auto" >/sys/fs/cgroup/io.cost.qos 2>/dev/null || { echo "no io.cost here"; continue; }
			say "no limits, a weight of 10 to 100 with io.cost: $(cat /sys/fs/cgroup/io.cost.qos)"
			;;
		esac
		for job in "reads:$jobs_read" "small synced writes:$jobs_sync" "one big write:$jobs_flood"; do
			# shellcheck disable=SC2086
			as ika noise-ika fio --directory=/home/ika --time_based --runtime=3600 --size=256M --group_reporting ${job#*:}; sleep 6
			row "A: ${job%%:*}: B's file"; probe disk "$seconds"
			row "  B's MariaDB write"; probe mysql "$seconds" write
			quiet noise-ika; sleep 1; sync
		done
		cat "/sys/fs/cgroup/user.slice/user-$a.slice/io.stat" 2>/dev/null | cut -c1-120 | head -3 || true
	done
}

network() {
	if rhel; then
		packages iperf3 nftables iproute-tc podman passt
		packages "kernel-modules-extra-$(uname -r)" || true # it has sch_netem
	else
		packages iperf3 nftables iproute2 podman uidmap slirp4netns passt crun
	fi
	nft --version
	ip netns add world; ip link add out0 type veth peer name in0 netns world
	ip addr add 10.9.9.1/24 dev out0; ip link set out0 up
	ip -n world addr add 10.9.9.2/24 dev in0; ip -n world link set in0 up; ip -n world link set lo up
	if ip netns exec world tc qdisc add dev in0 root netem delay 20ms limit 100000 2>/dev/null; then echo "20 ms away"; else echo "no netem on this kernel"; fi
	systemd-run --quiet --collect --unit=sink ip netns exec world iperf3 -s
	systemd-run --quiet --collect --unit=mail ip netns exec world python3 -c 'import socket
s = socket.create_server(("10.9.9.2", 25))
while True: s.accept()[0].sendall(b"220 hello\r\n")'
	sleep 1
	speed() { as_wait ika iperf3 -c 10.9.9.2 -t 6 -O 2 -P "$1" -J 2>&1 | python3 -c 'import json,sys; t = sys.stdin.read(); d = json.JSONDecoder().raw_decode(t[t.index("{"):])[0]; e = d.get("end", {}); print("%.0f Mbit/s, %d sent again" % (e["sum_received"]["bits_per_second"] / 1e6, e["sum_sent"].get("retransmits", 0)) if "sum_received" in e else d.get("error", "failed"))'; }
	as_wait() { local uid; uid=$(id -u "$1"); systemd-run --quiet --collect --pipe --wait --slice="user-$uid.slice" --uid="$uid" --gid="$uid" --working-directory="/home/$1" "${@:2}"; }
	hello='import socket
try:
    print(socket.create_connection(("10.9.9.2", 25), 3).recv(20))
except OSError as e:
    print(e)'
	row "no limit, one connection"; speed 1
	say "nftables: a limit for each project, what is above it is dropped"
	nft -f - <<-N
		table inet ikt {
			limit l$a { rate over 12500 kbytes/second burst 4 mbytes; }
			map speed { type uid : limit; elements = { $a : "l$a" }; }
			set closed { type uid; elements = { $a }; }
			set starts { type uid; flags dynamic; timeout 1m; }
			chain out {
				type filter hook output priority 0; policy accept;
				oifname "lo" accept
				meta skuid @closed tcp dport 25 reject with tcp reset
				limit name meta skuid map @speed drop
			}
		}
	N
	row "100 Mbit/s, one connection"; speed 1
	row "100 Mbit/s, eight"; speed 8
	row "port 25 for ika"; as_wait ika python3 -c "$hello"
	row "port 25 for ikb"; as_wait ikb python3 -c "$hello"
	usermod --add-subuids 1000000000-1000065535 --add-subgids 1000000000-1000065535 ika
	loginctl enable-linger ika 2>/dev/null || true; sleep 2
	image=public.ecr.aws/docker/library/alpine:3.20
	row "port 25 from a container of ika's"
	(cd /home/ika && setpriv --reuid $a --regid $a --init-groups env HOME=/home/ika XDG_RUNTIME_DIR=/run/user/$a podman --cgroup-manager=cgroupfs run --rm "$image" sh -c 'nc -w 3 10.9.9.2 25 </dev/null; echo "ended $?"' 2>&1 | tail -n 2 | cut -c1-300 | tr '\n' ' '); echo
	nft delete rule inet ikt out handle "$(nft -a list chain inet ikt out | awk '/dport 25/{print $NF}')"
	row "  and once it is open"
	(cd /home/ika && setpriv --reuid $a --regid $a --init-groups env HOME=/home/ika XDG_RUNTIME_DIR=/run/user/$a podman --cgroup-manager=cgroupfs run --rm "$image" sh -c 'nc -w 3 10.9.9.2 25 </dev/null; echo "ended $?"' 2>&1 | tail -n 2 | cut -c1-300 | tr '\n' ' '); echo
	say "new connections: at most 100 a second"
	nft add rule inet ikt out ct state new add @starts "{ meta skuid limit rate over 100/second burst 200 packets }" drop
	many='import socket, time
ok, end = 0, time.monotonic() + 5
while time.monotonic() < end:
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    try:
        s.sendto(b"x", ("10.9.9.2", 1000 + ok % 50000)); ok += 1
    except OSError:
        pass
    s.close()
print(ok, "packets to as many ports sent in 5 seconds")'
	before=$(ip -n world -s -j link show in0 | python3 -c 'import json,sys; print(json.load(sys.stdin)[0]["stats64"]["rx"]["packets"])')
	row "ika"; as_wait ika python3 -c "$many"
	after=$(ip -n world -s -j link show in0 | python3 -c 'import json,sys; print(json.load(sys.stdin)[0]["stats64"]["rx"]["packets"])')
	echo "arrived: $((after - before))"
	nft delete table inet ikt
	say "tc: a queue for each project"
	tc qdisc add dev out0 root handle 1: htb default 1 && tc class add dev out0 parent 1: classid 1:1 htb rate 10gbit && tc class add dev out0 parent 1: classid 1:10 htb rate 100mbit && tc qdisc add dev out0 parent 1:10 fq_codel
	nft -f - <<-N
		table inet ikt {
			chain out { type route hook output priority 0; policy accept; meta skuid $a meta priority set 1:10; }
		}
	N
	row "100 Mbit/s, one connection"; speed 1
	row "100 Mbit/s, eight"; speed 8
	nft delete table inet ikt; ip netns del world
}

mkdir -p /opt/fair; cp "$here"/*.py /opt/fair/; chmod -R a+rX /opt/fair
echo "$PRETTY_NAME, $(uname -r), $(nproc) processors, systemd $(systemctl --version | head -1 | cut -d' ' -f2)"
people
"$1"
