# Innkeeper's own backup, and the recovery kit

The projects' [backups](backups.md) are encrypted, and Innkeeper knows their passwords. So Innkeeper itself is backed up too. If the server is lost, the **recovery kit** opens that backup, and with it all the others. The decisions behind it are in [ADR-0028](../adr/0028-backups.md).

**Download the recovery kit as soon as you have chosen a place for backups, and keep it away from the server.** Without it, nobody can open the backups once the server is gone.

## The recovery kit

**Settings → Innkeeper itself → Download the recovery kit** (Owner). It asks for your passkey again. The console's Overview reminds you until somebody has it.

It is a short text file with:

- the **recovery key**: eight groups of four letters and digits, such as `7K2M-9QXT-…`. There is no other copy of it outside the server;
- where the backups are;
- how to open them, on any computer, without Innkeeper.

The secret of a bucket's access key is not in it. If you do not have it any longer, make a new key at the provider.

Keep it in a password manager, or on paper in a safe place. **Whoever has it and can reach the backups can read everything**: all projects, their databases and their passwords.

Take a new one when you change the place for backups: the page and the Overview say so. The recovery key stays the same.

On the server's command line, as root:

```bash
sudo -u innkeeper innkeeper-core recovery-kit > recovery-kit.txt
```

Then move the file away from the server. Each time that somebody takes the kit is recorded in the audit log (`backup.recovery_kit_taken`).

**If somebody else has the kit**, make sure that they cannot reach the backups: for a bucket, delete its access keys at the provider and enter a new one in Settings. The recovery key itself cannot be changed yet.

## What is backed up

| In the backup, under `/innkeeper` | What |
|---|---|
| `database.dump` | Innkeeper's database: users, projects, sites, settings, the audit log |
| `kek` | The key that opens the secrets in it ([why it matters](servers.md#back-up-the-key-file)) |
| `etc` | The settings of Innkeeper's services, `/etc/innkeeper`, with the panel's certificate |
| `agent` | What the server proves to the control plane with that it is itself |
| `repositories.json` | Where the projects' backups are, and their passwords |
| `installation.json`, `README.txt` | Which installation it is, and what each file is for |

If `core.env` names files elsewhere, such as a certificate in another folder, those are not in it.

- **Every night at 5:30**, after the projects' backups.
- **At once** when you choose a place, and when a new project got its first backup, as only a later backup has that one's password.
- **Back Innkeeper up now** in Settings makes one by hand.

They go to the same place as the projects' backups, into `control-plane/<ID>` of the directory, or `innkeeper/control-plane/<ID>` of the bucket. They are kept for the same time, and read back in the same way once a week. If one fails, [you hear about it](backups.md#when-you-hear-about-it) as with projects; it is called *Innkeeper itself* there.

A backup takes a few seconds, and Innkeeper runs meanwhile.

## When the server is lost

A command that rebuilds a server from its backups is being worked on. What it needs is in the backups already. Until then, everything can be opened by hand. The kit has these commands with your own values:

```bash
restic -r /mnt/disk/backups/control-plane/<ID> restore latest --target innkeeper-backup
```

restic asks for a password: the recovery key, with its hyphens. For a bucket, set the variables that the kit names first.

Then look into `innkeeper-backup/innkeeper/repositories.json`. It lists each project with its repository and password:

```bash
RESTIC_REPOSITORY=… RESTIC_PASSWORD=… restic restore latest --target alice
```

What is in it, and how databases are loaded, is in the guide on backups ([Putting files back by hand](backups.md#putting-files-back-by-hand)).

Delete `innkeeper-backup` once you are done: it has every password.

## Putting Innkeeper's database back

If only the database is damaged, or something was changed by mistake, put it back on the same server. **What was changed in Innkeeper since the backup is lost**; the projects' own files and databases are not touched.

1. Open the backup as [above](#when-the-server-is-lost), as root on the server.
2. Stop Innkeeper, and set the present database aside:

   ```bash
   systemctl stop innkeeper-core
   ```

   ```bash
   sudo -u postgres psql -c 'ALTER DATABASE innkeeper RENAME TO innkeeper_old'
   ```

3. Load the backup into a new one:

   ```bash
   sudo -u postgres createdb --owner=innkeeper innkeeper
   ```

   ```bash
   sudo -u postgres pg_restore --no-owner --role=innkeeper -d innkeeper < innkeeper-backup/innkeeper/database.dump
   ```

4. Start Innkeeper:

   ```bash
   systemctl start innkeeper-core
   ```

If the file `/var/lib/innkeeper/core/kek` is lost as well, put `kek` back there first, with mode 0600 and the owner `innkeeper`.

**Projects that were made after the backup** are unknown to Innkeeper then. Their users, files and databases stay on the server, but their sites are no longer served, and nothing manages them. The agent's log names them. Make them again with other names, and copy their files.

**Projects that were removed after the backup** come back, but empty: Innkeeper does not know that they were removed. Put their data back from their [backups](backups.md#putting-something-back), or remove them again. Backups that were deleted since are gone for good.

Once all is well, delete the old database: `sudo -u postgres dropdb innkeeper_old`.

## A copy before each update

When a new version of Innkeeper changes its database, it copies it first to `/var/lib/innkeeper/core/copies`, with or without a place for backups. The last three copies are kept.

To go back to the version before, install that version's packages, and load the copy as [above](#putting-innkeepers-database-back). The version of the database is at the end of the file's name.

If the database cannot be copied, the new version does not start, and changes nothing. Its log says why:

| Message | What to do |
|---|---|
| "pg_dump is missing" | Install PostgreSQL's client programs |
| "pg_dump failed: … server version mismatch" | The database is on another server, with a newer PostgreSQL. Install the client programs of that version |
| "pg_dump failed: … No space left on device" | Make room in `/var/lib/innkeeper` |

To go on without a copy, start it once with `INNKEEPER_MIGRATE_WITHOUT_COPY=yes` in `/etc/innkeeper/core.env`, and remove the line afterwards.
