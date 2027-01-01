# Backups

Innkeeper backs every project up at night, encrypted, to a directory of the server or to S3-compatible storage. It backs [itself](recovery.md) up as well: download the recovery kit once you have chosen a place. The decisions behind it are in [ADR-0028](../adr/0028-backups.md).

## Where backups go

Choose the place in the setup, or later in **Settings → Backups → Where they go** (Owner, System administrator).

| Place | What to know |
|---|---|
| A disk of this server | A directory, such as `/var/backups/innkeeper`. It and all the folders above it must belong to root, and only root may change them. It cannot be in `/home`, `/etc`, `/usr`, `/var/lib` or another folder of the system |
| A bucket at another place | At any service that speaks S3. Its endpoint (an `https` address), name, region if the provider needs one, and an access key. Innkeeper keeps to the folder `innkeeper/` in it |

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

### Another server of yours

Innkeeper does not copy backups to another server over SSH. It would need a key to that server, and whoever breaks into this one would have it, and with it everything there: the backups first. Run a server for S3 there instead, such as the gateway above, on an `https` address. It gives out a key for one bucket, and keeps old versions.

### When backups are gone

If backups are no longer where they should be, and Innkeeper did not delete them, the project's page and the Overview say **Earlier backups are gone**, for a week, and [an email](#when-you-hear-about-it) does too. The next backup notices it. In the list, they are marked **Gone** for 30 days, and cannot be used.

If you or a colleague deleted them by hand, there is nothing to do. **Otherwise somebody else has the key to the bucket, or is root on the server:**

