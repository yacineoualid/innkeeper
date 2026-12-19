# Databases

A project can have MariaDB and PostgreSQL databases, on its server, for its sites and apps ([ADR-0023](../adr/0023-databases.md)). They are managed in the panel, on the project's page, under **Databases**.

## Who can do what

| Role | See databases and users | Create, change and remove them |
|---|---|---|
| Owner | yes | yes |
| System administrator | yes | yes |
| Billing, Support, Auditor | yes | |

Removing a database also asks for your passkey, if you have not used it in the last 10 minutes.

## Engines

- **MariaDB 11.4 LTS** suits WordPress and most PHP sites. It speaks MySQL's protocol, so MySQL clients and drivers work.
- **PostgreSQL 16** suits many apps, such as those made with Laravel, Django or Rails.

The agent installs each engine the first time a project on the server makes a database of it. Neither engine is reachable from other machines.

## Names

A database's or user's name is the project's name, an underscore and a name of 1 to 32 lowercase letters, digits and underscores that starts with a letter: `alice_shop`. This is cPanel's convention, so sites moved from cPanel keep their names.

- MariaDB and PostgreSQL each have their own names: `alice_shop` can exist in both.
- `information_schema` and `performance_schema` are the engines' own, and cannot be a project's, whatever the project's name.
- In PostgreSQL, a user cannot have a database's name, because the database's owner role takes it. The panel offers `<name>_app` instead.
- The name of a removed database or user stays taken until its server has dropped it, so that a new database cannot be dropped in its place.

## Users and their access

A user signs in to the project's databases of its engine. For each database it has one of three presets:

| Preset | What the user may do |
|---|---|
| **All** | Everything in the database: create and change tables, read and change rows, and drop the database. It cannot grant access to others. |
| **Read and write** | Read and change rows; not change tables. |
| **Read only** | Read rows. |

Each user may have 20 connections open at once.

In PostgreSQL, each database is owned by a role of its own that cannot log in, named like the database. A user with **All** is a member of that role, and its sessions switch to it, so every table belongs to the database whichever user made it: two users of one site can both run its migrations. **Read and write** and **Read only** cover the tables and sequences of the `public` schema, those there now and those made later; other schemas are for users with **All**.

**New database** can also make a user with **All** on it, in one step, as WordPress and most apps need. For MariaDB the user is offered the database's own name, as on cPanel.

## Passwords

Innkeeper generates each user's password: 24 letters and digits. **The panel shows it once**, with the connection details and a connection URL, and keeps only what the engine checks it against (a `mysql_native_password` hash or a SCRAM-SHA-256 verifier). Nobody can read the password again, from the panel or the server. Copy it into the site's settings.

A lost password cannot be recovered: choose **New password** to get another one, then update the site's settings. The old password stops working when the server applies the change.

## Connecting

From the project's sites and apps on the same server:

| | MariaDB | PostgreSQL |
|---|---|---|
| Host | `localhost` (the socket, for PHP), or `127.0.0.1` | `127.0.0.1`, or the socket directory `/run/postgresql` |
| Port | 3306 | **5433** |
| URL | `mysql://user:password@127.0.0.1:3306/database` | `postgresql://user:password@127.0.0.1:5433/database` |

PostgreSQL's port is 5433, not the usual 5432: sites' databases have a cluster of their own, apart from Innkeeper's own database.

## Database tools

phpMyAdmin (for MariaDB) and Adminer (for PostgreSQL) come in the next version, on a host name of their own: `db.<server's address with dashes>.sslip.io` until the project has its domain, never the panel's. This version has what signs you in to them:

- `DatabaseService.OpenDatabaseTool` needs the right to manage projects, and is recorded in the audit log (`hosting.database_tool_opened`) with the temporary user's name.
- The project's server makes a **temporary database user** with all privileges on the project's databases of that engine, valid for **one hour**. Its name, `ik_tmp_<expiry>_<random>`, carries its expiry, and no project's names can start with `ik_`. In MariaDB it signs in over the socket only; in PostgreSQL it works as each database's owner, like a user with **All**.
- The server writes a **one-time ticket** for it, valid for **one minute**, in `/run/innkeeper/dbtools/tickets`, under the SHA-256 of the ticket, readable by root only. Neither the panel, nor the control plane, nor the browser ever holds the temporary user's password.
- The panel will open the tool with the ticket after the URL's `#`, which browsers do not send to servers or write to logs. The panel's own security policy lets its forms post to itself only.
- Every minute, the agent drops the temporary users that expired and ends their sessions, and deletes the tickets past their minute. It also does this when it starts.

## Sizes

