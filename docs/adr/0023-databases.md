# 0023. Databases: MariaDB and PostgreSQL for projects

- **Status**: Accepted (2026-12-24)
- **Date**: 2026-12-19

## Context

Slice 4 of the [P1 plan](../p1-plan.md) brings databases:

- MariaDB (the default) and PostgreSQL, installed when first used;
- databases and users per project, with generated passwords, privilege presets and connection strings to copy;
- phpMyAdmin and Adminer behind the edge, with sign-on from the panel;
- server checks: a database made in the panel, reached from a PHP site and through a tool.

WordPress and most PHP sites need MariaDB or MySQL. Laravel, Node.js and Python apps often use PostgreSQL.

What the distributions ship:

| | Ubuntu 24.04 | AlmaLinux 9 (9.9's streams) |
|---|---|---|
| MariaDB | 10.11, in `universe`: updated so far, without Canonical's security commitment | 10.11 and 11.8 (`mariadb:10.11`, `mariadb:11.8`) |
| PostgreSQL | 16, in `main` | 15, 16 and 18 (`postgresql:15`, `:16`, `:18`) |
| phpMyAdmin, Adminer | 5.2.1 and 4.8.1, in `universe` | phpMyAdmin in EPEL |

Plan §5 names MariaDB 11.4 LTS and PostgreSQL 17.

What exists:

- **The control plane's own database** is the distribution's PostgreSQL 16 (`postgresql:16` on AlmaLinux) in the default cluster, port 5432. The `innkeeper` user reaches it with **peer** authentication only (the installer).
- **The cage** (ADR-0005) shows the database sockets read-only, the ones the account can reach. The accounts' PHP-FPM masters (ADR-0021) run with `ProtectSystem=strict`, which leaves `/run` readable. Connecting to a socket needs no write access to its mount.
- **PHP** from slice 3 already has `mysqlnd`, `mysqli`, `pdo_mysql` and `pgsql` for every version. Each PHP build's default socket for `localhost` is its distribution's MariaDB socket.
- **Agent requests** (ADR-0022): the control plane can ask a server something and wait for the answer.
- **Sealed secrets** (ADR-0007): the control plane seals secrets with the key-encryption key.
- **cPanel archives** (plan §7.15, ADR-0018) carry databases, users and grants with their password hashes. P4 imports them "with the password hashes kept".

The lab below (2026-12-19) tried MariaDB 10.11 and two PostgreSQL 16 clusters on Ubuntu 24.04.

## Decision

1. **Engines and where they come from** (Q1):
   - **MariaDB 11.4 LTS** from MariaDB's own repository (`deb.mariadb.org` and `rpm.mariadb.org`, the MariaDB Foundation's redirectors to its mirrors). It is signed with MariaDB's key, which the agent pins and fetches by fingerprint from Ubuntu's keyserver, as for PHP (D3). It is the plan's version, the same on both systems, and supported by MariaDB until May 2029.
   - **PostgreSQL 16** from the distributions. It is the PostgreSQL that the control plane already uses: in Ubuntu's `main`, and the stream that the installer enables on AlmaLinux.
   - The agent installs an engine when a project's first database of that engine is made, from its own fixed list (as for PHP, ADR-0021 Q1).
   - More versions per server, and the plan's PostgreSQL 17, come with database servers (plan §7.7), after P1.
2. **How the servers are set up**, through Innkeeper's own files only:
   - **MariaDB** listens on `127.0.0.1` and its socket, the distribution's default path (`/run/mysqld/mysqld.sock` on Ubuntu, `/var/lib/mysql/mysql.sock` on AlmaLinux). It has `skip-name-resolve`, `local-infile=0`, `skip-symbolic-links` and `secure-file-priv` set to an empty directory of its own, `/var/lib/mysql-files`; MariaDB refuses to start while that directory is missing (seen while building), so the agent makes it first. The agent connects as `root` over the socket with `unix_socket` authentication, never with a password.
   - **PostgreSQL** gets a **cluster of its own for sites** (Q2): port 5433, `listen_addresses = 'localhost'` and its socket in `/run/postgresql`. Site users sign in with SCRAM-SHA-256 over the socket and loopback; the agent uses `postgres` by peer authentication. `CONNECT` is taken from `PUBLIC` on every database, `postgres` and `template1` included. On Ubuntu the cluster is `pg_createcluster 16 sites`. On AlmaLinux it is Innkeeper's own unit, `postgresql-sites.service`, with its own data directory made by `initdb` (settled in the third pull request, which also labels port 5433 for SELinux). A peer map lets root sign in as `postgres`, so the agent needs no password.
   - Neither engine is reachable from other machines in P1. Remote work goes through SSH tunnels (slice 5).
