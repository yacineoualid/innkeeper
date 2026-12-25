# Threat note: databases

This note covers projects' MariaDB and PostgreSQL databases, their users, and the database tools (phpMyAdmin and Adminer) with their sign-on from the panel, as P1's slice 4 ships them ([ADR-0023](../adr/0023-databases.md), [user guide](../admin/databases.md)). It builds on the isolation of accounts ([threat note](threat-note-isolation.md)), on PHP sites ([threat note](threat-note-php-sites.md)) and on the agent's requests ([ADR-0022](../adr/0022-agent-requests.md)). It is listed for the external security audit.

## Assets

- **Each project's data**: its databases' tables and rows, often its sites' users, orders and secrets.
- **Each project's database credentials**: its users' passwords, which sit in its sites' settings.
- **The engines themselves**: MariaDB's `root` and PostgreSQL's `postgres` reach every project's data, and the server's files.
- **Innkeeper's own database**, in its own PostgreSQL cluster on the control plane's server.
- **The server**: the agent installs the engines and the tools as root.

## Threats and mitigations

### One project against another

| Threat | Mitigation | Test |
|---|---|---|
| A project names a database or user that is another project's, or the engines' own | Names are the project's name, an underscore and `[a-z][a-z0-9_]{0,31}`; the control plane and the agent both check that a name starts with its own project's prefix. `information_schema` and `performance_schema` are refused whatever the project's name. Temporary users start with `ik_`, which no project's name can | `TestCheckName`, `TestCheckFullName`; `TestChecksNames` in both engines; `TestDatabases` |
| In MariaDB, a grant on `alice_shop` also matches `aliceXshop`, as `_` is a wildcard in grants (ADR-0023's lab) | Grants name the database with `_` escaped (`alice\_shop`), so `_` matches only `_`. The agent changes grants column by column, so a change never leaves a wider grant behind | `TestGrantChanges`, `TestLiveServer`; `database.sh mariadb-attacks`, against a project named so that the trap is armed |
| A project's user reads another project's database, lists it, or connects to it | MariaDB: each user has grants on its own project's databases only, and `SHOW DATABASES` lists only those. PostgreSQL: `CONNECT` is revoked from `PUBLIC` on every database, and granted to its own users; `postgres` and `template1` are closed to all but `postgres` | `TestLiveServer`, `TestLiveCluster`; `database.sh mariadb-attacks` and `postgres-attacks` (reads over the socket and loopback refused, `SHOW DATABASES`) |
| A project's user takes another's role, or more rights | PostgreSQL: users are plain roles, without `CREATEDB`, `CREATEROLE` or `SUPERUSER`; a user with *All* is a member of its database's owner role, which cannot log in, and of no other. MariaDB: users get no global privilege and no `GRANT OPTION` | `database.sh postgres-attacks` (`SET ROLE` another's owner or `postgres`, `CREATE DATABASE`, `CREATE ROLE`, `ALTER ROLE … SUPERUSER` refused); `database.sh mariadb-attacks` (`GRANT`, `CREATE DATABASE` refused) |
| A project's user reaches the control plane's own database | Sites' PostgreSQL databases live in a cluster of their own, on port 5433; Innkeeper's database is in the other cluster, whose access rules let no site user in | `database.sh postgres-attacks` (port 5432 refused) |
| One project's connections starve another's | Each user may hold 20 connections; temporary users, 10 | `database.sh mariadb-attacks`, `postgres-attacks` (the 21st connection refused) |

### The server

| Threat | Mitigation | Test |
|---|---|---|
| A user reads or writes the server's files through the engine (`LOAD_FILE`, `INTO OUTFILE`, `LOAD DATA LOCAL`, `COPY … TO`, `COPY … FROM PROGRAM`, `pg_read_file`) | MariaDB: no `FILE` privilege, `secure-file-priv` an empty directory, `local-infile = 0`, `skip-symbolic-links`. PostgreSQL: no user is a superuser or in `pg_read_server_files`, `pg_write_server_files` or `pg_execute_server_program` | `database.sh mariadb-attacks`, `postgres-attacks` (each refused) |
| Someone on the network reaches an engine | Both listen on loopback and their sockets only; the firewall's defaults stay. MariaDB's `root` and PostgreSQL's `postgres` sign in only as the system's root (`unix_socket`, peer authentication), so no engine password is stored on the server | `database.sh mariadb`, `postgres` (what each listens on, root over TCP refused); `TestEnsureUbuntu`, `TestEnsureRHEL` |
| A tampered package or repository installs other code as root | MariaDB comes from MariaDB's own repository, signed with a key pinned in the agent; PostgreSQL from the distribution. The agent installs only from its own fixed list; the control plane never names a package | `TestEnsureUbuntu`, `TestEnsureRHEL` in both engines; the server checks install from them on every run |

