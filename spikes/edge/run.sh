#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Edge spike (ADR-0006): Caddy as a library with on-demand TLS, a routing
# table that changes at run time and per-site request holding, measured
# against Pebble, a local ACME server. See README.md.
#
# Needs Go (the toolchain in go.mod), openssl and curl. Runs as any user and
# listens on 127.0.0.1 only:
#   14000, 15000  Pebble (ACME, management)
#   9001, 9002    origins A and B
#   8443, 2020    the edge (HTTPS, control API)
#
# Usage: ./run.sh [hosts]        (default 1000)
#        KEEP=1 ./run.sh [hosts]  keeps the logs and certificates
#        SOAK=30m ./run.sh        a longer soak (default 5m)
#        ORIGIN_B=10.0.0.2:9002 ONLY=cutover ./run.sh 10
#                                 only the cutover, to an origin on another
#                                 server, where bin/origin -listen :9002
#                                 -name B -delay 20ms runs
set -euo pipefail

hosts=${1:-1000}
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
pids=()

cleanup() {
	for p in "${pids[@]}"; do
		kill "$p" 2>/dev/null || true
	done
	wait 2>/dev/null || true
	if [ -n "${KEEP:-}" ]; then
		echo "kept $work" >&2
	else
		rm -rf "$work"
	fi
}
trap cleanup EXIT
trap 'exit 1' INT TERM

log() { printf '\n## %s\n\n' "$*"; }

# wait_for URL [curl options]: poll until the URL answers.
wait_for() {
	local url=$1
	shift
	for _ in $(seq 100); do
		if curl --noproxy '*' -fsS -o /dev/null "$@" "$url" 2>/dev/null; then
			return 0
		fi
		sleep 0.1
	done
	echo "no answer from $url" >&2
	exit 1
}

export GOTOOLCHAIN=${GOTOOLCHAIN:-go1.27.5}
cd "$here"
go build -o "$work/bin/" ./cmd/...
# Pebble v2.10.3 can deadlock under concurrent orders (README.md). Build it
# from a copy with pebble-fix.awk applied, through a workspace, so that it
# uses the same dependency versions as this module.
pebble_dir=$(go list -m -f '{{.Dir}}' github.com/letsencrypt/pebble/v2)
cp -r "$pebble_dir" "$work/pebble-src"
chmod -R u+w "$work/pebble-src"
awk -f pebble-fix.awk "$pebble_dir/db/memorystore.go" >"$work/pebble-src/db/memorystore.go"
printf 'go 1.27.5\n\nuse (\n\t%s\n\t%s\n)\n' "$here" "$work/pebble-src" >"$work/go.work"
GOWORK=$work/go.work go build -o "$work/bin/pebble" github.com/letsencrypt/pebble/v2/cmd/pebble
cd "$work"
bin=$work/bin

# Pebble serves its ACME API over HTTPS; give it a certificate from a
# throwaway CA that the edge is told to trust.
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 \
	-subj /CN=edge-spike-ca -keyout "$work/ca.key" -out "$work/ca.pem" 2>/dev/null
openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes \
	-subj /CN=localhost -keyout "$work/pebble.key" -out "$work/pebble.csr" 2>/dev/null
printf 'subjectAltName=IP:127.0.0.1,DNS:localhost\n' >"$work/san.ext"
openssl x509 -req -in "$work/pebble.csr" -CA "$work/ca.pem" -CAkey "$work/ca.key" \
	-CAcreateserial -days 1 -extfile "$work/san.ext" -out "$work/pebble.pem" 2>/dev/null
cat >"$work/pebble.json" <<EOF
{
  "pebble": {
    "listenAddress": "127.0.0.1:14000",
    "managementListenAddress": "127.0.0.1:15000",
    "certificate": "$work/pebble.pem",
    "privateKey": "$work/pebble.key",
    "httpPort": 5002,
    "tlsPort": 5001,
    "keyAlgorithm": "ecdsa",
    "profiles": {"default": {"description": "spike", "validityPeriod": 7776000}}
  }
}
EOF
# Accept every challenge, skip the validation delay and never reject a nonce:
# the spike measures the edge, not ACME validation.
PEBBLE_VA_ALWAYS_VALID=1 PEBBLE_VA_NOSLEEP=1 PEBBLE_WFE_NONCEREJECT=0 \
	"$bin/pebble" -config "$work/pebble.json" >"$work/pebble.log" 2>&1 &
