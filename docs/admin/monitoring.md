# Monitoring

Innkeeper measures your servers and projects once a minute, and shows what they do as charts. The decisions behind it are in [ADR-0029](../adr/0029-monitoring-firewall-and-guard.md).

There is nothing to set up. The first numbers of a server come two minutes after its agent started.

It also watches for what goes wrong, and [tells you](#alerts).

## A server

**Console → Servers** has a line for each, with how busy it was in the last ten minutes, and how full its memory and its fullest disk are. Choose one for all of it, at **How it does**:

- **Now**: the processors, the memory, each disk, and how many requests come in. A disk is red from 85% on. Below it stands when it will be full, if it goes on as in the last two weeks: choose it to see [what fills it](what-needs-you.md). Where files and folders run out before space does, the count of files is shown instead. Each disk is there once, by where it is mounted. `/boot`, and what cannot be written to, is left out.
- **What runs**: whether the edge, Apache, MariaDB and the projects' PostgreSQL run. A service that the server does not have, or that somebody turned off with `systemctl disable`, is not listed.
- **Over time**, each with the most that there was:

| Chart | What it means |
|---|---|
| Processors | The share of all processors' time. *Waits for disks* is time in which nothing could be done until a disk had answered. *Taken by host* is time that the provider of a virtual server gave to other customers: if it is high for long, the server is not at fault |
| Load | How many programs ran or waited to. More than there are processors, for long, means that something waits |
| Memory | What is in use, without what the system would give back at once. Swap is on top of it |
| Disks, how full | The larger share of space and files |
| Network | On the way out of the server. Traffic between programs on it is not counted |
| Disks, reading and writing | All disks together |

If programs were ended because no memory was left, a notice above the charts says how many. See `journalctl -k -g 'Out of memory'` on the server for which ones.

## The sites of a project

**Panel → the project → Sites → the site → All requests, and how fast they were answered**, under its page views, has its numbers and charts:

| | What it means |
|---|---|
| From the page cache | The share of requests that the [page cache](page-cache.md) answered. Only for a site that has one on |
| Requests a minute | *Answered* are all that went well, with those that were sent to another address, such as from `www.` *Not found or refused* are answers from 400 to 499: a page that is not there, or a visitor who may not see it. Robots that try addresses cause most of them. *Failed* are answers from 500 on: **the site's own fault** |
| Time until the answer | How long the first byte took: half of all answers took at most the first line's time, and 95 in 100 at most the second one's. The edge counts in steps (50, 100, 250 and 500 ms, 1, 2.5 and 5 s), so these are good estimates, and what took longer than 5 s is shown as up to 10 s |
| Sent | Without what goes through a WebSocket |

- **The edge counts the answers, and keeps nothing about visitors**: no addresses, no pages, no browsers. For statistics about visitors, install an app such as Umami from the [catalogue](app-catalogue.md).
- Every page, picture and script is a request of its own, so this is not the number of visitors.
- What visitors ask for while a site is [closed](app-catalogue.md) is not counted, nor are requests from programs on the server to `127.0.0.1`.
- To see which pages failed, open the [site's logs](apache-and-php.md).

### Page views

A page view is a page that somebody opened, and got. The customer's [first pages](first-pages.md) say how many there were, and `/sites/{site_id}/page-views` does for [programs](programs.md).

- **The edge counts them too, without cookies and without a word about who came.** There is nothing to put into the pages, and nothing to ask visitors for.
- The same person counts each time. Pictures and scripts do not count, nor does what is not found, refused, led elsewhere or fails.
- Robots that say so are left out, such as those of search engines. So are WordPress behind its sign-in, a site that is closed to visitors, and Innkeeper's own look at whether it works.
- They are kept by the day for two years, in the host's time zone, and by the hour for 90 days.
- They are other than those of a tool with a script in the page: people who block such scripts are counted here.

The page of a server has the requests to all its sites together.

## A project

**Panel → the project → Overview → All about your plan and its use** has **Use of the server**: processors, memory, and reading and writing, for everything that runs as the project: PHP, web apps, workers, jobs, containers, SSH and the terminal. A dashed line shows [what it may use](hosting-accounts.md).

- The processors are counted: 0.5 is half of one, all the time.
- **What MariaDB and PostgreSQL do for a project is not in it**, as they serve all projects together. A container app's own database is.

## Alerts

**What needs you → Alerts**, behind the last line of the yellow box on the [overview](overview.md), shows what is wrong now, and what was in the last 7 days. The page of a server and the page of a project show their own. What you can do something about is also on the list of [what needs you](what-needs-you.md).

| Alert | It begins | It is over | What to do |
|---|---|---|---|
| **Disk filling up** | When 90% of the space, or of the files that a disk can hold, is used. From 97% on it is marked as grave | Under 85% | `sudo du -xh --max-depth=2 / \| sort -h \| tail` finds what takes the space. Often it is backups on the same disk, old logs, or the images of container apps. A full disk stops the databases, so do not wait |
| **Site down** | After three checks in a row that failed: within about 7 minutes, and earlier if visitors get errors | After two that went well | Look into the [site's logs](apache-and-php.md), or those of its [web app](processes.md) or [container app](container-apps.md). The alert says what the site answered |
| **Disk space** | When a project has used 90% of its [limit](disk-limits.md#limit-a-project), or of the files that go with it. Graver once it is full | Under 85% | Its programs cannot write any more: uploads, sign-ins and updates fail. Delete what is not needed under **Files**, or raise the limit in the console |
| **Limit reached** | When a limit of a project did harm: visitors read that its site is busy, a program was ended because its memory was used up, MariaDB refused a connection, or its mail had to wait. Being slowed down is only shown | When there was none of that for 22 hours, without an email | [What the project uses](plans.md#see-what-a-project-uses-and-what-it-reached) says which. A [page cache](page-cache.md) helps a site that is busy; a larger plan helps in any case |
| **Service stopped** | When the edge, Apache, MariaDB, the projects' PostgreSQL, the [name server](domains.md), the [mail server](mail.md), the server for mailboxes, the spam filter or the [filter for attacks](site-rules.md#the-filter-for-attacks) did not run for 5 minutes | When it runs | `systemctl status` and `journalctl -u` on the server say why. The page of the server has the names |
| **Server silent** | When its agent said nothing for 5 minutes | When it is back | See whether the server runs, in your provider's console. If its sites work, only the agent has gone: `systemctl status innkeeperd` |
| **Certificate not renewed** | 10 days before it runs out. The edge renews one much earlier, so by then it has failed for days | When there is a new one | See whether the domain still points at the server, under the site in the panel, and [what else can be wrong](edge.md) |
| **Domain not found** | When the registry has a [DNSSEC](domains.md#dnssec-signed-domains) key for a domain that leads here, and the domain is signed with another one or not at all. Innkeeper asks the registries every hour | When the keys fit, or the registry has none | Large parts of the internet do not find the domain. Its page shows what to enter at the registrar |
| **Address on a list** | When a [list of senders of spam](mail.md#whether-the-server-is-on-a-list) has the server's address. Graver if it is Spamhaus, which most providers ask | When no list has it any more | Find out what sent the spam, then have the address taken off. The server's page has the links |
| **Mail stopped** | When a mailbox or a project's sites and apps [behaved like a spammer](mail.md#who-behaves-like-a-spammer-is-stopped), and Innkeeper stopped them. The staff hear of it for customers' projects, too | When somebody lets it send again | The project's page **Email** says what was seen, and has the button |
| **Harmful files** | When files of a project look harmful, or are not as their makers published them. The staff hear of it for customers' projects, too, if it is a false page, or if the customer is [new](customers.md#new-customers) | When none is left on the list | The project's page Security has them. See [harmful files](harmful-files.md#what-to-do) |
| **Busy newcomer** | When a project of a [new customer](customers.md#new-customers) has used 80% of its share of the processor for three hours. Only the staff see it | Under 40%, or once you know the customer | See what runs in the project, and what is in its files. Many visitors are in the site's numbers. If somebody digs for coins, [suspend the project](suspending.md) |

[Backups](backups.md) have notices of their own.

### Emails

With an [email relay](setup-and-settings.md#email-relay), Innkeeper writes to all owners and system administrators. About a customer's project it writes to [the customer's people](customers.md#who-gets-which-emails) instead. Everybody chooses which emails they get, under **Your account**. You get one

- when something begins or gets worse, half a minute later, so that what happens together is in one email. There are at least five minutes between two;
- once a day while it lasts;
- when it is over.

Something that comes and goes is told of three times in a day. After that, you hear of it only once it has lasted an hour.

If a server is silent or its edge stopped, you get one email about that, and not one for each of its sites.

### How a site is checked

Every five minutes, a server asks its own edge for the first page of each of its sites, over HTTPS, as a visitor would. If that fails, or half of the visitors get errors, it asks every minute, until it had two good answers. After Innkeeper started anew, it asks all sites within the first minutes.

- **Down** means no answer within 10 seconds, an answer of 500 or more, or a certificate that ran out or is for another name. "Not found" and "forbidden" are answers.
- Only sites that have a certificate and are [open to visitors](app-catalogue.md) are checked. The check shows up in the site's logs as `Innkeeper-Check/1.0`, from the server itself.
- To turn it off for a site: **Panel → the project → Sites → Requests**, choose the site, **Check that … answers**.
- **It asks from inside.** It cannot see that the domain leads elsewhere, or that your provider's network is down.

### If Innkeeper itself is gone

If the main server is down, nobody is there to write to you. A **watchdog** outside takes care of that: a service that expects a call every minute, and writes to you when none comes. Such as [Healthchecks.io](https://healthchecks.io), which has a free plan, or an Uptime Kuma with a "Push" monitor on **another** server.

1. Add a check there, with a period of one minute and some minutes of grace. You get an address.
2. **Console → Settings → If this server is off → Set it up…**: enter it. Innkeeper calls it when you save, and says if that did not work.

Innkeeper calls it only while its database works and the rules above are looked at. It sends nothing but the call. **Whoever knows the address can call it too**, and hide that Innkeeper is gone, so keep it to yourself.

## Reading the charts

- Choose an **hour**, a **day**, a **week** or **90 days**. A point is the average of a minute, 5 minutes, an hour and 6 hours. So a short peak looks lower in a longer chart.
- Point at a chart, or go to it with the Tab key and use the arrow keys, for the values of one moment. **As a table** has them all.
- A gap means that nothing was measured: the server was off, or its agent did not run. While only the control plane is away, the server keeps the last hour and sends it later.

## Where the numbers are

In Innkeeper's own database: every minute for 2 days, and every hour for 90 days. Page views are kept by the day for two years, too. With 100 sites and 50 projects that is about 160 MB.

- They are **not in Innkeeper's own backup**. A [rebuilt server](recovery.md) begins with empty charts.
- Whoever may see [servers or projects](staff-and-roles.md) sees their numbers and alerts. Those who may change projects can turn the check of a site off, which is in the audit log.
- Alerts that are over are kept for 90 days.

## When something is wrong

| What you see | What to do |
|---|---|
| "This server has not measured anything yet" | Wait two minutes. If it stays, its agent may be older than the control plane: update `innkeeper-agent` there |
| "It was not asked yet" at a site | It has no certificate yet, or is closed to visitors, or the check is less than five minutes old |
| An alert, but no email | **Settings → What this server sends** says why. Without a relay, or while it refuses the mail, nothing goes out; it is sent once the relay works |
| "The watchdog could not be called" | Open its address in a browser. If it leads to another address, enter that one |
| Gaps in every chart | `systemctl status innkeeperd` on the server |
| The charts stop, and the log of `innkeeper-core` says "left out numbers of a server: is its clock right?" | The server's clock is wrong by more than some minutes. Turn on time synchronisation: `timedatectl set-ntp true` |
