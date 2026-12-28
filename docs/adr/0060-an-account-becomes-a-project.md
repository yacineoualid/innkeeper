# 0060. An account becomes a project

- **Status**: Proposed (accepted with its merge). The questions are decided as recommended, as the owner said for all of P4 on 2026-12-28
- **Date**: 2026-12-28

## Context

The second slice of the [P4 plan](../p4-plan.md#2-an-account-becomes-a-project-l). A host has the archive of a cPanel account, and wants its websites to run here. [ADR-0018](0018-cpanel-account-archives.md) fixed the rules: look first and import then, write files as the account's own user, load dumps never as an administrator, and go through the same checks as the panel. Mail is slice 3, FTP slice 4, and the old server itself slices 5 and 6.

What decides whether a host trusts this is not the ordinary case. It is a shop that has `/home/anna/public_html/cache` in a settings file, a dump of another database, and a job that sends a newsletter.

### What there is

- A project can be **held**: its sites are closed and nothing of it runs until its data is there. Restoring a lost server needed that ([ADR-0028](0028-backups.md)).
- An unpacker that runs as the project in its cage, and databases that are loaded by a locked owner.
- Sites that are closed to visitors, but open for the staff with a link ([ADR-0027](0027-app-catalogue-and-wordpress.md)).
- A site's files are in `~/sites/NAME/public`, always. The agent and the edge get the folder as a path, though.

### Trials (2026-12-28)

With Apache 2.4, PHP 8.3 and MariaDB 10.11 on Ubuntu 24.04, and the rules of our virtual hosts.

| Tried | Result |
|---|---|
| A `.htaccess` file as cPanel writes it, with its handler for PHP, and old lines such as `php_value` and `suPHP_ConfigPath` | PHP runs. Apache notes what it does not know, and goes on |
| A file `old.phtml` | **Its source was sent to the visitor.** cPanel runs such files. This is a weakness of all PHP sites here, moved or not |
| A dump of MySQL 8, as it is | Hardly anything of it was loaded: its sort order `utf8mb4_0900_ai_ci` is unknown to MariaDB, and with the table fail its rows, view and trigger |
| The same with four changes | Loaded as a whole, by a user without any other rights. The trigger and the view are the owner's |
| A dump with `\! touch /var/tmp/x` in it | The client refused it, and nothing ran |
| A user of MySQL 8, whose password has the newer kind of hash | MariaDB 10.11 does not know that kind |

## Decision

### First the list

1. **Archives lie in a folder of the server**, `/var/lib/innkeeper-agent/arrivals`, where only root can write. A host copies them there with `scp` or `rsync`. *Console → Moves* shows what is in it. Uploading in the browser comes with slice 8, where customers need it.
2. **A look comes first.** The agent reads the archive and makes its [manifest](0018-cpanel-account-archives.md); nothing is written. From it comes a list of everything, each with one of four words:
   - **comes along**;
   - **comes changed**, with what changes;
   - **does not come along**, with the reason, and what to do instead;
   - **has to be decided**, such as a domain that another project has.
3. **Then the choices**: the project's name (the account's, if it is free), its customer or none, its plan. A plan that is too small for the files says so before, and not after an hour.

### The move

4. **The project is held** until all is there. Then it is let go, but **its sites stay closed to visitors, and its jobs stopped**. The staff can look at each site with a link. **Go live** opens them and starts the jobs. Otherwise a newsletter would go out twice, once from each server.
5. **Its files keep their places.** `public_html` stays `public_html`, and `example.net` stays beside it. So a site can now have a folder of its own (Q1), and not only `sites/NAME/public`. Folders can be inside one another, as cPanel has it for subdomains.
6. **What is in the home comes along, but for what is cPanel's**: `mail` and `etc` (slice 3), `.cpanel`, `ssl`, `logs`, `access-logs`, `tmp`, `.cagefs`, `.trash` and the like. Devices, set-user-ID bits, and links that are not in the home are treated as ADR-0018 says.
7. **Old paths go on working.** Where the account had another home, such as `/home2/anna`, or gets another name here, its programs find their home at the old place, too. The kernel shows it there, in the sandbox of PHP, of jobs and of shells. No file is searched for paths and changed: nobody could promise to find them all. **But for `.htaccess`**: Apache reads it, which is not in the project's sandbox and does not see the old place. There, the home's old path becomes the new one, as in the line that names the passwords of a folder. The report counts these files. Symbolic links into the old home get its new path for the same reason.
8. **PHP**: the same version, or the next one that we have: 8.0 becomes 8.1, and 7.0 to 7.3 become 7.4. **PHP 5 has no successor here.** Such a site comes with 7.4, and the list says that it will probably not work.
9. **Files that cPanel runs as PHP run here, too**: `.php`, `.phtml`, and `.php5`, `.php7` and `.php8`. Whatever else sounds like PHP, such as `.phps`, is refused and never sent as text. This is so for all PHP sites.
10. **Databases** keep their names, as ours have the same form. If the project has another name than the account, they do as well; then the list says so, as settings files must change.
    - A dump is loaded as it comes, by the locked owner, without a copy on the disk. On the way, the parts are taken out that only an administrator may do, the names of definers, and sort orders that MariaDB does not know get the nearest one that it does.
    - A statement that fails does not stop the rest. The report has the first of them, without data, and how many tables the dump has and how many are there.
    - PostgreSQL's dumps go to `pg_restore`, as our own backups do, but one failing statement does not stop the rest there either.
    - Rows may be larger than MariaDB takes otherwise (16 MB), up to 1 GB, while a dump is loaded.
