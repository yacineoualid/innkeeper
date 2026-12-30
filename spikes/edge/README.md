# Spike: the edge on Caddy

The question, from [ADR-0006](../../docs/adr/0006-edge.md): can a Go program that embeds Caddy as a library serve thousands of sites with on-demand certificates, move a site between origins under load without failing a request, and change its routing table at run time without dropping connections?

## What it is

A separate Go module, so that Caddy's dependencies stay out of the product's `go.mod`. It pins Caddy v2.11.9 (with CertMagic v0.25.6) and, as a Go tool, Pebble v2.10.3, Let's Encrypt's ACME test server.

- `edge/`: four Caddy modules.
  - The **`innkeeper` app** holds the routing table (host → backend) and a small control API: `PUT /routes` replaces the whole table, `POST /hold` and `POST /release` gate one site, `GET /inflight` counts its requests in flight, `GET /stats` reports memory and counters. The table lives outside Caddy's configuration, so a change never reloads Caddy and never touches a connection.
  - **`innkeeper_route`**, an HTTP handler: finds the request's site (unknown host: 421), waits while the site is held (up to `max_hold`, then 503 with `Retry-After`), counts the request in flight and records the backend.
  - **Upstreams** for Caddy's reverse proxy: the backend the handler recorded.
  - **Permission** for on-demand TLS: a certificate only for a host in the table.
- `cmd/edge`: Caddy with those modules, loaded from a JSON configuration built in code. The Caddy admin API is off.
- `cmd/origin`: a backend that answers with its name, `A` or `B`, after a set delay.
- `cmd/load`: the load generator and checks. Every request goes to the edge's address with the host name in SNI and `Host`, and the edge's certificate is checked against Pebble's root.
- `pebble-fix.awk`: a fix for a deadlock in Pebble (below), applied to a copy at build time.

A cutover is: hold the site, wait for its requests in flight to reach zero, sync the last changes (100 ms here, standing in for the final rsync), release the site to the new backend. Requests that arrive during the hold wait at the edge, then go to the new backend.

## Running it

```bash
spikes/edge/run.sh
```

It needs Go, openssl and curl, runs as any user and listens on 127.0.0.1 only (14000 and 15000 for Pebble, 9001 and 9002 for the origins, 8443 and 2020 for the edge). It takes about seven minutes and prints a Markdown report. `run.sh 200` uses 200 hosts; `SOAK=30m` makes the soak longer; `KEEP=1` keeps the logs and certificates.

Pebble runs with `PEBBLE_VA_ALWAYS_VALID=1`, so it accepts every challenge without contacting the edge: the spike measures the edge, not ACME validation. Its certificates are trusted by the load tool only.

CI does not build this module. After changing it, run `go vet ./...`, `go test -race ./...` and `../../.bin/golangci-lint run --config ../../.golangci.yml ./...` here, with `GOTOOLCHAIN=go1.27.5`.

## Results

### Development container, 2026-12-14

Ubuntu 24.04.5, kernel 6.18, 4 CPUs shared by Pebble, the edge, both origins and the load tool. Each origin request takes 20 ms. All three exit criteria passed.

| Criterion | Result |
|---|---|
| 1,000 hosts with on-demand certificates, stable memory | 1,000 new certificates in 12.8 s, 50 hosts at a time, none failed; a host's first response took 0.54 s at the median and 3.8 s at most. Then a 5-minute soak, 32 clients over the 1,000 hosts with keep-alive: 441,303 requests, none failed, p99 24 ms. At each 30-second sample the edge's RSS was 161–164 MiB and its heap 29.5–30.0 MiB. |
| A site moves between two origins under load, with no failed request and added latency no more than the hold | 32 clients on one site for 20 s: 29,245 requests, none failed. The site was held for 117 ms in all (17 ms to drain, 100 ms of sync); the 32 requests that arrived meanwhile took at most 138 ms, that is the hold plus one 20 ms request. No answer came from A after the release, and none from B before the hold. |
| Routing updates in under one second without dropping connections | The whole table of 1,000 routes was replaced 100 times, every 200 ms, moving every host between A and B. Each replacement took 1.2 ms at the median and 3.5 ms at most, through the control API. 29,541 requests, none failed; no request that started after a replacement had returned was answered by the old backend. The edge closed no connection, and the clients needed no new one. |

Other measures:

- With the certificates in memory, the 1,000 hosts took 0.79 s (new TLS connections, 50 at a time). After a restart, with the certificates loaded from storage, 0.81 s.
- The edge starts at 50 MiB. With 1,000 certificates and 1,000 open connections it uses about 122–163 MiB, so roughly 70–110 KiB per host with its connection.
- A host that is not a site is refused during the handshake by the permission module, before any ACME order.

<details>
<summary>The full report</summary>

```text

## CertMagic's default ACME throttle

certs: first request to 30 hosts, 30 at a time
  before: RSS 50.4 MiB, heap 4.1 MiB, 10 goroutines, 0 certificates allowed, 0 refused
  30 requests, 0 failed, latency p50 11.563s, p99 21.566s, max 21.567s
  took 21.567s: 1.4 hosts a second
  after: RSS 59.0 MiB, heap 5.7 MiB, 70 goroutines, 30 certificates allowed, 0 refused

## 1000 new certificates, throttle raised

certs: first request to 1000 hosts, 50 at a time
  before: RSS 50.3 MiB, heap 4.1 MiB, 10 goroutines, 0 certificates allowed, 0 refused
  1000 requests, 0 failed, latency p50 543.19ms, p99 2.801s, max 3.825s
  took 12.822s: 78.0 hosts a second
  after: RSS 122.1 MiB, heap 29.5 MiB, 1447 goroutines, 1000 certificates allowed, 0 refused

## The same hosts again (certificates in memory)

certs: first request to 1000 hosts, 50 at a time
  before: RSS 120.7 MiB, heap 20.7 MiB, 447 goroutines, 1000 certificates allowed, 0 refused
  1000 requests, 0 failed, latency p50 35.94ms, p99 67.18ms, max 76.72ms
  took 791ms: 1263.9 hosts a second
  after: RSS 128.5 MiB, heap 29.4 MiB, 1402 goroutines, 1000 certificates allowed, 0 refused

## Unknown host

not-a-site.test: no answer: tls: internal error; permission refusals 0 -> 1

## Soak for 5m, memory every 30 s

soak: 32 clients over 1000 hosts for 5m0s, keep-alive
  before: RSS 121.6 MiB, heap 12.9 MiB, 400 goroutines, 1000 certificates allowed, 1 refused
  at 30s: RSS 163.3 MiB, heap 29.7 MiB, 1108 goroutines, 1000 certificates allowed, 1 refused
  at 1m0s: RSS 163.4 MiB, heap 29.7 MiB, 1108 goroutines, 1000 certificates allowed, 1 refused
  at 1m30s: RSS 163.8 MiB, heap 29.9 MiB, 1108 goroutines, 1000 certificates allowed, 1 refused
  at 2m0s: RSS 163.4 MiB, heap 29.8 MiB, 1106 goroutines, 1000 certificates allowed, 1 refused
  at 2m30s: RSS 161.4 MiB, heap 29.7 MiB, 1108 goroutines, 1000 certificates allowed, 1 refused
  at 3m0s: RSS 162.9 MiB, heap 29.9 MiB, 1108 goroutines, 1000 certificates allowed, 1 refused
  at 3m30s: RSS 162.8 MiB, heap 29.9 MiB, 1107 goroutines, 1000 certificates allowed, 1 refused
  at 4m0s: RSS 162.9 MiB, heap 29.5 MiB, 1108 goroutines, 1000 certificates allowed, 1 refused
  at 4m30s: RSS 163.1 MiB, heap 30.0 MiB, 1107 goroutines, 1000 certificates allowed, 1 refused
  441303 requests, 0 failed, latency p50 21.64ms, p99 24.15ms, max 55.48ms
  connections: 1000 opened, 0 closed by the edge
  1471 requests a second
  after: RSS 162.9 MiB, heap 29.4 MiB, 1076 goroutines, 1000 certificates allowed, 1 refused

## Cutover of one site from A to B under load

cutover: 32 clients on site-0000.test for 20s; at 5s the site is held, drained, synced for 100ms and released to B
  29245 requests, 0 failed, latency p50 21.63ms, p99 24.85ms, max 137.6ms
  connections: 32 opened, 0 closed by the edge
  served by A 7371, by B 21874; A after the release 0, B before the hold 0
  drain 17ms, hold 117ms in all; 32 requests arrived during the hold, slowest 137.6ms

## Routing table replaced every 200 ms

reload: 32 clients over 1000 hosts for 20s; the whole table is replaced every 200ms, switching every host between A and B
  100 replacements of 1000 routes; a replacement took p50 1.23ms, max 3.45ms (control API round trip)
  29541 requests, 0 failed, latency p50 21.58ms, p99 24.27ms, max 31.09ms
  connections: 1000 opened while warming up, 0 more during the replacements; closed by the edge: 0 while warming up, 0 during the replacements
  stale answers: 0

## A host removed from the table

site-0000.test: TLS handshake completed, answer 421 ""

## After a restart (certificates from storage), then a restart without site-0000

certs: first request to 1000 hosts, 50 at a time
  before: RSS 50.4 MiB, heap 4.1 MiB, 10 goroutines, 0 certificates allowed, 0 refused
  1000 requests, 0 failed, latency p50 37.57ms, p99 70.64ms, max 84.33ms
  took 810ms: 1234.7 hosts a second
  after: RSS 112.4 MiB, heap 26.8 MiB, 1075 goroutines, 1000 certificates allowed, 0 refused
site-0000.test: no answer: tls: internal error; permission refusals 0 -> 1

## Edge log: warnings and errors, by message

      4 "msg":"admin endpoint disabled"
```

