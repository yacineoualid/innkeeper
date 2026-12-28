# 0018. Reading cPanel account archives

- **Status**: Proposed (pending real archives from cPanel servers)
- **Date**: 2026-12-14

## Context

Plan §7.15 moves accounts from cPanel to Innkeeper in two ways: a live transfer from a source server, and uploaded `cpmove` archives. Both work from the archive that cPanel's `pkgacct` writes, so the archive reader is the first part of the migration suite and a P0 spike.

An archive is untrusted input. A customer can upload one, and a source server can be compromised. Tar archives are a known way in:

- an entry named `../../etc/cron.d/x` or `/etc/cron.d/x`;
- a symbolic link to `/etc`, followed by a file written beneath it;
- a hard link to a host file such as `/etc/shadow`;
- device files, named pipes and set-user-ID programs;
- archives that unpack to far more than their size, and metadata files large enough to exhaust memory.

The metadata is code in disguise too: `mysql.sql` is SQL, forwarders can run programs, and `userconfig` and `httpfiles` hold Apache configuration.

cPanel documents which items an archive holds ([Backup Tarball Contents](https://docs.cpanel.net/knowledge-base/backup/backup-tarball-contents/), versions 102 to the latest), but not their formats, and it says the contents can change at any time. Other facts from cPanel's documentation of [`pkgacct`](https://docs.cpanel.net/whm/scripts/the-pkgacct-script/) and [`restorepkg`](https://docs.cpanel.net/whm/scripts/the-restorepkg-script/):

- `pkgacct` writes gzip by default.
- `--nocompress` and `--incremental` write a plain tar.
- Split archives are named `cpmove-USER.tar.gz.partNNNNN`.
- `restorepkg` accepts `cpmove-USER`, `cpmove-USER.tar[.gz]`, `USER.tar[.gz]` and `backup-MM.DD.YYYY_HH-MM-SS_USER.tar[.gz]`.

The formats of the files inside (the account file, userdata, mail and FTP password files, forwarders, grants) are known from cPanel servers, not from documentation. The spike was written without a cPanel server, so they must be checked against real archives.

## Decision

1. **Inspect, then import.** `internal/migrate/cpmove.Read` reads an archive once, as a stream. It extracts nothing, writes nothing to disk and runs nothing. It returns a **manifest**:
   - the account;
   - its domains, DNS zones, mail, databases and database users with their grants;
   - certificates, FTP logins, cron jobs, SSH keys and DKIM keys;
   - counts for the home directory;
   - every top-level item with what an import does with it;
   - warnings.

   Discovery shows the manifest and the import plan is built from it. The import (P4) reads the archive a second time for the content.
2. **What is accepted.**
   - Gzip or plain tar. zstd, xz and bzip2 are refused with a clear message.
   - One top-level directory of any name, or the items at the top of the archive.
   - Only the account file (`cp/USER`) is required. A missing or broken item becomes a warning, so that an archive made with `--skiphomedir` or other `--skip` options can still be read.
   - Split archives are joined by the upload before they are read (P4).
3. **What is refused.** cPanel never writes these entries, so they mean a tampered archive, and the whole archive is refused (`ErrUnsafe`):
   - absolute names, `..`, `.` or empty path components, NUL;
   - names over 4,096 bytes, or components over 255;
   - an entry outside the top-level directory;
   - an entry beneath a symbolic link that came earlier in the archive;
   - a hard link that leaves the archive or passes through a symbolic link.
4. **What is tolerated, with a warning or a count.**
   - Links in the home directory are counted: absolute ones and those that leave the home separately.
   - Symbolic and hard links outside the home directory are ignored.
   - Device files and named pipes are skipped and counted.
   - Set-ID bits are counted; the import drops them.
   - A metadata file over the size limit is skipped.
   - Warnings stop at 100, followed by a count of the rest.
5. **Limits.** At most:
   - 50 million entries;
   - a total size, set by the caller (an upload sets one; the default is none);
   - 4 MiB per metadata file;
   - 64 MiB of metadata held in memory.

   YAML is read with the YAML library already in use, which refuses excessive aliasing.
6. **No secrets in the manifest.**
   - Password hashes are reduced to the name of their scheme (`sha512-crypt`, `mysql-native` and so on).
   - Keys are reported as present or not.
   - Cron jobs are counted, not kept.
   - A forwarder to a program keeps only the program's path.
   - Names from the archive have invisible characters replaced, so that they cannot carry terminal escape codes.

   The manifest can therefore be stored, logged and shown.
7. **What each item becomes.**

   | Items | Becomes | Notes |
   |---|---|---|
   | `cp/USER`, `shell`, `quota`, `homedir_paths` | The hosting account: plan, owner, contact address, start date, suspension, disk quota | |
   | `userdata/` | Domains: main, addon (with the subdomain cPanel attaches it to), parked, sub | Document roots are made relative to the home. A document root outside the home is not imported. |
   | `dnszones/` | DNS zones | Only checked lightly here (size, SOA record); parsed when imported |
   | `homedir/etc/DOMAIN/`, `homedir/mail/` | Mailboxes with their quotas and password hashes | |
   | `va/`, `vad/` | Forwarders, catch-alls, autoresponders and domain aliases | Forwarders to a program or a file are shown, not imported |
   | `mysql/`, `psql/` | Databases from their dumps | |
   | `mysql.sql` | MySQL users with password hashes, and grants on whole databases | Read by a small tokenizer, never run. Global, table, column, routine, role and wildcard grants are not imported. |
   | `apache_tls/`, `domainkeys/` | Certificates with their keys; DKIM keys | |
   | `proftpdpasswd` | FTP logins with password hashes | A login whose directory is outside the home is not imported. cPanel's `USER_logs` login is skipped. |
   | `cron/`, `homedir/.ssh/authorized_keys` | Cron jobs, SSH keys | |
   | `homedir/` | The home directory | |
   | `vf/` (Exim filters), `httpfiles/`, `userconfig/`, `mm*/` (Mailman), `ccs/` (calendars and contacts), `dnssec_keys/`, reseller and suspension items, `webcalls.json` | Shown for a person to review | Apache configuration from an archive is never applied |
   | `shadow`, logs, bandwidth, counters, the copies in `ssl/`, `sslcerts/`, `sslkeys/`, and other caches | Not imported | |

   Plan §7.15 lists "password hashes for panel login where possible". Panel sign-in uses passkeys (ADR-0009), so the account's system password is not imported. The customer gets an invitation to add a passkey.
8. **Rules for the import (P4).** They are fixed now, so that the reader gives the import what it needs:
   - The agent writes the home directory as the account's own user, inside its cage (ADR-0005). Each name is resolved beneath the home with `openat2` and `RESOLVE_BENEATH`, and created with `O_CREAT|O_EXCL|O_NOFOLLOW`. No special file is created and set-ID bits are dropped. Symbolic links are created as they are: the web servers' rules decide what they may reach (ADR-0017). Hard links only point to files already written in the same home.
   - Metadata goes through the same API calls as the panel (create a domain, a mailbox, a database user), so every check, quota and audit event applies.
   - Database dumps are loaded as the account's own database user, never as an administrator. `DEFINER` clauses are rewritten to that user.
   - Mail, FTP and database password hashes are kept when Innkeeper supports their scheme. Otherwise the person must set a new password.
9. **`ik cpmove inspect [-json] FILE`** prints the manifest as a report, offline. With it anyone can check an archive before uploading it.

Before this ADR is accepted, the reader must run on real archives:

- from at least two cPanel versions: the latest, and an older long-term-support one;
- gzip and `--nocompress`, named `cpmove-USER` and `backup-DATE_USER`;
- for an account with addon, parked and sub domains, mail accounts with forwarders and an autoresponder, MySQL (on MySQL 8 and on MariaDB), PostgreSQL, a certificate, an FTP login and cron jobs.

For each archive, the manifest must match what WHM shows for the account. These formats are assumed and must be confirmed or fixed:

- the keys of the account file;
- the unit of the `quota` file (MiB);
- the name of an addon domain's userdata file;
- the layout of `homedir/etc/DOMAIN/`;
- the syntax of `va/` and `vad/`;
- the statements in `mysql.sql` on MySQL 8 and on MariaDB;
- the fields of `proftpdpasswd`;
- the content of `apache_tls/`.

*Changed on 2026-12-28:* this said that a throwaway account with a cPanel trial licence is enough. It is not allowed. cPanel's [licence](https://www.cpanel.net/wp-content/uploads/2026/11/cPanel-WHM-EULA-incl-cPanelAI-1126.pdf) (section 2.4.4) forbids to "use the Software to develop any application having the same primary functions as the Software", and a trial may be used only to evaluate it (section 2.4.3). So nobody of the project installs cPanel for this. The [P4 plan](../p4-plan.md) proposes another way: hosts run the reader on archives of their own accounts, and send a report of the form only, without names or content. Real archives are not committed, and are not sent to us. Small synthetic archives that match the reports replace the hand-made sample in the tests.

## Consequences

- Discovery and the import plan need no disk space and run nothing from the archive, so they can run in the control plane.
- Changes in cPanel's format show up as warnings and as unknown items, not as failed imports.
- A large archive is read twice, once to inspect and once to import. Reading is cheap next to the import itself.
- The home directory is counted, not listed. Homes with millions of files cost no memory.
- Some things need a person:
  - Exim filters are not turned into Sieve;
  - Mailman lists, calendars and contacts are not imported;
  - forwarders to programs are not imported.
- Customers set up passkeys instead of keeping their cPanel password.
- The same knowledge serves the export in `cpmove` format (plan §7.13) later.

## Alternatives considered

- **Unpack to a temporary directory, then read.** This needs disk space for the whole archive. It also does the dangerous part, writing untrusted paths, before anything is checked, and in the wrong place: the control plane.
- **Run `mysql.sql` against a scratch MySQL server** to read the grants. This runs untrusted SQL. A tokenizer that reads only `GRANT`, `CREATE USER` and `ALTER USER` is enough.
- **Read only through the WHM API.** This works for the live transfer, but not for uploaded archives, which the plan also wants. The live transfer can still use the API for discovery later.
- **A full DNS zone parser now** (such as `miekg/dns`). It is a new dependency, and the zones are imported into PowerDNS in P4. It can come with that work.
- **cPanel's own `restorepkg`.** It needs cPanel.
