# 0066. Bringing one's own site

- **Status**: Proposed (accepted with its merge). The questions are decided as recommended, as the owner said for all of P4 on 2026-12-28
- **Date**: 2026-12-29

## Context

The eighth slice of the [P4 plan](../p4-plan.md#8-bringing-ones-own-site-s). Somebody orders hosting here, and has a website somewhere else already. *How does it get to you?* is the first question of everyone who changes their host. With most hosts, the answer is a ticket, and a day of waiting.

cPanel lets each customer make a backup of their own account: [**Files → Backup Wizard → Back Up → Full Backup → Generate Backup**](https://docs.cpanel.net/cpanel/files/backup-wizard/). It lies in their home folder then, as `backup-…tar.gz`, to be downloaded. They cannot bring it back themselves: "This function is only available in WHM". It is an archive of the kind that a host makes, and we can take those since [slice 2](0060-an-account-becomes-a-project.md). So here the customer can do it without anybody of the staff (D9).

Two things can be in the way over there, says the same page. The old host can have turned the feature off, and it may fail for an account that is nearly full.

### What is there

- **The look, the list, the move, the report** and *Go live*, for owners and administrators, from a folder where only root can write.
- **A reader for archives of people who mean harm** ([threat note](../security/threat-note-cpmove.md)), with limits for everything. It runs inside the agent, which is root, and it runs twice: for the look, and for the move.
- **Files are unpacked as the project**, in its cage; dumps are loaded by an owner without rights; and all else goes through the doors of the panel.
- **Uploads** in the panel: up to 4 GiB, in calls of 1 MiB through the control plane. One that breaks off begins anew.
- **The comparison** of slice 6 fetches pages from the address that stands in the archive.

### What changes when customers do it

1. **They choose what is in the archive.** Until now, that was somebody whom the host let in as an owner. A hole in the reader would be root's now, for everybody who orders.
2. **They have a project already**, from the order, with a name that came from their domain, and with a place that is paid for.
3. **Nobody of us looks at it with them.** Whatever the list says, they have to understand and be able to do.
4. **An address in an archive is one that a stranger wrote.** We must not fetch from it.

## Decision

### The way

1. **In the panel, on the page of an empty project**: *You have a website already? Bring it here.* It says in three steps how to get the backup from cPanel, and what to do if that does not work there, and takes the file.
2. **The upload goes on where it stopped**, after a break, another day, or in another browser: they choose the same file again. It lies in a folder of the agent's own, not in the project: no program of theirs can change it while we read, and it does not count for their space.
3. **How large it may be**: what the plan allows in space, and 50 GB at most. The server keeps a tenth of its disk free, whatever comes.
4. **Then the same list as the staff has**, with the same four words, in words for customers: without what is the server's, and with what they can do themselves.
5. **Bring it here** fills the project. Then they look at their sites with the link that only they have, and choose **Go live** themselves (Q3).
6. **What to do with their domain** stands on the same page until it is done: for each domain, where it leads now, and the records that have to be changed where it is registered, to copy.
7. **The archive is deleted** by itself: seven days after it went live, or 14 days after the upload if nothing came of it. It has their passwords.

### Into which project

8. **Into the empty project that they have** (Q1). It stays the same project: with its customer, its plan, what they bought, its people, the order's page, and the number that another program has for it. What the archive has is made in it through the doors of the panel, as slice 5 does with what is new on a running server: what a door refuses is said, and does not hold up the rest.
9. **Empty** is a project without databases, domains with mail, apps, jobs and FTP accounts, and with one site at most, which gives way. For all others the page says what is in the way. The DNS of a domain and keys for SSH may be there already, and stay. What lies in the project's folder is deleted first, and the button says so.
10. **We change the names in the settings ourselves.** On a cPanel server, the names of databases and their users begin with the account's name, here with the project's: `anna_shop` becomes `bakery_shop`. That stands in the settings of every site. Since slice 2, a move looks for the files that have a database user with its password. In these files, and in no others, the old names become the new ones, as whole words. The report lists the files. The staff's moves get that, too, wherever a project has another name than the account had.
11. **Giving it up** empties the project again, and the site that it began with is back.

### Whom it lets in

12. **The host decides** whether customers can do it: *Settings → Customers bring their sites*. It is on where customers are let in (Q2).
13. **Whoever may remove the project** may do it, as it replaces all that is there. Guests of the project and programs cannot.
14. One archive at a time for each customer, and five in a day. A server reads one archive of a customer and fills one project from one at a time, so one of its two places for moves stays free for the staff, and theirs go first where more than one of them waits. All of it runs with the lowest priority.
15. **Domains** count as if the customer had entered them. Theirs still leads to the old host, so it is open, and is theirs once it leads here. One that leads here already needs the proof. One that somebody else has stays behind, and the list says so.

### Safety

16. **Archives are read by a process that has nothing**, like the one that looks for harmful files ([ADR-0041](0041-harmful-files-and-advice.md)): a user of its own, no network, no files but that archive, 1 GB of memory, one processor, and a limit for its time. That goes for the look and for the move. For the move it hands on a plain row of entries, a name and the bytes, and never the archive's own form. The agent checks each of them again, as it does today. The staff's archives take the same way: there is only one.
17. **The comparison asks where the domain leads**, as the public DNS says, and never the address in the archive. It connects only to public addresses that are not ours, and follows no redirect elsewhere.
18. **What an archive brings must fit the project**, with its plan and with what somebody gave it beyond that: no keys without SSH, and sites, domains, databases, mailboxes and jobs only as many as it may have. The list says what stays behind. It does not say who has a domain that is here already: only that somebody has it.
19. The staff see all moves of customers on **Moves**, and can give one up. The audit log has who did it.

### In the shop

20. The order page asks already how the site begins: with WordPress, or empty. **With the website that I have** is a third answer to that (Q4), and no question of its own. Then the project begins empty, and the page of the order and the email lead to *Bring your site here*. They say to leave the domain as it is until then, and do not list its new records as they do otherwise.
21. The domain that they enter leads to the old host, of course. The order takes it as it does today: it comes to the site once it leads here.

## Questions for the owner (decided as recommended, 2026-12-29)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **Into which project?** | (a) Into an empty one, which keeps its name; names of databases change, and we write them into the settings. (b) A new one with the old account's name takes the place of the empty one. (c) Into any project, beside what is there. | **(a)**. With (b), no name changes, but a dozen tables point to a project, and other programs know its ID. Whatever is forgotten there is a customer without what they paid for. With (c), two sites want the same names and folders, and somebody has to decide that who has never heard of it. |
| Q2 | **On or off at the beginning?** | (a) On, where customers are let in. (b) Off, until the host turns it on. | **(a)**. Reading is locked away since this slice, and all else has the limits of the project. A host who does not know of it would answer tickets instead. |
| Q3 | **Who opens the site?** | (a) The customer. (b) The staff, after a look. | **(a)**. It is theirs, and the old one still runs. Nobody comes here before they change their DNS. |
| Q4 | **Does the shop ask?** | (a) Yes, with one more answer to how the site begins. (b) No, the panel offers it afterwards. | **(a)**. Whoever has a site and gets a new WordPress has to remove that first. |

## How

- **Agent**: `UploadArchive` (offset, bytes) into a folder of its own, `uploads/ID`, and `innkeeperd archive`, which the agent starts through `systemd-run` with the limits of `innkeeper-scan@.service`, a user that systemd makes up for each run, and an empty root folder with a view of the archive alone, which can only be read. (Not `TemporaryFileSystem=/`, as the others have it: with `DynamicUser`, systemd leaves the server's root in its place, without a word. The first version had that, and only the lab showed it. So the program also looks by itself whether it sees more than it should, and does not begin then.) It writes to a pipe: the list of the look, or the entries for the move. Archives in parts and in folders work as before, since the view has all of it, and so do accounts that were packed on a running server.
- **Control plane**: `BringService` (`innkeeper.moves.v1`), whose methods name a project, so that the wall between customers holds as for all others. Tables `brought_archives` (customer, project, size, how much came, the hash of the beginning, when it is deleted) and `bring_settings`; `moves` know the archive and the project that it is for. What is written with the last part is a move like any other, and goes the same steps.
- **Filling a project that is there** is `hosting.KeepUp` of slice 5, with an account that had nothing before. Giving it up is a move that brings nothing: the server empties the folder, and then the first site is made again.
- **Names in settings files**: `landing.Rename`, whole names only, and only in files where the search for passwords has found a user with its password. A name that is there in another way, such as in a program that puts it together, is not found: then the site cannot reach its database, the comparison says so, and the report names the database.
- **Tests**: every method as a stranger; an upload that is cut, resumed with another file, too long; a look that asks for more memory, forks, and opens a connection; an archive whose address is `127.0.0.1` or the cloud's metadata; a project that is no longer empty when the move begins.

## Pull requests

1. This decision.
2. **Reading locked away**, and names in settings files. Both are for the staff's moves as well.
3. **Bringing it**: the upload, filling an empty project, giving up, limits, and the end of archives.
4. **The pages**: *Bring it here* in the panel, the list in words for customers, what to do with the domain, the setting, and the staff's view.
5. **The shop's question**, the guide for customers and hosts, the threat note, the browser test, and the server checks on both systems.

## Not in this slice

- **Backups of other panels** (Plesk, DirectAdmin), and of WordPress plugins. The page says so, and that one can upload files and databases by hand.
- **Fetching it from the old host by itself**, with the customer's password for cPanel. We would have to keep it, and sign in as them somewhere else.
- **What changes over there after the backup was made.** The page says to make it shortly before, and to close a shop first. For mailboxes there is [Fetch mail](../admin/mail.md#mail-from-another-server).

## Consequences

- Somebody who changes their host can do it on a Sunday evening, without a ticket.
- Nothing that is root reads the form of an archive any more, whoever it came from.
- An archive takes space that nobody pays for, for some weeks at most.
- The names of databases and their users change for everybody who brings a site. Programs outside the server that use them have to be told; the report lists the names.