3. **Databases and users belong to a project.**
   - **Names** are `<account>_<name>`, such as `alice_shop`. The name part is 1 to 32 lowercase letters, digits and underscores, starting with a letter. That is cPanel's convention, so imported names stay the same. The longest name has 49 characters, which fits both engines (PostgreSQL 63, MariaDB 64 for databases and 80 for users). `information_schema` and `performance_schema` are refused: an account named `performance` could otherwise make a database named `schema` (found while building).
   - Names are unique per project and engine. In PostgreSQL, a user cannot take a database's name: the database's owner role has it (below).
   - **A user has grants** on any of the project's databases of the same engine, each with a **preset**: *All*, *Read and write* or *Read only*.
     - In MariaDB:
       - *All* is `ALL PRIVILEGES` on the database, without `GRANT OPTION`;
       - *Read and write* is `SELECT, INSERT, UPDATE, DELETE, CREATE TEMPORARY TABLES, LOCK TABLES, EXECUTE, SHOW VIEW`;
       - *Read only* is `SELECT, SHOW VIEW`.

       **The database name in a `GRANT` is always escaped** (`alice\_shop`). `_` and `%` are wildcards there. In the lab, a grant on `alice_a_b` written plainly gave `alice_app` the database `alicexa_b`, which would belong to an account called `alicexa`.
     - In PostgreSQL, each database is owned by a **role of its own that cannot log in**, named like the database.
       - *All* makes the user a member of that role and switches its sessions to it (`ALTER ROLE … IN DATABASE … SET role`). Every table then belongs to the owner role, whichever user made it. In the lab, a second user could change a table that the first made in a migration.
       - *Read and write* and *Read only* are the owner role's default privileges, and grants on what exists.
   - Each user has a **connection limit**, 20 by default. MariaDB users are made for `localhost` (the socket) and `127.0.0.1`, with the same password and grants.
   - The panel shows each database's **size**, asked from the server when the page opens (an agent request). Sizes are not stored and not counted in the account's limits yet.
4. **Passwords are shown once** (Q3).
   - The control plane generates the password: 24 letters and digits, about 143 bits.
   - The panel shows it once, with the connection strings. The control plane keeps only the **verifier** that the engine checks:
     - MariaDB's `mysql_native_password` hash. PHP's `mysqlnd` cannot use MariaDB's `ed25519` plugin.
     - PostgreSQL's SCRAM-SHA-256 verifier.
   - Verifiers are kept in the store and go to the agent in the user's object. In the lab, both engines took a verifier computed outside them.
   - *Refined while building the first pull request, and confirmed by the owner on 2026-12-19:* **the verifiers are not sealed.** The desired state keeps a copy of each object's spec to send to the agent, so sealing them would need a way to seal parts of the desired state. A verifier of a random 143-bit password cannot be turned back into it, and neither engine lets a verifier sign in by itself. Sealing becomes worth it with P4's imports, whose hashes come from passwords that people chose.
   - *Reset password* makes a new one. P4 imports cPanel's hashes as they are, so moved sites keep working.
5. **Objects and the agent.**
   - Two new kinds in the project's server's desired state:
     - `database`: account, engine and name;
     - `database_user`: account, engine, name, verifier, connection limit and grants (database and preset).
   - The agent's database reconciler:
     - installs and sets up the engine on first use;
     - makes and drops databases;
     - makes users, and sets the verifier when it changes;
     - makes each user's grants exactly those listed, revoking the rest.
   - It drops only what an object names, never anything matched by a prefix.
   - Removing a database drops it with its data: there are no backups until slice 9, so the panel asks for the database's name first. Removing a project removes its databases and users first.
6. **Sites and apps reach databases** over the sockets and loopback, which the accounts' PHP pools and the cage already see.
   - The panel gives the connection details: host (`localhost` or `127.0.0.1` for MariaDB; `/run/postgresql` or `127.0.0.1`, port 5433, for PostgreSQL), database, user and password.
   - It also gives a URL (`mysql://…`, `postgresql://…`) and a PDO DSN.
