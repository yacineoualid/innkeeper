# 0073. Moving without a break, and backups every hour: what was measured

- **Status**: Accepted. The owner took both recommendations on 2026-12-30. The run on two servers that are really apart is still to come (decision 14)
- **Date**: 2026-12-30

## Context

The first slice of the [P5 plan](../p5-plan.md#1-what-has-to-be-proven-first-m). It builds nothing. The plan promises two numbers: nobody waits longer than **five seconds** when a project changes its server, and with a server at most **an hour** is lost. Both hang on what nobody had tried: whether a database can be brought along while people write into it, and whether 400 projects can be backed up each hour.

It was tried in the lab ([`spikes/two-servers`](../../spikes/two-servers/README.md)): two servers of MariaDB and two of PostgreSQL on one machine, with a slow line between them, and a shop in which people order without a break. Each number is of one run. What only two servers that are really apart can say is still open.

**Both numbers can be kept, by what the lab says.**

| | |
|---|---|
| A shop of 1 GB changes its server | Its visitors wait 0.08 seconds with MariaDB, 0.02 with PostgreSQL |
| The same, if everything is copied while they wait | 37 and 14 seconds |
| One project is backed up, to a bucket | 1.4 seconds, so 400 need 9 minutes of each hour, one after the other |

## Decision

### A database moves

1. **The first copy is made while the site goes on.** It shows how long each table takes, and which of them change meanwhile.
2. **If those can be copied again within three seconds, that is done while visitors wait.** Then it needs nothing else. It is enough for nearly every site that sells nothing, and for a shop of up to 80 MB or so with MariaDB, and 100 with PostgreSQL. (That is read between the sizes that were measured.) The other two seconds are for files, mail, and starting the apps.
3. **Larger ones follow.** The new server gets what has changed since the first copy, again and again, until it is close behind. Then visitors wait for the last bit only.
   - **MariaDB**: the agent of the old server picks this database's changes out of the server's log. MariaDB could do it alone, by its own replication. But then the new server gets the changes of *all* projects of the old one, against the [plan's rule](../p5-plan.md).
   - **PostgreSQL**: by its own logical replication, which sends one database only. Its counters are brought along at the end.
4. **The new server looks again at what comes.** To replay MariaDB's log, one needs a right with which one can write into every database of the server. In the lab, a change to another project's database came in that way. So the agent reads what it gets itself. Rows go in only if they are of this database. Statements, such as a change to a table's form, go in by a second connection that does not have this right. How exactly is for the design of [slice 8](../p5-plan.md#8-without-a-failed-request-l).
5. **What cannot follow is said before the click.**

   | | What Innkeeper does |
   |---|---|
   | MariaDB: tables of the old kind (MyISAM) that the site writes to. Old sites often have them | The simple way (2) |
   | PostgreSQL: tables without a key. The site itself would get errors | Tells the database beforehand how to name their rows (`REPLICA IDENTITY FULL`). That was tried, and works |
   | PostgreSQL: tables that change their form in the middle | Begins again |
   | PostgreSQL: large objects | The simple way |

   If the simple way takes longer than five seconds, the page says how long, and offers an hour at night, with a page that says *One moment*.
6. **Being ready for that is turned on once there is a second server** (Q1), in the following night. Both databases have to restart for it, which takes some seconds. It costs 3 to 4% of the speed at full load. MariaDB's log takes 9 KB more for each order, and is kept for a day. With one server, all stays as it is.

### Backups every hour

7. **One pass, and not five steps.** A backup at night reads everything twice, stops the project in between, clears old ones away and counts. Every hour, restic goes over the project once. That takes a quarter of the time.
8. **The project does not stop for it** (Q2). The backup is marked as taken while it was running. The one at night goes on as it is.
9. **Databases are read only if they have changed.** One of 1 GB takes 7 seconds with MariaDB and 4 with PostgreSQL, and whoever orders meanwhile notices nothing.
10. **Two or more projects at once**, if one after the other does not fit into half an hour. Old backups are cleared away once a day.
11. **A bucket is asked about 14 times for each**, 9 of which write or list. For 400 projects every hour, that is 2.6 million of these a month. It costs nothing at [Backblaze](https://www.backblaze.com/cloud-storage/transaction-pricing), and about 7 dollars at [Cloudflare](https://developers.cloudflare.com/r2/pricing/).
12. **A server for backups runs restic's own server** in the mode that only takes new ones. In the lab, it refused to delete any, and all else worked. Our backups are kept by their age already, as [restic's manual](https://restic.readthedocs.io/en/stable/060_forget.html#security-considerations-in-append-only-mode) asks for there.

### The front door

13. **It can do it as it is.** A site went over to a server that was 1 and 20 ms away, under load: of 44,091 requests none failed, and the slowest waited 0.2 seconds. The edge in the product [has had this hold](0006-edge.md) since P1.

### What the two rented servers still have to say

14. The same with a site and a database of 1 GB, between two servers that are really apart, and with 400 projects and a real bucket. If that says something else, this record is changed before slice 5 or slice 8 is designed.

## Questions for the owner (decided as recommended, 2026-12-30)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **When does a server get ready for large databases to leave it?** | (a) In the night after a second server has joined. (b) Only when a large one is to move: a restart then, and the move a night later. (c) On every server, from the start. | **(a)**. The restart comes at a time when nobody notices, and not when a server is full and somebody is in a hurry. Whoever has one server pays nothing. |
| Q2 | **Does a project stop for its backup every hour?** | (a) No. (b) Yes, for about a second, as at night. | **(a)**. Databases are copied as of one moment in any case. Files and databases can be a second or two apart, which matters to hardly any site. One that keeps its data in a file, such as SQLite, has the backup of the night, which is exact. |

## Consequences

- Slices 5, 7 and 8 can be built as planned, and the exit stays: a hundred moves without a failed request.
- Slice 7 needs only the simple way. Slice 8 adds the following, and with it the riskiest code of P5: a reader of MariaDB's log that believes nobody.
- Innkeeper has to look into a database before it says how it will move. That look is useful by itself: tables without a key and of the old kind are slow, too.

## Alternatives considered

- **MariaDB's own replication.** The pause was even shorter, 0 to 0.02 seconds. But see decision 3.
- **Copying the files of the tables** (`FLUSH TABLES … FOR EXPORT`). Not tried. MariaDB would open files that another server has written, and that server may have been broken into.
- **Triggers in the customer's tables** that write changes down. They change the customer's database, slow each order, and are seen by the site's own programs.
- **One disk for both servers**, over the network. It is a system of its own to run, and a new place where everything can stop at once.