### Passwords

| Threat | Mitigation | Test |
|---|---|---|
| Someone reads users' passwords from Innkeeper's database, its backups or the agent's desired state | Innkeeper generates each password (24 letters and digits), shows it once, and keeps only the engine's verifier (`mysql_native_password`'s hash, SCRAM-SHA-256). A verifier alone does not sign in: both engines' protocols need the password, or a verifier together with a recorded sign-on, and the engines are reachable from the server only. 24 random characters do not fall to guessing. Verifiers are not sealed: the owner confirmed this refinement of ADR-0023 | `TestGeneratePassword`, `TestVerifiers`, `TestCheckVerifier` |
| A password shows up in logs or the audit log | Passwords go only in the create and reset answers. The audit log records names, engines and grants, never passwords or verifiers | `TestDatabases` (no event holds a password or a verifier) |

### The database tools and their sign-on

| Threat | Mitigation | Test |
|---|---|---|
| A flaw in a tool (a script injected through a table's data, say) acts in the panel | The tools have a host name of their own (`db.<address>.sslip.io`), never the panel's, so their scripts and cookies cannot reach the panel. The panel opens them with `window.open` and cuts `opener`, or a `noopener noreferrer` link | `Databases.test.tsx`; the browser test (`window.opener` is null in the tool's tab) |
| Someone opens another project's tool | `OpenDatabaseTool` needs `hosting.manage` on the project, and is audited (`hosting.database_tool_opened`, with the temporary user's name). The agent makes a temporary user only on the project's own databases | `TestOpenDatabaseToolChecks`, `TestOpenDatabaseTool` |
| The temporary user's password leaks from the browser, the control plane or logs | Only the server and the tool see it: the agent writes it in a ticket's file, under the SHA-256 of the ticket. The ticket goes after the URL's `#`, which browsers do not send; the tool's page takes it out of the address bar and the history, and posts it to its own origin. The sign-on page sends `Referrer-Policy: no-referrer` and `Cache-Control: no-store` | `TestOpenDatabaseTool`; `database.sh tools` |
| A ticket is used twice, late, or guessed | A ticket is 256 random bits and works once, for a minute: the tool takes its file with an atomic rename and deletes it; the agent deletes tickets past their minute | `TestOpenDatabaseTool`; `database.sh tools` (a second use refused, the file gone) |
| A temporary user outlives its use | It expires after an hour: MariaDB's users are dropped by the agent, which ends their sessions (in the lab a dropped user lost its privileges at once, on open connections too); PostgreSQL's have `VALID UNTIL` as well. The agent sweeps every minute, and when it starts | `TestLiveTemporaryUsers` in both engines; `database.sh tools` (grants, expiry, limit) |
| What a project wrote in a view or routine runs with more rights than the project's, when the agent keeps it for the database after its temporary user is gone (ADR-0028, decision 8) | The agent makes it again as the database's owner, `ik_own_<database>`, never as root: that user has all privileges on this one database and nothing else. It is locked, over the socket only, and gets a random password for the moment in which the agent works as it. The client takes no commands from the text and runs no programs (`--binary-mode`, `--sandbox`) | `TestLiveOwners`, `TestOwnerIsLockedAgain`, `database.sh tools` (the owner's lock and grants, and a view that outlives its maker) |
| A backup copies more of the engines than the project's databases, or leaves a way in (ADR-0028, decision 8) | The copy is made as a temporary user too, with rights on the project's databases only, by programs that run as `innkeeper-dump`, a system user that does nothing else, and not as root. The user is dropped once the copy is done, and expires by itself after 12 hours. The copies are root's, and removed when the backup ends or the project goes | `TestBackupsOfDatabases`, `TestRemoveAccountWhileDumping`, `TestLiveDump` (both engines); `backup.sh backup` |
| What is in a backup runs with more rights when it is loaded: SQL that names other databases, users or files, commands of the client's, a view that names the administrator (ADR-0028, decision 8) | MariaDB's files are loaded as the database's locked owner, with a password that works for that time only, by a client that takes no commands and runs as `innkeeper-dump`; PostgreSQL's by `pg_restore` as a temporary user in the database's owner role, never by `psql` | `TestLiveDump` of both engines, with hostile files; `thief.sh hostile-check` |
| A site sees its database empty or half loaded while it is put back, and offers strangers its installer | The database's users lose their rights and their sessions before it is emptied, and get them back once it is loaded, also if the agent is cut short in between | `TestRestoreInPlace`, `TestRestoreGoesOn`; `restore.sh restore-watch` |
| The tool signs in to another server, driver or user than the ticket's (Adminer takes them from its URL) | phpMyAdmin: one server, `localhost`, `AllowArbitraryServer = false`, signed in only through the sign-on session. Adminer: Innkeeper's wrapper forces the sites' cluster, accepts only the PostgreSQL driver and the session's temporary user, before its expiry, and has no login form | `database.sh tools` (the control plane's cluster, MariaDB and `postgres` refused, the temporary user without its session refused) |
| The tool's own files are served or changed: its settings with the cookie secret, its libraries, its setup pages | The virtual host refuses what the tools only include (phpMyAdmin's `libraries`, `vendor`, `config.inc.php`, Adminer itself, Innkeeper's includes, release files); phpMyAdmin's `setup/` is not installed. The tools' files are root's; `config.inc.php` is readable by the tools' group only | `TestSyncTools`; `database.sh tools` (each 403, `setup/` 404, modes and owners) |
| Code that runs in a tool reads accounts' files, runs programs, or takes the server's resources | The tools' PHP-FPM runs as `innkeeper-dbtools`, which is not in `innkeeper-web`, with `ProtectHome=yes`, `ProtectSystem=strict` and the accounts' sandbox; `open_basedir` covers only its own directories, and `exec`, `system` and their kind are disabled; 512 MiB and 64 tasks at most | `TestSyncTools`; `database.sh tools` (the unit's user and `ProtectHome`, the tools' user cannot list a home) |
| The tools' user makes root change another file: it swaps a folder it owns, or a ticket, for a link or a FIFO | The tools' folders sit in folders of root's (`/var/lib/innkeeper/dbtools`, `/run/innkeeper/dbtools`), so the tools' user cannot replace them. The agent opens those folders with `O_NOFOLLOW` before it changes them, makes tickets with `O_EXCL`, and reads them with `O_NOFOLLOW` and `O_NONBLOCK`, only regular files, at most 64 KiB | `TestMakeDirsFollowsNoLink`, `TestOpenDatabaseTool` (a link and a FIFO among the tickets) |
| A tampered download installs another tool | Releases are pinned in the agent with their SHA-256 sums. phpMyAdmin's matches its published sum and signature (Isaac Bennetch's key, `3D06 A59E CE73 0EB7 1B51 1C17 CE75 2F17 8259 BD92`); Adminer publishes none, so its sum was taken from its GitHub release. Downloads are limited to 64 MiB; the archive may hold no link and no path outside its folder | `TestEnsureRefuses` (a wrong sum, a link, a path outside), `TestPinnedReleases`, `TestDownloadPinned` |

## Known gaps (accepted for now)

- **PostgreSQL's catalogue shows every project's database and role names** to any site user, though not their contents. This is how PostgreSQL works, and why the sites' cluster is not Innkeeper's own.
- **A user with *All* can drop its own database.** The agent makes it again, empty, at its next pass. Its data is in the project's [backups](../admin/backups.md).
- **Databases do not count against an account's limits yet**, and connection limits are per user, not per project.
- **All projects on a server share the tools' host and their PHP-FPM pool.** A flaw that runs code in phpMyAdmin or Adminer reaches the databases open in them, for up to an hour each: tickets and sessions hold temporary users' passwords. In a browser, a script injected through one project's data could act in another project's tool session on the same server. The tools' host keeps it from the panel either way.
- **Fixes to the tools come with Innkeeper's releases**, as they are pinned in the agent. Until a release ships, a known flaw in a tool stays.
- **What people do in a tool is not in Innkeeper's audit log**; opening it is.
- **A temporary user lasts its hour** even when its staff member signs out or loses their role.
- **The tools' host name needs a certificate of its own.** While previews use sslip.io (D2), that adds to the shared rate limit.