7. **Database tools** (Q4).
   - **What and where:**
     - phpMyAdmin for MariaDB and Adminer for PostgreSQL, at releases pinned in the agent with their SHA-256 sums, installed with the engine.
     - They run as their own system user, `innkeeper-dbtools`, in their own PHP-FPM pool with the accounts' sandbox. That user is not in `innkeeper-web`, so the tools read no site.
     - Apache serves them in a virtual host of their own; a server with no PHP site yet gets Apache and PHP with them (ADR-0021). The edge routes a **host name of their own** to it: `db.<server's sslip.io name>` until the project domain (D2). Never the panel's origin, so a flaw in a tool cannot act in the panel.
   - **Sign-on from the panel**, opened from a database's *Open in phpMyAdmin* or *Open in Adminer*. It needs `hosting.manage` and is audited.
     1. The control plane asks the server (an agent request).
     2. The agent makes a **temporary database user** with *All* on the project's databases of that engine, valid for one hour. Its name, `ik_tmp_<expiry>_<random>`, carries its expiry and cannot be a project's. In MariaDB it signs in over the socket only.
     3. It also makes a **one-time ticket**: a random value, valid for 60 seconds, in a file that only the tools' user reads. It answers with the ticket.
     4. The panel opens the tool in a new tab with the ticket after the URL's `#`, which browsers do not send, and the tool's page posts it to its own origin, so it stays out of logs. (A form posting it straight to the tool, the first idea, cannot be: the panel's CSP has `form-action 'self'`. Settled in the fourth pull request.)
     5. The tool's sign-on page reads the ticket, deletes it and signs in as the temporary user.

     Neither the browser nor the control plane ever sees that user's password.
   - **Ending a session:** after the hour, the agent drops the temporary user and ends its sessions. In the lab, a dropped MariaDB user lost its privileges at once, even on a connection already open. When it starts, the agent drops any temporary users left over.
8. **Server checks**, on both systems:
   - the browser test makes a MariaDB and a PostgreSQL database and user in the panel;
   - a PHP page of the project reaches both, over the socket and TCP, writes and reads;
   - the second project's users and pages cannot reach the first's databases, in either engine, nor read server files (`FILE`, `COPY … TO`);
   - the lab's trap: a third account, `e2esitexa`, has a database `e2esitexa_b`, which a plain grant on the first project's `e2esite_a_b` would match. The first project's user must not reach it;
   - the engines listen on loopback only;
   - a tool's sign-on works through the edge, and a used or late ticket is refused.
9. **Pull requests:**
   1. The contract, the store, the service and the panel: databases, users, grants, passwords shown once, and the objects in the desired state. Until the next PRs, the agent reports `EngineNotAvailable`.
   2. MariaDB on the server: the repository, the set-up, the reconciler, sizes, and the server checks.
   3. PostgreSQL: the sites' cluster, the reconciler, and the server checks.
   4. The tools and their sign-on, a threat note on databases, and the server checks through the tools.

## Questions for the owner

The owner took all four recommendations on 2026-12-19.

| | Question | Recommended and decided |
|---|---|---|
| Q1 | **Which MariaDB and PostgreSQL, from where.** (a) The distributions: MariaDB 10.11 and PostgreSQL 16 on both systems. (b) MariaDB 11.4 LTS from MariaDB's repository, PostgreSQL 16 from the distributions. (c) The vendors' repositories for both: MariaDB 11.4 and PostgreSQL 17 or newer (PGDG). | **(b)**. Ubuntu's MariaDB is in `universe`, without Canonical's security commitment; MariaDB's own repository gives the same LTS on both systems, supported to May 2029, and it is the plan's version. Its key is pinned like the PHP repositories' (D3). PostgreSQL 16 is in Ubuntu's `main` and is what the control plane runs, so it adds nothing to install. PGDG on AlmaLinux would ask to turn off the `postgresql` module that the installer enables. |
| Q2 | **Where sites' PostgreSQL databases live.** (a) A cluster of their own, port 5433. (b) The control plane's cluster, port 5432. | **(a)**. Sites need passwords over the socket, while the control plane's cluster takes peer authentication only. In the lab, any role could list every database's and role's name: in a shared cluster, sites would see Innkeeper's own. A cluster of its own also keeps connection slots, memory, restarts and a flaw in a site's session away from the control plane's data. It costs about 22 MiB when idle (lab). Its port is not the usual one, which the connection strings show. On AlmaLinux, SELinux may need port 5433 labelled: the server checks will show it, and the agent's policy module can do it. |
| Q3 | **Database passwords.** (a) Shown once; the control plane keeps only the engines' verifiers, sealed. (b) Kept sealed and shown again on request. | **(a)**, as on cPanel. A leak of the control plane's database or its backups then reveals no database password, and imports keep cPanel's hashes. Someone who loses a password resets it and updates the site's settings. Slice 8's installers make their own users and write the password into the site at that moment. Refined on 2026-12-19: the verifiers are kept unsealed (decision 4), which the owner confirmed. |
| Q4 | **Database tools.** (a) phpMyAdmin for MariaDB and Adminer for PostgreSQL, at pinned releases, on a host name of their own, with sign-on through temporary users (decision 7). (b) Adminer only, for both. (c) None in P1: connection details only, and SSH tunnels from slice 5. | **(a)**. People moving from cPanel know phpMyAdmin, and phpMyAdmin does not do PostgreSQL. The distributions' packages are older, in `universe` on Ubuntu, and bring web server configuration of their own. Pinned releases mean that Innkeeper's releases bring the tools' security fixes. |

## Lab (2026-12-19)

On Ubuntu 24.04 in Claude's container: MariaDB 10.11.14 from Ubuntu, and a second PostgreSQL 16.15 cluster on port 5433 beside the development one on 5432. The behaviours tried are long-standing; the server checks confirm them on MariaDB 11.4 and on AlmaLinux.

| What was tried | Result |
|---|---|
| A MariaDB user made from a `mysql_native_password` hash computed outside, signing in over the socket, over TCP to `127.0.0.1`, and from PHP 8.3 (PDO and mysqli) | All signed in; a wrong password was refused |
| `GRANT ALL ON alice_a_b.*` written plainly, then a read of `alicexa_b`, another account's database | **Read its secret**, and `SHOW DATABASES` listed it |
| The same grant escaped (`alice\_a\_b`) | Refused; only `alice_a_b` listed |
| A fourth connection with `MAX_USER_CONNECTIONS 3` | Refused |
| `LOAD_FILE('/etc/passwd')`, `SELECT … INTO OUTFILE` without `FILE` | Nothing read; refused |
| A temporary user dropped while its session runs | The open session lost its privileges at once; a new one was refused |
| A PostgreSQL role made from a SCRAM-SHA-256 verifier computed outside, over the socket, TCP and PHP's PDO | All signed in |
| Another account's database with `CONNECT` taken from `PUBLIC` | Refused |
| `COPY … TO` a file, `pg_read_file` | Refused |
| The same role against the control plane's cluster (peer only) | Refused |
| `pg_database` and `pg_roles` read by a site's role | **Every database's and role's name listed** |
| A database owned by a role that cannot log in; two members switched to it; a migration by one, a change by the other; a read-only user through default privileges | All worked; the read-only user could not write; `SET ROLE postgres` refused |
| A member of the owner role dropping its own database from `postgres` | Dropped: `postgres` is open to `PUBLIC` by default, so the cluster takes `CONNECT` from it |
| Memory when idle (proportional set size) | PostgreSQL's second cluster about 22 MiB; MariaDB about 98 MiB |

## Consequences

- **Two engines and one more PostgreSQL cluster on a personal server**, installed only once a project uses them. MariaDB's idle memory (about 98 MiB with its defaults) counts against the plan's small-server budget; sizing its buffer pool to the server's memory can come later.
- **One more third-party repository** (MariaDB's), with a pinned key. The server checks install from it on every run, so a broken repository shows quickly.
- **The agent talks to both engines.** For MariaDB it uses the `mariadb` command, with statements built only from checked names and verifiers, so no Go driver is added (settled in the second pull request). It uses pgx, already a dependency, for PostgreSQL.
- **No password is stored anywhere in Innkeeper.** Support cannot recover one; people reset it.
- **Database names are cPanel's,** so P4's imports keep names, users, grants and passwords.
- **Known gaps for the threat note:**
  - PostgreSQL's catalogue shows all projects' database and role names to any site user.
  - A user with *All* can drop its own database. The agent makes it again, empty, at its next pass.
  - Databases do not count against an account's limits yet.
  - Connection limits are per user, not per project.
- **The tools' host name needs a certificate** of its own. While previews use sslip.io (D2), that adds to the shared rate limit.

## Alternatives considered

- **Passwordless sign-in for each account** (MariaDB's `unix_socket`, PostgreSQL's peer authentication): apps' settings expect a user and a password, and containers and tools cannot use it. It may suit shells later.
- **One database server per account, in a container**: memory for each account. Slice 7's Compose apps can bring their own.
- **Tokens signed by the control plane, checked by the tool** (the plan's wording): the tool would need the signing key and a database password. The agent's ticket and temporary user keep both on the server.
- **The edge speaking FastCGI to the tools' pool, without Apache**: one hop less, but new code in the internet-facing edge.
- **MySQL 8.4** from Oracle: the plan lists it as an option for later.