pids+=($!)
wait_for https://127.0.0.1:14000/dir --cacert "$work/ca.pem"
# The root that signs the certificates Pebble issues; the load tool checks
# the edge's certificates against it.
curl --noproxy '*' -fsS --cacert "$work/ca.pem" -o "$work/acme-root.pem" https://127.0.0.1:15000/roots/0

# Two origins standing in for two servers; each request takes 20 ms.
"$bin/origin" -listen 127.0.0.1:9001 -name A -delay 20ms >"$work/origin-a.log" 2>&1 &
pids+=($!)
if [ -z "${ORIGIN_B:-}" ]; then
	"$bin/origin" -listen 127.0.0.1:9002 -name B -delay 20ms >"$work/origin-b.log" 2>&1 &
	pids+=($!)
fi

# routes FIRST: the routes of hosts FIRST to hosts-1, all on origin A.
routes() {
	printf '['
	for i in $(seq "$1" $((hosts - 1))); do
		[ "$i" -gt "$1" ] && printf ','
		printf '{"host":"site-%04d.test","backend":"127.0.0.1:9001"}' "$i"
	done
	printf ']\n'
}
routes 0 >"$work/routes.json"
routes 1 >"$work/routes-without-0.json"

edge_pid=
# start_edge STORAGE [flags]: start the edge and wait for its control API.
# ROUTES names another routes file.
start_edge() {
	local storage=$1
	shift
	"$bin/edge" -acme-email spike@edge.test -acme-root "$work/ca.pem" -storage "$storage" \
		-routes "${ROUTES:-$work/routes.json}" "$@" \
		>>"$work/edge.log" 2>&1 &
	edge_pid=$!
	pids+=("$edge_pid")
	wait_for http://127.0.0.1:2020/stats
}
stop_edge() {
	kill "$edge_pid"
	wait "$edge_pid" 2>/dev/null || true
}

load() { "$bin/load" "$1" -root "$work/acme-root.pem" "${@:2}"; }

echo "# Edge spike results"
echo
echo "$(date -u +%Y-%m-%dT%H:%MZ), $(nproc) CPUs, $(uname -sr), $hosts hosts"

if [ "${ONLY:-}" = cutover ]; then
	log "Cutover of one site from A to B under load, B at ${ORIGIN_B:-127.0.0.1:9002}"
	start_edge "$work/storage" -acme-rate 100000
	load cutover -c 32 -d 20s -b "${ORIGIN_B:-127.0.0.1:9002}"
	stop_edge
	exit 0
fi

log "CertMagic's default ACME throttle"
start_edge "$work/storage-throttle"
load certs -n 30 -c 30
stop_edge

log "$hosts new certificates, throttle raised"
start_edge "$work/storage" -acme-rate 100000
load certs -n "$hosts" -c 50

log "The same hosts again (certificates in memory)"
load certs -n "$hosts" -c 50

log "Unknown host"
load unknown -host not-a-site.test

log "Soak for ${SOAK:-5m}, memory every 30 s"
load soak -n "$hosts" -c 32 -d "${SOAK:-5m}" -every 30s

log "Cutover of one site from A to B under load"
load cutover -c 32 -d 20s

log "Routing table replaced every 200 ms"
load reload -n "$hosts" -c 32 -d 20s -interval 200ms

log "A host removed from the table"
curl --noproxy '*' -fsS -X PUT --data-binary "@$work/routes-without-0.json" http://127.0.0.1:2020/routes
load get -host site-0000.test

log "After a restart (certificates from storage), then a restart without site-0000"
stop_edge
start_edge "$work/storage" -acme-rate 100000
load certs -n "$hosts" -c 50
stop_edge
ROUTES=$work/routes-without-0.json start_edge "$work/storage"
load unknown -host site-0000.test
stop_edge

log "Edge log: warnings and errors, by message"
grep '"level":"\(warn\|error\)"' "$work/edge.log" | grep -o '"msg":"[^"]*"' | sort | uniq -c || true
