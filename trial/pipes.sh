#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# A trial: may a service hand systemd its pipes, with SELinux?
set -uo pipefail
semodule -DB # show what is denied silently
seen() {
	sleep 1
	tail -n +$(($1 + 1)) /var/log/audit/audit.log | grep 'avc:' | grep -v 'comm="\(sshd\|ausearch\)' |
		sed 's/.*avc: *//; s/pid=[0-9]* //; s/ino=[0-9]* //; s/path="[^"]*" //' | sort | uniq -c | head -20
}
# nested COMMAND: as the agent does it, from a service in its domain
nested() {
	local from
	from=$(wc -l </var/log/audit/audit.log)
	systemd-run --quiet --wait --collect -p SELinuxContext=system_u:system_r:unconfined_service_t:s0 -p StandardOutput=file:/tmp/ik-out -p StandardError=file:/tmp/ik-out /usr/bin/bash -c "$1"
	echo "exit $?: $(tr '\n' ' ' </tmp/ik-out)"
	rm -f /tmp/ik-out
	seen "$from"
}
for mode in 1 0; do
	setenforce $mode
	printf '\n== pipes, SELinux %s\n' "$(getenforce)"
	nested 'systemd-run --quiet --pipe --wait --collect /usr/bin/echo hello 2>&1 </dev/null | cat'
	printf '\n== a pipe as input too, SELinux %s\n' "$(getenforce)"
	nested 'echo hello | systemd-run --quiet --pipe --wait --collect /usr/bin/cat 2>&1 | cat'
done
setenforce 1
printf '\n== what the policy allows\n'
dnf install -y -q setools-console >/dev/null 2>&1
sesearch -A -s init_t -t unconfined_service_t -c fifo_file
sesearch -A -s init_t -t unconfined_service_t -c fd
sesearch -A -s init_t -t unconfined_service_t -c unix_stream_socket
sesearch -A -s init_t -t container_runtime_t -c fifo_file
sesearch -A -s container_runtime_t -t unconfined_service_t -c fifo_file
sesearch -A -s container_runtime_t -t unconfined_service_t -c fd
printf '(allow init_t unconfined_service_t (fifo_file (read write getattr append)))\n' >/tmp/ik-trial.cil
semodule -i /tmp/ik-trial.cil
printf '\n== with a rule\n'
nested 'systemd-run --quiet --pipe --wait --collect /usr/bin/echo hello 2>&1 </dev/null | cat'
nested 'echo hello | systemd-run --quiet --pipe --wait --collect /usr/bin/cat 2>&1 | cat'
