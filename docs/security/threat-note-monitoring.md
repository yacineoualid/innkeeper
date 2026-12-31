# Threat note: monitoring, firewall and Guard

This note covers P1's slice 10 ([ADR-0029](../adr/0029-monitoring-firewall-and-guard.md)): the numbers that servers, projects and sites give, the alerts made of them, the firewall, and the bans after failed sign-ins. What a server may tell the control plane at all is in the [note on servers](threat-note-nodes.md), and the edge's other duties in the [note on the edge](threat-note-edge.md). It is listed for the external security audit.

## Assets

- **The way in.** Whoever can close SSH and the panel to an administrator, or open a server's ports, holds the server.
- **That something is noticed**: a site that is down, a disk that fills up, somebody who tries passwords.
- **What is known about visitors and strangers**: addresses, and what they typed as a user name.
- **The administrators' attention.** Alarms that cry all the time are turned off.

## Threats and mitigations

### Numbers

| Threat | Mitigation | Test |
|---|---|---|
| The numbers tell who visited a site, and what they read | The edge counts by host and by kind of answer, in memory. No address, page or browser is in it. For [page views](../adr/0077-page-views.md) it looks at the browser's name and at what a request is for, and keeps neither | `TestTraffic`, `TestPageViews` |
| Somebody makes a site look busier than it is, with a program that calls itself a browser | Nothing hinders that. The numbers are for the customer alone, and nothing is paid or decided by them | |
| A project makes up numbers, or reads those of others | They come from the kernel's own accounts of each control group, and from the edge, whose control socket only root and `innkeeper` can open. A server's numbers count only for the projects and sites that are on it | `TestMeasure`, `TestRecord`; `guard.sh guard-attacks` |
| Numbers fill the database: a server that sends too many, or strange ones | Each report is cut to what a server can have, what lies outside the last hour is left out, and values are capped. Minutes go after 2 days and hours after 90 | `TestStrangeNumbers`, `TestCondense` |
| Strangers fill the edge's memory with made-up hosts | Only hosts in the routing table are counted | `TestTraffic` |

### Alerts and the watchdog

