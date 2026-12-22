#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Checks an account's web apps, workers and scheduled jobs on the server
# (ADR-0025), for the browser test of the server checks (docs/testing.md);
# account.sh runs it. Run it as root:
#
#   process.sh process-files NAME UID
#       write the checks' programs, as the account, to ~/apps/check
#   process.sh process NAME UID PROC PORT DOMAIN PATH_URL SECRET
#       the Node.js app PROC, built: its service and sandbox, its secret kept
#       from other users, served over HTTPS on DOMAIN and at PATH_URL, with a
#       WebSocket, and started again after a crash
#   process.sh process-health NAME UID ok|bad
#       make the Node.js app's health check pass or fail
#   process.sh process-attacks NAME UID PROC PORT DOMAIN OPEN_PORT SECRET OTHER OTHER_UID
#       OTHER against the account's apps: connecting to their ports
#       (OPEN_PORT's app listens on every address), reading the secret,
#       stopping the app, and taking its port when it crashes, again and again
#   process.sh process-gone NAME UID
#       nothing of the account's processes is left
#
# Each check prints "ok" or "FAIL" with what it found; the script exits 1
# when any fails.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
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
	sed -n '8,22p' "$0" >&2
	exit 2
}

[[ $EUID -eq 0 ]] || {
	echo "process.sh: run me as root" >&2
	exit 2
}
(($# >= 3)) || usage
action=$1 name=$2 uid=$3
[[ $name =~ ^[a-z][a-z0-9]*$ && $uid =~ ^[0-9]+$ ]] || usage
app=/home/$name/apps/check

# as_uid UID CMD...: run a command as an account, outside its cage, as a
# program that got out of it would.
as_uid() {
	local id=$1
	shift
	(cd / && exec setpriv --reuid="$id" --regid="$id" --clear-groups env -i PATH=/usr/bin:/bin "$@")
}

# get URL [CURL ARGS...]: fetch, trusting Pebble's root; the answer's status
# is on a line of its own after the body.
get() {
	local url=$1
	shift
	curl -sS --noproxy '*' --cacert "$pebble_root" --max-time 10 -w '\n%{http_code}\n' "$@" "$url" 2>&1 || true
}

# write_files: the programs. None needs a package from npm or PyPI.
write_files() {
	as_uid "$uid" mkdir -p "$app"
	as_uid "$uid" tee "$app/server.js" >/dev/null <<-'JS'
		const http = require("http"), crypto = require("crypto"), fs = require("fs");
		const page = fs.existsSync("dist/page.txt") ? fs.readFileSync("dist/page.txt", "utf8") : "not built";
		const readable = (f) => { try { fs.readFileSync(f); return "readable"; } catch { return "refused"; } };
		const server = http.createServer((req, res) => {
		  const path = req.url.replace(/^\/api/, "");
		  // As frameworks that refuse unknown hosts do.
		  const known = /\.innkeeper\.test$/.test(req.headers.host || "");
		  if (path === "/healthz") {
		    res.statusCode = !known ? 400 : fs.existsSync("unhealthy") ? 500 : 200;
		    return res.end();
		  }
		  if (path === "/crash") return res.end("crashing", () => process.exit(3));
		  if (path === "/about") {
		    const secret = crypto.createHash("sha256").update(process.env.CHECK_SECRET || "").digest("hex");
		    return res.end([`uid=${process.getuid()}`, `homes=${fs.readdirSync("/home")}`, `shadow=${readable("/etc/shadow")}`,
		      `node=${process.version}`, `secret=${secret}`, `pids=${fs.readdirSync("/proc").filter((p) => /^\d+$/.test(p)).length}`].join("\n"));
		  }
		  res.end(`${page} at ${req.url}`);
		});
		// A WebSocket that echoes one short text frame.
		server.on("upgrade", (req, socket) => {
		  const accept = crypto.createHash("sha1").update(req.headers["sec-websocket-key"] + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11").digest("base64");
		  socket.write(`HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ${accept}\r\n\r\n`);
		  socket.on("error", () => {});
		  socket.on("data", (d) => {
		    if ((d[0] & 15) !== 1) return socket.end();
		    const mask = d.subarray(2, 6), text = "echo " + Buffer.from(d.subarray(6, 6 + (d[1] & 127)).map((b, i) => b ^ mask[i % 4]));
		    socket.write(Buffer.concat([Buffer.from([0x81, text.length]), Buffer.from(text)]));
		  });
		});
		server.listen(process.env.PORT, process.env.HOST, () => console.log(`listening on ${process.env.HOST}:${process.env.PORT}`));
	JS
	as_uid "$uid" tee "$app/build.js" >/dev/null <<-'JS'
		const fs = require("fs");
		console.log(`building as ${process.getuid()}, PORT ${process.env.PORT}`);
		fs.mkdirSync("dist", { recursive: true });
		fs.writeFileSync("dist/page.txt", "built");
	JS
	# It listens on every address, whatever $HOST says.
	as_uid "$uid" tee "$app/app.py" >/dev/null <<-'PY'
		import http.server, os, sys
		class App(http.server.BaseHTTPRequestHandler):
		    def do_GET(self):
		        body = f"python {sys.version_info.major}.{sys.version_info.minor} as {os.getuid()} at {self.path}".encode()
		        self.send_response(200)
		        self.send_header("Content-Length", str(len(body)))
		        self.end_headers()
		        self.wfile.write(body)
		    def log_message(self, *a): pass
		http.server.ThreadingHTTPServer(("", int(os.environ["PORT"])), App).serve_forever()
	PY
	as_uid "$uid" tee "$app/worker.php" >/dev/null <<-'PHP'
		<?php
		while (true) {
		    echo "php ", PHP_MAJOR_VERSION, ".", PHP_MINOR_VERSION, " works as ", trim(shell_exec("id -un")), "\n";
		    sleep(5);
		}
	PHP
	ok "the checks' programs are in $app"
}

# websocket URL HOST: open a WebSocket through the edge, send a frame, print
# the echo.
websocket() {
	python3 -I - "$1" "$2" "$pebble_root" <<-'PY' 2>&1 || true
		import base64, os, socket, ssl, sys
		path, host, root = sys.argv[1:]
		s = ssl.create_default_context(cafile=root).wrap_socket(socket.create_connection((host, 443), 10), server_hostname=host)
		s.settimeout(10)
		key = base64.b64encode(os.urandom(16)).decode()
		s.sendall(f"GET {path} HTTP/1.1\r\nHost: {host}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: {key}\r\n\r\n".encode())
		got = b""
		while b"\r\n\r\n" not in got: got += s.recv(4096) or sys.exit("closed: " + repr(got))
		if b" 101 " not in got.split(b"\r\n")[0]: sys.exit(got.split(b"\r\n")[0].decode())
		mask, text = os.urandom(4), b"hello"
		s.sendall(bytes([0x81, 0x80 | len(text)]) + mask + bytes(b ^ mask[i % 4] for i, b in enumerate(text)))
		frame = got.split(b"\r\n\r\n", 1)[1]
		while len(frame) < 2 or len(frame) < 2 + frame[1]: frame += s.recv(4096) or sys.exit("closed")
		print(frame[2:2 + frame[1]].decode())
	PY
}

# check_process PROC PORT DOMAIN PATH_URL SECRET
check_process() {
	local port=$2 domain=$3 path_url=$4 secret=$5
	local unit=innkeeper-proc-$name-$1.service file=/etc/innkeeper/processes/$name/$1.json
	local out key value pid cgroup host
	expect "$unit" "$(systemctl is-active "$unit" 2>&1 || true)" active
	expect "$unit at the server's start" "$(systemctl is-enabled "$unit" 2>&1 || true)" enabled
	pid=$(systemctl show -P MainPID "$unit")
	cgroup=$(systemctl show -P ControlGroup "$unit")
	expect "its cgroup" "$cgroup" "/user.slice/user-$uid.slice/$unit"
	expect "its user" "$(stat -c %u "/proc/$pid" 2>&1)" "$uid"
	if command -v getenforce >/dev/null 2>&1 && [[ $(getenforce) != Disabled ]]; then
		out=$(ps -o label= -p "$pid" 2>&1)
		if [[ $out == *:unconfined_service_t:* ]]; then ok "$unit in $out"; else fail "$unit in '$out'"; fi
	fi

	# On its own domain; the first request gets the certificate.
	out=$(curl -sS --noproxy '*' --cacert "$pebble_root" -f --max-time 30 --retry 30 --retry-delay 2 --retry-all-errors \
		"https://$domain/hello" 2>&1 | tail -n 1) || true # the retries come before
	expect "https://$domain/hello" "$out" "built at /hello"
	expect "${path_url}/hello" "$(get "$path_url/hello" | head -n 1)" "built at /api/hello"
	host=${path_url#https://} host=${host%%/*}
	expect "a path beside the route, on the site itself" "$(get "https://$host/apix" -o /dev/null | tail -n 1)" 404
	expect "a WebSocket on https://$domain" "$(websocket /socket "$domain")" "echo hello"
	expect "a WebSocket on $path_url" "$(websocket /api/socket "$host")" "echo hello"

	# What it is and sees: the account, in its cage, with its secret.
	local -A seen=()
	out=$(get "https://$domain/about")
	while IFS='=' read -r key value; do
		if [[ $key =~ ^[a-z]+$ ]]; then seen[$key]=$value; fi
	done <<<"$out"
	local before=$failures
	expect "the app runs as" "${seen[uid]:-}" "$uid"
	expect "the app sees in /home" "${seen[homes]:-}" "$name"
	expect "the app reads /etc/shadow" "${seen[shadow]:-}" refused
	expect "the app got its secret" "${seen[secret]:-}" "$(printf %s "$secret" | sha256sum | cut -d' ' -f1)"
	if [[ ${seen[node]:-} =~ ^v[0-9]+\. ]]; then ok "Node.js ${seen[node]}"; else fail "Node.js: '${seen[node]:-}'"; fi
	if [[ ${seen[pids]:-99} -le 6 ]]; then ok "${seen[pids]} processes visible"; else fail "${seen[pids]:-no} processes visible"; fi
	if ((failures > before)); then printf 'the app answered:\n%s\n' "$out"; fi

	# The secret is in the root-only file, not in a unit or on a command line.
	expect "$file" "$(stat -c '%U:%G %a' "$file" 2>&1)" "root:root 600"
	expect "/etc/innkeeper/processes" "$(stat -c '%U:%G %a' /etc/innkeeper/processes 2>&1)" "root:root 700"
	if grep -qF "$secret" "$file"; then ok "control: the secret is in $file"; else fail "control: the secret is not in $file"; fi
	out=$(grep -lF "$secret" /etc/systemd/system/innkeeper-* 2>/dev/null || true)
	expect "units that hold the secret" "${out:-none}" none
	# This script and sudo have it on their own; the account's do not.
	out=$(pgrep -u "$uid" | while read -r p; do tr '\0' ' ' <"/proc/$p/cmdline" 2>/dev/null | grep -F -- "$secret" || true; done)
	expect "the account's command lines that hold the secret" "${out:-none}" none

	# A crash: back within the 5 seconds of its restart policy, and its start.
	get "https://$domain/crash" >/dev/null
	sleep 1
	out=$(curl -sS --noproxy '*' --cacert "$pebble_root" -f --max-time 5 --retry 20 --retry-delay 1 --retry-all-errors \
		"https://$domain/again" 2>&1 | tail -n 1) || true
	expect "after a crash" "$out" "built at /again"
	if [[ $(systemctl show -P MainPID "$unit") != "$pid" ]]; then ok "systemd started it again"; else fail "it never ended"; fi
	if ss -Hltn "sport = :$port" | grep -q "127.0.0.1:$port"; then ok "it listens on 127.0.0.1:$port"; else fail "nothing listens on 127.0.0.1:$port"; fi
}

# check_attacks PROC PORT DOMAIN OPEN_PORT SECRET OTHER OTHER_UID
check_attacks() {
	local port=$2 domain=$3 open=$4 secret=$5 other=$6 ouid=$7
	local unit=innkeeper-proc-$name-$1.service file=/etc/innkeeper/processes/$name/$1.json
	local addr addrs code pid p readable=0
	addrs=(127.0.0.1)
	mapfile -t -O 1 addrs < <(ip -4 -o addr show scope global | awk '{ split($4, a, "/"); print a[1] }')
	if [[ -e /proc/net/if_inet6 ]]; then addrs+=('[::1]'); fi

	# Connecting: the open app answers on every address, but only for root,
	# the edge and its own account.
	for addr in "${addrs[@]}"; do
		[[ $addr == '[::1]' ]] && continue # the open app listens on IPv4
		code=$(curl -s --noproxy '*' --max-time 5 -o /dev/null -w '%{http_code}' "http://$addr:$open/" || true)
		expect "control: root on $addr:$open" "$code" 200
		code=$(as_uid "$uid" curl -s --noproxy '*' --max-time 5 -o /dev/null -w '%{http_code}' "http://$addr:$open/" || true)
		expect "control: $name on its own $addr:$open" "$code" 200
	done
	for addr in "${addrs[@]}"; do
		for p in "$port" "$open"; do
			code=$(as_uid "$ouid" curl -s --noproxy '*' --max-time 5 -o /dev/null -w '%{http_code}' "http://$addr:$p/" || true)
			expect "$other connects to $addr:$p" "$code" 000
		done
	done

	# The secret, from outside any cage.
	expect "$other reads $file" "$(as_uid "$ouid" cat "$file" >/dev/null 2>&1 && echo read || echo refused)" refused
	for pid in $(pgrep -u "$uid"); do
		if as_uid "$ouid" cat "/proc/$pid/environ" >/dev/null 2>&1; then readable=$((readable + 1)); fi
	done
	expect "$name's processes whose environment $other reads" "$readable" 0
	if tr '\0' '\n' </proc/"$(pgrep -u "$uid" -f 'node server.js' | tail -n 1)"/environ | grep -qF "$secret"; then
		ok "control: the secret is in the app's environment"
	else
		fail "control: the secret is not in the app's environment, so the check above proves nothing"
	fi

	# Its service.
	pid=$(systemctl show -P MainPID "$unit")
	for p in stop kill restart; do
		as_uid "$ouid" systemctl --no-ask-password "$p" "$unit" >/dev/null 2>&1 || true
	done
	expect "$other stops, kills and restarts $unit: its PID" "$(systemctl show -P MainPID "$unit")" "$pid"

	# Its port, as it crashes: twelve processes that take it whenever it is
	# free. The agent looks every 30 seconds.
	local squat=ik-check-squat-$other.service state=/run/ik-server-checks took='' answer codes='' start back=''
	mkdir -p "$state"
	install -m 0755 "$here/squat.py" "$state/squat.py"
	systemctl stop "$squat" 2>/dev/null || true
	systemctl reset-failed "$squat" 2>/dev/null || true
	systemd-run --quiet --unit="$squat" --slice="user-$ouid.slice" --uid="$ouid" --gid="$ouid" \
		/usr/bin/python3 -I "$state/squat.py" "$port" 150
	sleep 1
	systemctl kill --signal=KILL "$unit"
	start=$SECONDS
	while ((SECONDS - start < 100)); do
		if [[ -z $took ]] && [[ $(curl -s --noproxy '*' --max-time 2 "http://127.0.0.1:$port/" || true) == SQUATTER ]]; then
			took=$((SECONDS - start))
		fi
		answer=$(get "https://$domain/mine")
		code=${answer##*$'\n'}
		[[ " $codes " == *" $code "* ]] || codes+=" $code"
		if [[ $answer == *SQUATTER* ]]; then
			fail "the edge sent a visitor to $other's process"
			break
		fi
		if [[ $answer == "built at /mine"* ]]; then
			back=$((SECONDS - start))
			if [[ -n $took ]]; then break; fi
		fi
		sleep 0.5
	done
	if [[ -n $took ]]; then
		ok "control: $other's process took port $port"
	else
		fail "control: $other never took port $port, so the attack proves nothing"
	fi
	if [[ -n $back ]]; then
		ok "the app has its port back after $back s; the edge answered$codes meanwhile, never as $other"
	else
		fail "the app did not get its port back within 100 s (the edge answered$codes): $(systemctl show -P ActiveState "$unit")"
	fi
	sleep 3
	expect "$other's service goes on" "$(systemctl is-active "$squat" || true)" active
	expect "$other is not paused" "$(cat "/sys/fs/cgroup/user.slice/user-$ouid.slice/cgroup.freeze" 2>&1)" 0
	expect "timers left to let it go on" "$(systemctl list-timers --all --no-legend 'innkeeper-thaw-*' | wc -l)" 0
	expect "the app keeps its port" "$(get "https://$domain/still" | head -n 1)" "built at /still"
	systemctl stop "$squat" 2>/dev/null || true
	systemctl reset-failed "$squat" 2>/dev/null || true
}

check_gone() {
	local out
	out=$(systemctl list-units --all --plain --no-legend "innkeeper-proc-$name-*" "innkeeper-build-$name-*" "innkeeper-job@$name-*" | awk '{ print $1 }' | paste -sd' ')
	expect "units of $name's processes" "${out:-none}" none
	out=$(find /etc/systemd/system -name "innkeeper-proc-$name-*" -o -name "innkeeper-build-$name-*" | paste -sd' ')
	expect "unit files of $name's processes" "${out:-none}" none
	expect "/etc/innkeeper/processes/$name" "$(test -e "/etc/innkeeper/processes/$name" && echo exists || echo none)" none
	if nft list set inet innkeeper-apps owners 2>/dev/null | grep -qE "\. $uid\b"; then
		fail "the rule on the ports still names UID $uid"
	else
		ok "the rule on the ports no longer names UID $uid"
	fi
}

case $action in
process-files)
	(($# == 3)) || usage
	write_files
	;;
process-health)
	(($# == 4)) || usage
	case $4 in
	ok) as_uid "$uid" rm -f "$app/unhealthy" ;;
	bad) as_uid "$uid" touch "$app/unhealthy" ;;
	*) usage ;;
	esac
	ok "the app's health check will be $4"
	;;
process)
	(($# == 8)) || usage
	check_process "$4" "$5" "$6" "$7" "$8"
	;;
process-attacks)
	(($# == 10)) || usage
	check_attacks "$4" "$5" "$6" "$7" "$8" "$9" "${10}"
	;;
process-gone)
	(($# == 3)) || usage
	check_gone
	;;
*) usage ;;
esac

if ((failures > 0)); then
	printf '%d check(s) failed.\n' "$failures"
	exit 1
fi
