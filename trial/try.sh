#!/bin/bash
# On a new AlmaLinux 9 as root: what a transient unit makes of SELinuxContext=,
# and how GitHub's API answers from here.
set -u
. /etc/os-release; echo "$PRETTY_NAME, systemd $(systemctl --version | head -1), SELinux $(getenforce)"
for ctx in "-system_u:system_r:unconfined_service_t:s0" "system_u:system_r:unconfined_service_t:s0"; do
	echo "== SELinuxContext=$ctx"
	systemd-run -q --wait -p "SELinuxContext=$ctx" -p Type=oneshot -u "try-$RANDOM" /bin/sh -c 'id -Z >/tmp/ctx; true'
	echo "exit $?: $(cat /tmp/ctx 2>&1)"; rm -f /tmp/ctx
done
echo "== as a unit's file"
printf '[Service]\nType=oneshot\nSELinuxContext=-system_u:system_r:unconfined_service_t:s0\nExecStart=/bin/sh -c "id -Z >/tmp/ctx"\n' >/run/systemd/system/try-file.service
systemctl daemon-reload; systemctl start try-file; echo "exit $?: $(cat /tmp/ctx 2>&1)"
echo "== GitHub's API"
for i in $(seq 1 6); do
	printf '%s ' "$(curl -sS -o /dev/null -w '%{http_code}/%{remote_ip}/%{ssl_verify_result}' --max-time 10 https://api.github.com/repos/laravel/laravel/zipball/06d016a364a37430eec9cbc52209adce3d7667ce 2>&1 | tail -c 90)"
	sleep 2
done
echo; getent ahosts api.github.com | head -4; getent ahosts codeload.github.com | head -2
openssl s_client -connect api.github.com:443 -servername api.github.com </dev/null 2>/dev/null | grep -E "issuer|Verification" || true
cat /etc/resolv.conf; resolvectl status 2>/dev/null | head -20; true
