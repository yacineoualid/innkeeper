# Threat note: backups

This note covers P1's slice 9 ([ADR-0028](../adr/0028-backups.md)): how projects and Innkeeper itself are backed up, where the backups are, and what comes back from them. Some parts have their place in other notes: [projects that were removed and put back, and files that come back](threat-note-accounts.md), [copying and loading databases](threat-note-databases.md), [volumes of container apps](threat-note-containers.md), [a rebuilt server](threat-note-nodes.md) and [the emails](threat-note-setup.md). It is listed for the external security audit.

## Assets

- **The backups**: all files, databases and settings of every project, as they were for the last six months.
- **What opens them**: a password for each project, the recovery key for Innkeeper's own backup, which has all the others in it, and the bucket's key.
- **A project's data while it is copied**, databases above all, which lie on the server's disk as files for that time.
- **That there are backups**, when they are needed. Whoever wants to extort money deletes them first.
- **The server's disk, memory and time**, which backups share with everything else.

## Threats and mitigations

### While a backup is made

| Threat | Mitigation | Test |
|---|---|---|
| A project has another's files, or the server's, copied into its own backup, to read them there: it swaps a folder for a link meanwhile, or puts a link where a volume is | The copying is done by `innkeeper-backup`, in a sandbox that sees the one project's files, read-only, and nothing else of the server. Its views of homes and volumes follow no links. FIFOs hold nothing up | `backup.sh backup-attacks` (links and FIFOs swapped for half a minute, against a control that the backup is whole) |
| A neighbour reads what a backup takes or makes: the password, the bucket's key, the databases' copies, or the project through the backup's view of it. Or it stops, starts or deletes backups | All of it is root's or `innkeeper-backup`'s. Secrets reach the service as systemd's credentials, and are never an argument or in restic's environment | `backup.sh backup-neighbour` (16 attempts during a backup, from outside the cage); `TestRun` |
| A flaw in restic lets one project's backup into another's | It sees one project at a time. Readings of several backups may run beside each other as the same system user, so each has a user namespace of its own, and cannot look into the others. The engines' programs, which have a password in their environment, run as yet another user, `innkeeper-dump` | `TestReadProperties`; the lab (a shell in the place of restic, which read the other's password before this was so) |
| restic is replaced on the way, or on the server | The agent pins its release by SHA-256. The file is root's, and checked again before it is used | `TestEnsureTool`, `TestPinnedTools`; `backup.sh backup` |
| A project keeps the others from being backed up, as one backup runs at a time: with a file that says it has terabytes, tables that it keeps locked, or millions of files | After two hours, a backup is ended if another one waits. What it copied stays, so an honest one gets further each time. A locked table is left out after five minutes, and named. If the server has no memory left, the kernel ends restic before anything else | `TestTurns`, `TestSlowBackup`, `TestTablesIn`, `TestRun`; the lab (a file of 4 TB, a locked table) |
| A backup takes the last room of a disk that the projects write to as well | It does not start with less than 1 GB left, and is stopped when 500 MB are left. What it had copied until then is removed. Copies of databases stop at 1 GB | `TestFullDisk`, `TestTidyFullDisk`, `TestDumpFiles`; the lab |
| The project stands still for good, because its backup was killed or hangs in the middle | Three things let it go on, each by itself: the service however it ends, a timer after ten seconds, and the agent | `TestPause`; `backup.sh backup-busy` |
| Somebody who broke into a site has it left out of its backups, so that there is nothing to go back to | What is left out is a fixed list of caches. A file in a folder that says that it is one (`CACHEDIR.TAG`) is not believed | `TestLiveRestic`; `thief.sh hostile-check` |

### Where the backups are

