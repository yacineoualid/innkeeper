# P2 · Shared hosting on one server: the plan in slices

**Status**: accepted. The owner took the five recommendations below on 2026-12-25. All eleven slices are built, as pull requests one on top of the other (2026-12-26). A twelfth came at the end, as the feature matrix had something that no slice had: suspending a project. Before `v0.2.0`, two things take a real server ([ADR-0043](adr/0043-the-exit-check-of-p2-and-v0.2.md), decision 6).

P2 lets other people in. Until now everybody who signs in works for the one who runs the server. After P2 a server has customers, who see their own projects and nobody else's, with their own mail and DNS. The [development plan](02-development-plan.md#113-milestone-contents-and-exit-criteria) sets its scope and its exit:

> **Exit**: 200 test accounts on one 8-core server pass the noisy-neighbour tests; restoring any object works; email passes SPF, DKIM, DMARC and reverse DNS checks.

The rules are those of the [P1 plan](p1-plan.md): vertical slices, in order, each with its design first, its guide, its threat note where it is sensitive, and its checks on Ubuntu and AlmaLinux. Two are added:

- **Nothing runs before it is used.** Mail, DNS and the scanner are installed by the agent when somebody first needs them, as MariaDB is. A personal server without mail stays as small as it is.
- **What P2 brings is for personal servers too.** Their owners get mail, DNS and the protection of sites, without customers or plans.

## Before P2 starts

