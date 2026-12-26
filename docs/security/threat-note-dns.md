# Threat note: DNS

This note covers the name servers for the projects' domains ([ADR-0036](../adr/0036-dns.md)):
- zones, whose they are, and what is found out about them elsewhere (`internal/hosting/zones.go`, `zonelooks.go`, `internal/hosting/zone`);
- records of sites, and certificates for all names below a domain (`zonesites.go`, `challenges.go`, `internal/edge/challenges.go`);
- signed domains and name servers elsewhere (`dnssec.go`, `nameservers.go`);
- PowerDNS on the servers (`internal/agent/powerdns`, `internal/agent/zones.go`).

It is listed for the external security audit.

## Assets

- **Where a domain leads.** Whoever changes that gets its visitors, its mail, new passwords for accounts that belong to its addresses, and certificates.
- **That domains are found at all.** Without an answer, sites and mail are down, also those that are elsewhere.
- **Keys**: those that sign domains, and those with which name servers elsewhere copy them.
- **Other people's networks**: a name server can be used to flood them.

Who attacks: the internet, which asks from any address; a customer who wants another's domain; a program of a project on the server; whoever runs a name server that Innkeeper asks; and one elsewhere that copies zones.

## Threats and mitigations

### Whose domain

| Threat | Mitigation | Test |
|---|---|---|
| A customer adds a domain that leads here and is somebody else's, such as one whose owner told the registrar first, or one that was removed here | Refused, unless it was that customer's here in the last 30 days. Staff can allow it. Innkeeper asks the registry itself, and knows its name servers by address, too, if somebody gave them other names | `TestWhoseZone` |
| A customer adds a name below or above a domain that another has here, or that is a domain of another's site | Refused as for sites (ADR-0034, decision 13), under one lock with them. What is an ending for everybody, such as `co.uk`, cannot be added | `TestWhoseZone`, `TestCheckOne` |
| Two customers add the same domain, and wait for it to lead here | Only one can have it. Nothing proves whose it is before it leads here; staff can remove it | `TestZones` |
| Someone reads or changes the zone of another project | Its ID belongs to a project, as all do | `TestStrangers` |
| The domain of a removed project is up for grabs | It is kept for its customer for 30 days, and comes back with the project | `TestZonesOfRemovedProjects` |
| A customer learns from a zone of the host's who else has sites in it | Names of others' projects and sites are left out for all but staff | `TestSitesInZones` |

### Records

| Threat | Mitigation | Test |
|---|---|---|
| A record breaks the zone, or PowerDNS, or puts something into another zone | Each is read and written anew by a DNS library, by its type, with a name in the zone. There are up to 1,000, of 12 types; name servers for the domain itself are Innkeeper's. What PowerDNS still refuses is shown, and the zone stays as it was | `TestCheckOne`, `TestCheckTogether`, `TestRRSets` |
| A zone file is a bomb, or reads other files | It is up to 1 MiB, read without `$INCLUDE`, and no further than 1,000 records, also if `$GENERATE` would make more | `TestFile` |
| Somebody changes a zone, and nobody sees it | Each save is a version with its person, its time and its difference, and in the audit log. An earlier one comes back with one click | `TestZones` |
| A site's record leads visitors of a customer's own record elsewhere | A record of one's own always wins. Records of sites come only in zones of the same customer, or of the host | `TestSitesInZones` |
| Innkeeper is made to ask servers in the host's network, by a domain with name servers there | It asks only at public addresses, and at private ones only if its own is private. A question is a DNS question for names of that domain, and nobody sees the answer but as records | `TestFindNobody`, `TestFindRecords` |
| Innkeeper is used to flood a name server, or is kept busy by one that is slow | Up to 600 questions for a domain, within 25 seconds, for 4 domains at the same time. A zone is looked at again after 5 seconds at the earliest | `TestFind`, `TestZoneUse` |

### Certificates for all names below a domain

