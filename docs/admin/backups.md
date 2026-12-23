# Backups

Innkeeper backs every project up at night, encrypted, to a directory of the server or to S3-compatible storage. The decisions behind it are in [ADR-0028](../adr/0028-backups.md).

> **Not finished yet.** Backups cannot be put back from the panel yet; that comes with the next change. Until then, files and databases can be put back [by hand](#putting-files-back-by-hand).

## Where backups go

Choose the place in the setup wizard, or later in **Settings → Backups** (Owner, System administrator).

| Place | What to know |
|---|---|
| A directory on this server | Such as `/var/backups/innkeeper`. It and all the folders above it must belong to root, and only root may change them. It cannot be in `/home`, `/etc`, `/usr`, `/var/lib` or another folder of the system |
| An S3-compatible bucket | Its endpoint (an `https` address), name, region if the provider needs one, and an access key. Innkeeper keeps to the folder `innkeeper/` in it |
| Another server, over SSH | Comes in a later version. Nothing is backed up until then |

When you save the place, the server tries it: it writes, reads and deletes a small file. If that fails, the place is not saved and the page says why.

**A directory on the same disk as the projects does not survive the loss of the disk or the server.** It helps against mistakes only, and Settings and each project's page say so. Use another disk or, better, a bucket at another provider.

If the directory is on a disk of its own, Innkeeper leaves a file there, `.innkeeper-backups`. When that file is missing, the disk is probably not mounted, and backups fail rather than fill the disk below it. If you empty the directory on purpose, save the place in Settings again.

When you change the place, new backups go to the new one, starting with a whole one. The old ones are not moved. They stay in the list, and where they are.

### A bucket that a thief cannot empty

The server needs the bucket's key to make backups, so somebody who breaks into the server has it too, and could delete them. The bucket can prevent that:

1. Turn on **versioning** for the bucket. What is deleted or overwritten then stays as an old version.
2. Add a **lifecycle rule** that removes old versions after 30 days. Without it, they are kept and paid for without end.
3. Give Innkeeper a key that may read, write and delete files in this bucket, but **may not delete old versions** (`s3:DeleteObjectVersion` at Amazon; `writeFiles` without `deleteFiles` at Backblaze B2) nor change the bucket's settings.

Settings and each project's page warn when a bucket says that it keeps no old versions. Some keys may not ask, and then nothing is shown. Not every provider has versioning.

Tried so far with [Versity's S3 gateway](https://github.com/versity/versitygw) on a test server, not with a provider's bucket.

## When, and for how long

- **Every night between 1:00 and 5:00**, in the server's time, each project at a minute of its own. One at a time per server, after the server's other work.
- A night that was missed, for example because the server was off, is made up for as soon as it can be. So is the first one, once there is a place. A project made since then waits for its first night.
- A backup that fails is tried again an hour later, three times in all.
- **Back up now** on the project's page makes one at once.
- **Back up every night** turns the nightly ones off for a project. The backups that it has stay.

Backups are kept for a time that you choose with the place: every one for 7 days, then one a week for 4 weeks, then one a month for 6 months, unless you change it. The time is counted from the newest backup, so when backups stop, the last ones are never removed. What does not change is stored once, so older backups cost little.

Once a week, a nightly backup also removes data that no backup needs any longer, and reads a tenth of the rest back. So all of it is read within ten weeks. If something is wrong, the project's page says so.

## What a backup holds

- **The project's files**: all of its home, `/home/<project>`.
- **Its databases**, MariaDB and PostgreSQL, those of the server.
- **The data of its container apps**: their volumes. Images are not in it, as they can be fetched again.
- **Its settings in Innkeeper**: its sites, domains, databases, processes and apps, as a JSON document, from which the project can be made again. Passwords and secrets in it are sealed with the installation's key-encryption key.

Left out: `.cache` and other folders of caches, the copies that undo an update of WordPress, `wp-content/cache`, and folders with a `CACHEDIR.TAG` file.

The project's page shows each backup with its size and what it added. **Incomplete** means that the backup is there, but something could not be read; the page names it. Files that programs delete while the backup runs are not missed.

### The project stands still for a moment

A file that a program writes to while it is copied may be damaged in the copy. This matters most for databases kept in files, such as SQLite, and for databases in containers. So Innkeeper does this:

1. It copies the databases of the server, then backs everything up once while the project runs. This does most of the work.
2. It stops the project's own programs where they are: PHP, web apps, workers, containers and SSH sessions. A second pass takes what changed since. Then they go on as if nothing had happened.

The second step usually takes one to three seconds. Visitors wait and lose nothing. The copy is as if the server had lost power at that moment, which databases are made to recover from.

**After ten seconds the project goes on in any case**, also when the backup is killed or hangs. The page then says *Taken while the project was running*: a file that was written to just then may be damaged in it. The same is said when a project could not be stopped.

The server's own MariaDB and PostgreSQL are never stopped, as they serve every project. Each database is copied as it is at one moment, a little before the files. MariaDB tables that know no transactions (MyISAM, Aria) may change while they are copied.

A database that cannot be copied does not stop the rest: the backup is then **Incomplete**, and names it. Of a MariaDB database with a damaged table, only that table is left out. The copies need as much free disk space in `/var/lib/innkeeper` as the databases take, for the length of the backup. When less than 1 GB would be left on the disk, the database is left out and the backup says so.

## Removing a project

A project's backups stay where they are when the project is removed, but the panel no longer lists them. Keeping them for a while, and deleting them, comes later.

## Putting files back by hand

Each project has a [restic](https://restic.net) repository of its own, `projects/<project's ID>` in the directory, or `innkeeper/projects/<project's ID>` in the bucket. Its password is random. Innkeeper keeps it sealed in its database, and gives it to the project's server for the length of a backup only.

As root on the server with the control plane, ask how to open a project's backups:

```bash
sudo -u innkeeper innkeeper-core backup-access --project alice
```

It prints two or three lines to paste into a shell of root's, and is recorded in the audit log (`backup.access_shown`). They hold the password, so keep them out of files and messages. For a bucket, also set `AWS_SECRET_ACCESS_KEY` to the key's secret. Then list the backups:

```bash
/opt/innkeeper/tools/restic-0.20.0 snapshots
```

And put a folder of one of them into a new, empty folder, to look at first:

```bash
/opt/innkeeper/tools/restic-0.20.0 restore latest:/files/sites/blog --target /root/blog-from-backup
```

In a backup are:

| Folder | What |
|---|---|
| `/files` | The project's home |
| `/databases/mariadb` | For each database, `<name>.sql` with its tables and their data, and `<name>.definitions.json` with its views, routines, triggers and events |
| `/databases/postgresql` | For each database, `<name>.dump`, which `pg_restore` reads |
| `/volumes` | The volumes of container apps, as `<app>_<volume>/_data`. Their files belong to the users inside the containers |
| `/config` | `project.json`, its settings, and `server.json`, the numbers of its users on this server |

Restic 0.14 or later opens them on any computer. Only the databases of the newest backup, for example, go to `/root/from-backup` with:

```bash
/opt/innkeeper/tools/restic-0.20.0 restore latest --include /databases --target /root/from-backup
```

To put a table of a MariaDB database back, restore the `.sql` file and load it as a user of the project's who has *All* on the database, **never as root**: what is in it comes from the project. Load it into an empty database first and look at it, as it replaces tables of the same names.

```bash
mariadb --sandbox -u alice_app -p alice_copy < /root/from-backup/databases/mariadb/alice_shop.sql
```

For PostgreSQL, use `pg_restore` and never `psql`, for the same reason:

```bash
pg_restore --no-owner --no-privileges -h 127.0.0.1 -p 5433 -U alice_app -d alice_copy /root/from-backup/databases/postgresql/alice_shop.dump
```

**Innkeeper itself is not backed up yet.** Without its database and the file `/var/lib/innkeeper/core/kek`, nobody can open the projects' backups. Keep copies of both on another machine, apart from each other ([why](servers.md#back-up-the-key-file)).

## On the server

| What | Where |
|---|---|
| Services | `innkeeper-backup@<project>.service`, started by the agent, says when to pause and when to copy. `innkeeper-backup-copy@<project>.service` copies, in a sandbox. Their output: `journalctl -t innkeeper-backup` |
| User | `innkeeper-backup`. In its sandbox it may read any file of the one project that it sees, and nothing else of the server |
| restic | 0.20.0, downloaded for the first backup from its project's releases on GitHub and checked against the SHA-256 that the agent knows; `/opt/innkeeper/tools` |
| What a backup is told | `/var/lib/innkeeper/backup/<project>`, root's. The password, the bucket's key and the databases' copies are there only while it runs |
| Who copies the databases | A temporary user with rights on the project's databases only, as those of [phpMyAdmin and Adminer](databases.md), dropped once it is done |
| What ends the pause | The service itself, and a timer of its own, `innkeeper-backup-release-<project>` |
| What it read of a bucket | `/var/cache/innkeeper-backup/<project>`, encrypted |

A backup needs 80 to 130 MB of memory for a project of usual size. A server that reaches the internet through a proxy uses it for backups as well, if `HTTPS_PROXY` is set for `innkeeperd`.

## When something is wrong

| Message | What to do |
|---|---|
| "… is not as it was when it was tried" | The directory's disk is not mounted, or the directory was emptied. Mount it, or save the place again in Settings |
| "The disk of … is nearly full" | Less than 1 GB is left. Make room, or keep backups for a shorter time |
| "It was made with another password" | The place has a repository of the same project from another installation. Move it away, or choose another place |
| "The backup did not end as it should: it was cut short" | The server restarted, or the service was stopped. The next backup goes on from what is there |
| "The … database … could not be backed up" | The rest is in the backup. The message gives the reason: too little room on the server's disk, a damaged table, or a database that is not there yet |
| "Taken while the project was running" | If it is there every night, the project changes too much in too short a time, or has very many files. Its backups are of use still, but busy files may be damaged in them |
| "The backups may be damaged" | The disk or the storage lost something. Check it. A new backup stores again what is missing; if the message comes back a week later, choose another place |