1. **Delete the bucket's access key** at the provider, and make a new one.
2. Find out how they got it. It was on the servers that are backed up, for root only. Treat them as [broken into](recovery.md#when-the-server-is-lost) until you know better.
3. **Bring the old versions back**, if the bucket keeps them. Any computer with [rclone](https://rclone.org) can do that. Set the bucket up in it with `rclone config`, with a key that may read old versions, such as your account's own. Below, it is called `bucket`, and its name is `keeps`. First look for a time at which all was there still. It is in the time zone of that computer:

   ```bash
   rclone size --s3-version-at "2026-12-20 12:00:00" bucket:keeps/innkeeper
   ```

   Then have the bucket as it was at that time. What was added since goes, and stays as an old version:

   ```bash
   rclone sync "bucket,version_at='2026-12-20 12:00:00':keeps/innkeeper" bucket:keeps/innkeeper
   ```

4. Enter the new key in **Settings → Backups → Where they go**, and **back the projects up**. After that, the list has the old backups again.

A directory on the server keeps no old versions. What was deleted there is lost.

## The page of a project

**Backups** begins with a day: a row of those of which there is a backup, today's first. Of several on one day, such as one made by hand, each has its time. Choose one, and below stands what you can have back of it:

- **A site**, with its files and its database: [**Bring it back…**](first-pages.md#back-to-an-earlier-day) A site that was made later is not there.
- **A file or a folder**, **Mail**, **A database alone**, and **Data of an app**. Each leads to a page with nothing else on it.
- **Several things at once, or beside what is there** leads to [all that is in it](#putting-something-back).

Beside it stands **What happened since then**: what you, your people and your host did after that backup. All of it would be gone from what you bring back. Orders and comments of visitors would be, too, and are not listed. Your customers see as well **how long backups are kept**, and whether they are on another disk than the project. Where they are is for the staff.

**All backups, and how each went** has the list with their sizes, and what was wrong.

## When, and for how long

- **Every night between 1:00 and 5:00**, in the server's time, each project at a minute of its own. One at a time per server, after the server's other work.
- A night that was missed, for example because the server was off, is made up for as soon as it can be. So is the first one, once there is a place. A project made since then waits for its first night.
- A backup that fails is tried again an hour later, three times in all.
- **A backup may take two hours if others wait.** After that it is ended, and the next one goes on from what is there already. So a large project whose first backup goes to a distant bucket may need some nights, and never leaves the others without theirs.
- **Back up now** in the project's **Backups** section makes one at once.
- **Back up every night** turns the nightly ones off for a project. The backups that it has stay.

Backups are kept for a time that you choose with the place: every one for 7 days, then one a week for 4 weeks, then one a month for 6 months, unless you change it. The time is counted from the newest backup, so when backups stop, the last ones are never removed. What does not change is stored once, so older backups cost little.

Once a week, a nightly backup also removes data that no backup needs any longer, and reads a tenth of the rest back. So all of it is read within ten weeks. If something is wrong, the project's page says so.

## When you hear about it

The [overview](overview.md) says whether all projects were backed up, and if not, what is wrong with which:

| | When |
|---|---|
| **Failed** | The last backup failed, for the reason shown |
| **Incomplete** | The last one lacks something |
| **Missing** | There has been no good backup for 26 hours, whatever the reason. The control plane counts that itself, so it notices a server that is off, too, and says so |
| **Damaged** | The weekly look at the backups found that something is wrong with them |
| **Gone** | Earlier backups are no longer in their place, though Innkeeper did not delete them. [What to do](#when-backups-are-gone) |

*Innkeeper itself* in the list stands for [its own backup](recovery.md).

Those with an [email relay](setup-and-settings.md#email-relay) also get an email, sent to every owner and system administrator who did not turn it off. About a customer's projects, [the customer hears](customers.md#who-gets-which-emails), and you do if many fail:

- **At most one a day while something is wrong**, with everything that is wrong at the time. It gives the reason, and links to each project's page.
- **One when all is well again.** Something that goes wrong within the same day after that is in the next day's email.
- **None between 1:00 and 8:00.** By then the night's backups are over, those that are tried again too.

Projects with **Back up every night** turned off are left out, except for damage and for backups that are gone. Without a place for backups there is nothing to tell: [advice](advice.md) says that nothing is backed up.

If the control plane itself is off, nobody is written to. Watch it from elsewhere, for example with a service that asks for `https://<panel>/healthz`.

## What a backup holds

- **The project's files**: all of its home, `/home/<project>`.
- **Its databases**, MariaDB and PostgreSQL, those of the server.
- **The data of its container apps**: their volumes. Images are not in it, as they can be fetched again.
- **[Its mail](mail.md)**: all mailboxes with their folders.
- **Its settings in Innkeeper**: its sites, domains, databases, processes and apps, as a JSON document, from which the project can be made again. Passwords and secrets in it are sealed with the installation's key-encryption key.

Left out: `.cache`, the caches of npm and Composer, `wp-content/cache`, and the copies that undo an update of WordPress. Nothing else is, whatever a folder says of itself: a `CACHEDIR.TAG` file has no effect.

The list of all backups shows each with its size and what it added. **Incomplete** means that the backup is there, but something could not be read; the page names it. Files that programs delete while the backup runs are not missed. A message whose folder or mark changes in the very second in which it is copied may be missing from that one backup.

### The project stands still for a moment

A file that a program writes to while it is copied may be damaged in the copy. This matters most for databases kept in files, such as SQLite, and for databases in containers. So Innkeeper does this:

1. It copies the databases of the server, then backs everything up once while the project runs. This does most of the work.
2. It stops the project's own programs where they are: PHP, web apps, workers, containers and SSH sessions. A second pass takes what changed since. Then they go on as if nothing had happened.

The second step usually takes one to three seconds. Visitors wait and lose nothing. The copy is as if the server had lost power at that moment, which databases are made to recover from.

**After ten seconds the project goes on in any case**, also when the backup is killed or hangs. The page then says *Taken while the project was running*: a file that was written to just then may be damaged in it. The same is said when a project could not be stopped.

The server's own MariaDB and PostgreSQL are never stopped, as they serve every project. Each database is copied as it is at one moment, a little before the files. MariaDB tables that know no transactions (MyISAM, Aria) may change while they are copied.

A database that cannot be copied does not stop the rest: the backup is then **Incomplete**, and names it. Of a MariaDB database with a damaged table, or one that a program keeps locked for more than five minutes, only that table is left out. The copies need as much free disk space in `/var/lib/innkeeper` as the databases take, for the length of the backup. When less than 1 GB would be left on the disk, the database is left out and the backup says so.

## Putting something back

| What was lost | Where it comes back |
|---|---|
| A whole site, with its database | **Go back to an earlier day**, on [the site's page](first-pages.md#back-to-an-earlier-day) |
| A file or a folder | The file itself, under [**As it was before**](ssh-and-files.md#the-file-manager), or the project's **Backups**, below |
| A database | The same. If the database itself was removed, add one with its name first, or let the backup make a new one |
| The data of a container app | The same. If the app was removed, add it again first |
| [Messages, or a mailbox](#mail) | The same. If the mailbox was removed, add it again first |
| A site that was removed | **Sites**, under **Removed in the last 30 days** ([how](hosting-accounts.md#sites)). Its files are still in the project's home, or come from a backup |
| A domain that was removed, with its DNS | **Domains**, in the same way ([how](domains.md#remove-a-domain)) |
| Records of a domain | The domain's page, under its [earlier versions](domains.md) |
| A project that was removed | **Removed projects** in the console ([how](#putting-a-removed-project-back)) |
| The whole server | A new server, with the [recovery kit](recovery.md#when-the-server-is-lost) |

On the project's page, choose a day, and then one part of that backup or **Several things at once** (Owner, System administrator). The list of all backups has **Look inside** beside each. The project's server reads the backup for that, which takes a second or more. Choose files, folders, databases, the data of container apps and [mail](#mail), and where they go:

| | Beside what is there | In place of what is there |
|---|---|---|
| Files and folders | Into a new folder in the project's home, named after the backup's time, such as `restored-2026-12-22-0118` | Each takes the place of the one that is there. What is newer in it goes |
| Databases | Each into a new one, named after the backup's day, such as `alice_shop_1222` | Each is emptied and filled again |
| Data of container apps | Into `container-data/<app>/<volume>` of that folder | Each volume takes the place of the present one. The app is stopped meanwhile |
| What is there now | Stays as it is | Is backed up first |
| Can go | Everything in the backup | The same, but for all of the home at once, all of `sites` at once, and databases and container apps that the project no longer has |

To put a website back that is broken, choose its folder in `sites` and its database, **in place**.

To look at an old state of a website first, put its folder beside what is there, make a new site, and copy what is in its `public` into that site's `public` (copy rather than move: copies get the web servers' group).

**A new database has no users yet.** Give one rights on it under **Databases**, or look at it with phpMyAdmin or Adminer there.

### In place

1. The present state is backed up, as **Before something was put back**. That backup is kept for 7 days, whatever is chosen in Settings. If it fails, nothing is changed.
2. Everything is fetched from the backup, next to where it goes. If something is missing or does not fit on the disk, nothing is changed.
3. Container apps whose data comes back are stopped. If one does not stop, nothing is changed.
4. The databases' users are shut out and their sessions ended, so that no program sees a database that is half there. Then the databases are filled. If one cannot be, **all of them get back what they had**, and files and volumes are not touched.
5. Each folder and each volume takes the place of the old one in a single step. Visitors meet either the old or the new one, never half of one.
6. The databases' users may enter again. The container apps that were stopped start, and web apps, workers and container apps that work in one of the folders are restarted.

A site whose database is being filled says for that time that it cannot reach it. WordPress does not offer its installer to anybody meanwhile, as it would with an empty database.

**To undo it**, put the same parts back from the backup that was made before.

It needs room on the server's disk for the files and volumes, and for two copies of each database, until it is done.

A restore goes on when the agent or the server restarts in the middle. One runs at a time per server, and the project is not backed up meanwhile.

### Mail

Choose a mailbox, or single folders of it under **Folders**. **The messages that the mailbox does not have any more are added to it.** Nothing that is in it changes, so there is no choice of where to, and no backup is made first. Afterwards the page says how many came back.

- A message counts as there in whichever folder of the mailbox it is now. What somebody only moved does not come back twice.
- Messages come back as read or unread as they were, and with the time at which they came. Labels do not come back.
- A folder that is gone comes back with its messages.
- With a whole mailbox come its [filters](mail.md#webmail), and its contacts and settings in webmail, unless it has some now.
- If the messages do not fit into the mailbox, nothing is changed. Make it larger first, under **Email**.
- **A mailbox that was removed**: add one with the same address under **Email** first, then put its mail back.

### What comes back

- **Files** as they were: their content, modes, links, and times to the second. FIFOs, sockets and devices are left out, and so are the set-user-ID, set-group-ID and sticky bits and extended attributes. Hard links come back as files of their own. A link on its own cannot be chosen: it comes back with the folder that it is in.
- **MariaDB databases** with their views, routines, triggers and events. These belong to the database's own locked user afterwards ([why](databases.md)). One that names something that is gone cannot be made again; the page then says **Done, but not all** and names it.
- **PostgreSQL databases** as a whole or not at all.
- **The data of container apps**: all of an app's volumes at once, as they fit together. Their files belong to the same users inside the containers as before, also on a server that gives the project other numbers. Only volumes that the app has now come back in place. The page names those that were left out, and those that the backup does not have, which stay as they are. If the app is gone, add one with the same name and Compose file first, then put its data back.

**Files are written by the project's own user, in its sandbox**, and databases with the project's rights only. What somebody put into a backup can do no more when it comes back than the project could itself.

Beside what is there, the files of a volume belong to the project itself, so that its programs can read them. They are meant to be looked at or copied from; a database's files do not work from there. Delete them once you are done: they may hold what the app keeps from the project's sites.

## Downloading from a backup

On the same pages, the button next to a file, a folder, a database, a volume or a mailbox downloads it (Owner, System administrator, and the project's own people). It is recorded in the audit log.

| What | Comes as |
|---|---|
| A file | It is |
| A folder, all of the home, or a volume | A ZIP archive |
| A mailbox | A ZIP archive with a file for each message, in folders as the server has them (Maildir). Each file is an ordinary message, as in an `.eml` file |
| A MariaDB database | `<name>.sql.gz`. phpMyAdmin imports it as it is, and `gunzip -c alice_shop.sql.gz \| mariadb alice_copy` loads it. Views, routines, triggers and events are at its end, and belong to whoever loads it |
| A PostgreSQL database | `<name>.sql.gz`, for `psql`: `gunzip -c alice_shop.sql.gz \| psql -v ON_ERROR_STOP=1 alice_copy` |

- Nobody knows the size of an archive beforehand, so the browser cannot show how much is left. If a download breaks off, the browser says that it failed: it never leaves a short file as if it were whole.
- A server sends three at a time. One that nobody takes anything of for ten minutes ends.
- The links work once, for a minute, in the browser that asked.
- The older `mysql` client of MySQL stops at the first line of a MariaDB database, `/*M!999999\- enable the sandbox mode */`. Remove that line for it.
- **Load such files into an empty database, as a user of that database only, never as an administrator**: what is in them comes from the project.

### Everything at once

**Take everything along**, below the list of backups, gives all of a project as one ZIP archive. Customers can do that themselves, at any time and at no cost, whoever may download from backups. You can send it to them, too. It is made from the newest backup, so back up first if something has changed.

| In it | |
|---|---|
| `README.html` | What is where, and how another host takes it over. In German for customers who read German |
| `files/` | The files of the project, with its sites |
| `databases/` | Each database as SQL |
| `mail/` | A folder for each address, and in it the messages in their folders. Each is a file (`.eml`) that mail programs open. Its rules for sorting are there, too |
| `volumes/` | The data of container apps |
| `dns/` | The records of each domain as a zone file, as they are now |
| `settings.json` | Sites, databases, apps, jobs, mail addresses and SSH keys as they are now, for people and programs |

There are no passwords and no secrets in it, as nobody can read them here. Contacts in webmail are not in it either; whoever has the mailbox exports them there.

It is packed while it is sent, so nothing of it takes space on the server. A download that breaks off is no archive that opens, so nobody takes half of it for all.

If you host for others in the EU, the [Data Act](https://eur-lex.europa.eu/eli/reg/2023/2854/oj) may want this of you: whoever changes to another provider has to get their data in a common form, and from 12 January 2027 at no cost. Whether hosting of websites is covered by it is not settled. Ask your lawyer.

### Taking data along

When a project is suspended because [a bill is not paid](late-bills.md) or because its [product has ended](renewals.md#ending), its people can change nothing in it, and still download from its backups: files, databases, volumes and mailboxes, or [everything at once](#everything-at-once). It is their data, also while they owe you something. In the moment in which it is suspended, Innkeeper makes a backup for that. The emails about it have the link.

If you suspended the project yourself, they cannot. There may be something in it that nobody should pass on, so look first, and download for them what they need.

## Removing a project

A project is removed in the Admin console, under **Projects → Hosting accounts** (Owner, System administrator). If there is a place for backups, it asks how:

| | What happens |
|---|---|
| **Back it up a last time first** | The project goes on until that backup is made, and is then removed. If the backup fails or lacks something, **the project stays**, and the page says why. Until it is made, **Keep** calls the removal off. Nothing can be added to the project meanwhile, as it might be missing in the backup |
| **Remove it now** | It is removed at once. What changed since its newest backup is lost |
| **Remove it now, with its backups** | Its backups are deleted too, in every place that has some. Nothing of it can be brought back |

After the first two, the backups are kept for **30 days**. The page lists the project under **Removed projects** for as long.

What a visitor changes between the moment that the last backup copies the files and the moment that the project is gone, usually less than a minute, is not in the backup. Close the project's sites to visitors first if that matters.

### Putting a removed project back

**Put it back** brings the project back on its server as it was: its sites with their domains and settings, its databases with their users and passwords, its web apps, workers, jobs and container apps with their variables and secrets, its SSH keys, and its limits. Then its files, its databases, the data of its container apps and its mail come from its newest backup. Mail programs find their folders and messages as before.

**Until its data is there, its sites are closed to visitors, nothing of it runs, and nobody can sign in to it**, whether over SSH or from the panel. A website that met an empty database might offer its installer to whoever comes first. The project's page in the Customer panel says how far it is. Once all is there, the project runs, and if its nightly backups are on, it is backed up at once.

If a part cannot be put back, such as a database that does not load or that the backup does not have, the page names it, and the project stays closed. You can **try again**, or look at what is there with the file manager, the terminal and the database tools, and then **let it run as it is**. Trying again puts everything back anew, in the place of what you changed meanwhile.

Some things may be different:

- **A domain** that another site got meanwhile stays with that site. The page says which.
- **Ports** of web apps and container apps may be others. Programs get theirs in `PORT`, as always.
- What [comes back of files](#what-comes-back) is the same as with any restore.
- **WordPress's copies** for undoing an update are in no backup, so the last update cannot be undone from the panel.

A project cannot come back while another one has its name, once its server was removed from Innkeeper, or while the server still removes it. The page says so.

### Deleting the backups

**Delete its backups**, next to a removed project, deletes them now. After 30 days, Innkeeper does it by itself. In both cases it also forgets what it kept of the project's settings, secrets and domains.

- The project's server deletes them. If it is off, they are deleted once it is back. If the place refuses, such as a bucket whose key may not delete, the page says so, and Innkeeper tries again every hour.
- The repository's keys go first, so that the rest cannot be read any more even if something interrupts it.
- **A bucket that keeps old versions** keeps these files as long as its lifecycle rule says, 30 days if you followed [the guide](#a-bucket-that-a-thief-cannot-empty). Whoever has the repository's password, from Innkeeper's database or an older [recovery kit](recovery.md), can read them until then.
- If the server was removed from Innkeeper, a directory on it is left as it is.

Removing a project, putting it back and deleting its backups are in the audit log.

## Putting files back by hand

The panel does this for you ([above](#putting-something-back)). By hand, it also works on another computer, and without Innkeeper.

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
| `/mail` | Its mailboxes, as `<ID>/Maildir`, with a file for each message. Which address has which ID is in `server.json` |
| `/config` | `project.json`, its settings, and `server.json`, the numbers of its users on this server and the IDs of its mailboxes |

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

Innkeeper itself is backed up to the same place. If the server is lost, its [recovery kit](recovery.md) opens that backup, and with it a new server gets [everything back](recovery.md#when-the-server-is-lost). **Download the kit before you need it.**

## On the server

| What | Where |
|---|---|
| Services | `innkeeper-backup@<project>.service`, started by the agent, says when to pause and when to copy. `innkeeper-backup-copy@<project>.service` copies, in a sandbox. Their output: `journalctl -t innkeeper-backup` |
| User | `innkeeper-backup`. In its sandbox it may read any file of the one project that it sees, and nothing else of the server. The programs of MariaDB and PostgreSQL that copy and load databases run as `innkeeper-dump` |
| restic | 0.20.0, downloaded for the first backup from its project's releases on GitHub and checked against the SHA-256 that the agent knows; `/opt/innkeeper/tools` |
| What a backup is told | `/var/lib/innkeeper/backup/<project>`, root's. The password, the bucket's key and the databases' copies are there only while it runs |
| Who copies the databases | A temporary user with rights on the project's databases only, as those of [phpMyAdmin and Adminer](databases.md), dropped once it is done |
| What reads a backup | `innkeeper-backup-read-<random>.service`, as the same user in the same kind of sandbox, without the right to read others' files |
| What unpacks files | `innkeeper-restore-<random>.scope`, as the project's own user, in its cage |
| What unpacks volumes | `innkeeper-podman-<project>-<random>.service`, as root of the project's containers, which sees their storage only |
| How far a restore is | `/var/lib/innkeeper/restore/<project>`, root's. The password and the databases' copies are there only while it runs. In the home, and in the folder of a volume, `.innkeeper-restore-…` has the files until they are in place |
| What ends the pause | The service itself, and a timer of its own, `innkeeper-backup-release-<project>` |
| What it read of a bucket | `/var/cache/innkeeper-backup/<project>`, encrypted |

A backup needs 80 to 130 MB of memory for a project of usual size, and some 300 MB for one of 400,000 files. If the server has none left, the backup is ended before anything else. A server that reaches the internet through a proxy uses it for backups as well, if `HTTPS_PROXY` is set for `innkeeperd`.

## When something is wrong

| Message | What to do |
|---|---|
| "… is not as it was when it was tried" | The directory's disk is not mounted, or the directory was emptied. Mount it, or save the place again in Settings |
| "The disk of … is nearly full" | Less than 1 GB is left. Make room, or keep backups for a shorter time |
| "The disk where the backups go is nearly full: when less than 500 MB was left, the backup was stopped …" | What the project has now does not fit. Nothing of it stays on the disk. Make room, or choose a larger place |
| "It took more than 2 hours, and other backups waited …" | A large first backup gets further each night. If it does not, look for files that are very large or say that they are, and for tables that a program keeps locked |
| "… restic was killed, probably because the server had no memory left" | Look at what uses the memory at that time. The project may have millions of files |
| "It was made with another password" | The place has a repository of the same project from another installation. Move it away, or choose another place |
| "The backup did not end as it should: it was cut short" | The server restarted, or the service was stopped or failed. The next backup goes on from what is there. If it happens again, `journalctl -t innkeeper-backup` on the server says why |
| "The … database … could not be backed up" | The rest is in the backup. The message gives the reason: too little room on the server's disk, a damaged table, or a database that is not there yet |
| "Taken while the project was running" | If it is there every night, the project changes too much in too short a time, or has very many files. Its backups are of use still, but busy files may be damaged in them |
| "The present state could not be backed up first, so nothing was changed" | The message gives the reason. If there is no room for one more backup, put the parts back beside what is there |
| "… Everything is as it was before" | A database of the backup could not be loaded, for the reason that the message gives. Put it back beside what is there to look at it |
| "The container app … could not be stopped" | One of its services does not end, or systemd cannot be asked. Look at its logs, stop the app under **Apps**, and try again |
| "The download did not start: as many downloads from backups go on as the server allows" | Wait until one is done, or stop one in the browser |
| "… could not get back what it had, and is empty now" | Neither the backup's nor the present one could be loaded, usually because the disk is full. Make room, then put the database back from **Before something was put back** |
| "The backups may be damaged" | The disk or the storage lost something. Check it. A new backup stores again what is missing; if the message comes back a week later, choose another place |