| Threat | Mitigation | Test |
|---|---|---|
| A project uses the check of its site against the agent, which is root: it answers without end, sends the agent elsewhere, or leaves it waiting | The agent reads no body and at most 1 MB of a header, follows no redirect, talks to its own edge alone, and gives up after 10 seconds. What it reports is one of a few fixed sentences | `TestSite` |
| The same, once a day, when the agent reads the first page for [the site's picture](../adr/0079-pictures-of-sites.md) | It reads at most 512 KB, goes from one tag to the next and builds nothing, follows three redirects at most and only to the site's own names, and still talks to its own edge alone. Addresses and a colour come of it, of a fixed form, and the control plane checks them again | `TestLook`, `TestRead`, `TestSiteFace` |
| A site's picture on the first page runs something in the panel, reads what its people do, or has them click | The site is in a frame in a frame, both locked: no script runs, no form is sent, nothing opens. It gets no cookie and not the panel's address. The panel's own policy still allows nothing from elsewhere: only the page of the picture does, for the one name that the site has, and it has no script | `TestServePicture`; tried with Chromium |
| Somebody sees the picture of a site that is not theirs | The page of the picture asks who it is, as every call does | `TestServePicture` |
| A project floods the administrators with emails, with a site that breaks every few minutes | What comes and goes is told of three times a day, and then only once it has lasted an hour. There are five minutes between two emails | `TestRestlessSite`, `TestTellTogether` |
| A customer reads of the host or of other customers in an email or on the page of backups | Each alert and each backup problem goes to those whom it is about, in an email of their own. What a server says of a failed backup reaches customers without the names of servers, buckets and folders | `TestWhoIsTold`, `TestTellCustomers`, `TestWhatCustomersRead` |
| Nobody hears that something is wrong, as everybody turned the emails off or a customer has nobody yet | The console shows all to the staff. Projects of a customer without an owner count as the host's. What is wrong stays untold until somebody wants to hear of it | `TestWhoIsTold` |
| Words of a server's or a project's in an email or on the console do something there | Emails are plain text of one line for each alert, without control characters. The console writes text, never HTML | `TestSiteAlert` |
| The control plane is gone, and nobody notices | The watchdog outside is called only after the rules were looked at with the database, so its calls stop with either | `TestWatchdog`; `alerts.sh watchdog-called` |
| The watchdog's address is a secret of a kind: whoever knows it can keep the watchdog quiet | It is shown to those who may read the settings only, and is in no log and no error message | `TestWatchdog` |
| Somebody has the control plane call an address inside the network | Only owners and system administrators can set it, who hold the servers in any case. The answer is not shown, only its status | `TestTryWatchdog` |

### The firewall

| Threat | Mitigation | Test |
|---|---|---|
| A program can be reached from outside that nobody meant to open: a project's on every address, a database, an old service of the system's image | Whatever is not on the list is dropped, over IPv4 and IPv6. New servers have it on from the start | `firewall.sh outside-reach`; `guard.sh guard-attacks` (a project's program) |
| An administrator locks themselves out | The port of sshd is looked up and cannot be closed. What closes anything is tried for two minutes, and the way back is systemd's, prepared before the change, so it needs neither the agent nor the panel | `TestFirewallTrial`; `firewall.sh firewall-agent` (the agent is stopped meanwhile) |
| Innkeeper closes something that was in use | On a new server it stays off if other programs can be reached, and says so. An update never turns it on. It leaves `ufw` and `firewalld` alone | `TestCautiousFirewall`, `TestOtherFirewall`, `TestNewServer` |
| The rules go away: another program empties nftables, or the server starts again | The agent loads them again within half a minute. At boot they are there before the network | `firewall.sh firewall-flush`; `TestFirewall` |
| A project changes the rules, or ends a trial | It has no right over nftables, over systemd's units, or over the files | `guard.sh guard-attacks` |
| Text that somebody typed as an address ends up as a rule | The control plane and the agent each parse addresses and write them anew | `TestFirewallRules`, `TestSetFirewallRefuses` |

### Guard

| Threat | Mitigation | Test |
|---|---|---|
| Somebody guesses passwords or keys over SSH | Five failed connections within ten minutes close SSH, the panel and the port for servers to the address, on all servers, for longer each time | `TestBans`, `TestGuard`; `guard.sh guard-fail`, from another network |
| **Somebody has others banned**: with user names that look like sshd's own lines, or as a project that writes such lines to the system's log | The address is read from the end of the line, behind whatever was typed. The journal itself notes who wrote a line, and only root's lines from sshd's unit count | `TestReadSignIns`; `guard.sh guard-forge` (both, on a real sshd) |
| A web page has its visitors' browsers fail to sign in, so that they are banned from the panel | Calls that a browser marks as coming from another site are not counted. Others than reads are refused in any case | `TestAnotherSite` |
| The administrator is banned: by their own mistakes, or by a stranger behind the same address | Addresses from which an administrator or a user of the server signed in within 30 days are never banned. Another address, or `innkeeper-core guard unban` on the server, lifts a ban | `TestSpared`, `TestLift`; `guard.sh guard-trust`, `guard-unban` |
| A project makes its address one that is never banned, to try the keys of others from there | Its own sign-ins do not count for that | `TestReadSignIns` |
| Visitors lose the sites because somebody with their address is banned | A ban leaves the sites open | `guard.sh`, `firewall.sh outside-reach` during a ban |
| What people typed as a user name, often a password by mistake, is kept | The agent does not send it, and the control plane does not know it | `TestReadSignIns` |
| Strangers with many addresses fill the database, or keep the servers busy with new lists | An IPv6 address counts with its /64. Failures are kept for ten minutes, and at most 100,000 bans. The servers get the newest 10,000, in fewer and fewer changes the more there are | `TestNetworks`, `TestBans`, `TestSignInsUntilSent` |
| Bans stop working, and nobody knows | The console names the servers that could not use them. The agent loads them again if they are gone | `TestSync`, `TestGuard` |

### Sign-ins to WordPress

| Threat | Mitigation | Test |
|---|---|---|
| Somebody guesses passwords of a WordPress | Ten wrong ones within five minutes from an address and for a host, and 60 calls to `xmlrpc.php`, then the edge refuses more. Attempts count before WordPress has answered, so that a hundred at once are not more | `TestSignInLimit`, `TestSignInsAtOnce`; `guard.sh wordpress-guess` |
| The limit is passed by, with another way to write the path | It works on the resolved path, and for whatever comes behind the script's name | `TestSignInLimit` |
| Somebody keeps the owner of a site out by guessing | It counts by address, and the site itself stays open. Behind a proxy with one address for all, it can be turned off for the site | `TestSignInLimit` |
| Many addresses fill the edge's memory | At most 50,000 are remembered | `TestSignInsAtOnce` |

## Known gaps (accepted for now)

- **Many addresses that try one password each are not noticed.** Guard counts by address. SSH with keys alone is the answer to that ([how to](../admin/guard.md#better-still-no-passwords-over-ssh)).
- **A server is believed.** Whoever is root on one of them can have any address banned on all, but those of the administrators, or have one called trusted. They can also make up that server's numbers.
- **An administrator who is somewhere new**, behind an address that a stranger shares, can be banned from the panel and SSH. The guide says what to do.
- **From a server itself, passwords can be tried without a ban**, as it is never banned. This is shown.
- **Docker opens its ports past the firewall**, as it does past others.
- **What goes out is not limited**: a project can reach other servers' ports and send spam. Limits for that come with email.
- **The limit for WordPress knows `wp-login.php` and `xmlrpc.php` alone**, not the sign-in forms of shops and other plugins, and counts apart for each host name of a site.
- **IPv6 has only been tried in the unit tests**, and the rules against nftables itself: the server checks' networks have none.
- **Addresses that failed are kept for 90 days.** They are personal data in some countries; the privacy notice for customers comes with the store.
- **Whoever is root on the server can turn all of this off**, and change what it says.