11. **Database users keep their passwords.** With MySQL's older hash they just do. For the newer kind, **Innkeeper looks for the password in the settings files that name the user, and tests what it finds against the hash** (Q2). Only if none fits is there a new one, and the report says which files name the user. The password itself never leaves the server: what the control plane gets is its hash as MariaDB has it.
12. **Certificates come along**, for domains that come along. So HTTPS works from the first second, before the DNS has changed. The edge uses each until a week before it ends. Then it gets its own, as for every site.
13. **Jobs**: their times and commands, with the paths of cPanel's PHP changed to ours. They are stopped until *Go live*. Where a line cannot be read, the list shows it.
14. **SSH keys** become the project's.
15. **DNS zones** come here if the name servers are set up here. Records that led to the old server are left out, as sites and mail write their own; so are cPanel's own names, such as `cpanel` and `webdisk`. All others stay as they are. Nobody asks these zones until the domain leads to our name servers.
16. **A suspended account** becomes a suspended project.

### When something goes wrong

17. **It can be done again.** If a move breaks off, *Try again* empties the project, which is still held, and starts from the archive. *Give up* removes the project. The archive stays until somebody deletes it.
18. **A report** stays with the move: what came, how much, what did not, and why. It can be saved as text for the customer.

### Safety

19. What is in an archive is hostile. All that [the note](../security/threat-note-cpmove.md) says holds, and the import adds nothing that runs with more rights than the project: files are written in its cage, dumps loaded as its owner, and everything else goes through the calls of the panel, with their limits and audit events.
20. **A domain is nobody's because it is in an archive.** One that another customer has is not taken from them. The staff may add domains without a proof, as everywhere.
21. Owners and administrators may move accounts. No program can (ADR-0057).

## Questions

| # | Question | Options | Decided as recommended |
|---|---|---|---|
| Q1 | **Where do the files of a moved site go?** | (a) Where they were, and the site has that folder. (b) Into `sites/NAME/public`, like all others, with links at the old places. | **(a)**. Our web server follows no links for a good reason (ADR-0017), so (b) would break sites that have their full path somewhere. And others ask for a folder of their own, too. |
| Q2 | **Passwords of MySQL 8.** | (a) Look for them in settings files, and test them against the hash. (b) New ones for all. | **(a)**. The password stands in the site's own files anyway, and is tested here on the server. With (b) each such site is broken until somebody mends its settings. |
| Q3 | **When does a moved project start?** | (a) With *Go live*, by hand. (b) By itself, when all is there. | **(a)**. Until the DNS changes, the old server does the work. Slice 6 presses the button at the right moment. |

## In pull requests

1. This design.
2. Sites with a folder of their own, homes at an old place, and `.phtml`.
3. The agent's side: looking into an archive, files, databases, certificates.
4. Moves in the control plane, and their pages.
5. The threat note, the guide, and the checks on both systems with made-up accounts.

## Alternatives considered

- **Our own backup's form in between**: turn an archive into a backup, and restore that. It needs the space twice, and a restore knows neither old homes nor other databases.
- **Unpack all, then sort.** See ADR-0018.
- **Change paths in files.** They are in databases as well, in serialised values with their length, and in files that nobody expects.
- **MySQL 8 beside MariaDB.** Another server to keep up to date and to give memory to, for as long as one site needs it.
