# 0029. Monitoring, alerts, the firewall and Guard

- **Status**: Accepted (2026-12-24)
- **Date**: 2026-12-24

## Context

Slice 10 of the [P1 plan](../p1-plan.md) asks for:

- numbers of the server, and the requests and errors of each site, in the panel and the console;
- an email on a few fixed rules: a disk filling up, a failed backup, a site down;
- a firewall with the ports that each role needs, shown in the console;
- **Guard**: addresses are banned after failed sign-ins to the panel and SSH.

What exists: the agent reports facts that rarely change, such as the size of the memory, and no numbers over time. The edge sees every request and counts none. Emails about backups work (ADR-0028, decision 10). The installer opens ports if `ufw` or `firewalld` runs, and does nothing otherwise, so on most rented servers there is no firewall at all. The panel slows down addresses that ask too often. SSH has no such limit on Ubuntu 24.04.

Facts that shape the design (the lab is below):

- **ADR-0007 chose VictoriaMetrics for numbers.** It is made for millions of series. A personal server has some hundreds.
- **An address in sshd's log can be made up.** sshd writes the user name into the line as it came. In the lab, a sign-in as `a from 9.9.9.9 port 22 ssh2` gave `Failed password for invalid user a from 9.9.9.9 port 22 ssh2 from 127.0.0.1 port 41196 ssh2`. Whoever reads the first address bans a stranger. And every project can write lines to the system's log that say they are from sshd.
- **Several firewalls add up.** A connection must pass all of them. Ours cannot open what `ufw` closed.
- **A firewall can lock its owner out**, and so can a ban.
- **Innkeeper cannot tell anybody that its own server is off.**

## Decision

### Numbers

1. **They are kept in PostgreSQL for now, not in VictoriaMetrics** (Q1). This changes when ADR-0007's decision 6 takes effect, for numbers and logs: VictoriaMetrics comes when there are many servers (P5), or earlier if the numbers outgrow PostgreSQL. *(Changed with the [plan of P5](../p5-plan.md#12-many-servers-at-a-glance-m) on 2026-12-30: it comes only when they do. 2,000 projects need about 6.4 GB.)* All access goes through one package, so that it can be exchanged.
   - Kept: every minute for 2 days, and every hour for 90 days.
   - In the lab, 100 sites and 50 projects took 160 MB for that, and a chart was read in under a millisecond.
   - They are left out of Innkeeper's own backup, which would grow many times over.
2. **What is measured**, once a minute, by the agent. It sends the numbers over its stream, and keeps up to an hour of them while the control plane is away.
   - *The server*: processor, load, memory, swap, disk space and inodes of each disk that Innkeeper uses, reading and writing, network, programs ended for lack of memory, and whether the edge, the web server and the databases' services run.
   - *Each project*: processor, memory, processes, reading and writing, from the kernel's own accounts of its slice. What MariaDB and PostgreSQL do for a project is not in it, as they serve all.
   - *Each site*: requests by kind of answer (2xx, 3xx, 4xx, 5xx), bytes sent, and how long the first byte took, in eight steps.
3. **The edge counts the requests**, in memory, for the hosts in its table only. **It keeps nothing about visitors**: no addresses, no pages, no browsers. Statistics about visitors are for an app such as Umami, which is in the catalogue.
4. **Where they are shown.** Console: a page for each server, with charts for an hour, a day, a week and 90 days. Panel: the project's use of the server, and each site's requests, errors and response times. The charts are part of `@innkeeper/ui`, without a new library, and each can be read as a table too.

### Alerts

