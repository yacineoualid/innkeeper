# Threat note: cPanel account archives

This note covers reading cPanel account archives (`cpmove-USER.tar.gz` and the like) with `internal/migrate/cpmove` and `ik cpmove inspect` ([ADR-0018](../adr/0018-cpanel-account-archives.md)). It also records the rules that the import (P4) must follow, because the reader alone writes nothing.

It is listed for the external security audit.

## Assets

- **The server that imports**: its files (`/etc`, other accounts' homes), its users and its services. An import runs with enough rights to create an account.
- **Other accounts and their domains**, which an archive could try to claim.
- **The secrets inside an archive**: password hashes, private keys, database dumps, and cron lines and forwarders that may hold passwords.
- **The control plane's memory and the administrator's terminal**, which read and show what the archive holds.

Who attacks: a customer who uploads an archive, or someone who controls the source server.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| An entry named `/etc/cron.d/x` or `../../etc/cron.d/x` would be written outside the home | The archive is refused (`ErrUnsafe`): absolute names, `..`, `.` and empty components, NUL and over-long names. The import also resolves every name with `openat2` and `RESOLVE_BENEATH` | `TestReadRefuses` (absolute path, dot-dot, long name, long component) |
| A symbolic link to `/etc`, then a file beneath it, would write through the link | An entry beneath a symbolic link that came earlier is refused. The import creates files with `O_NOFOLLOW` and `RESOLVE_BENEATH` | `TestReadRefuses` (beneath a symlink, relative and metadata symlinks) |
| A hard link to `/etc/shadow` or to a file through a symbolic link would put a host file in the home | A hard link outside the archive or through a symbolic link is refused; outside the home directory, hard links are ignored. The import links only to files it has written in the same home | `TestReadRefuses` (hard link cases), `TestReadTolerates` (metadata hard link) |
| A second top-level directory hides entries that a careless extractor would put elsewhere | Refused | `TestReadRefuses` (second top dir) |
| A device file or named pipe blocks or reaches a device | Skipped and counted; the import never creates special files (ADR-0017) | `TestReadTolerates` (device and fifo) |
| A set-user-ID program gives the account more rights | Counted; the import drops set-ID bits and writes as the account's own user | `TestReadTolerates` (setuid file) |
| An archive unpacks to far more than its size, or holds millions of entries | Read as a stream with limits on entries and on total size; nothing is written | `TestReadRefuses` (too many entries, too many bytes) |
| Large or numerous metadata files exhaust memory | 4 MiB per metadata file (larger ones are skipped with a warning) and 64 MiB in all | `TestReadRefuses` (too much metadata), `TestReadTolerates` (large metadata file) |
| A YAML file with nested aliases (a "billion laughs") exhausts memory or time | The YAML library refuses excessive aliasing, within the per-file limit; the domains then come from the account file | `TestReadTolerates` (YAML alias bomb) |
| `mysql.sql` runs SQL as an administrator: global privileges, `CREATE FUNCTION … SONAME`, changes to other users | Never run. A tokenizer reads only `GRANT`, `CREATE USER` and `ALTER USER`; only grants on a whole database are kept, and global, table, column, routine, role and wildcard grants are reported and dropped | `TestGrants`, `FuzzSQLStatements` |
| A forwarder runs a program as the mail system, or writes to a file | Forwarders to a program or a file are shown, not imported | `TestDestinations` |
| `userconfig` or `httpfiles` adds Apache directives to the server | Shown for review, never applied | The item table in `read.go`; `TestReadSampleFields` |
| A document root or FTP directory outside the home exposes other files | Not imported, with a warning | `TestRelHome`, `TestReadTolerates` (document root outside home, with dot-dot; FTP outside home) |
| Secrets leak into logs, the database or the screen through the manifest | The manifest keeps hash scheme names, not hashes; key presence, not keys; a count of cron jobs; only the program of a pipe | `TestReadSample` (no secret in the manifest), `TestCpmoveInspect` |
| Names in the archive carry terminal escape codes or right-to-left overrides into an administrator's terminal | Invisible characters in names and warnings are replaced with `?`; domains, addresses and logins are checked | `TestReadTolerates` (terminal escapes in names) |
| A crafted archive crashes the reader | Fuzz tests over archives and SQL | `FuzzRead`, `FuzzSQLStatements` (run briefly by hand; the seeds run in every test run) |

## The report of the form

`ik cpmove form` describes archives without naming anybody ([guide](../admin/cpanel-form.md)). Hosts send its report to us, so what is in it leaves their server. It also runs as root on a server that is not ours.

| Threat | Mitigation | Test |
|---|---|---|
| A name, an address, a password or content gets into the report | What stands in a field is never written out, unless the word is on a list that is part of the program. An unknown name of a field or file is written out only if at least five accounts have it, and no name that was seen in any archive is part of it. Everything else becomes a kind, such as *domain* | `TestFormGivesNobodyAway`: made-up owners put their names and secrets into some forty places, one of them into seven accounts. The test fails if any of these rules is taken out |
| Several archives of one account count as several accounts | Only the newest one of each account is read | `TestCpmoveForm` |
| A word that several accounts share is somebody's all the same, such as the host's own name | The host reads the report before they send it, and can hide words | `TestCpmoveForm` (`-hide`) |
| The report says how large a host is | Numbers are given in steps, and shares as *all*, *most*, *some* or *few* | `TestRough` |
| The program sends something by itself | It makes no connection. The guide starts it without a network, so that nobody has to believe it | By hand |
| A backup kept as a folder has links to other files of the server, which the program would read as root | It never follows a link, and checks that each file is still the one that it looked at | `TestFolderFollowsNoLink` |
| A crafted or damaged archive stops the program, or keeps it busy | The limits of the reader hold here, too | `TestDamaged` (1,000 archives in each run; 120,000 once by hand), `FuzzDescribe` |

### Of a WHMCS database

`ik whmcs form` does the same with a dump of a WHMCS database ([guide](../admin/whmcs-form.md)). There, every client of the host could write something, and there are more secrets in one file than anywhere else.

| Threat | Mitigation | Test |
|---|---|---|
| A dump has SQL that does harm | None of it is run. The program understands only `CREATE TABLE` and `INSERT` with plain values, and skips the rest | `TestReadDumpOddities` |
| A name, a sum or a secret gets into the report | Values are never written out but for the words of our list, and not even those where people write something, such as a first name. Of a column for passwords or keys it says only which kind of hash is there. Of settings only those that we know | `TestFormGivesNobodyAway` in `internal/migrate/whmcs` |
| The name of a table or a column says for whom a module was made | Only tables of WHMCS's own are named | The same test |
| There is one database for each host, so that five of a kind cannot help | Unknown words are never written out | By design |
| A damaged dump stops the program, or keeps it busy | One value may have 64 MiB, a row 4,096 values | `TestDamaged` in `internal/migrate/whmcs` |

## Known gaps (accepted for now)

- The import itself comes in P4. Until then, these rules are decisions, not code:
  - writing the home as the account's user in its cage, with `openat2`;
  - loading dumps as the account's own database user, with `DEFINER` clauses rewritten;
  - checks that a domain in an archive is not another account's, and that the importer may add it.
- A database dump is SQL from the archive. Loaded as the account's user, it can do what that user can do to the account's own databases, and no more.
- Archives say which domains they hold, but nothing proves ownership. The import must check domains against existing accounts, the same way the panel does when a domain is added.
- The formats inside an archive are assumed from cPanel servers until real archives are tested (ADR-0018). A format the reader misreads gives a wrong manifest or warnings, not a write.
- Zone files are only checked lightly here. They are parsed when the DNS import comes.
- Total size has no default limit, because archives of large accounts are large. The upload sets one.