| Threat | Mitigation | Test |
|---|---|---|
| Whoever can read the place reads the projects: the storage's provider, a thief of the disk, another customer | restic encrypts everything, names included. Each project has a password of its own, 256 random bits, which Innkeeper keeps sealed | `backup.sh backup` (no text of the project's in the repository), `TestManualBackup` |
| **A thief on the server has the bucket's key, and deletes all backups with it** | The server cannot prevent that, but the bucket can: with old versions kept, and a key that may not delete those, all of it comes back ([guide](../admin/backups.md#a-bucket-that-a-thief-cannot-empty)). Innkeeper warns if a bucket says that it keeps none | `TestTryBucket`; `thief.sh bucket-thief`, `bucket-back` |
| Nobody notices: the next backup makes a new repository, and all seems well | The server says which old backups it removed itself. What else is not there is told on the project's page, on the console's first page and by email | `TestBackupsAreGone`; the browser test (the thief) |
| A project, or whoever broke into it, deletes or spoils its own backups | It cannot reach them, wherever they are: they are not in its cage, belong to another user, and their password and the bucket's key are never in the project. Older ones cannot be changed by newer ones | `backup.sh backup-neighbour` |
| Backups go to a place that others can change, or that leads elsewhere | A directory must be root's with all the folders above it, and may not be a link nor in a folder of the system or the projects. If its disk is not mounted, nothing is written | `TestTryDirectory`, `TestPrepareInADirectory`; `backup.sh backup-place-away` |
| Somebody on the way reads or changes what goes to a bucket, or gets its key | HTTPS only, with the server's trusted authorities. Requests are signed, so the secret key itself is never sent, and no redirect is followed | `TestTryBucket`, `TestSignature` |
| Backups stop, or are damaged, and nobody hears of it until one is needed | The control plane counts by itself how long ago the last good one was. Each week a tenth of the data is read back | `TestMissingBackups`, `TestDamageIsAProblem`, `TestWeeklyTidying` |
| When backups stop, the last ones are deleted as they get old | Their age is counted from the newest | `TestRun` |

### What comes back

| Threat | Mitigation | Test |
|---|---|---|
| Names or contents that a project chose do something when its databases are copied, loaded or downloaded: SQL or commands in the names of tables and columns, and in comments | The engines' own programs quote them. MariaDB's client runs in its sandbox mode and takes no commands, `psql` is never used, and nothing is loaded as an administrator ([more](threat-note-databases.md)). Files for download refuse commands as well, as far as the reader's own client knows how | `TestLiveDump` of both engines; `thief.sh hostile-check` (such tables in both engines, in place and as a copy) |
| Somebody looks into backups, puts something back or downloads it without the right to | All of it needs `hosting.manage` and is audited. A backup is always read as the project's that it belongs to | `TestListBackupContents`, `TestBackupDownload` |
| A restore goes wrong and the present state is lost | In place, that is backed up first, and nothing is changed if that fails. Everything is fetched before anything changes, and each folder takes its place in one step | `TestRestoreInPlace`, `TestRestoreFails`, `TestRestoreGoesOn`; `restore.sh restore-watch` |

### Innkeeper's own backup and the recovery kit

| Threat | Mitigation | Test |
|---|---|---|
| Someone gets the recovery kit, which opens everything | Only an owner may take it, with a passkey used just now. Each time is audited. It says itself how to keep it. It has no key to the bucket, so whoever has only the kit has nothing | `TestRecoveryKit`, `TestRecoveryKitRules` |
| Innkeeper's secrets are read while they are backed up: its database, and the key that opens the secrets in it | For the length of the backup, they wait in folders that nobody else can enter, and are then removed. The service that copies them has no privilege, and sees only them | `TestOwnBackup`, `TestGatherOwn`, `TestOwnUnit`; `backup.sh own-backup` |
| The backups are there, but nobody has their passwords, as those were on the lost server | They are in Innkeeper's own backup, which is made again as soon as there is a new one. The console reminds the owners until somebody has the kit | `TestOwnBackup`; `rebuild.sh server-back` |

## Known gaps (accepted for now)

- **Whoever is root on the server can delete the backups in a directory of it, and read every project's.** Only a bucket that keeps old versions helps against the first.
- **That backups are gone is noticed by the next backup.** Nobody looks at those of removed projects, nor of projects whose nightly ones are turned off.
- **All projects share the bucket's key.** A flaw in restic could delete others' backups with it, but not read them.
- **The sandboxes can reach the network**, also for a directory on the server, where they do not need it.
- **What somebody changes slowly gets into the backups, too.** The older ones stay for as long as the settings say, but Innkeeper does not compare them, nor notice that a project shrank.
- **The recovery key and the projects' passwords cannot be changed yet.** If the kit gets into the wrong hands, the way to the backups must be closed instead ([guide](../admin/recovery.md#the-recovery-kit)).
- **Backups name their projects' IDs**, and other users of the server can see how many there are and when they were made.
- **A provider can lose or withhold everything.** There is one place for backups; a second one comes later.