| Threat | Mitigation | Test |
|---|---|---|
| A site gets a certificate for `*.` of a domain that is somebody else's | The edge asks for one only while the domain has its zone here, in the same customer's hands or the host's, and leads here | `TestNamesBelow` |
| A server that was broken into has records made in zones of others | The control plane takes from a server's edge only the record `_acme-challenge` for a `*.` name of a site on that very server, with the form of such a value. It goes as soon as the edge does not ask for it any more | `TestNamesBelow` |
| Visitors make the edge order certificates without end, by names that they think of | There is one for all names below, and none for a single one of them | `TestNamesBelow` (edge) |
| `*.example.com` of one site takes the visitors of another's name below | An exact name goes first, in the edge and in Apache | `TestNamesBelow` (webstack); the browser test |

### Signed domains

| Threat | Mitigation | Test |
|---|---|---|
| Somebody on the way gives false answers for a domain | DNSSEC, with one click. Whoever checks signatures takes no others | `dns.sh dns-signed` |
| Turning it off, removing the zone or leaving makes the domain vanish for days | The signatures stay until the registry has had no key for two days. While it has one, the zone cannot be removed | `TestSignedZones` |
| The registry has another key, by mistake or after an attack at the registrar | The page says so at the top, and an email goes to the customer and the staff | `TestSignatureAlert` |
| A key is read from the database or from a backup of it | It is sealed with the key-encryption key, bound to its zone, as other secrets are. The name servers have it open, in files of PowerDNS's user | `TestSignedZones`; `dns.sh dns-attacks` |

### The name server

| Threat | Mitigation | Test |
|---|---|---|
| It is used to flood somebody: small questions in their name, large answers to them | The kernel lets through 100 questions a second over UDP for each network (`/24`, `/56`), after the first 500, before PowerDNS sees them. Others lose nothing, and the one who is flooded still gets answers over TCP. A flood of 3.2 MB brought its victim 85 KiB | `TestDNSLimit`; `dns.sh dns-flood` |
| It is asked for anything and answers for the whole internet | It has only the zones, and refuses all else. It is no resolver | `dns.sh dns-attacks` |
| Somebody copies a zone, and with it the list of all names | Only with a key. Without one, nobody gets it, also from the server itself | `dns.sh dns-attacks`, `dns-copy` |
| Somebody takes all its TCP connections | 20 for each address, of 500 | `TestEnsure` |
| A project's program changes zones, or reads keys | PowerDNS's API is on a socket in a folder that only root and its own user enter, and has a key besides. Its settings and data are not readable for projects. There is no port for it | `dns.sh dns-attacks` |
| A project's program takes port 53 | Ports below 1024 are root's. PowerDNS has them at the server's own addresses; if something else is there, the agent says so | `TestEnsureElsewhere` |
| PowerDNS has a hole, and somebody gets in | It runs as a user of its own, locked in by systemd as its makers ship it. They get what it has: the zones and their keys. Updates come from its makers' repository with the system's | – (operational) |
| Its data is lost or changed on the server | The agent looks once a minute whether all zones are there, and makes them again, with the same keys | `TestZones` (agent); `dns.sh dns-lost` |

### Name servers elsewhere

| Threat | Mitigation | Test |
|---|---|---|
| One that copies zones is broken into | It has a key of its own, with which one can read all zones, but change nothing here. It can give false answers to those who ask it, unless the domain is signed: the keys that sign stay here. Removing it makes its key worthless at once | `TestCopies`; `dns.sh dns-copy` |
| Somebody takes its key from Innkeeper | Only owners and system administrators see it, with a passkey used in the last 10 minutes, and the audit log says who did | `TestCopies` |

## Known gaps (accepted for now)

- **Nothing proves whose a domain is** before it leads here. The first customer who adds it has it.
- **All records are public**, and so are the names in a signed domain, as a list. The page says so.
- **One name server** is a single point of failure, unless there is a second one. The settings say so.
- **A key stays the same** until DNSSEC is turned off and on. There is no change of keys on the way yet.
- **A large flood** fills the server's line before the kernel can drop it. That is for the hoster, or for a second name server elsewhere.
- **The registrar** is the way round all of this: whoever gets into the account there has the domain. Its owner should lock it well.
- **The external audit has not been.** It comes before 1.0.
