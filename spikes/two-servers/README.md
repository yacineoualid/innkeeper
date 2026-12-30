# Spike: a project changes its server, and backups every hour

The questions, from [slice 1 of the P5 plan](../../docs/p5-plan.md#1-what-has-to-be-proven-first-m):

- How long do visitors wait while the **database** of a site goes to another server? Nobody shall wait longer than five seconds.
- What does it take to back **400 projects up every hour**?
- Does a request fail when a **site** goes over to a server that is further away?

What follows from the answers is in [ADR-0073](../../docs/adr/0073-moving-without-a-break.md).

## What it is

A Go module of its own, so that a driver for MariaDB stays out of the product.

- `cmd/follow` starts two servers of MariaDB 10.11 or PostgreSQL 16, with the settings that ours have, and a slow line between them. It makes up a shop of the size that is asked for: posts, their details, options, sessions, and visits, which have no key. Customers order without a break, each order with a number of its own. Then the database moves, in one of these ways (`--how`):
  - `all`: visitors are held, and everything is copied.
  - `changed`: everything is copied while the shop goes on. Then visitors are held, and only the tables that have changed are copied again.
  - `follow`: everything is copied while the shop goes on, and then what has changed since, until the new server is close behind. Visitors are held for the rest.
  - `replica`: the same, by MariaDB's own means.

  At the end, both databases are compared table by table, and each order that was answered has to be there once. `--how cost` measures what it costs a database to be ready for this, `--how odd` tries what real databases have in them, too, and `--how dump` how long a backup reads one.
- `cmd/line` is the slow line for other programs, as this kernel cannot slow a network down.
- `hourly.sh` backs made-up projects up with restic, as our agent does it at night, and in one pass.
- `rights.sh` tries whether somebody who may write into one database can write into another one by way of MariaDB's log.
- For the site, it is the [edge's spike](../edge/README.md) with origin B at the other end of the line.

## Running it

It needs root, MariaDB 10.11, PostgreSQL 16 and Go, and listens on 127.0.0.1 only. The folder must be new, and open to the users of both databases.

```bash
go build -o /tmp/follow ./cmd/follow && go build -o /tmp/line ./cmd/line
/tmp/follow --engine mariadb --how follow --mb 200 --dir /var/tmp/spike
```

```bash
WORK=/var/tmp/hourly RESTIC=… S3=… LINE=/tmp/line ./hourly.sh bucket 3 3000
```

CI does not build this module. After changing it, run `go vet ./...` and `../../.bin/golangci-lint run --config ../../.golangci.yml ./...` here, with `GOTOOLCHAIN=go1.27.5`.

## Results, 2026-12-30

A development container with 4 processors, which both servers, the shop and its customers share. The line has a gigabit a second, and the way there and back takes 1 ms, or 20 ms where it says *far*. **Each number is of one run.** In all of them, no order failed, none was missing and none was there twice, and both databases were the same.

### For how long visitors wait

Seconds, with 20 orders a second:

| | Size | MariaDB | PostgreSQL |
|---|---|---|---|
| Everything is copied while they wait | 50 MB | 1.6 | 1.1 |
| | 200 MB | 7.2 | 3.3 |
| | 200 MB, far | 6.9 | 5.1 |
| | 1 GB | 36.8 | 14.0 |
| Only what has changed: a shop, where all tables change | 200 MB | 7.3 | 5.0 |
| Only what has changed: a site that sells nothing | 200 MB | 0.8 | 1.0 |
| | 1 GB | 3.8 | 2.6 |
| **The new server follows** | 200 MB | **0.08** | **0.02** |
| | 200 MB, far | 0.23 | 0.09 |
| | 200 MB, 200 orders a second | 0.56 | 0.61 |
| | 1 GB | **0.08** | **0.02** |
| MariaDB by its own means | 200 MB | 0.00 | |
| | 200 MB, far | 0.02 | |
| | 1 GB | 0.00 | |

The first copy of 1 GB takes 50 seconds with MariaDB and 20 with PostgreSQL. Nobody waits for it.

### What it costs to be ready for that

Sixteen customers who order as fast as they can, three times six seconds each:

| | Orders a second | On the disk for each order |
|---|---|---|
| MariaDB as it is | 4471, 4503, 4808 | 3.5 KB |
| with its log of changes | 4220, 4354, 4559 | 12.6 KB |
| PostgreSQL as it is | 4612, 4771, 4803 | 9.4 KB |
| with `wal_level = logical` | 4378, 4585, 4932 | 9.6 KB |

Both need a restart for it.

### What cannot follow

| | What happens |
|---|---|
| MariaDB: tables of the old kind, MyISAM, that are written to meanwhile | The copy stops: *Duplicate entry*. Such tables are not copied as of one moment |
| MariaDB: tables that change their form, triggers, routines, views | All the same afterwards |
| PostgreSQL: a table without a key | **The site itself gets an error** when it changes a row: *cannot update table … because it does not have a replica identity*. With `REPLICA IDENTITY FULL` before, all is well |
| PostgreSQL: a table that changes its form, or a new one | It stops following. New tables are not there |
| PostgreSQL: large objects | They are not there |
| PostgreSQL: triggers and views | All the same afterwards |

### Whose changes the new server sees

- By MariaDB's own means, the new server gets the log of the *whole* old server, and leaves out itself what it does not want: so says [its documentation](https://mariadb.com/docs/server/ha-and-performance/standard-replication/replication-filters). With `mariadb-binlog --database` at the old server, a neighbour's change was not among what was sent. The program's help says that this works with a log on the same machine only. It did work over the network, too.
- **Who may replay the log can write into every database** (`rights.sh`): with rights on one database and `BINLOG REPLAY`, a change to another project's database went in. When the new server picked out once more, it did not.

### Backups every hour

restic 0.20, with 3,000 files and 56 MB in each project, 3 projects (4 in the folder). The bucket ([versitygw](https://github.com/versity/versitygw)) and the server ([rest-server](https://github.com/restic/rest-server) 0.15.0, `--append-only`) are 20 ms away. Seconds for each project:

| | A folder | A bucket | A server of one's own |
|---|---|---|---|
| As at night, nothing changed: two passes, then clearing up | 3.6 | 6.4 | 4.6 |
| One pass, nothing changed | 0.8 | 1.4 | 1.1 |
| One pass, 40 files and the database changed | 0.8 | 1.4 | 1.1 |
| One pass, four projects at once | 0.3 | 0.5 | 0.4 |

- One pass needs about 0.7 seconds of a processor. With 20,000 files and 343 MB, it took 1.1 seconds into a folder.
- One pass makes 14 requests to a bucket when nothing has changed: 5 that list, 4 that write, 4 that read and 1 that deletes.
- A dump of 1 GB took 6.7 seconds with MariaDB and 3.5 with PostgreSQL. The slowest order meanwhile took 18 ms with MariaDB (24 without a dump), and 69 with PostgreSQL (57 without).
- **The server that only takes new ones refused** to delete backups (403), as it should. All else worked.

### The site

`ORIGIN_B=… ONLY=cutover ../edge/run.sh 10`, 32 clients without a break for 20 seconds:

| Server B is away | Requests | Failed | The site was held | The slowest that was held |
|---|---|---|---|---|
| 1 ms | 26,552 | 0 | 122 ms, of which 100 stand for the last copy | 167 ms |
| 20 ms | 17,539 | 0 | 107 ms | 177 ms |

## Still to run on the two rented servers

- The site, and a database of 1 GB, between two servers that are really apart.
- Backups to a real bucket, with 400 projects.
