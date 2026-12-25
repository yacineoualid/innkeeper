# Plans

A **plan** says what a project may have and use. It is a name with a set of limits, such as *Small* with one site and 10 GiB. Give each project a plan, and change the plan to change all of them. The design is [ADR-0035](../adr/0035-plans-and-a-fair-share.md).

**Console → Plans** is there if the installation's [profile](setup-and-settings.md) is one with customers. A personal server has no plans: each project has [limits of its own](hosting-accounts.md#change-the-limits).

Owners and system administrators make and change plans. The rest of the [staff](staff-and-roles.md) can read them.

## Three to begin with

Choose **Start with Small, Medium, Large**, and change them as you like:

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
| SSH and the terminal | allowed | allowed | allowed |

## What each limit does

| Limit | When it is reached |
|---|---|
| **CPU** | The project gets slower. 100 percent is one core |
| **Memory** | One of the project's programs is ended |
| **Processes** | No other program can start |
| **Disk space** | Nothing more can be written. It holds on servers with [disk limits](disk-limits.md) on. Databases are not in it |
| **Sites, domains, databases, web apps and workers, scheduled jobs, container apps** | No more can be added. **0** is none at all, and an empty field is no limit |
| **SSH and the terminal** | Allowed or not |

- An app from the [catalogue](app-catalogue.md) takes what it is made of: WordPress a site and a database, Laravel also a worker and a scheduled job if you want them, others a container app.
- A name that only leads to another of the same site, such as `www.example.com`, does not count as a domain.
- What a project has beside these, such as backups and environment variables, takes no place.

## A limit takes nothing away

A project that has five sites and gets a plan for three keeps its five. It cannot have a sixth, nor a fourth again once it has fewer. The same goes for databases, apps and everything else that is counted. What comes back from a backup comes back whole.

Two things are different:

- **SSH is over** when it is not allowed any more. Its keys open no new connection, and the panel's terminals end within seconds. The project keeps its keys, and they work again once SSH is allowed. As with a [key that is removed](ssh-and-files.md), whoever is connected at that moment stays so until they leave.
- **CPU, memory, processes and disk space** hold as soon as the server has them. A project that is over its disk space can read and delete, but not write.

## Give a project its plan

Choose it when you make a project: in the console under **Hosting accounts**, on a [customer's](customers.md) page, or in the panel. The smallest plan is chosen until you choose another one.

For a project that is there, choose **Change limits** under **Hosting accounts**, then its **Plan**.

**Exceptions** are for a single project that needs something else than its plan says, such as 50 GiB instead of 10. Choose the limit under **Add an exception** and enter the number. An exception stays when the plan changes, and when the project gets another plan. **As the plan** ends it.

**Limits of its own** is for a project without a plan. They begin with what it may have now.

## Change a plan

**Change** a plan, and all projects that have it get the new limits at once, except where one has an exception. First, the console lists the projects that have more than the plan will allow. Choose **Save all the same** if that is what you want.

If your customers are to keep what they bought, leave their plan as it is and make a new one for new projects.

A plan can be removed once no project has it. A [removed project](backups.md#removing-a-project) that had it comes back with the same limits, as its own.

## Domains, not too many at once

A project gets at most **20 new domains within an hour**. Each needs a certificate, and Let's Encrypt gives a server only [so many](https://letsencrypt.org/docs/rate-limits/). Nobody shall use them up for all others. The staff are not held to it.

## What is not limited yet

How fast a project reads and writes, what it sends out, how many visitors wait for its pages, and how much its databases do. They come next. Until then, give projects only to people whom you trust.