</details>

### What else the spike found

- **CertMagic's ACME throttle.** CertMagic allows 10 ACME orders per 10 seconds for each CA and account (`certmagic.RateLimitEvents`). At that pace 1,000 new hosts take about 17 minutes; of 30 new hosts, the last waited 21.6 s for its first response. The spike's edge raises it with `-acme-rate` to measure the edge itself.
- **The real limit is the CA's.** Let's Encrypt allows 300 new orders per account every 3 hours, refilling at one every 36 seconds, and 50 new certificates per registered domain every 7 days; renewals are exempt from both ([rate limits](https://letsencrypt.org/docs/rate-limits/)). A server that takes over 1,000 sites at once cannot get their certificates in the first minute, whatever the edge does.
- **Set an ACME account email.** Without one, CertMagic stores the first account under the name `default`. A second issuance running at the same moment finds that folder, takes `default` as the email and registers a new account with the contact `mailto:default`, which the CA refuses. That host's certificate then waits for CertMagic's retry a minute later. Without an email it happened in all three first batches tried, to one host each time; with an email it has not happened in any run since.
- **Pebble v2.10.3 can deadlock** under concurrent orders. `FindValidAuthorization` holds the store's read lock while it waits for an authorisation's lock; the `Authz` handler holds that authorisation's lock while it waits for the store's read lock, which a queued writer (`AddChallenge`) blocks. Pebble then answers nothing, and every ACME request times out. It stalled in two of the seven runs that issued 1,000 certificates, at 470 and 566 orders. `run.sh` builds Pebble from a copy in which `pebble-fix.awk` makes the function copy the list and release the store's lock first; six trials of the case that stalled then passed. This is a bug in the test server only, and worth reporting upstream.
- **A host removed from the table.** A certificate already in memory is still used for its handshake, and the routing handler answers 421. After a restart the stored certificate is not loaded for that host (the permission module is asked again), so the handshake is refused. The product should drop the certificate from the cache and from storage when a site is removed.
- **Replacing the whole table is cheap.** `go test -bench Replace ./edge/` replaces it while lookups run on two other goroutines: 0.3 ms for 1,000 routes, 2.7 ms for 10,000 and 35 ms for 100,000 (24 MB allocated each time). Sending the whole table on every change is fine for a server, and deltas can wait.

### To an origin further away, 2026-12-30

With `ORIGIN_B` and `ONLY=cutover`, and a slow line in between ([`spikes/two-servers`](../two-servers/README.md#the-site)): B was 1 ms, and then 20 ms away. Of 26,552 and 17,539 requests, none failed. The site was held for 122 and 107 ms, and the slowest request that was held took 167 and 177 ms.

### Still to run on the test servers

- The cutover between two origin **servers** over a real network, with the PROXY protocol, and a real final sync instead of a 100 ms pause.
- Let's Encrypt's staging service with real HTTP-01 and TLS-ALPN-01 validation, on sslip.io names, ports 80 and 443 and HTTP/3.
- A soak of several hours, and the edge under systemd with its limits.
