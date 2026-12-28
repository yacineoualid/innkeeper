# Checking a cPanel account archive

*Console → Moves* [brings an account of cPanel here](moving-here.md), and shows before what comes along. `ik` can look into an archive without a server: it reports what the archive holds, by name. It works offline: it does not unpack the archive, run anything from it or contact the control plane. The decisions behind it are in [ADR-0018](../adr/0018-cpanel-account-archives.md).

`ik` comes with the `innkeeper-agent` package. You can also build it from source with `make build` and run `dist/linux_<arch>/ik`.

## Make an archive on the cPanel server

As root on the cPanel server:

```bash
/scripts/pkgacct USER
```

This writes `cpmove-USER.tar.gz`, usually in `/home`. A backup from WHM or from the cPanel **Backup** page (`backup-MM.DD.YYYY_HH-MM-SS_USER.tar.gz`) works too, compressed or not. To leave out the home directory and keep the archive small:

```bash
/scripts/pkgacct --skiphomedir USER
```

## Check it

```bash
ik cpmove inspect cpmove-USER.tar.gz
```

The report shows:

- the account: plan, owner, home directory, creation date and disk quota;
- each domain with its kind (main, addon, parked or sub), document root, PHP version and other names;
- DNS zones, mail accounts, forwarders, domain aliases and autoresponders;
- databases, MySQL users and their grants;
- certificates, FTP logins, cron jobs, SSH keys and DKIM keys;
- counts for the home directory, including links that point outside it and files with set-ID bits;
- every top-level item of the archive, by what an import does with it: **import**, **review** (shown to a person, not applied as it is), **ignore** or **unknown**;
- warnings.

`ik cpmove inspect -json FILE` prints the same as JSON.

`FILE` can also be:

- the first part of a split archive (`cpmove-USER.tar.gz.part00001`): the others are found beside it;
- a folder with the files of one account, as WHM's incremental backups have it;
- `-`, for an archive that another program unpacks: `zstd -dc FILE | ik cpmove inspect -`.

The exit code is 0 when the archive could be read, with or without warnings, and 1 when it could not. An archive is refused when it is not a cPanel account archive, is compressed with something other than gzip, or has an entry that could land outside its place when unpacked (for example `../`, an absolute path or a path through a symbolic link). cPanel never writes such entries.

## Before you share a report

The report holds no password hash, private key or cron command: password hashes appear only as the name of their scheme, such as `sha512-crypt`. It does name the account's domains, email addresses and databases. Check it before you share it, for example in a bug report.

## What does not move

[The guide to moving](moving-here.md#what-to-know) says it for each part. These are shown but never imported:

- forwarders that send mail to a program or a file;
- Exim filters, Mailman lists, calendars and contacts, and custom Apache configuration (`userconfig`, `httpfiles`);
- database grants on the whole server, on single tables or on name patterns;
- document roots and FTP directories outside the home directory;
- the account's cPanel password: Innkeeper sign-in uses passkeys, so the customer gets an invitation instead.
