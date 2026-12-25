# 0035. Plans, and a fair share for everybody

- **Status**: Proposed (decided by the owner on 2026-12-25, accepted with its merge)
- **Date**: 2026-12-25

## Context

The third slice of the [P2 plan](../p2-plan.md). Since slice 2, a server has customers. Now it needs to say what each of them gets, and to hold them to it, so that one project cannot take the server from the others.

What exists:

- **Each project has limits of its own** on processors, memory, processes (ADR-0005) and disk space (ADR-0031). Staff enter them one by one.
- **Nothing limits** reading and writing, what a project sends out, how many sites, domains or databases it has, or what it may use.
- **Services that all projects share** have no idea whose work they do: the edge, Apache, MariaDB, PostgreSQL.
- **Only staff make projects**, until there are plans (ADR-0034, Q4).
- **The profile is fixed** once setup is finished, so a personal server cannot get customers.

Hosts buy CloudLinux for most of this. Its [limits](https://docs.cloudlinux.com/cloudlinuxos/limits/) are what customers know: one processor, 1 GB of memory, 1 MB/s and 1,024 operations a second on the disk, 100 processes, 20 PHP requests at once.

### What a trial showed

On GitHub's runners, on Ubuntu 24.04 and AlmaLinux 9, and with an installed Innkeeper in the lab ([the numbers](#the-trial)):

1. **A single slow page can stop every PHP site of a server, today.** 200 visitors at once on a page that takes 20 seconds fill all of Apache's workers. Every other PHP site stops answering. It lasted for minutes after the last visitor had left, as Apache works through what they asked for.
2. **When projects use the memory that they were promised, the kernel may end MariaDB**, and with it every site. It did so on both systems.
3. **One project that writes a big file makes all others wait for seconds**: 5 seconds instead of 1 millisecond to save a small file.
4. **Long questions to PostgreSQL slow the others down**, on AlmaLinux to a ninth of their speed. Fewer connections do not help enough.
5. **The kernel has what is needed for all four**, on both systems, without a restart, and with SELinux enforcing.

The first two are not about customers: they can happen on a personal server too.

## Decision

### Plans

1. **A plan is a named set of limits.** Console → **Plans**, for owners and system administrators (`plans.manage`).

   | | What it limits | When it is reached |
   |---|---|---|
   | **Processor** | Percent of one core, also for long questions to databases | Slower |
   | **Memory, processes** | As today | A program is ended, or cannot start |
   | **Disk space** | As today | Nothing more can be written |
   | **Disk speed** | MB and operations a second | Slower |
   | **Network speed** | What the project's own programs send | Slower |
   | **PHP requests at once** | In all its sites together | Visitors wait up to 10 seconds, then read that the site is busy |
   | **Database connections** | In each of the two servers, for all its users together | No more connections |
   | **Sites, domains, databases, apps, scheduled jobs** | How many | No more can be added |
   | **May use** | Container apps; web apps and workers; SSH and the terminal; mail straight to other servers | Not offered |

   Each number can be *no limit*, except processor, memory and processes. Slice 5 adds mailboxes.
2. **A project has a plan, or limits of its own** as today. A project with a plan can have **exceptions**, such as 50 GB instead of 10. They stay when the plan changes, and the page shows them beside the plan's numbers.
3. **A changed plan holds for all projects that have it, at once** (Q1). Before it is saved, the console lists the projects that have more than it will allow.
4. **A limit never takes away what is there.** Whoever has five sites and gets a plan for three keeps five, and cannot add a sixth. Container apps go on running where a plan no longer has them. Only SSH ends at once, as it is a way in: its keys open no new connection, and the panel's terminals close. A connection that is open at that moment goes on until its person leaves, as with a key that is removed. What comes back from a backup comes back whole.
5. **Three plans to begin with**: Small, Medium and Large, offered at the end of setup and to be changed at will. Small is 1 core, 1 GiB, 10 GB, 50 MB/s, 100 Mbit/s, 10 PHP requests, 20 connections, 1 site with 5 domains and 2 databases, and no containers.
6. **One place counts.** Everything that makes something takes a place in its project, in the same transaction, under a lock. A test calls every method that makes something, on a project whose plan is full, so that a new one cannot be forgotten.
7. **The agent knows no plans**, only numbers, as today.

### Customers and their projects

8. **Staff give a customer places**: how many projects of which plan, such as three of *Small*. Its owners make and remove projects in them (Q2). A removed project is backed up a last time and can come back for 30 days, as today, and its place is free again. An order in the shop will add places (P3).
9. **More is promised than there is.** Hosts do that on purpose, as few use all they have. Each server's page shows what its projects were promised beside what it has: memory, disk space, processors. It warns and does not refuse.

### The server first

These hold on **every server, with or without plans** (Q4).

10. **Memory that projects cannot have**: a quarter of the server's, at least 1 GiB and at most 8 GiB. It is a limit on all projects together (`user.slice`). If they need more, the kernel ends the largest program among *theirs*, and not the database that all need.
11. **Places at Apache.** The edge lets as many PHP requests of a project through as its limit says, and 16 more, which wait in PHP's queue. Others wait in the edge, where a waiting request costs next to nothing, for up to 10 seconds. Then the visitor reads that the site is busy and gets the status 503.
    - **A place is free when Apache has answered, not when the visitor has gone.** Otherwise somebody who asks and hangs up, again and again, would fill Apache all the same.
    - Apache itself gets more workers, so that the places of several busy projects fit.

### A fair share

12. **Disk speed** is the kernel's limit on each project's slice (`io.max`), for the disk that has the homes. A mere weight was tried: it does not help against somebody who writes a big file.
13. **Databases.** MariaDB does the work of all in one program with many threads, and PostgreSQL has a program for each connection. The agent looks four times a second whose questions run for longer than a quarter of a second. It moves those threads and programs into a control group of their project, with the project's processor limit, and back afterwards. Short questions are never touched.
    - No other MariaDB is needed. CloudLinux's Governor does the same with a changed one.
    - `systemctl daemon-reload` takes such groups' limits away without a word. So the agent looks after them each time.
    - Connections are counted for each project and not only for each user, and both servers may have more of them in all than today's 151 and 100.
    - In PostgreSQL, one question may use 1 GiB for temporary files, which count towards nobody's disk space.
14. **What projects send out** goes through rules of the kernel's firewall for each project's user. That covers containers too.
    - **Port 25 is closed** for a project with a plan, unless the plan opens it, as ADR-0005 has it. A site that was broken into sends spam that way, and then other servers refuse all mail from this one. Mail through a provider, on port 587 or 465, goes on. Slice 5 brings the server's own mail server.
    - **Network speed**, for a project whose plan limits it.
    - **At most 100 new connections a second**, after the first 200, with a plan, so that nobody attacks others from here, or fills the table of connections that all share.
    - Talking to the server itself, such as to its databases, is not limited.
15. **Domains**: at most 20 new ones an hour in a project. Let's Encrypt gives a server [300 orders in three hours](https://letsencrypt.org/docs/rate-limits/), and nobody shall use them up for all.

### What people see

16. **The project's page has its plan**: each limit with what is used of it, and what was reached in the last seven days: how long the project was slowed down, how often a program was ended, how many visitors were turned away. The agent and the edge measure that each minute, with the numbers of ADR-0029.
17. **An email when a limit did harm**: visitors turned away, a program ended, no more connections. At most once a day for a project, to its customer's owners and whoever else wants it. It says what was reached, when, and what helps. Being slowed down is only shown, as it is what a limit is for.
18. **Staff see who is at their limits** in the console's list of projects, and get no emails about it.
19. **Traffic of the month** is shown and not limited (Q3): what the edge sent to visitors, and what the project's programs sent.

### From a personal server to one with customers

20. **Settings → Profile → Let customers in** turns a personal server into a shared one. It makes the three plans, shows which projects may use the whole server, and offers to give them limits. It turns nothing off. The way back is open while there are no customers.
21. **A personal server has no plans.** It has what is under *The server first*, and the limits of each project as today, now also on disk and network speed.

### In the server checks

22. **A noisy neighbour of each kind**, on both systems: processor, memory, processes, a big file, many small files, slow pages, long questions to both databases, a flood of connections, port 25 from a program and from a container. Beside it a project whose pages must take no longer than twice their usual time, plus 10 milliseconds. The browser test makes a plan, changes it, reaches its limits, and has a customer make a project.

## Questions for the owner (decided as recommended, 2026-12-25)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **What does a changed plan change?** | (a) All projects that have it, at once. (b) Only new ones. The others keep the numbers that they had. | **(a)**. The plan's name then says what a project has. Plesk [does the same](https://docs.plesk.com/en/administrator-documentation/account-administration/customers-and-resellers/hosting-plans-and-subscriptions/relationship-between-plans-and-subscriptions/), with exceptions for single ones, as here. To keep old customers on old numbers, one makes a new plan and leaves the old one as it is. |
| Q2 | **Who makes a customer's projects?** | (a) Its owners, in places that staff give them. (b) Staff only, until there is a shop (P3). | **(a)**. An agency starts a project for its client on a Sunday without asking anybody, and the shop will only have to fill in the places. |
| Q3 | **Monthly traffic** | (a) Shown, not limited. (b) A limit in the plan, and the sites stop when it is used up, as in cPanel. | **(a)**. Many providers include so much traffic that few reach it, and a shop that goes dark on its best day is nobody's wish. A bill for more traffic can come with P3. |
| Q4 | **When does every server get what is under *The server first*?** | (a) Now, as a small pull request of its own into `main`, so that `v0.1.0` has it. (b) With this slice, after `v0.1.0`. | **(a)**. Both weaknesses are in what is about to be released, and the first takes one slow page and 200 visitors. `v0.1.0-rc.1` can be tagged meanwhile: it is there to try the release itself. A second candidate would follow with the mend. |

## Pull requests

Each on top of the one before.

1. This design, with the trial.
2. **The server first**: memory for the server, places at Apache. It goes into `main` by itself, before `v0.1.0`.
3. **Plans**: the console's page, a project's plan and exceptions, what may be used, and the places for sites, domains, databases, apps and jobs, with the test that calls every method that makes something.
4. **A fair share on the server**: disk and network speed, port 25, new connections, and the databases.
5. **What people see**: the plan on the project's page, limits that were reached, the email, the server's promises, and the month's traffic.
6. **Customers make projects, and a personal server becomes a shared one.** Threat note, guide, the browser test and the noisy neighbours in the server checks.

## Not in this slice

- **Prices, orders and upgrades by customers**: the shop (P3).
- **Limits for each site** in a project, or for each customer over all projects. A place has a plan, and that adds up.
- **How many connections a web app or a container app may have**, and limits on requests from one visitor. They belong to the edge's rules (slice 8).
- **Moving a project to a quieter server** (P5).
- **The disk's work for databases.** Their files are not in the projects' slices. A long question is slowed by its processor limit, and that slows its reading too.

## Consequences

- One project can no longer stop the others by accident, and hardly on purpose.
- A project's own programs may be ended although it is within its limits, when all projects together want more than there is. That is what promising more than there is means, and the server's page says how much it is.
- Whoever is signed in to the server over SSH is in the same memory limit as the projects. The kernel ends the largest program first, which a shell is not.
- The agent looks into the databases four times a second. In the trial a look took 1 to 19 milliseconds while 16 long questions ran.
- The edge must know which project a request is for, and how many it may have. The page cache tells it that already for some sites.
- Whoever sends mail straight from a project to port 25 needs a plan that allows it, or a provider.

## Alternatives considered

- **CloudLinux.** It does this well, for a fee for each server, with a kernel and a MariaDB of its own.
- **An Apache for each project.** Nobody could fill another's, but each takes memory whether or not somebody visits. PHP already has its own programs in each project.
- **A shorter queue for each project's PHP.** Tried: Apache's workers then wait for a place in the queue, and all is as before.
- **Ending long questions after a time.** A report or a backup is long and wanted. MariaDB's makers say themselves that this [is not enough](https://mariadb.com/kb/en/aborting-statements/) against overuse.
- **Weights instead of limits for the disk** (`io.cost`). Good against many small reads and writes, useless against a big file, and it has to guess how fast the disk is.
- **Queues in the kernel for the network** (`tc`). The firewall's limit did as well, without a second set of rules.

## The trial

2026-12-25, [`spikes/fair-share`](../../spikes/fair-share/README.md). Virtual machines with 4 processors and 4 GiB, Ubuntu 24.04.5 with kernel 6.8 and AlmaLinux 9.9 with kernel 5.14 and SELinux enforcing. The times are the middle ones (p50) of a neighbour that does the same small thing again and again.

**Slow pages** (Ubuntu, an installed Innkeeper in the lab; a page that sleeps, with 4 PHP workers)

| Visitors at once | Another site of the same Apache |
|---|---|
| None, or 40 | 0.6 ms |
| 200 | No answer within 15 seconds. The same for minutes after they had gone, with 146 requests still waiting |
| 200, with a queue of 16 for the project's PHP | No answer |
| 200, with 20 places in the edge (a trial version) | **0.6 ms**, during and after. Those without a place got 503 after 10 seconds |

**Memory**: five projects with a limit of 1 GiB each use 880 MiB, on 4 GiB

| | Ubuntu | AlmaLinux |
|---|---|---|
| As today | The kernel ended MariaDB and 9 programs of the projects | It ended MariaDB, which stayed down, and 7 programs |
| All projects together have 1.5 GiB less than the server | **MariaDB ran on**, 30 programs of the projects were ended | **The same** |

**Disk**: a small file is written and synced

| What the other project does | Ubuntu (ext4) | AlmaLinux (XFS) |
|---|---|---|
| Nothing | 1.4 ms | 0.9 ms |
| Writes a big file | 5,354 ms | 4,676 ms |
| The same with a weight of 10 to 100 | 4,522 ms | 2,942 ms |
| The same with 50 MB/s and 1,024 operations | **1.0 ms** | **0.8 ms** |
| Reads small pieces all over, without a limit | 6.8 ms | 5.4 ms |
| The same with the limit | **1.0 ms** | **0.8 ms** |

**Databases**: connect, ask a short question, leave, while another project asks 16 long questions at once

| | PostgreSQL, Ubuntu | PostgreSQL, AlmaLinux | MariaDB, Ubuntu | MariaDB, AlmaLinux |
|---|---|---|---|---|
| Alone | 7.8 ms | 3.6 ms | 1.1 ms | 1.3 ms |
| 16 long questions | 18.2 ms | 31.9 ms | 3.0 ms | 1.4 ms |
| The other may have 4 connections | 24.5 ms | 21.1 ms | 1.4 ms | 1.5 ms |
| Its long questions in a group | 13.0 ms | 10.9 ms | 1.4 ms | 1.5 ms |
| The group may have one processor | **7.9 ms** | **4.0 ms** | **1.2 ms** | **1.4 ms** |

With 4 connections, the other's 12 programs without one kept knocking, which costs PostgreSQL as much as the questions. Writing was not harmed much with or without the group.

**Network**, to a server 20 ms away

| | Ubuntu | AlmaLinux |
|---|---|---|
| Without a limit | 1,584 Mbit/s | 562 Mbit/s |
| Limit of 100 Mbit/s, one connection, and eight | 103 and 103 | 102 and 70 |
| The same as from a container | 85 | 102 |
| Port 25, from a program and as from a container | Refused, no answer | Refused, refused |
| The neighbour's port 25 | Open | Open |
| New connections in 5 seconds, limited to 100 a second after the first 200 | 699 | 699 |

Not tried: more than 4 processors, 200 projects (slice 11), disks behind LVM or software RAID, and MariaDB's own packages, which Innkeeper installs in version 11.

**With everything in place**, 2026-12-25: one page of a project, asked for again and again while its neighbour does its worst (`share.sh share-neighbours`): the time in the middle, and the longest. GitHub's machines have 2 processors.

| | Ubuntu | At most | AlmaLinux | At most |
|---|---|---|---|---|
| Alone | 9.5 ms | | 8.9 ms | |
| 32 busy programs | 12.6 ms | | 9.1 ms | 21 ms |
| Programs that want all the memory | 11.1 ms | | 9.1 ms | 13 ms |
| A program that makes copies of itself | 16.3 ms | | 9.7 ms | 18 ms |
| A big file | 10.7 ms | 1,532 ms | 9.6 ms | 26 ms |
| Many small files | 11.0 ms | 684 ms | 9.4 ms | 19 ms |
| 200 visitors of a slow page | 11.2 ms | | 8.5 ms | 13 ms |
| Four long questions to MariaDB | 15.0 ms | | 8.6 ms | 16 ms |
| Four long questions to PostgreSQL | 14.0 ms | | 11.2 ms | 16 ms |
| A flood of connections | 13.4 ms | | 10.0 ms | 17 ms |

Nobody noticed a neighbour, but for a single page on Ubuntu: it waited 1.5 seconds for the disk while the big file was written.
