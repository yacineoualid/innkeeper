# Monitoring

Innkeeper measures your servers and projects once a minute, and shows what they do as charts. The decisions behind it are in [ADR-0029](../adr/0029-monitoring-firewall-and-guard.md).

There is nothing to set up. The first numbers of a server come two minutes after its agent started.

## A server

**Console → Servers**, then the name of the server.

- **Memory and disks** as they are now. A disk turns amber from 85% on, and red from 90% on. Where files and folders run out before space does, the count of files is shown instead. Each disk is listed once, by where it is mounted. `/boot`, and what cannot be written to, is left out.
- **Services**: whether the edge, Apache, MariaDB and the projects' PostgreSQL run. A service that the server does not have, or that somebody turned off with `systemctl disable`, is not listed.
- **Over time**:

| Chart | What it means |
|---|---|
| Processors | The share of all processors' time. *Waiting for a disk* is time in which nothing could be done until a disk had answered. *Taken by the host* is time that the provider of a virtual server gave to other customers: if it is high for long, the server is not at fault |
| Load | How many programs ran or waited to. More than there are processors, for long, means that something waits |
| Memory | What is in use, without what the system would give back at once. Swap is on top of it |
| Disks, how full | The larger share of space and files |
| Network | On the way out of the server. Traffic between programs on it is not counted |
| Disks, reading and writing | All disks together |

If programs were ended because no memory was left, a notice above the charts says how many. See `journalctl -k -g 'Out of memory'` on the server for which ones.

## The sites of a project

**Panel → the project → Requests** has a table with all sites of the project, and charts for the one that you choose:

| | What it means |
|---|---|
| Requests a minute | *Answered* are all that went well, with those that were sent to another address, such as from `www.` *Not found or refused* are answers from 400 to 499: a page that is not there, or a visitor who may not see it. Robots that try addresses cause most of them. *Failed* are answers from 500 on: **the site's own fault** |
| Time until the answer | How long the first byte took: half of all answers took at most the first line's time, and 95 in 100 at most the second one's. The edge counts in steps (50, 100, 250 and 500 ms, 1, 2.5 and 5 s), so these are good estimates, and what took longer than 5 s is shown as up to 10 s |
| Sent | Without what goes through a WebSocket |

- **The edge counts the answers, and keeps nothing about visitors**: no addresses, no pages, no browsers. For statistics about visitors, install an app such as Umami from the [catalogue](app-catalogue.md).
- Every page, picture and script is a request of its own, so this is not the number of visitors.
- What visitors ask for while a site is [closed](app-catalogue.md) is not counted, nor are requests from programs on the server to `127.0.0.1`.
- To see which pages failed, open the [site's logs](apache-and-php.md).

The page of a server has the requests to all its sites together.

## A project

**Panel → the project → Use of the server**: processors, memory, and reading and writing, for everything that runs as the project: PHP, web apps, workers, jobs, containers, SSH and the terminal. A dashed line shows [what it may use](hosting-accounts.md).

- The processors are counted: 0.5 is half of one, all the time.
- **What MariaDB and PostgreSQL do for a project is not in it**, as they serve all projects together. A container app's own database is.
- How much disk space a project takes is not measured yet. [Its last backup](backups.md) shows the size.

## Reading the charts

- Choose an **hour**, a **day**, a **week** or **90 days**. A point is the average of a minute, 5 minutes, an hour and 6 hours. So a short peak looks lower in a longer chart.
- Point at a chart, or go to it with the Tab key and use the arrow keys, for the values of one moment. **As a table** has them all.
- A gap means that nothing was measured: the server was off, or its agent did not run. While only the control plane is away, the server keeps the last hour and sends it later.

## Where the numbers are

In Innkeeper's own database: every minute for 2 days, and every hour for 90 days. With 100 sites and 50 projects that is about 160 MB.

- They are **not in Innkeeper's own backup**. A [rebuilt server](recovery.md) begins with empty charts.
- Whoever may see [servers or projects](staff-and-roles.md) sees their numbers.

## When something is wrong

| What you see | What to do |
|---|---|
| "This server has not measured anything yet" | Wait two minutes. If it stays, its agent may be older than the control plane: update `innkeeper-agent` there |
| Gaps in every chart | `systemctl status innkeeperd` on the server |
| The charts stop, and the log of `innkeeper-core` says "left out numbers of a server: is its clock right?" | The server's clock is wrong by more than some minutes. Turn on time synchronisation: `timedatectl set-ntp true` |
