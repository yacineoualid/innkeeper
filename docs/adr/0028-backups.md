# 0028. Backups

- **Status**: Accepted (2026-12-24)
- **Date**: 2026-12-22

## Context

Slice 9 of the [P1 plan](../p1-plan.md) brings backups. P1's exit needs them: "a developer runs WordPress, a Laravel app, a Node.js app and a Compose app with HTTPS and nightly backups in under 15 minutes". The plan (§7.11) asks for:

- a [restic](https://restic.net) repository per project, encrypted, on a local disk or S3-compatible storage, with the project's files, databases and configuration in one snapshot;
- a nightly backup by default, and restores of a site, a database or a file, to the same place or a new one;
- an e-mail when a backup fails, through an outgoing relay in Settings (decision D5);
- a backup of the control plane, with a recovery kit.

What exists: the setup wizard asks where backups go and seals the S3 key, but nothing uses the answers. Removing a project or a database deletes it for good. ADR-0007 wants a backup before every database migration of Innkeeper's own, and a recovery kit with the key-encryption key. Neither is built.

Facts that shape the design (the lab is below):

- **Backing up a project's files as root is not safe.** restic opens files by their path. A project that swaps a folder for a link at the right moment gets another project's files into its own backup, and can then restore and read them. In the lab, 8 of 56 backups held the other's secret.
- **Copying a busy file gives a broken copy.** SQLite [says so](https://www.sqlite.org/howtocorrupt.html), and in the lab all 12 copies of busy SQLite files were damaged. A copy of everything at one moment is different: a database opens it as after a power cut, and repairs itself ([PostgreSQL's documentation](https://www.postgresql.org/docs/current/backup-file.html)).
- **A database dump is a program written by the project.** Loading one as the administrator, or with `psql`, runs what it holds ([CVE-2025-8714](https://www.postgresql.org/support/security/CVE-2025-8714/)).
- **Encrypted backups are worth nothing without their passwords**, and those are in the control plane. On a personal server, it is lost together with everything else.

## Decision

1. **One restic repository per project.** The agent pins restic, as it does Composer: version 0.20.0 (BSD licence) and its SHA-256.
   - Its password is random. The control plane keeps it sealed and sends it with each task. restic reads it from a file that only it can open, so it is not in a command line or the environment.
   - Repositories are named by the project's ID, so a new project with an old name does not meet the old one's backups.
2. **Where backups go** (Q3): one place for the installation, from the setup wizard, changed in **Settings → Backups**.
   - A directory on this server, or an S3-compatible bucket over HTTPS. Backups over SSH come later, and the wizard says so.
   - The server tries the place before it is saved: it writes, reads and deletes a small file, with a short time limit. restic itself keeps trying a wrong address for a quarter of an hour.
   - **A directory on the same disk as the sites is allowed, with a warning that stays**: it helps against mistakes, not against the loss of the server.
   - When the place changes, new backups go to the new one. The old ones are not moved, and can be read as long as the old place can.
3. **What a backup holds**, as one snapshot:
   - the project's home, without caches and temporary files;
   - a dump of each of its databases;
   - the volumes of its container apps. Images are not in it, as they can be fetched again;
   - its configuration, written by the control plane: sites, domains, databases, processes, apps. Secrets in it stay sealed.

   A part that cannot be read, such as one database, does not stop the rest. The backup is then marked **incomplete**, says what is missing, and counts as failed for the e-mail.
4. **The project's programs stand still for a moment** (Q1), so that the copy is of one instant.
   1. The databases are dumped, and everything is backed up once while the project runs. This does most of the work.
   2. The project's own programs are paused: PHP, web apps, workers and containers. A second pass takes what changed since, and they go on.

   - In the lab this took 1 to 1.5 seconds, and 2.5 with 117,000 files. Visitors wait and lose nothing.
   - **After 10 seconds they go on in any case.** The backup is then marked as taken while the project was running.
   - systemd lets them go on even if the backup is killed, and the agent does when it starts.
   - MariaDB and PostgreSQL on the server serve everyone and are never paused.
5. **Who does the copying**: a system user of its own, `innkeeper-backup`, in a service that sees nothing but one project's files, read-only, and the place where backups go. Its one privilege is to read files whoever owns them. A link that leads out of the project then leads nowhere.
   - One backup at a time per server, with the lowest priority for the processor and the disk.
   - The dumps need as much free disk space as the databases. It is checked first.
6. **When** (Q4): each night between 1:00 and 5:00, the server's time, at a minute of the project's own. A night that was missed is made up for. **Back up now** does one at once.
   - Every project is backed up as soon as there is a place for backups. It can be turned off per project.
   - Kept: 7 daily, 4 weekly and 6 monthly ones. Their age is counted from the newest, so when backups stop, the last ones are never removed.
   - Once a week restic checks the repository and reads a tenth of its data back, so all of it is read within ten weeks.
7. **Restoring**, in the panel: choose a backup, look into it, and pick a file, a folder, a site, a database or an app's volumes.
   - **Beside what is there** is the default: a folder with the backup's date, a database with a new name, or the files in a new site.
   - **In place** first makes a backup of the present state, kept for 7 days, so a restore can be undone. A folder is unpacked next to the old one and then takes its place in one step. Nothing newer stays behind in it, and visitors never see half of it. A database is emptied and loaded. If loading fails, the state from before comes back.
   - A container app is stopped while its volumes are put back. The owners' numbers are translated to those the app sees, as another server gives other ranges.
   - A file or a folder can also be downloaded, and a database as SQL.
   - **Files are written by the project itself, in its cage**, with Innkeeper's own unpacker. It keeps links as links, never writes through one, and leaves out FIFOs and devices (ADR-0017).
8. **Databases are never dumped or loaded as the administrator.**
   - The agent uses temporary users, as phpMyAdmin's sign-on does (ADR-0023, decision 7), with rights on one database.
   - **PostgreSQL**: `pg_dump`'s own archive format and `pg_restore`, never `psql`, as the role that owns the database.
   - **MariaDB**: tables and data with `mariadb-dump`. Views, routines, triggers and events are kept apart from them, because each names the user who made it, and only an administrator may load one in somebody else's name. So each database gets a **locked user that owns them**. A restore signs in as that user, with a password that exists only for that time.
   - This also mends a fault in slice 4, which the lab found: **a view or a routine made in phpMyAdmin stops working an hour later**, when the temporary user who made it is gone. The locked user takes them over.
9. **A thief on the server holds the key to the bucket** and could delete the backups with it. Innkeeper cannot prevent that from the server itself, but the bucket can:
   - The guide shows how to make a bucket that keeps deleted and overwritten files for 30 days, with a key that may not remove those old versions. [Backblaze B2](https://www.backblaze.com/docs/cloud-storage-s3-compatible-app-keys), for one, has both. [Cloudflare R2](https://developers.cloudflare.com/r2/api/s3/api/) keeps no old versions. The guide says which providers were tried.
   - Innkeeper asks the bucket whether it keeps old versions, and shows it in Settings.
   - In the lab, everything came back after a thief had deleted it all with the server's own key.
10. **E-mail** (D5): **Settings → E-mail** takes a relay's host, port, sender, user and a sealed password, with a test button.
    - Always encrypted: TLS from the start on port 465, or STARTTLS, which must then succeed. With Go's standard library.
    - Passwords only. Microsoft 365 is [withdrawing them for SMTP](https://techcommunity.microsoft.com/blog/exchange/updated-exchange-online-smtp-auth-basic-authentication-deprecation-timeline/4489835), so the guide names what works instead.
    - A mail goes to the owners and system administrators when backups fail or are incomplete, when a check finds damage, and when **a project has had no good backup for 26 hours**. The control plane counts that itself, so a server that is off is noticed too. One mail a day at most, and one when all is well again.
    - The panel and the console show the same, with or without a relay.
11. **The control plane is backed up too, and a lost server can be rebuilt** (Q2).
    - Each night: Innkeeper's database, the key-encryption key, the server's identity and settings, and a list of the projects' repositories with their passwords. It goes to a repository of its own in the same place.
    - The password of that one is the **recovery key**. It is in the **recovery kit**, a short text file with the key, the place of the backups and what to do. An owner downloads it in Settings, with step-up, and the console reminds them until someone has. The bucket's key is not in it: a new one can be made at the provider.
    - **`innkeeper-core restore`** on a new server asks for the place and the recovery key. It puts the control plane back, and the agent then rebuilds accounts, sites, databases and apps from the desired state. Sites stay closed (ADR-0027, decision 4) and no program starts until the project's data is back.
    - With the recovery key, everything can also be opened with plain restic, without Innkeeper.
    - Before Innkeeper's own database is migrated, a copy of it is kept on the server, with or without a place for backups (ADR-0007).
12. **Removing a project** makes a last backup, which is kept for 30 days and can be restored as a project (Q5). **Delete its backups too** removes everything at once. If the last backup fails, the panel says so and asks again.
13. **WordPress's updates keep their own copy.** ADR-0027 (decision 8) meant snapshots to take its place. But an update should not depend on a bucket that may be slow or away, and undoing one takes a second.
14. **Audit**: changing the place, the policy and the relay, backups by hand, restores, downloads, deleting backups, the recovery kit, and `innkeeper-core restore`.
15. **Server checks**, on both systems:
    - a backup and a restore of WordPress with its database, in place and beside, of a Laravel app, of PostgreSQL, and of a container app with its database running;
    - a busy SQLite file, whole after a restore; a backup killed during the pause;
    - links and FIFOs swapped in while a backup runs; a dump and an archive with hostile content; a project asking for another's backup;
    - a wrong place, a full disk, a database that cannot be dumped, and the e-mail that follows, against a small mail server;
    - an S3 server, and a thief with its key;
    - **the server lost**: Innkeeper removed, installed again and brought back from the bucket with the recovery kit.
16. **Pull requests:**
    1. the MariaDB fault; the place for backups in Settings; nightly and manual backups of files and configuration, and their list in the panel;
    2. databases, volumes and the pause;
    3. restoring and downloading;
    4. e-mail: the relay, the test, and the notices;
    5. the control plane's backup, the recovery kit, the restore on a new server, and removed projects;
    6. the threat note, the guide, and the attacks in the server checks.

**Not in this slice**: backups over SSH; places of a project's own; hourly backups; test restores with a report; export as a cPanel archive; copies of a WordPress site under a new address, which come with staging; going back to any point in time; backup servers (P5).

## Questions for the owner

The owner took all five recommendations on 2026-12-23.

| | Question | Recommended and decided |
|---|---|---|
| Q1 | **Pausing a project for a second or two each night** (decision 4). (a) All its own programs. (b) Only container apps. (c) Nothing: copy while it runs. | **(a)**. With (c), databases kept in files, as many small apps do, come back damaged, and it shows only when a restore is needed. (b) misses the same files outside containers. |
| Q2 | **Rebuilding a lost server** (decision 11). (a) In this slice, with the recovery kit. (b) Later, with the guide for doing it by hand. | **(a)**. It is one more pull request. Without it, a lost server means lost passwords, and backups in a bucket that nobody can open. |
| Q3 | **Where backups can go at first.** (a) A directory on the server, and S3-compatible storage. (b) Also another server over SSH. | **(a)**. Many providers sell S3-compatible storage. SSH needs its own keys and host checks, and can follow at any time. |
| Q4 | **How long backups are kept.** (a) 7 daily, 4 weekly and 6 monthly. (b) 7 daily and 4 weekly. (c) Longer. | **(a)**. A site that was broken into is often noticed only after weeks. Unchanged files are stored once, so older backups cost little. It can be changed in Settings. |
| Q5 | **Backups of a removed project.** (a) A last backup, kept for 30 days, unless you choose to delete all at once. (b) Always delete with the project. | **(a)**. Removing the wrong project is a mistake that cannot be mended today. The choice to delete at once is there for people who must erase data. |

## Lab (2026-12-22)

On a full installation of Innkeeper on Ubuntu 24.04 in Claude's container, as the browser test leaves it: a project with five sites, WordPress and Laravel among them, databases of both kinds, and a container app with PostgreSQL. With restic 0.20.0, and [Versity's S3 gateway](https://github.com/versity/versitygw) as the bucket. The disks were in memory and the bucket was on the same machine, so times on a real server will be longer.

| Tried | Result |
|---|---|
| A project of 257 MB in 14,900 files | First backup 1.7 s, 51 MB stored; the next 1.1 s. To S3: 2.3 s and 1.4 s. restic used 80 to 125 MB of memory |
| A project swaps a folder for a link to another's while it is backed up | As root, by path: **8 of 56** backups held the other project's secret. In the sandbox of decision 5: **0 of 49**. FIFOs stopped neither |
| Busy SQLite files, in both of its modes | Copied while running: **12 of 12 damaged**. Copied during the pause: **12 of 12 whole** |
| PostgreSQL in a container, 257 MB, at 4,900 transactions a second | All copies opened with their sums right, three made while it ran and three in a pause of 0.65 s. The first kind was luck |
| The pause for the whole project | 1.1 to 1.4 s; 2.5 s with 117,000 files. A request during a pause of 1.5 s was answered after 1.8 s. A backup killed during it, or over its time limit: the project went on at once |
| MariaDB with views, functions, procedures, triggers and events | Loaded into a database with another name by its locked owner, without an administrator's rights. The views, functions, procedures and triggers worked when used; the event was there |
| PostgreSQL with a view, a function and an extension | Loaded beside and in place, as the owning role |
| WordPress's 124 MB, unpacked in the cage | 1.7 s; the same bytes |
| A thief with the server's key deletes the whole bucket | With old versions kept, both snapshots came back, and restic found no errors |
| **The server lost**, and a new one, with the steps of decision 11 done by hand | The control plane was back in 2 s from a copy of 400 KB. Within 4 minutes the agent had installed what it needs and rebuilt three projects, their seven sites, six databases and the container app. With the data back, WordPress, Laravel, the PHP site, the static site and the container app answered. WordPress's files were the same, byte for byte |

What the last trial taught:

- **A rebuilt site gets Innkeeper's placeholder page**, which stayed among WordPress's files. A restore replaces a folder; it does not add to it.
- **Processes gave up** because their files were not there yet. They must wait for the data.
- **Owners' numbers in volumes** must be translated on the way (decision 7).
- **GNU tar 1.35 saves links that lead out of the folder as plain files.** That is right for a stranger's archive. A project's own backup should come back as it was, so the unpacker is Innkeeper's own.

**Tried since, on 2026-12-24**: AlmaLinux with SELinux, on GitHub's runners. SELinux's policy did not let systemd make the empty files in the sandbox over which it mounts `/etc/hosts` and the agent's program, so no backup started. The agent now loads a policy module of its own before the first backup, `innkeeper-agent.cil`, with that one permission: `(allow init_t root_t (file (create)))`.

**Not tried**: a real provider's bucket, a slow or broken connection, large databases, and an e-mail relay.

## Consequences

- **A project's backups are its own**: its own repository and password, read by a user that sees nothing else. A flaw in restic does not lead from one project to another.
- **A site can wait for a second or two at night.** Programs that count time see a jump.
- **Losing the recovery kit and the server means losing the backups.** Nobody else has the key. That is why the console insists.
- **Whoever holds the recovery kit and can read the bucket has everything.** The threat note says how to keep it.
- **The dumps need room on the server** for a short time each night.
- **A second tool that reads all files** comes to the server, with its updates through Innkeeper's releases.
- **Slice 10** can use the relay and the notices for its other alerts.

## Alternatives considered

- **BorgBackup**: as good, but its stable version cannot use S3, and version 2, which can, is still a beta. **Kopia** does much the same as restic, which the plan chose.
- **restic as root** on the project's path: simple and common, and the lab shows what it leaks.
- **Backing up as the project's own user**: safe, but container volumes belong to other users, and a project could then reach and delete its own backups.
- **Snapshots of the file system** (LVM, Btrfs, ZFS): one instant without a pause. Most servers have ext4 without LVM, and it cannot be added later.
- **Piping dumps straight into restic**, without a file: saves the room, but each database becomes a snapshot of its own, and a backup is no longer one thing that is there or not.
- **Rewriting the makers' names in MariaDB's dumps** with a search and replace, as many scripts do: it can change the project's data, and views name their database inside.
- **A locked bucket** (S3 Object Lock): stronger than old versions, as not even the provider's account can delete. restic must delete its own lock files and old data, so it does not fit without care. Old versions give most of it.
- **A passphrase chosen by the owner** instead of a recovery key: easier to remember, and so easier to guess for whoever copies the bucket.
