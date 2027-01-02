# Plans

A **plan** says what a project may have and use. It is a name with a set of limits, such as *Small* with one site and 10 GiB. Give each project a plan, and change the plan to change all of them. The design is [ADR-0035](../adr/0035-plans-and-a-fair-share.md).

**Products and plans → Plans** is there if the installation's [profile](setup-and-settings.md) is one with customers. A personal server has no plans: each project has [limits of its own](hosting-accounts.md#change-the-limits). It has both once it [lets customers in](setup-and-settings.md#let-customers-in).

Owners and system administrators make and change plans. The rest of the [staff](staff-and-roles.md) can read them.

## Three to begin with

Choose **Start with Small, Medium, Large**, and change them as you like. A server that lets customers in has them already:

| | Small | Medium | Large |
|---|--:|--:|--:|
| CPU | 1 core | 2 cores | 4 cores |
| Memory | 1 GiB | 2 GiB | 4 GiB |
| Processes | 100 | 200 | 400 |
| Disk space | 10 GiB | 25 GiB | 100 GiB |
| Sites | 1 | 5 | 25 |
| Domains, of all sites together | 5 | 25 | 100 |
| Databases | 2 | 10 | 50 |
| Web apps and workers | 1 | 5 | 20 |
| Scheduled jobs | 5 | 20 | 50 |
| Container apps | none | 2 | 10 |
| Mailboxes, of all domains together | 10 | 50 | 200 |
| Recipients of mail an hour, for each mailbox and for the sites and apps | 100 | 300 | 1,000 |
| SSH and the terminal | allowed | allowed | allowed |
| Disk speed | 50 MB/s | 100 MB/s | 200 MB/s |
| Disk operations a second | 1,000 | 2,000 | 4,000 |
| Network speed | 100 Mbit/s | 200 Mbit/s | 500 Mbit/s |
| PHP requests at once | 10 | 20 | 40 |
| Database connections | 20 | 40 | 100 |
| Mail straight to other servers | not allowed | not allowed | not allowed |

## What each limit does

