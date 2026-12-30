# Threat note: cPanel account archives

This note covers reading cPanel account archives (`cpmove-USER.tar.gz` and the like) with `internal/migrate/cpmove` and `ik cpmove inspect` ([ADR-0018](../adr/0018-cpanel-account-archives.md)), [bringing an account here](#bringing-an-account-here), and [fetching accounts from a running server](#from-a-running-server).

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

### Of how a move went

On the page of an old server and on that of a WHMCS, the host can save a text about how it went ([ADR-0072](../adr/0072-the-exit-check-of-p4-and-v0.4.md)). It is made of what is in our database, where names stand in nearly every sentence.

| Threat | Mitigation | Test |
|---|---|---|
| A name in one of our sentences gets into the report | The sentence itself is never written. Innkeeper looks which text of its own source it was made of, and writes that, with gaps where something was put in. Whatever fits none is counted, and not shown | `TestOf` in `internal/migrate/said`; `TestReportWithoutNames` in `internal/moves` and in `internal/oldbilling`: in a made-up host, each name is a word that nothing else has, and none may be in the report. The exit check of P4 does the same with a host of 200 accounts |
| The old server or the database says something in a place where a version or the name of a system is expected | Only what looks like one is written, and systems by a list | The same tests |
| It says what somebody earns | Sizes are given in steps, and sums of money in percent of each other. The currencies are numbered | The same tests |
| It gets to us, and the host does not know | Nothing sends it. The host reads it on the page, and saves it | By design |
| Somebody else reads it | It takes the same right as moving accounts, or as managing the sales | `TestStrangers` and the tests beside it in `internal/corecmd` |

### Of a WHMCS database

`ik whmcs form` does the same with a dump of a WHMCS database ([guide](../admin/whmcs-form.md)). There, every client of the host could write something, and there are more secrets in one file than anywhere else.

| Threat | Mitigation | Test |
|---|---|---|
| A dump has SQL that does harm | None of it is run. The program understands only `CREATE TABLE` and `INSERT` with plain values, and skips the rest | `TestReadDumpOddities` |
| A name, a sum or a secret gets into the report | Values are never written out but for the words of our list, and not even those where people write something, such as a first name. Of a column for passwords or keys it says only which kind of hash is there. Of settings only those that we know | `TestFormGivesNobodyAway` in `internal/migrate/whmcs` |
| The name of a table or a column says for whom a module was made | Only tables of WHMCS's own are named | The same test |
| There is one database for each host, so that five of a kind cannot help | Unknown words are never written out | By design |
| A damaged dump stops the program, or keeps it busy | One value may have 64 MiB, a row 4,096 values | `TestDamaged` in `internal/migrate/whmcs` |

## Bringing an account here

*Console → Moves* makes a project of an archive ([guide](../admin/moving-here.md), [ADR-0060](../adr/0060-an-account-becomes-a-project.md)). The rules above became code for that. Its mail comes along, too ([ADR-0061](../adr/0061-its-mail.md)). Three programs touch what is in an archive:

- **the agent**, as root: it reads the archive as a stream, takes it apart, and writes nothing of it into the home itself, but for one thing: it renames the unpacked files into their places. Messages it writes into the mailboxes, where only the mail server and root get;
- **`innkeeperd backup unpack --foreign`**, as the project, in its cage: it writes the files;
- **the database's own client**, as the locked owner of one database: it loads the dump.

| Threat | Mitigation | Test |
|---|---|---|
| Somebody puts an archive of theirs into the folder | Only root can write or read there. What customers upload lies in [another one](#when-customers-bring-archives) | `move.sh` (`move-plant`: the folder is root's, with mode 700) |
| Somebody without the right for it brings accounts here | All of it needs `nodes.manage`, which owners and administrators have. No key of a program can have it | `TestStrangers` and the tests beside it in `internal/corecmd`, which go through every method |
| A file is written outside the home, or as another user | The unpacker runs in the project's cage, and opens every path below its folder only (`os.Root`). The folder is a new, hidden one in the home. Set-ID bits, devices and pipes are left out | `TestUnpackForeign`, `TestMoveFails`, `move.sh` (`move-hostile`) |
| A link leads out of the home | Links are taken over as links. The edge and Apache do not follow one that leads out ([ADR-0017](../adr/0017-web-server-file-access.md)), and the agent never opens one | `move.sh` (`move-hostile`: links to `/etc/passwd` and to another project's home) |
| A dump does what only an administrator may do: users, rights, settings of the server, files | It is loaded by a user who has rights on this one database and nothing else. Statements that change the server are taken out on the way. The client refuses commands of its own, such as `\!`, and `LOAD DATA LOCAL` | `TestStatements`, `TestLiveForeign`, `move.sh` (`move-hostile`) |
| A dump changes the database of another project | The same user has no rights there. A database is loaded only if its new name begins with the project's | `TestMoveRefuses`, `move.sh` (`move-hostile`: `USE`, `INSERT` and `DROP` against another project) |
| `mysql.sql` gives a user rights on everything, or on the database of somebody else | It is never run. A user gets the rights here that the panel can give, and only on the project's own databases | `TestUsersOfMySQL8`, `move.sh` |
| An archive claims the domain of another customer, or a certificate for it | A domain that another project has does not come along: somebody has to decide. A certificate is used only for a name that is a site of the same project, and never in the place of one that is there | `TestDecide`, `TestDecisions`, `TestBrought`, `move.sh` (`move-hostile`) |
| An archive claims the mailbox, the addresses or the mail of a domain that is somebody else's | The mail of a domain can be here once, and of a domain that the account does not have, nothing comes along. No mail comes here before the domain's DNS leads here | `TestMail`, `TestMoveMail` in `internal/moves`, `move.sh` (`move-hostile`) |
| A file in a mailbox is a link to another file of the server, or its name leads out | Only files and hard links within the archive's own mail are taken, and only those with the name of a message or one of five that Dovecot needs. They are written below a new folder (`os.Root`), as files of the project's mail user | `TestMoveMail` in `internal/agent`, `move.sh` (`move-hostile`) |
| A forwarder runs a program, or writes into a file | It stays behind | `TestMail` |
| An automatic answer is a script that does more, or answers itself | We write the script, and the old text stands in it as text only. Dovecot answers no lists and no other answers, and each sender once in three days | `TestAnswerRules`, `TestMail` |
| The hash of a password makes each try of a sign-in take minutes | Hashes with more than 200,000 rounds, or bcrypt above 13, are not taken over | `TestTakesHash` |
| Addresses lead back to themselves | Such targets are left out | `TestMail` |
| A job, a key or a `.htaccess` file gets more than the panel gives | Jobs go through the panel's own checks and run in the cage. Keys with restrictions are not taken over, as they would lose them. `.htaccess` files are bound as those of all projects are ([the note on PHP sites](threat-note-php-sites.md)) | `TestMake`, `move.sh` |
| A newsletter goes out twice, or visitors see half a site | The project is held until all is there. Its sites are closed and its jobs stopped until *Go live* | `TestMove` in `internal/moves`, `move.sh` (`move-closed`) |
| Secrets get into places where they stay | Crontabs, hashes, keys that sign mail and automatic answers are sealed in the database, and go once the move is over. Passwords that are found in settings files are tested in memory. Only the hash that MariaDB needs leaves the server. The report quotes no statement of a dump, as it may have data | `TestMove`, `TestWithoutData`, `move.sh` (`move-secrets`) |
| Looking for passwords keeps the server busy | Files up to 1 MB whose name sounds like settings, 300 texts of each file, 2,000 tries for each user, and 20,000 for an account. A try takes about half a millisecond | `TestMoveTries`, `TestSettings`, `FuzzCandidates` |
| **A hole in the reader gives an archive's author the server** ([ADR-0066](../adr/0066-bringing-ones-own-site.md)) | The agent, which is root, never reads the form of an archive. A program does, as a user that is made up for each run, in an empty root folder with that archive and itself in it. Before it reads, it looks whether it sees anything else of a server, and does not begin then. It has no network and few calls to the kernel, and may only read. It hands on names and bytes, and the agent looks at each as if a stranger had sent it. So whoever takes that program over can say what an archive could have said, too | `TestRowsMakeNoSense`, `FuzzRows`, `TestClosed` and `TestProperties` in `internal/agent/archives`, `move.sh` (`move-reader`) |
| An archive is made to be slow, or to take all memory | The program has one processor, 1 GB of memory and a day. Two are looked into at once on a server. Deleting an archive ends what reads it | `TestLookEnds`, `TestBrokeOff`, `move.sh` (`move-reader`, `move-unread`) |
| Changing names of databases in the settings of a site breaks something else in it | Only whole names that begin with the account's change, only in files that have a database user with its password, and never where the password is such a name itself. The report lists the files, and the names that were not found | `TestNamesInSettings`, `TestRename`, `TestNames` |
| A huge archive fills the disk or the memory | Nothing is unpacked twice, and nothing outside the project, whose disk limit holds. The room is looked at before. Metadata has the limits above | `TestMoveFails` |
| Two moves at once, or a restart in between, mix things up | One move at a time on each server, and one for each project. One that was cut short begins anew, with an empty project | `TestMoveGoesOn`, `TestMoveFails` |

## When customers bring archives

A customer uploads the archive of their old host, and it fills an empty project of theirs ([guide](../admin/moving-here.md#8-customers-bring-their-sites-themselves), [ADR-0066](../adr/0066-bringing-ones-own-site.md)). All of the above holds. What is new: whoever wrote the archive may be anybody who has ordered here, and nobody of the staff looks at it.

| Threat | Mitigation | Test |
|---|---|---|
| Somebody fills or empties the project of another customer | Every call names a project, and needs the right to remove it there. Guests and programs do not have it | `TestStrangers` and the tests beside it in `internal/corecmd` |
| Somebody puts another archive in the place of one that was looked into | It lies where only root gets at it, not in the project. After the last part, nothing can be written to it any more | `TestUpload`, `move.sh` (`bring-here`) |
| The name of a file leads somewhere else | The file is called by an ID that the control plane makes. Its name is only shown | `TestUpload` |
| Uploads fill the disk | At most what the plan has in space, and 50 GB. A tenth of the disk stays free. One archive at a time for each customer, and five in a day. One that nothing comes of goes after 14 days | `TestUpload`, `TestBringingBounds` |
| Many bring large archives at the same time, and the server has time for nothing else | One look and one project at a time on each server. What reads has one processor and 1 GB of memory | `TestStaffFirst` |
| An archive has more than the project may have, or what a plan does not allow | It goes through the doors of the panel, with the limits of that project. What a door refuses stays behind, and the page says so | `TestBringingBounds`, `TestBring` |
| An archive says that the old site is at an address inside, such as that of the control plane or of the cloud's metadata, and we fetch it from there | Nobody asks the archive. Innkeeper asks the DNS where the domain leads, and the agent connects to public addresses only | `TestBring`, and `TestComparisonsOfArchives` in `internal/agent` |
| Somebody tries domains, to learn who is a customer here | They read that somebody has it, and not who. Whoever adds a domain to a site reads the same. Five archives in a day bound how many they can try | `TestBroughtDomains` |
| Somebody claims a domain by bringing an archive that has it | It counts as if they had entered it: it is theirs once it leads here. One that leads here already needs a [proof](threat-note-strangers.md) | `TestBring`, `TestLeftDomain` |
| An upload takes all calls that a person has, or somebody uses its way for more calls | Its parts do not count as calls. Each has to name an upload that is open in that project | `TestBring`, `TestStrangers` |
| The PHP of one customer reads the names that others had on their old server | A home at an old place, such as `/home2/anna`, is shown in the sandbox of its own project only, below an empty folder of that. Nothing of it is on the server's disk | `TestSyncMovedSite`, `move.sh` (`bring-emptied`) |
| The passwords in an archive lie around | It is deleted seven days after going live, or at once with a click | `TestBring`, `move.sh` (`bring-gone`) |

## From a running server

*Console → Moves → Connect* brings accounts from a server that still runs ([guide](../admin/moving-a-server.md), [ADR-0063](../adr/0063-from-a-running-server.md)). Two things are new: we have a key to the root user of another server, and whoever has a site there can prepare a trap for us. The old server is the host's, and may be broken into. So all that comes from it is read as hostile, and all rules above hold here, too.

| Threat | Mitigation | Test |
|---|---|---|
| Somebody answers in the old server's place, and gives us accounts of their own | Nothing is asked before somebody has compared the fingerprint. The key of the host is kept, and every connection is refused that has another one | `TestConnect` in `internal/migrate/oldserver`, `TestConnectOldServer`, the browser test |
| Our key to the old server is stolen | It is made by the agent for this one server, lies where only root reads it, and is in no backup and not in the control plane. The line for it has `restrict`, and `from=` with our address. It is deleted when the server is forgotten | `TestOldServers` in `internal/agent`, `source.sh` (`source-forgotten`) |
| Somebody without the right for it connects a server or brings accounts | `nodes.manage`, and a passkey just before for connecting, confirming, bringing and forgetting. No key of a program can have it | `TestStrangers` and the tests beside it in `internal/corecmd` |
| A name in the lists of the old server becomes a command there, as root | Every argument is quoted, and names of accounts, domains and folders are checked before. Those that are not valid are left out | `TestRun`, `TestAnswers` in `internal/migrate/oldserver` |
| The old server sends lists without an end, or in another form | Each command has a limit for its answer. What cannot be read is said, and the rest is used | `TestRun`, `TestAnswers`, `TestPackFails` |
| **A customer there leads us to files of others**: a folder of theirs is a link to `/etc` or to another home, and root would follow it | Their home is read as the account's own user, never as root. A trial with root showed that `/etc` would have come along | `TestCopy`, `source.sh` (`source-traps`) |
| The sender of `rsync` writes outside of the target, which [older versions allowed](https://kb.cert.org/vuls/id/952657) | The receiver runs as the project, in its cage, and for mail in the sandbox for mail. It sees nothing of others | `TestCopy`, `source.sh` (`source-traps`) |
| The program in the cage asks the agent for another command over there | It passes on bytes, and one word with the options of `rsync`, which has to have the form that we expect. The rest of the command is the agent's own | `TestSender` |
| Set-ID bits, devices, pipes and sockets come along | They are left out, and rights are cut to what files here may have | `TestCopy`, `source.sh` (`source-traps`) |
| **An old state overwrites what people do here** | Files and databases are only fetched while the project is marked as arriving, which ends with *Go live*. The agent looks at that mark itself, before the databases and again before the files. After Innkeeper came back from a backup, no project has it | `TestFetchChanges`, `TestMoveAgain`, `TestRebuildOnTheSameServer` |
| What is made there after the first copy gets more than the panel would give | It goes through the panel's own doors, with the plan's limits and the rules for whose domain it is. What a door refuses is not made | `TestKeepUp`, `TestKeepUpLimits` |
| Somebody who may no longer sign in there still can here | Keys and FTP accounts that are gone there are named, with the advice to remove them. They are not removed by themselves, as nobody knows whether they are wanted here | `TestKeepUp` |
| We bring the old server to its knees | The lowest priority for all that runs there, one to five accounts at once, a limit for the speed, and 1 GB that stays free there | `TestPace`, `TestPackLeavesRoom` |
| Names of accounts and commands with secrets get into logs | The journal has the commands that ran there, which have names of accounts and folders, and nothing of their content | `source.sh` (`source-forgotten`) |

## The switch

A [switch](../admin/moving-a-server.md#6-switch-over) takes an account's visitors, mail and DNS from the old server to here ([ADR-0064](../adr/0064-the-switch.md)). Three things are new. We change something over there, as root. For some weeks, we believe that server when it says who a visitor is. And a program of ours decides at night whether a site is open here or there.

| Threat | Mitigation | Test |
|---|---|---|
| Somebody without the right for it has accounts switched, or changes DNS records on the old server | `nodes.manage`, and a passkey just before for getting ready, switching, leading on and going back. No key of a program can have it. Each is in the audit log | `TestStrangers` and the tests beside it in `internal/corecmd` |
| A name in a zone or in the lists of the old server becomes a command there | Every argument is quoted. Names of accounts and domains are checked. Rules for Apache hold nothing of what came from the old server but for the account's checked name and our address | `TestRun`, `TestHostileZones`, `TestLeadWeb` in `internal/migrate/oldserver` |
| Our rules stop the old web server, and with it all others' sites | cPanel tests them before Apache reads them. If it refuses, they are taken away again. Apache goes on with its old ones meanwhile, and ends what is under way | `TestPauseRefused` |
| A switch breaks off, and the old site stays closed | The rule for the pause has a time in it, ten minutes from the last renewal. Apache looks at the clock itself, so it needs nobody to end it | `TestPause`, `TestSwitchFails` |
| **An order is taken in both places, or lost** | The old sites are closed before the last copy, and it is checked that they are, also just before the project opens. If the pause did not hold, nothing opens. Once it is open here, the old site never takes an order again, unless somebody goes back | `TestSwitchLastCopy`, `TestOldTasksPauseHolds`, `source.sh` (`source-orders`: visitors who order five times a second all the while) |
| An old copy overwrites what was written here since | Nothing is fetched into a project that was live here, by night or by a click, before somebody says so | `TestFetchChanges`, `TestSwitchOver` |
| After Innkeeper came back from a backup, it goes on with a switch that is long over | It does not go on with any | `TestSwitchesAfterRestore` |
| **A visitor says that they come by way of the old server**, with another address, to get round limits and locks | Only a connection from the old server's own address may name a visitor, only for sites that were switched over from there, and only the last entry counts, which that server wrote | `TestLedBy`, `TestLedVisitors` in `internal/edge` |
| Somebody with an account on the old server says so from there | They can: programs of its customers have the same address. So nobody is ever locked out of this server for what came by way of the old one: otherwise they could lock out whom they like. It ends when the old server is switched off | `TestLedBy`; see the gaps below |
| The old server is locked out, and with it all visitors that it leads here | Its address is never locked out while it leads somebody on | `TestOldServerIsSpared` in `internal/guard`, `TestLeadFrom` in `internal/hosting` |
| Spam comes through the old server, or is sent back by it to people who never wrote it | Mail is judged by who gave it to the old server, as Exim's own line says. Spam goes into Junk instead of being refused | The tests of `internal/maild`, `source.sh` (`source-led`) |
| Whoever stands between both servers reads what visitors send | The old server passes requests on with encryption. It does not check our certificate, as a name may have none here yet. So somebody who can take over our address in between could read them. They could do that to visitors, too | Accepted; see the gaps below |
| The letter to a customer has them take their domain apart | It names records that the domain's own name servers have now, and our name servers only for a domain whose zone is here. The staff reads it before it goes out | `TestSwitchLetter` |
| Records on the old server that somebody changed meanwhile are overwritten | A record is changed only if it is still what it was when we read it. What was there before is kept, for the way back | `TestChanges` |

## Known gaps (accepted for now)

- **If our server cannot reach the old one for more than an hour, just after a project opened here, the pause over there ends** before it could be made lasting. Then the old site answers again to whoever still comes there, until the next try, a minute after the connection is back. The page says that visitors are not led on.
- **While an old server leads on, its customers can pretend to be any visitor** to sites that came from there: their programs have the server's address. They get round the limits for sign-ins of these sites with it. Switch the old server off soon.
- **The way between both servers is encrypted, but the old one does not check who answers here.**

- **An archive of a site that was broken into brings the intruder's files along.** The nightly look for [harmful files](threat-note-web-files.md) finds what it knows. Look at old sites before they go live.
- A database dump is SQL from the archive. Loaded as the owner of its database, it can do what that user can do there, and no more. Triggers and views in it run later with the rights of that same owner.
- **While accounts come, our server has a key to the root user of the old one.** Whoever breaks into ours as root meanwhile has the old one, too. Forget it when the last account is here.
- Nothing proves that a domain in an archive is the customer's. The staff who move an account vouch for it, as when they add a domain in the panel.
- `nodes.manage` lets somebody make projects from archives without the permission to manage projects. Whoever may manage servers can do more than that already.
- The formats inside an archive are assumed from cPanel servers until real archives are tested (ADR-0018). A format the reader misreads gives a wrong manifest or warnings, not a write.
- Total size has no default limit, because archives of large accounts are large. The upload sets one.
