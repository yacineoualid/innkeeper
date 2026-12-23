# Backups

Innkeeper backs every project up at night, encrypted, to a directory of the server or to S3-compatible storage. The decisions behind it are in [ADR-0028](../adr/0028-backups.md).

> **Not finished yet.** Backups hold a project's files and its settings in Innkeeper. **Databases and the data of container apps are not in them yet**, and backups cannot be put back from the panel yet. Both come with the next changes. Until then, make copies of your databases in another way. Files can be put back [by hand](#putting-files-back-by-hand).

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
- **Its settings in Innkeeper**: its sites, domains, databases, processes and apps, as a JSON document, from which the project can be made again. Passwords and secrets in it are sealed with the installation's key-encryption key.

Left out: `.cache` and other folders of caches, the copies that undo an update of WordPress, `wp-content/cache`, and folders with a `CACHEDIR.TAG` file.

The project's page shows each backup with its size and what it added. **Incomplete** means that the backup is there, but something could not be read; the page names it. Files that programs delete while the backup runs are not missed.

A file that a program writes to just then may be damaged in the backup. This matters for databases kept in files, such as SQLite. A short pause at night will prevent it, with the next changes.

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

The project's files are under `/files`, its settings in `/config/project.json`. Restic 0.14 or later opens them on any computer.

**Innkeeper itself is not backed up yet.** Without its database and the file `/var/lib/innkeeper/core/kek`, nobody can open the projects' backups. Keep copies of both on another machine, apart from each other ([why](servers.md#back-up-the-key-file)).

## On the server

| What | Where |
|---|---|
| Service | `innkeeper-backup@<project>.service`, started by the agent. Its output: `journalctl -u 'innkeeper-backup@*'` |
| User | `innkeeper-backup`. In its service it may read any file of the one project that it sees, and nothing else of the server |
| restic | 0.20.0, downloaded for the first backup from its project's releases on GitHub and checked against the SHA-256 that the agent knows; `/opt/innkeeper/tools` |
| What a backup is told | `/var/lib/innkeeper/backup/<project>`, root's. The password and the bucket's key are there only while it runs |
| What it read of a bucket | `/var/cache/innkeeper-backup/<project>`, encrypted |

A backup needs 80 to 130 MB of memory for a project of usual size. A server that reaches the internet through a proxy uses it for backups as well, if `HTTPS_PROXY` is set for `innkeeperd`.

## When something is wrong

| Message | What to do |
|---|---|
| "… is not as it was when it was tried" | The directory's disk is not mounted, or the directory was emptied. Mount it, or save the place again in Settings |
| "The disk of … is nearly full" | Less than 1 GB is left. Make room, or keep backups for a shorter time |
| "It was made with another password" | The place has a repository of the same project from another installation. Move it away, or choose another place |
| "The backup did not end as it should: it was cut short" | The server restarted, or the service was stopped. The next backup goes on from what is there |
| "The backups may be damaged" | The disk or the storage lost something. Check it. A new backup stores again what is missing; if the message comes back a week later, choose another place |