| Limit | When it is reached |
|---|---|
| **CPU** | The project gets slower. 100 percent is one core. Its long questions to databases may use as much again: see below |
| **Memory** | One of the project's programs is ended |
| **Processes** | No other program can start |
| **Disk space** | Nothing more can be written. It holds on servers with [disk limits](disk-limits.md) on. Databases are not in it |
| **Sites, domains, databases, web apps and workers, scheduled jobs, container apps, mailboxes** | No more can be added. **0** is none at all, and an empty field is no limit |
| **Recipients of mail an hour** | Each [mailbox](mail.md#what-is-sent) can write to so many, and all sites and apps of the project together to as many. Mail programs hear that they should try again later, and whoever runs the project gets an email. A plan that does not say has 500. A project of a [new customer](customers.md#new-customers) has 100 for all of it together, for 30 days |
| **SSH and the terminal** | Allowed or not |
| **Disk speed, disk operations** | The project's programs wait for the disk, and nobody else does. Reading and writing have the same limit, each for itself |
| **Network speed** | What the project's programs send to other servers gets slower. The pages of its sites are not in it, as the edge sends them |
| **PHP requests at once** | Of all its sites together. Whoever comes then waits for up to 10 seconds, and reads that the site is busy after that. It is never more than the project's memory allows ([many visitors at once](apache-and-php.md#many-visitors-at-once)) |
| **Database connections** | To MariaDB, and as many to PostgreSQL, for all database users of the project together. More are refused, or closed if several users have them. Without a limit, each user may have 20 |
| **Mail straight to other servers** | Allowed or not: see below |

- An app from the [catalogue](app-catalogue.md) takes what it is made of: WordPress a site and a database, Laravel also a worker and a scheduled job if you want them, others a container app.
- A name that only leads to another of the same site, such as `www.example.com`, does not count as a domain.
- What a project has beside these, such as backups and environment variables, takes no place.

## A limit takes nothing away

A project that has five sites and gets a plan for three keeps its five. It cannot have a sixth, nor a fourth again once it has fewer. The same goes for databases, apps and everything else that is counted. What comes back from a backup comes back whole.

Two things are different:

- **SSH is over** when it is not allowed any more. Its keys open no new connection, and the panel's terminals end within seconds. The project keeps its keys, and they work again once SSH is allowed. As with a [key that is removed](ssh-and-files.md), whoever is connected at that moment stays so until they leave.
- **CPU, memory, processes and disk space** hold as soon as the server has them. A project that is over its disk space can read and delete, but not write.

## Give a project its plan

Choose it when you make a project: in the console under **Projects → Hosting accounts**, on a [customer's](customers.md) page, or in the panel. The smallest plan is chosen until you choose another one.

Customers make projects themselves in [places](customers.md#places-customers-make-projects-themselves) that you give them: so many of this plan, so many of that.

For a project that is there, choose **Change limits** under **Hosting accounts**, then its **Plan**.

**Exceptions** are for a single project that needs something else than its plan says, such as 50 GiB instead of 10. Choose the limit under **Add an exception** and enter the number. An exception stays when the plan changes, and when the project gets another plan. **As the plan** ends it.

**Limits of its own** is for a project without a plan. They begin with what it may have now.

## See what a project uses, and what it reached

**The project's overview** shows its plan to everybody who sees the project: each limit with what is used of it, and what was reached in the last seven days, such as how long the project was slowed down, how many programs were ended, and how many visitors were turned away. The server measures this once a minute. PostgreSQL does not say how many connections it refuses, so the page says for how long all of them were in use.

It also shows what the project sent since the month began, to the visitors of its sites and by its own programs. There is no limit on that.

**An email** comes when a limit did harm: visitors were turned away, a program was ended, or MariaDB refused a connection. It goes to the owners of the customer that has the project, or to you for your own projects, at most once a day. Everybody chooses under **Your account** whether they want it (*Limits*). Being slowed down is what a limit is for, so nobody gets an email about it.

**Hosting accounts** marks the projects that reached a limit in the last day, and sorts them first if you like.

**A server's page** adds up what its projects may have, beside what the server has: **Promised to … projects**. More than there is works as long as few use all they have, as with every host. For memory, it leaves out what [the server keeps for itself](hosting-accounts.md#memory-that-is-kept-for-the-server).

## Change a plan

**Change** a plan, and all projects that have it get the new limits at once, except where one has an exception. First, the console lists the projects that have more than the plan will allow. Choose **Save all the same** if that is what you want.

If your customers are to keep what they bought, leave their plan as it is and make a new one for new projects.

A plan can be removed once no project has it, and no customer has places for it. A [removed project](backups.md#removing-a-project) that had it comes back with the same limits, as its own.

## What a project sends to other servers

**Mail straight to other mail servers is closed** in the three plans, and in every plan that does not allow it: no program of the project can connect to port 25 of another server. Whoever breaks into a site sends spam that way, and soon nobody takes mail from your server any more. Sites send their mail through a provider, on port 587 or 465, which works in any case. WordPress has plugins for that.

A project with a plan can open **100 new connections a second**, after the first 200, so that nobody attacks others from your server. That is far more than a site needs.

Projects of customers also make at most **ten connections a minute** to where people sign in on other servers: SSH, Telnet, Windows and remote desktops. That is enough to fetch code and to publish a site, and too few to guess passwords. What is more waits a few seconds. They do not reach [private networks](firewall.md#what-customers-projects-reach-inside) either.

All of this also holds for what runs in the project's containers. Talking to the server itself, such as to its databases, is not limited. The rules are in `/etc/innkeeper/outbound.nft`, and `nft list table inet innkeeper-outbound` shows them with how much they refused.

## Domains, not too many at once

A project gets at most **20 new domains within an hour**. Each needs a certificate, and Let's Encrypt gives a server only [so many](https://letsencrypt.org/docs/rate-limits/). Nobody shall use them up for all others. The staff are not held to it.

## Long questions to databases

All projects share MariaDB and PostgreSQL. A question that takes longer than a quarter of a second counts for its project: together, a project's long questions in one of the two servers may use as much of the processor as the project may. So a report that runs for minutes does not slow down the sites of others. Short questions are never touched. What phpMyAdmin and Adminer ask, and copying a database for a backup, count for the project too.

A question to PostgreSQL may use 1 GB for temporary files, which count for nobody's disk space. One that needs more ends with `temporary file size exceeds temp_file_limit`.

## What is not limited

- **How much a project's databases have on the disk.** The panel shows it, and [monitoring](monitoring.md) tells when the disk fills up.
- **Many short questions at once.** A project with 20 connections that asks one after the other on all of them keeps 20 cores busy, if there are so many. Fewer connections are what helps.
- **The disk's work for databases.** A long question is slowed down by its share of the processor, and that slows its reading too.
- **How many visitors come to a site**, and how much its pages send to them.
