# P5 · More than one server: the plan in slices

**Status**: accepted. The owner took the recommendations D1 to D9 on 2026-12-30.

After P4 a host can live from Innkeeper, and bring everything along. But all of it is on one server, or on several that know nothing of each other. A second server can join today and hold projects, with a front door of its own. Then a new project goes to the first server in the list unless the staff chooses, no project can move, and if a server dies, its projects are [made again by hand](admin/recovery.md). P5 changes that. The [development plan](02-development-plan.md#113-milestone-contents-and-exit-criteria) sets its scope and its exit:

> **Exit**: a 5-node test cluster with 2,000 accounts; 100 live migrations in a row with no failed requests under load; losing any non-control node loses no data.

The last part is said otherwise now ([D6](#decisions)): *if a server is lost, its projects are back on the others, and no more than the last hour is missing.*

The rules are those of the plans before: vertical slices, in order, each with its design first, its guide, its threat note where it is sensitive, and its checks on Ubuntu and AlmaLinux. Four are added:

- **One server stays as simple as it is.** Whoever has one sees nothing of all this, and pays for none of it: no more programs, no more memory.
- **A project is in one place, and everybody knows which.** Two servers that both think they have it would both take orders and send mail. So a server that comes back after its projects were put elsewhere starts none of them.
- **A server that was broken into does not open the others.** It can ask them for what its own projects need, and for nothing else.
- **The servers go on without the control plane**, as they do now. No visitor needs it.

## What is there already

More than one would think. Servers [join with a token](admin/servers.md), and their agents get what they are to do from the control plane. A project's user number is [the same on every server](adr/0013-desired-state-sync-and-hosting-accounts.md), so files keep their owners. The edge [can hold requests](adr/0006-edge.md) while a site changes its place. Every server can be [a name server](admin/domains.md#a-second-name-server), bans hold on all, and updates go [from one to the next](adr/0033-updates-from-the-console.md). And P4 has built nearly all steps of a move: a first copy that takes its time, a second one of what has changed, a short pause, a comparison, an old server that leads on, and a way back.

What is tied to one server: databases, mailboxes and apps are only reached from within; certificates lie where they were issued; and mail programs, SFTP and FTP have the address of one server in their settings.

## Before P5 starts

- **P2, P3 and P4 come into `main`** (D1). Today, 252 pull requests lie one on top of the other. P5 changes what lies at the bottom: the front door, databases, mail and backups. Each fault that somebody finds down there would have to be carried up through all of them, and through those of P5.
- **For the owner**:
  - **The two rented servers** that `v0.1.0` needs can do the first slice as well. Please keep them some days longer.
  - **At the end, five servers for a day.** At [Hetzner](https://www.hetzner.com/cloud/general-purpose/), for one, a server with 4 processors of its own and 16 GB costs 0.1178 euros an hour, so five cost about 14 euros a day, without VAT. On the day of this plan, the page said that none was to be had just then.

## Decisions

| # | Question | Decided as recommended |
|---|---|---|
| D1 | **When do we begin?** (a) With slice 1 at once, as it only measures. With the others once P2 to P4 are in `main`. (b) With all at once, on top of the pile. (c) After the first hosts have lived with `v0.3` for some months. | **(a)**. Slice 1 touches nothing of the product, and tells us whether the rest can be kept. With (b) there is more to show, and the release comes later ([risks](#risks)). (c) is right for the later slices: whoever has two servers will tell us what they miss. |
| D2 | **What comes first?** (a) Surviving the loss of a server, then moving. (b) Moving first. | **(a)**. A second server doubles the chance that one of them breaks, so it has to help on that day. It is also the smaller half: a project that can be put back elsewhere from its backup is half a move. |
| D3 | **How are the servers arranged?** (a) Every server is whole. A project is on one of them, with its files, databases, mail and apps. (b) As the development plan has it: servers for websites, others for databases, others for mailboxes. | **(a)**. Those who come to us have a handful of servers, and not hundreds. If one of five whole servers fails, a fifth of the customers notice. If the one for databases fails, all do. A page of WordPress asks its database [fewer than 50 times if it is well kept, and hundreds of times if not](https://www.kualo.com/knowledgebase/wordpress-optimisation/understanding-and-reducing-database-query-load-in-wordpress), and with (b) each question goes over the network. The price of (a): no project can be larger than a server. The roles stay in the settings, so mailboxes or databases of their own can come once somebody needs them. |
| D4 | **How do servers talk to each other?** (a) With encrypted connections of our own, and the certificate that each server got when it joined. (b) WireGuard, as the development plan has it. | **(a)**. With whole servers there is little to say: requests of visitors, sign-ins, and the copy of a move. (b) joins the *networks*: whoever breaks into one server then stands before every door of the others. It also needs a part of the kernel that Red Hat calls [an unsupported preview](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/9.4_release_notes/technology-previews) in version 9, and AlmaLinux is made from that. With (a), a server that is removed is locked out by the list that is there. |
| D5 | **Where do visitors arrive?** (a) At the server that has the project. After a move, the old one leads on until the DNS has followed. (b) Always at front servers, which only pass on. | **(a)**, with (b) for whoever wants it (slice 11). It needs no more machines, and visitors do not go a longer way. As every server can lead on, no address has to change for a move. |
| D6 | **How much may be lost with a server?** (a) At most an hour, for the plans that say so, and a day for the others. (b) Nothing: everything is written to two servers at once. (c) A day, as now. | **(a)**. (b) makes every order in a shop wait for a second server, and needs twice the disks, for files, mail and two kinds of databases, each in its own way. That is a product of its own. An hour looks within reach, and slice 1 measures it. It changes the exit, so it was the owner's to say. |
| D7 | **Where do backups go?** (a) To a bucket, as now, or to a server of one's own that takes new ones and never deletes on request. (b) Only to a bucket. | **(a)**. We refused backups to another server, as [whoever breaks in here would have the key to there](adr/0043-the-exit-check-of-p2-and-v0.2.md). [restic's own server](https://github.com/restic/rest-server) has a mode that solves this: it lets nobody delete or change what is there. Old backups are then cleared away by the backup server itself. |
| D8 | **Who decides that a project moves?** (a) Innkeeper proposes, and a person clicks. By itself it moves one only if a customer buys a plan that lives on other servers, and at night. (b) It evens out by itself. | **(a)**. A move that nobody asked for, and that goes wrong, costs more trust than a server that is a little fuller. Once hundreds have gone well at real hosts, (b) is a small step. |
| D9 | **May customers choose the place?** (a) Yes, if the host gives places a name, such as *Germany* and *USA*. Nothing goes to another place unless they ask. (b) Only the staff knows of places. | **(a)**. For many it is the first question, for their visitors or for the law. It costs a line in the shop. |

Releases are as before: `v0.6.0-alpha.1` and so on, after each slice. ([P6](p6-plan.md#decisions) comes first, and is `v0.5`.)

## The slices

Sizes as before: **S** is about one pull request, **M** two or three, **L** four or more.

### 1. What has to be proven first (M)

It builds nothing. It measures, on two servers that are really apart, and ends in a decision record: [ADR-0073](adr/0073-moving-without-a-break.md). The lab has said yes to both numbers. The two rented servers still have to.

- **A site changes its server under load.** This is the run that [ADR-0006](adr/0006-edge.md) still waits for: no request may fail, and none may wait longer than it is held.
- **A database follows while people write into it.** MariaDB can follow [one database of another server](https://mariadb.com/kb/en/multi-source-replication/) beside its own work. For that, the other has to keep a [log of all changes](https://mariadb.com/kb/en/activating-the-binary-log/), which ours do not today. PostgreSQL can follow, too, but [leaves out](https://www.postgresql.org/docs/16/logical-replication-restrictions.html) counters, large objects and changes to tables. Beside that, we try the simple way: copy everything, then hold the visitors and copy only the tables that have changed. How large can a database be for that, if nobody is to wait longer than five seconds?
- **Backups every hour** of 400 projects: how long they take, what they cost the server, and what the bucket.

### 2. Servers that know each other (M)

- Each server can reach each other one, through one door, with its certificate (D4). It works between two providers, too.
- What may be asked there is a short list, and each question names a project that the asking server has, or is about to get.
- The page *Servers* says whether they reach each other, how long the way is, and what is in the way if not. The firewall opens what is needed, to the other servers only.
- A server that is removed is refused by all others at once.

### 3. Where a project goes (M)

- **Groups of servers**, each with a name. A plan says to which group its projects go. [Enhance](https://enhance.com/docs/server-management/server-groups.html) has that, and so have the [server groups of WHMCS](03-feature-parity-matrix.md).
- **Within a group, to the one with the most room**, by what is really used and not by what was promised: space, memory, processor. Never to one that is full, away, or being emptied. *Full* is for the host to say.
- **A place for customers** (D9): the shop asks, if there is more than one.
- **A server for one customer or one reseller alone.** It can be sold as a product.
- Whoever chose *This server only* in setup can change to several later, without starting again.

### 4. A server is lost (L)

- **Is it really gone?** Perhaps only the way from the control plane to it is cut, and its visitors are served as ever. So Innkeeper asks the other servers whether they reach it, and looks at its sites from outside. If it still answers, the page says so, and what would happen to the orders of these minutes.
- **Then one click for all its projects**: each is made on the servers that are left, from its last good backup, with files, databases, mail, passwords, jobs and domains. The host can say which plans come first.
- The page says beforehand how old each backup is, and what does not fit anywhere. Afterwards it says what became of each.
- The DNS follows by itself where the zone is here. For the others there is the [letter of the switch](adr/0064-the-switch.md).
- **If the lost server comes back**, it starts none of them. The files stay there, so that what was written since the last backup can be fetched by hand.
- Certificates belong to the project, and no longer to a server. So they are in the backups, too, and a site has HTTPS at once in its new place.
- Customers get a message, which the host reads first. The status page says so already.

Enhance [has this](https://enhance.com/docs/server-management/disaster-recovery.html), but the password of each mailbox must be set by hand afterwards. Here they stay.

### 5. Backups every hour, and on a server of one's own (M)

- A plan says how often: every night, every six hours, or every hour. A project takes a second or two each time, and [does not stop for it](adr/0073-moving-without-a-break.md#backups-every-hour).
- **A server for backups** (D7) joins as others do. It holds no projects, and nobody signs in there. It clears old backups away itself, by their age and not by their number. Otherwise, a thief [could make many new ones](https://restic.readthedocs.io/en/stable/060_forget.html#security-considerations-in-append-only-mode) until the good ones are gone.
- Once a week, Innkeeper puts one project back somewhere for a try, and says whether it is whole.

*After this slice, the loss of a server costs an hour, and not the business.*

### 6. Every server knows the way (L)

- Whichever server a visitor comes to, the site answers. If its project lives elsewhere, the request goes there.
- The visitor's own address counts there, in logs, limits, bans and the filter for attacks. Only our own servers are believed when they name it.
- The same holds for all else that the front door shows: pages of suspended sites, the panel, brands and shops.
- Certificates are had by the server that the domain leads to, and by the one that has the project.

### 7. A project moves (L)

- First the list of what is to be moved, and what will be different: another system, another version of a database, a kernel that is older. Then the click.
- **The first copy runs while all goes on.** Then visitors are held, what has changed comes after, the new place answers, and they are let go. If it does not answer, the old one goes on, and nobody has seen more than a slow page.
- It takes what belongs to a project: files, databases of both kinds, mailboxes, apps with their volumes, jobs, keys, accounts for FTP, certificates and settings. The numbers of containers are different on each server, and are translated.
- **Back again** is possible, with what was written since. The old files stay for a week, closed.
- In this slice, the pause is as long as the last copy, as in the [switch of P4](adr/0064-the-switch.md). There, it was about half a minute.

### 8. Without a failed request (L)

- The databases follow [as slice 1 has shown](adr/0073-moving-without-a-break.md#a-database-moves), so that the pause is five seconds at most. Servers get ready for that in the night after a second one has joined. That is what the exit asks for.
- If a project writes faster than the copy can follow, Innkeeper says so and does not try. A person can choose an hour at night, and a page that says *One moment*.
- Open connections, such as those of a chat, are ended in order, so that the browser opens them anew.
- The check: a shop is ordered from without a break, and moved a hundred times. Each order is there once.

### 9. Sign-ins and mail follow (L)

- **Mail programs, SFTP and FTP go on with the address that they have.** The old server knows who has gone where, and leads the sign-in on. Dovecot [can do that](https://doc.dovecot.org/main/core/config/proxy/overview.html) for mailboxes. For SFTP we need a small program of our own.
- Mail that comes to the old server goes on to the new one. [Mailboxes are copied](https://doc.dovecot.org/latest/core/man/doveadm-sync.1.html) so that no mail program loads everything again.
- From now on, each project gets a name for its sign-ins, instead of a server's number.
- For domains whose DNS is elsewhere, the page counts who still comes the old way.

*After this slice, a project can move at noon, and nobody notices.*

### 10. Emptying a server, and evening out (M)

- **Empty this server**: all of its projects go to others, some at a time, with a report. Before that, Innkeeper says whether there is room. Then the server can be repaired, or given back.
- **A plan can live on better servers.** Who buys it moves there in the following night. The bill does not change for it: it is the plan's price.
- **Proposals**: which server is getting full and when, which project makes the others wait, and which moves would help (D8). With the numbers of the last weeks, and not of the last minute.

### 11. Front servers (M)

- A server can be a front door only: it has the addresses that all domains lead to, and passes on. Whoever has two of them can lose one. Both addresses are in the DNS. By [the standard](https://datatracker.ietf.org/doc/html/rfc8305#section-5), a program tries the next one after a quarter of a second. Whether browsers do that with two such addresses is measured first. Innkeeper takes the dead one out of its own zones within a minute.
- The addresses of the others are then known to nobody, and domains never have to change again.
- It is for those who want it (D5). The other slices do not need it.

### 12. Many servers at a glance (M)

- One page for all: which are full, which are slow, what each costs, and what its customers pay. When the next one is needed.
- Problems are told once and not by each server, as when a provider's network is away.
- The numbers stay in PostgreSQL. By what [ADR-0029](adr/0029-monitoring-firewall-and-guard.md) measured, 2,000 projects with two sites each need about 6.4 GB. VictoriaMetrics, which was planned for now, comes when that is not enough.
- Updates can begin with one group of servers, and go on to the next after some days.

### 13. The exit check, and v0.6 (M)

- For each change that touches it: three small servers on one of GitHub's machines, with moves back and forth, and one of the three switched off.
- **Before the release: five rented servers for a day**, with 2,000 made-up projects. A hundred moves in a row under load, without a failed request. One server is switched off, and its projects are back.
- What it finds is mended before `v0.6.0`. The guide says how to go from one server to two, and to five.

*After this slice, a host can grow.*

## What this changed in the development plan

| Before | Now | Why |
|---|---|---|
| A private network of all servers, with WireGuard | Encrypted connections of our own | D4 |
| Servers for databases, mailboxes and the front door | Whole servers. The front door as a choice | D3, D5 |
| Losing a server loses no data | At most the last hour | D6 |
| Evening out by itself | Proposals | D8 |
| VictoriaMetrics for numbers and logs | PostgreSQL goes on | It is enough |
| An address that moves from one front server to the other | Two addresses in the DNS | Most providers move an address only through [an interface of their own](https://community.hetzner.com/tutorials/configure-cloud-ha-keepalived) |

## What comes later

| What | When |
|---|---|
| Servers for mailboxes or databases alone (D3) | Once a host needs them, mailboxes first |
| A second copy that is always up to date (D6) | After 1.0, or for single databases once somebody asks |
| Evening out by itself (D8) | Once many moves have gone well at real hosts |
| Addresses that a provider can move to another server | Once somebody asks, one provider at a time |
| The control plane on several servers | After 1.0, as the development plan has it. Until then, [a lost one is put back](admin/recovery.md) from its backup, and the sites go on meanwhile |
| Servers that only build | P6, with deploys |
| Making servers at a provider by a click | After 1.0, with VPS |

## Risks

- **The pile.** 252 pull requests wait for each other, and none of them has met a real customer. Building P5 on top looks like progress and makes the release harder. What helps most is `v0.1.0`, and then P2, P3 and P4 in their order. All their checks are green. That is why D1 is the first question.
- **Two truths.** The worst that can happen in P5 is one shop on two servers, each with half of the orders. Every slice that moves something has to show that it cannot come to that, also if the network breaks in the middle.
- **The last five seconds.** Everything before them is known from P4. Whether databases can follow in that time is not. So slice 1 comes first, and if it says no, slice 8 gets smaller and the exit says so.
- **Servers trust each other a little more.** Until now, one that was broken into was alone. The threat note of slice 2 has to say what it can reach now, and the person from outside should look at that.
- **Few can try it.** Whoever begins with Innkeeper has one server. So P5 hears from real people later than the phases before, and the five rented servers have to stand in for them.
- **Review time** stays the pace-setter.
