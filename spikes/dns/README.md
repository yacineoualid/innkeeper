# Spike: a name server for hosted domains

Which name server fits Innkeeper, and what must stand around it? The results are in [ADR-0036](../../docs/adr/0036-dns.md#the-trial).

`run.sh pdns|knot` runs on a test server as root, never on one with data. It installs PowerDNS or Knot DNS from its makers' packages, makes 10,000 zones and changes them, and floods the server from a network beside it. `ZONES` and `SECONDS_EACH` make it shorter.

- `zones.py` has the records of a small site.
- `measure.py` makes and changes zones, over PowerDNS's API or with Knot's zone files.
- `flood.py` asks for large answers in somebody else's name, while a resolver asks as ever.
- `wildcard/` gets a certificate for `*.shop.example` with the library that the edge has. `run.sh` does not use it: it wants a PowerDNS with that zone, and Pebble that asks it.
  `go run ./spikes/dns/wildcard SOCKET https://localhost:14000/dir`

The two servers ran on 2026-12-25 on GitHub's runners, in virtual machines with 4 processors and 4 GiB. PowerDNS takes four minutes, mostly for the 10,000 zones, and Knot two. The certificate, the signed zones and the second name servers were tried in the lab, with PowerDNS 5.1.7.

What the runs taught about the scripts themselves:

- PowerDNS's package for AlmaLinux leaves its settings readable for root alone, while the service runs as `pdns`.
- With 10,000 zones, Knot was not ready again 3 seconds after a restart on AlmaLinux. So its own limit was not measured there.