5. **Six fixed rules.** Each opens an alert, which is shown on the console's Overview and the project's page until it is over:

   | Alert | Begins | Ends |
   |---|---|---|
   | A disk is filling up | 90% of the space or the inodes used; again at 97% | under 85% |
   | A site is down | three checks in a row failed | two went well |
   | A service does not run: the edge, the web server, MariaDB, PostgreSQL | after 5 minutes | when it runs |
   | A server does not report | after 5 minutes | when it does |
   | A certificate is not renewed | 10 days before it expires | when it is renewed |
   | Backups have a problem | as in ADR-0028 | as there |

   The edge renews a certificate when a third of its time is left. That is 15 days once Let's Encrypt's last for [45 days](https://letsencrypt.org/2025/12/02/from-90-to-45.html), so with 10 days left, renewing has failed for days. Rules of one's own come later.
6. **How a site is checked.** The agent asks the edge on its own server for the site's first page, over HTTPS and with its real certificate.
   - Down means: no answer within 10 seconds, or an answer of 500 or more. "Not found" and "forbidden" are answers.
   - Every 5 minutes, spread out, as each check makes WordPress work for a moment. When visitors get errors, or a check failed, it is every minute.
   - Checked are sites that have a certificate and are open to visitors. **Watch this site** turns it off for one.
   - It cannot see that the domain or the provider's network fails, as it asks from inside.
7. **Emails** go to owners and system administrators through the relay, as those about backups do. What begins together comes in one email, there are at least 5 minutes between two, one reminder a day while something lasts, and one when all is well. If a server is away or the edge is down, there is one email about that and not one for each site.
8. **A watchdog outside** (Q5). Settings takes an address that Innkeeper calls every minute while it is well, such as one from [Healthchecks.io](https://healthchecks.io/docs/http_api/) or from an Uptime Kuma elsewhere. When the calls stop, that service tells the owner. Only the call is sent, and nothing about the server.

### The firewall

9. **Innkeeper has a firewall of its own**, in an nftables table: everything from outside is closed, except
   - **SSH**, on the port that sshd listens on. The agent looks it up, and the rule cannot be removed;
   - **80 and 443**, also over UDP for HTTP/3, on servers with the edge;
   - **the panel's port**, if the panel is not behind an SSH tunnel;
   - **8444** for other servers, once there are any. Today it is open from the start;
   - ports that the owner adds, each for everyone or for chosen addresses.

   What the server itself begins is not limited.
10. **If `ufw` or `firewalld` runs, the server's firewall stays theirs.** Innkeeper then changes nothing. The console says so, and names the ports that are missing there. Two firewalls at once would leave everyone wondering which one closed a port.
11. **Nobody should lock themselves out.**
    - Before it is turned on, the console shows which programs listen to the outside and would be closed, with their ports, to be ticked.
    - After turning it on or changing it, the page asks to try a new connection, and then to press **Keep**. Without that, the server itself goes back after 2 minutes, even if the agent is gone.
    - It is on from the start on new servers (Q2). An update never turns it on. On the server's own console, `innkeeperd firewall off` turns it off.

### Guard

12. **What counts as a failed sign-in.**
    - *SSH*: a connection that ended without signing in, once each, however many keys it tried. The agent follows the journal. It takes only lines that **the journal itself** marks as root's and as the SSH service's, and reads the address from the end of the line.
    - *The panel*: refused passkeys, and wrong recovery codes, invitation links and setup links. *The agents' port*: wrong join tokens.
    - The user names that were tried are not kept: people type passwords there by mistake.
13. **When an address is banned**: 5 failures within 10 minutes for SSH, 10 for the panel. The first ban lasts 15 minutes, then an hour, 6 hours, a day, and a week, if the address comes back within 30 days. An IPv6 address counts with its /64 network.
    - The control plane decides, so there is one list for all servers, and every server gets each ban.
    - While the control plane is away, bans that exist go on, and new ones wait.
14. **A ban closes SSH, the panel and the agents' port, and not the sites** (Q3). Connections that are open stay open.
15. **Never banned**: the server itself and the other servers, addresses on a list in Settings, and any address from which an owner or administrator signed in to the panel, or somebody who is not a project over SSH, in the last 30 days. Their failures are shown.
    - A ban can be lifted in the console, or with `innkeeper-core guard unban ADDRESS` on the server.
16. **Bans work beside `ufw` and `firewalld`**, as a drop is final whoever says it. They have a table of their own.
17. **Sign-ins to WordPress are slowed down by the edge** (Q4). After 10 failed ones from an address within 5 minutes, it answers "too many requests" to `wp-login.php` for a while; for `xmlrpc.php` the limit is 60 requests. Nobody is banned for it: behind a proxy such as Cloudflare, all visitors come from the same addresses. It can be turned off per site.

### And

18. **Who sees and does what**: a project's numbers and alerts are for those who see the project; servers, the firewall and Guard for those who manage servers. Each change to the firewall, each ban lifted, and changes to the list are in the audit log. Bans are not, as strangers could fill it; they have their own list, for 90 days.
19. **Server checks**, on both systems:
    - the numbers of a project that uses the processor, and requests counted right, by kind;
    - a site that breaks, the email, and its return; a small disk that fills up;
    - from another network: what is open, what is closed, the way back without **Keep**, and a ban that ends;
    - hostile: made-up user names, a project that writes sshd's lines, and an administrator's address that fails.
20. **Pull requests:**
    1. numbers of servers and projects, with the charts;
    2. numbers of sites;
    3. alerts, the check of sites, and the watchdog;
    4. the firewall;
    5. Guard, and WordPress's sign-ins;
    6. the threat note, the guides and the attacks.

**Not in this slice**: logs to search through; alerts by other ways than email, and rules of one's own; checks from outside; a status page; limits on what projects send out, such as spam, which come with email in P2; blocking by country; a web application firewall; a project's disk use, which comes with quotas.

## Questions for the owner

The owner took all five recommendations on 2026-12-24.

| | Question | Recommended and decided |
|---|---|---|
| Q1 | **Where the numbers are kept** (changes an accepted decision, ADR-0007). (a) In PostgreSQL for now, and in VictoriaMetrics when there are many servers. (b) In VictoriaMetrics from the start. | **(a)**. One service less to install, update, protect and give memory to on a small server. (b) fits better from some thousands of sites on. |
| Q2 | **The firewall on a new server.** (a) On from the start, if no other firewall runs. (b) Off, until the owner turns it on. | **(a)**. Whoever does not think of it needs it most. What a project opens by accident is then not open to the world. |
| Q3 | **What a ban closes.** (a) SSH, the panel and the agents' port. (b) Everything, the sites too. | **(a)**. Offices and mobile networks share one address among many people. With (b), one person's wrong key closes a shop to all of them. |
| Q4 | **WordPress's sign-ins.** (a) Slowed down by the edge, in this slice. (b) Later, with the rest of Guard. | **(a)**. It is what robots attack most on such a server, and the edge sees it anyway. The plan has it later; it is a small addition. |
| Q5 | **A watchdog outside.** (a) An address to call every minute, if the owner enters one. (b) Later. | **(a)**. Without it, nobody hears of a server that is off. |

## Lab (2026-12-24)

In Claude's container: Ubuntu 24.04 and AlmaLinux 9.9 with their own systemd and sshd, and two networks beside each other for the firewall.

| Tried | Result |
|---|---|
| **PostgreSQL**: 1 server, 50 projects and 100 sites; minutes for 2 days, hours for 90 | 761,000 rows, 160 MB. One site's day in minutes: 0.7 ms; its 90 days: 0.5 ms; all sites' last hour: 17 ms |
| **VictoriaMetrics 1.158.0** with the same minutes | 28 MB of program; 24 MB of memory when empty, 230 MB after the numbers were loaded, all at once; an answer in 2 ms |
| Wrong passwords, unknown users, keys that do not fit, and rubbish, sent to sshd | One line at the end of each connection that had a user name, on both systems, with the true address last. Rubbish gives other lines |
| A user name that looks like the end of a line | Both sshds log it as it is: two addresses in one line |
| A project writes sshd's lines to the log, in four ways, one with sshd's process number and one with the journal's own fields | All arrived with the project's own user number, which it cannot change |
| **AlmaLinux 9.9's sshd** (9.9) | Punishes addresses by itself, for some seconds at first. Ubuntu 24.04's (9.6) does not |
| The firewall's rules between two networks | Open: 22 and 443. Closed: 4444. An open connection went on while the rules were loaded anew, and through a ban |
| A ban of 3 seconds | 22 closed, 443 open; after 3 seconds, 22 open again |
| 10,000 bans at once | 24 ms, and 3 ms for one more |
| Our table opens 443, and another one drops it | Closed |

**Not tried**: IPv6, which the container's kernel does not have; `ufw` and `firewalld` themselves; a real attack; a server with a provider's network.

## As it was built (2026-12-24)

Building it brought these refinements. The owner confirmed the second one on 2026-12-24.

- **Decision 7**: something that comes and goes is told of three times a day, and after that only once it has lasted an hour. A project with a restless site could otherwise fill the administrators' mailboxes.
- **Decision 11**: on a new server, the firewall stays off if programs that it would close can be reached from outside at that moment, and the console asks what to do. Otherwise Innkeeper would cut off what the server did before it came. On a fresh rented server, it is on from the start.
- **Decision 12**: over SSH, only connections that named a user count. Monitoring services and port scanners connect and leave, all day.
- **Decision 12**: calls to the panel that a browser marks as coming from another site do not count, so that no web page can have its visitors banned.
- **Decision 15**: the list of addresses that are never banned is on Guard's page, and not in Settings.
- **Decision 17**: only the sign-in itself is refused; the form and the site stay open. Each host name of a site counts by itself.

## Consequences

- **No new service** on the server, and no new library in the panel.
- **The control plane's database grows**: by 160 MB with 100 sites, and by less with fewer.
- **A server that the owner uses for other things too** needs those ports opened once. The console names them.
- **With the firewall on, the kernel keeps a list of connections.** A flood can fill it. That is so with every common firewall.
- **Attacks from many addresses, one try each, are not stopped by bans.** Keys instead of passwords do that, and the console says so when sshd takes passwords.
- **The check of a site is a visit**: it shows in the site's own logs, though not in Innkeeper's numbers.
- **Email is the only way to be told**, and needs a relay.

## Alternatives considered

- **Prometheus, Netdata or a hosted service** for the numbers: each brings a second interface, its own sign-in and its own agent.
- **fail2ban or CrowdSec** for bans: good and well known. fail2ban reads the log with patterns that must be kept up with each program, needs Python, and knows one server only. CrowdSec sends the attackers' addresses to its maker unless told not to. Both would need their own screens in the panel, and neither knows who signed in to it.
- **Only sshd's own penalties**: Ubuntu 24.04's version does not have them, and the panel would not be covered.
- **Managing `ufw` and `firewalld`** instead of a table of our own: two programs with different ideas, and neither is on a fresh rented server.
- **Checking sites from the control plane, or from outside**: from outside would be best, and needs a server elsewhere. The watchdog covers the worst case.
- **An alert for each error** a visitor gets: nobody reads the tenth email.