- `v0.1.0` is released: [PR 97](https://github.com/yacineoualid/innkeeper/pull/97) merged, the release candidate tried on two rented servers.
- Slices 12 and 13 of P1 are merged.
- **For the owner, soon, as it takes time**: the servers for the mail slices must be allowed to send mail. Many providers close port 25 on new servers. [Hetzner](https://docs.hetzner.com/cloud/servers/faq/), for one, opens it on request, once somebody has been a customer for a month and has paid the first invoice. Besides, a domain whose DNS can point at them (D2 of the P1 plan).

## Decisions

| # | Question | Decided as recommended |
|---|---|---|
| D1 | **What comes first?** (a) Customers and plans, then DNS and mail. (b) DNS and mail, then customers. | **(a)**. Of the control plane's methods, 105 ask only whether somebody works for the host. Each must learn whose project it is about. DNS and mail bring dozens more, which would be written twice. (b) would give those with a personal server their mail sooner. |
| D2 | **Which mail server?** (a) Postfix, Dovecot and Rspamd, as the development plan has it. (b) Stalwart, one program for all of it, calendars included. | **(a)**. Both systems ship Postfix and Dovecot with their security updates, hosts know them, and cPanel keeps its mailboxes in Dovecot too, which makes moving them simpler (P4). Stalwart is promising, but its [first stable version](https://linuxiac.com/stalwart-1-0-open-source-mail-server-reaches-its-first-stable-release/) is two months old. |
| D3 | **FTP and WebDAV**, which the development plan has in P2. (a) Later, with the import from cPanel (P4). (b) Here. | **(a)**. SFTP, the file manager and the terminal do the same today. FTP is for people who bring old habits and programs from cPanel, and it is one more program that the internet can reach. |
| D4 | **Updating Innkeeper from the console**, which no milestone names. (a) A small slice at the beginning of P2. (b) Later, with clusters (P5). | **(a)**. An alpha has many releases. Today nobody hears of one, and an update means the command line. Security fixes must reach people. |
| D5 | **When are there releases?** (a) After each slice, as `v0.2.0-alpha.1` and so on. (b) One `v0.2.0` at the end. | **(a)**. People get mail before the AI is done, mistakes show while they are fresh, and the way of updating is used often. |

## The slices

Sizes as in P1: **S** is about one pull request, **M** two or three, **L** four or more.

### 1. Updates from the console (M)

The design is [ADR-0033](adr/0033-updates-from-the-console.md). It is three pull requests: hearing of a release, the program that installs it, and the button.

- The console shows a new release with its notes, and an alert says so for one with security fixes.
- **Update** checks the signature, backs Innkeeper up, updates the packages, and goes back if the control plane does not come up again. Sites run on meanwhile.
- Server checks: from the last release to this one through the console, and one that fails and goes back.

### 2. Customers (L)

The design is [ADR-0034](adr/0034-customers.md). It is five pull requests after the design: whose project a call is about, customers and their people, their panel, the way back in with the notices, and looking as a customer.

- **A customer is an organisation with people in it**, as the data model has it from the beginning. A project belongs to a customer, or to the host as today.
- Every method about a project asks whether the caller may touch *this* project, in one place, before anything else. A method that does not say how it finds its project is refused to all but staff.
- Roles in a customer: owner, member, and read-only. A person can be let in to one project only, such as a freelancer.
- Invitations by email, and a way back in by email for customers who lost their passkeys (ADR-0010 put both off until there was email).
- Staff can look at the panel as a customer sees it, with a reason, and it is audited.
- The panel for customers: their projects, their people, their notices. Nothing of the server or of others.
- Threat note. **A test calls every method of the contract as a stranger**, so that a new one cannot be forgotten. The browser test has two customers who try each other's addresses.

### 3. Plans, and a fair share for everybody (L)

The design is [ADR-0035](adr/0035-plans-and-a-fair-share.md). It is five pull requests after the design: what protects every server, plans, the fair share on the server, what people see, and customers who make projects themselves with the way there from a personal server.

- The profile **Personal shared**, and a way there from a personal server.
- A **plan** is a named set of limits, and of what may be used: containers, SSH, the number of sites, databases and mailboxes. A project has a plan, and exceptions of its own.
- The limits that a shared server needs besides (ADR-0005): reading and writing, PHP requests at once, connections and long queries in databases, and what projects may send out.
- Customers see how close they are to their limits, and hear when they reach one.
- Server checks: a project that takes all it can get, of each kind, beside one that must not notice.

### 4. DNS (L)

The design is [ADR-0036](adr/0036-dns.md). It is five pull requests after the design: zones on the name server, the section *Domains* with its editor, records and certificates of sites, a second name server with DNSSEC, and the checks as a whole.

- PowerDNS as the server's name server. Its own packages: those of Ubuntu 24.04 are of version 4.8, which [gets no fixes any more](https://doc.powerdns.com/authoritative/appendices/EOL.html).
- Zones with an editor that knows what is right, templates such as for Google Workspace, import of zone files, a history with undo, and DNSSEC.
- A domain added to a site gets its records by itself. Domains whose DNS is elsewhere work as today: the panel shows what to add.
- Certificates for `*.example.com`, which need DNS.
- A second name server: most registries want two, so zones can go to one elsewhere too.
- Threat note: who may have a domain that another customer has, or a part of it.

### 5. Mailboxes (L)

- Postfix and Dovecot (D2): domains, mailboxes with their own sizes, addresses that forward, and one that takes all the rest.
- Mail comes in and goes out encrypted, with the edge's certificates. Mail programs find their settings by themselves.
- SPF, DKIM and DMARC records, set where the DNS is here and shown where it is not. The panel says which of them are missing, and whether the server's name and address match.
- Mail goes out directly, or through a relay where a provider closes port 25. Projects can only send through the server's own mail server, so that slice 6 can stop one that sends spam.
- Mailboxes are in the backups, and one mailbox or folder can be put back.
- Threat note. Server checks with a second mail server of the test's own.

### 6. Spam and trust (L)

- Rspamd for what comes in: limits for each mailbox, lists, and learning from what people move to *Spam*. For what goes out: its signatures, and limits for each project and mailbox.
- **A mailbox or a site that suddenly sends to many is stopped**, and its owner and the staff hear of it. One such site can have the whole server's address refused by others.
- What became of a message: accepted, waiting, or sent back and why. For staff, the queue.
- Whether the server is on a list of spammers, and the reports that others send about our mail (DMARC, TLS).

### 7. Webmail (M)

- Roundcube on a host name of its own, opened from the panel without a password, as phpMyAdmin is.
- Rules for sorting mail, and answers while somebody is away.
- Not here: calendars and contacts. They get a design of their own once somebody asks.

### 8. Rules and a guard for sites (M)

- What the edge can do for a site by a setting, of which P1 had only the first ones: redirects and headers of one's own, a password before a site or a folder, lists of addresses that may or may not come in, and pages for errors.
- A **web application firewall**: Coraza with the OWASP rules, in the edge. It first only reports, for a site that turns it on. There is no number yet for what it costs, so the design begins with a measurement.
- Threat note, and the attacks of the OWASP rules' own tests in the server checks.

### 9. Harmful files, and advice (M)

- WordPress and its plugins compared with what their makers published, which finds most of what intruders change.
- ClamAV beside that, at night, one project after the other. Its makers ask for [3 GB of memory](https://docs.clamav.net/), so it never runs all the time, and small servers do without.
- Files that are found are set aside and can be put back.
- The **security advisor**: a list of what is not right on the server and in the projects, each with what to do: an old PHP, SSH with passwords, a domain without DMARC, updates that wait.

### 10. AI for the one who runs the server (L)

- Off and out of sight until there is a key. First a provider's own interface for Claude, and the one that most others understand too, which also serves models on one's own machines.
- A budget that ends, a record of all that was sent and answered, and nothing leaves before secrets are taken out.
- The **health advisor** explains and orders what slice 9's advisor and the alerts found. It makes up nothing of its own.
- The **copilot** answers questions about the server, with tools that can only read.
- Threat note: what a log line or a page written by a stranger can make a model do.

### 11. The exit check and v0.2 (M)

- 200 projects on a server with 8 processors, some of them badly behaved, with the times of the others.
- Every kind of thing put back from a backup: a file, a site, a database, a mailbox, a zone, a project, the server.
- Mail to the big providers, from a server with a name and an address of its own.
- What the way of a newcomer shows to be wrong, the guides, `v0.2.0`.

### 12. Suspending a project (S)

The design is [ADR-0044](adr/0044-suspending-a-project.md). It is two pull requests after the design.

- Staff suspend a project with a reason, and let it go on: its sites are closed, nothing of it runs, nobody signs in as it. Its mail still comes in, and everything is there again afterwards.
- The console's list of projects can be searched, and does something to several at once.

## What P1 leaves, and where it goes

| Left over | Goes to |
|---|---|
| NGINX as a second web server (ADR-0032) | Waits until somebody needs it |
| Backups to another server over SSH, which the wizard offered | Not offered any more: a bucket is safer ([ADR-0043](adr/0043-the-exit-check-of-p2-and-v0.2.md), decision 5) |
| Certificates for `*.example.com`, more settings of the edge | Slices 4 and 8 |
| A page cache's store for WordPress's own objects (Valkey) | P6, as the development plan has it |
| Deploying with Git | P6 |
| Reading `cpmove` archives of real servers (ADR-0018) | P4, from reports of hosts who have cPanel ([D2](p4-plan.md#decisions)) |

## What P2 leaves, and where it goes

| Left over | Goes to |
|---|---|
| FTP and WebDAV (D3) | P4, with the import from cPanel |
| Mailboxes from other servers, and from a list ([ADR-0037](adr/0037-mailboxes.md)) | P4 |
| MTA-STS, DANE and BIMI ([ADR-0038](adr/0038-spam-and-trust.md)) | P7 |
| Calendars, contacts for phones, shared folders | A design of their own once somebody asks |
| Dynamic DNS, and records at other providers ([ADR-0036](adr/0036-dns.md)) | P7 |
| Known holes in WordPress's plugins ([ADR-0041](adr/0041-harmful-files-and-advice.md)) | P6, with its smart updates |
| Scanning files while they are written | After 1.0 |
| Suspending by itself, for bills | P3 |

## Risks

- **Slice 2 touches everything.** A single forgotten check shows one customer another's data. So the check is in one place, methods are closed until they say whose they are, and a test asks each as a stranger.
- **Mail from a new address is distrusted**, whatever we do. The relay is a full alternative, not a last resort, and the panel says honestly what is wrong.
- **Memory.** Mail, DNS and the scanner on a server with 4 GB, beside MariaDB, PostgreSQL and the sites. Each design begins with a measurement, and the guide says what a server needs for what.
- **The name server and the mail server are reached by everybody**, as the edge is. They get the same care: own users, small sandboxes, and limits against being used to attack others.
- **Review time** stays the pace-setter.
