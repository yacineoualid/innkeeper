# Innkeeper's own backup, and the recovery kit

The projects' [backups](backups.md) are encrypted, and Innkeeper knows their passwords. So Innkeeper itself is backed up too. If the server is lost, the **recovery kit** opens that backup, and with it all the others. The decisions behind it are in [ADR-0028](../adr/0028-backups.md).

**Download the recovery kit as soon as you have chosen a place for backups, and keep it away from the server.** Without it, nobody can open the backups once the server is gone.

## The recovery kit

**Settings → Backups → The key to all of it → Download the recovery kit** (Owner). It asks for your passkey again. The [overview](overview.md#the-beginning) reminds you until somebody has it.

It is a short text file with:

- the **recovery key**: eight groups of four letters and digits, such as `7K2M-9QXT-…`. There is no other copy of it outside the server;
- where the backups are;
- how to [rebuild the server](#when-the-server-is-lost) with them;
- how to open them, on any computer, without Innkeeper;
- how to say something on your [status page](status-page.md#when-your-server-is-away) meanwhile, if it is in a bucket at another provider.

The secret of a bucket's access key is not in it. If you do not have it any longer, make a new key at the provider.

Keep it in a password manager, or on paper in a safe place. **Whoever has it and can reach the backups can read everything**: all projects, their databases and their passwords.

Take a new one when you change the place for backups: the page and the overview say so. The recovery key stays the same.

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
- **Settings → Innkeeper itself → Back it up now** makes one by hand.

They go to the same place as the projects' backups, into `control-plane/<ID>` of the directory, or `innkeeper/control-plane/<ID>` of the bucket. They are kept for the same time, and read back in the same way once a week. If one fails, [you hear about it](backups.md#when-you-hear-about-it) as with projects; it is called *Innkeeper itself* there.

A backup takes a few seconds, and Innkeeper runs meanwhile.

## When the server is lost

You need the recovery kit, the backups, and a new server with Ubuntu 24.04 or AlmaLinux 9 that has nothing on it. If the backups were in a directory, connect their disk to the new server and mount it. If they were in a bucket, have the secret of its access key at hand, or make a new key at the provider.

**Tell your customers first**, if your status page is in a bucket at another provider: put a file `note.txt` there ([more](status-page.md#a-word-from-your-phone)). After the restore, the page there is right again by itself.

**Make sure that the old server is off, and stays off.** Two servers must not use the same backups. If the old one was stolen or broken into, delete its access key at the provider, and use a new one.

1. Copy the recovery kit to the new server, and get the installer:

   ```bash
   curl -fsSLO https://github.com/yacineoualid/innkeeper/releases/latest/download/install.sh
   ```

   While Innkeeper's repository is private, get it [as for the first installation](installation.md#get-the-installer), and add `--from` with its folder below.

2. Run it with the kit:

   ```bash
   sudo bash install.sh --restore kit.txt
   ```

   It installs Innkeeper, reads the backup, and shows what will come back: Innkeeper as it was at a certain time, and each project from its newest backup. **Until you type `yes`, nothing is changed.**

3. **Change the DNS records** of the panel and the sites to the new server's address, if that is another. The installer says so. Sign in at the panel's address as before, with your passkey.

   If the panel had [a name of sslip.io](installation.md#the-panels-address), that name led to the old server's address. The installer gives the panel a new one, and prints a link with which the owner makes a passkey there.

The projects come back one after the other. First, the new server gets what they need, such as PHP and the databases, which takes a few minutes. The installer says when each is back. You can leave it: all goes on by itself, and **Hosting accounts** shows how far it is. Until a project's data is there, its sites are closed to visitors and nothing of it runs.

If the data of a project cannot be put back, or it has no backup, **the project stays closed**, and its page in the Customer panel says why. There you can try again, or look at what is there and let it run as it is ([more](backups.md#putting-a-removed-project-back)).

| If | Then add |
|---|---|
| the disk with the backups is mounted elsewhere now | `--backups /mnt/disk/backups` |
| the bucket has a new access key | `--s3-access-key ID` |
| nobody is there to type the secret key | `--s3-secret-file FILE`, and `--yes` |
| the panel is to have another address | `--domain panel.example.com` |
| the panel had a certificate that you gave it, which has expired or was in a folder outside `/etc/innkeeper` | `--tls-cert FILE --tls-key FILE` |

If the installer was cut off, such as by a lost connection, run the same command again. What it has done stays, and it goes on from there.

**What is not as before:**

- What was changed in Innkeeper after its last backup is lost, such as a new project of today. What changed in the projects after their last backups is lost too.
- **Staff whose access you took away after that backup have it again.** Look at **Settings → Staff** first.
- Certificates of sites are not in the backups. Innkeeper gets new ones once the DNS records lead to the new server.
- Everybody has to sign in again.
- What you set up on the server yourself, outside Innkeeper, is not in the backups.
- On another operating system than before, a site may need another PHP version.

**With several servers**, this is for the one with the control plane. The others go on serving their sites meanwhile. They connect by themselves if the control plane has the same name as before. If they knew it by its number, put the new address into `/var/lib/innkeeper/agent/node.json` on each, and restart it with `systemctl restart innkeeperd`. A lost server without the control plane cannot be rebuilt in one go yet: remove it, and make its projects again on another.

### Opening the backups by hand

This works on any computer, without Innkeeper. The kit has these commands with your own values:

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

If only Innkeeper's database or its key is damaged, or something was changed by mistake, put Innkeeper back on the same server:

```bash
sudo innkeeper-core restore --kit kit.txt
```

It is the same command that the installer uses. **Projects that are on the server stay as they are**, with their files, databases and settings on the server; only what Innkeeper knows of them is as it was at the backup. It lists them, and asks before it changes anything. Their sites are served meanwhile. Until your `yes`, Ctrl+C ends it. After that, it does not stop half-way.

- **Innkeeper's settings** in `/etc/innkeeper` stay as they are on the server.

- **Projects that were removed after the backup**, and those whose home folder is gone, come back with the data of their newest backups. Remove them again if you do not want them.
- **Projects that were made after the backup** are unknown to Innkeeper then. Their users, files and databases stay on the server, but their sites are no longer served, and nothing manages them. The agent's log names them. Make them again with other names, and copy their files.
- **Settings** of a project that were changed after the backup, such as its domains, are as they were before.
- **Staff whose access you took away after the backup** have it again: look at **Settings → Staff**.
- **Bills that were sent after the backup** are unknown to Innkeeper. Bills no longer come by themselves until you [turn them on again](renewals.md#after-a-restore).
- **Payments since the backup**: those by card, Innkeeper [asks Stripe for](cards.md#after-a-restore). Those by transfer, you book again, such as from the bank's file.

What Innkeeper's database was before that is copied to `/var/lib/innkeeper/core/copies`. The last three copies are kept. If the database is so damaged that it cannot be copied, the command says so and changes nothing. Add `--without-copy` to replace it all the same.

To go back to one of the copies:

```bash
systemctl stop innkeeper-core
```

```bash
sudo -u innkeeper innkeeper-core load-copy --file /var/lib/innkeeper/core/copies/<file>
```

```bash
systemctl start innkeeper-core
```

Do that soon. Servers renew their certificates every 20 days, and one that did so after the copy was made is refused then. It has to [join again](servers.md).

## A copy before each update

When a new version of Innkeeper changes its database, it copies it first to `/var/lib/innkeeper/core/copies`, with or without a place for backups. Copies of the last three versions are kept.

To go back to the version before:

1. Stop the control plane with `systemctl stop innkeeper-core`. Your sites are served meanwhile.
2. Install that version's packages:

   | System | Command |
   |---|---|
   | Ubuntu | `apt-get install --allow-downgrades ./innkeeper*.deb` |
   | AlmaLinux | `rpm -U --oldpackage innkeeper*.rpm` |

3. Load the copy from before the update with the commands [above](#putting-innkeepers-database-back). The version of the database is at the end of the file's name: take the newest copy with the lowest number of those from this update.

What was changed in the panel since the update is gone then. The charts begin anew, as the numbers behind them are not in the copy. Without step 3, the older control plane does not start and says that the database is of a newer version. It changes nothing.

If the database cannot be copied, the new version does not start, and changes nothing. Its log says why:

| Message | What to do |
|---|---|
| "pg_dump is missing" | Install PostgreSQL's client programs |
| "pg_dump failed: … server version mismatch" | The database is on another server, with a newer PostgreSQL. Install the client programs of that version |
| "pg_dump failed: … No space left on device" | Make room in `/var/lib/innkeeper` |

To go on without a copy, start it once with `INNKEEPER_MIGRATE_WITHOUT_COPY=yes` in `/etc/innkeeper/core.env`, and remove the line afterwards.