The panel shows each database's size: for MariaDB, its tables' data and indexes, as MariaDB estimates them; for PostgreSQL, the database's files. It asks the project's server each time the page opens, so the server must be connected; nothing is stored. Sizes do not count against the project's limits yet.

## MariaDB on the server

The agent installs MariaDB the first time a project on the server makes a MariaDB database, from MariaDB's own repository. It installs only from a fixed list in its code.

| | Ubuntu 24.04 | AlmaLinux 9 |
|---|---|---|
| Repository | `https://deb.mariadb.org/11.4/ubuntu`, in `/etc/apt/sources.list.d/innkeeper-mariadb.sources` | `https://rpm.mariadb.org/11.4/rhel/9/…`, in `/etc/yum.repos.d/innkeeper-mariadb.repo` |
| Its signing key | pinned in the agent: `177F 4010 FE56 CA33 3630 0305 F165 6F24 C74C D1D8`, in `/etc/apt/keyrings/innkeeper-mariadb.asc` | the same key, in `/etc/pki/rpm-gpg/RPM-GPG-KEY-innkeeper-mariadb` |
| Packages | `mariadb-server`, `mariadb-client` | `MariaDB-server`, `MariaDB-client` |
| Innkeeper's settings | `/etc/mysql/mariadb.conf.d/90-innkeeper.cnf` | `/etc/my.cnf.d/innkeeper.cnf` |
| Socket | `/run/mysqld/mysqld.sock` | `/var/lib/mysql/mysql.sock` |

Innkeeper's settings:

- `bind-address = 127.0.0.1`: MariaDB listens on loopback and its socket only.
- `skip-name-resolve`: users exist for `localhost` (the socket) and `127.0.0.1`, never by host name.
- `local-infile = 0` and `skip-symbolic-links`.
- `secure-file-priv = /var/lib/mysql-files`, an empty directory. MariaDB does not start without it, so the agent makes it first.

MariaDB's `root` user signs in only as the system's root, over the socket (`unix_socket`): the agent uses it, and no MariaDB password is stored on the server. The agent removes anonymous users and the `test` database. It gives each user exactly the grants listed in the panel, written so that `_` in a database's name matches only `_`.

To look at it, on the server:

```bash
sudo mariadb -e 'SELECT User, Host FROM mysql.global_priv ORDER BY User'
sudo mariadb -e 'SHOW GRANTS FOR `alice_shop`@`localhost`'
```

## PostgreSQL on the server

Sites' databases live in a PostgreSQL cluster of their own, apart from the one that holds Innkeeper's own database. The agent makes it the first time a project on the server makes a PostgreSQL database, with PostgreSQL 16 from the distribution, the version Innkeeper itself uses.

| | Ubuntu 24.04 | AlmaLinux 9 |
|---|---|---|
| Package | `postgresql-16` | `postgresql-server`, from the `postgresql:16` stream |
| The cluster | `16/sites`, made with `pg_createcluster` | `/var/lib/pgsql/sites`, made with `initdb` |
| Its service | `postgresql@16-sites.service` | `postgresql-sites.service`, Innkeeper's own unit |
| Innkeeper's settings | `/etc/postgresql/16/sites/conf.d/90-innkeeper.conf` | `/var/lib/pgsql/sites/innkeeper.conf`, included from `postgresql.conf` |

Innkeeper's settings and access rules:

- port 5433, `listen_addresses = 'localhost'`, the socket in `/run/postgresql`;
- passwords checked with SCRAM-SHA-256, over the socket and loopback, for every user but `postgres`;
- `postgres` only by peer authentication, which a map lets the system's root use: the agent works as `postgres`, and no password is stored on the server;
- no one but `postgres` may connect to the `postgres` and `template1` databases;
- on AlmaLinux with SELinux, port 5433 labelled `postgresql_port_t`.

Any user can read the list of the cluster's databases and roles, so projects can see each other's database names, though not reach them. This is PostgreSQL's catalogue, and it is why the sites' cluster is not Innkeeper's own.

To look at it, on the server:

```bash
sudo -u postgres psql -p 5433 -c '\l'
sudo -u postgres psql -p 5433 -c '\du'
```

## Removing

- **Removing a database drops it with all its data.** Innkeeper does not back up databases yet, so this cannot be undone. The panel asks you to type the database's name. Its users stay, without access to it.
- **Removing a user** stops it from signing in. Its databases stay.
- **Removing a project** removes its databases and users.

## States

| State | What it means |
|---|---|
| **Waiting** | Not sent to the server yet. |
| **Applying** | The server has not applied the latest change yet. |
| **Ready** | On the server as it is. |
| **Degraded** | The server applied part of it; the reason says what is missing, such as `EngineNotAvailable`. |
| **Failed** | The server could not apply it, such as `InvalidSpec`; it tries again. |
