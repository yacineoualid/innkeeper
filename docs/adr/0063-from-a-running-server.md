# 0063. From a running server

- **Status**: Proposed (accepted with its merge). The questions are decided as recommended, as the owner said for all of P4 on 2026-12-28
- **Date**: 2026-12-29

## Context

The fifth slice of the [P4 plan](../p4-plan.md#5-from-a-running-server-l). Since [slice 2](0060-an-account-becomes-a-project.md), one account of cPanel becomes a project here: somebody makes its archive on the old server, copies it, and clicks. That is fine for ten accounts. A server has three hundred, and some of them take a day to copy. Its customers go on working meanwhile: they write articles, get mail, and add a mailbox.

After this slice, the host connects the old server once. Innkeeper lists what is there, brings as many accounts as one likes, and keeps them up to date until the day of the switch, which is [slice 6](../p4-plan.md#6-the-switch-l). Nobody notices anything.

### What there is

- An archive becomes a project, with a list before and a report after ([ADR-0060](0060-an-account-becomes-a-project.md)). It is held until all is there, and its sites stay closed until *Go live*.
- Mail from another server goes into an *image* first, and from there into the mailbox. So what is here already is never touched, and nothing comes twice ([ADR-0061](0061-its-mail.md)).
- Files are written by the project's own user in its cage.

### What cPanel offers

From its public documentation; [nobody of the project has it](../p4-plan.md#we-must-not-use-cpanel-or-whmcs-to-build-this).

- [`whmapi1`](https://api.docs.cpanel.net/whm/introduction) gives on the command line what WHM's interface gives over the network: the [accounts](https://api.docs.cpanel.net/openapi/whm/operation/listaccts/), the [packages](https://api.docs.cpanel.net/openapi/whm/operation/listpkgs/), the [versions of PHP](https://api.docs.cpanel.net/openapi/whm/operation/php_get_vhost_versions/).
- [`pkgacct --skiphomedir`](https://docs.cpanel.net/whm/scripts/the-pkgacct-script/) makes an archive without the home. Its documentation says to use that "if you will save or transfer the /home directory with another method, such as the rsync command".
- A whole archive needs [twice the size of the account](https://docs.cpanel.net/whm/scripts/the-pkgacct-script/) as free space. Old servers are full, which is often why people move.

### Trial (2026-12-29)

A home with 20,000 small files and one of 1 GB, on Ubuntu 24.04, from an `sshd` over the loopback. `rsync` writes as a user without rights. In the place of `ssh` it has a small program, which passes the bytes through a socket to another one. That one holds the key and starts `ssh`.

| Tried | Result |
|---|---|
| The first copy | 9 seconds |
| The same again, without a change | 0.3 seconds |
| A changed file, and 1 MB changed within the large one | 1.7 seconds, and all is the same |
| A folder and a file deleted there | They are gone here, too |
| `rsync` asks for `/etc/` instead of the home | The program with the key sees the whole command, and refused it |
| The key, with `restrict,from="…"` before it in `authorized_keys` | Commands run. A tunnel is "administratively prohibited", and from another address nobody gets in |
| Somebody made their folder `mail` a link to a folder of root's | Read by root, that folder came along. Read by the account's user, nothing did |
| The small program reads as programs do | It failed at first: `rsync` gives it pipes that do not wait. `--blocking-io` changes that |

## Decision

### Getting to know the old server

1. **One way in: SSH as root, with a key.** Nothing else is needed: no token for WHM, no second port (Q1).
2. **The key is made on the new server**, for this one old server, and never leaves it. The console shows a line for `/root/.ssh/authorized_keys` there. With `restrict` and `from=`, the key works from the new server's address alone, and opens no tunnels. Whoever takes the line out ends it.
3. **The old server shows who it is first.** The console shows the fingerprint of its host key, and the command that shows it over there. Somebody compares them and confirms. If the key ever changes, Innkeeper connects no more, and says why.
4. **What Innkeeper runs there is a short list**, in one file of the code and in the guide: `whmapi1` with four functions that read, `cat` of two files with versions, `getent passwd`, `df`, `find` for names and sizes, `pkgacct`, `tar` for some small files of a home, `rsync` that reads, and making and removing one folder of its own. All of it runs with the lowest priority. Each command is in the journal here.
5. **It changes nothing else.** The folder of its own is where the accounts' homes are, and only root can look into it. In it are the archives without homes, which have the databases, for as long as they take to be fetched.

### What is there

6. **A list of all accounts**: name, main domain, size, package, owner, whether it is suspended, and what has become of it here. It can be searched and sorted, and brought up to date.
7. **What will make trouble is said now**, and not after a night of copying: a version of PHP that we do not have, a domain or a name that somebody has here, more space than there is, mail in another form or on another server, and accounts of resellers with what belongs to them. The rest is said by the list of each account ([ADR-0060](0060-an-account-becomes-a-project.md), decision 2), once its archive is here.
8. **Packages become plans.** For each package that is in use, Innkeeper proposes a plan with the same space, sites, domains, mailboxes and databases. cPanel knows no limits for memory and processors, so these are the usual ones. The host changes what they like, or chooses a plan that they have, once for each package. An account without a package comes without a plan, or with one that is chosen for all of them.

### Many at once

9. **Choose, and go.** The chosen accounts wait in a queue. Two at a time are fetched from one old server, or one to five. The speed can be limited, and the queue can wait: what is under way ends, and nothing new begins.
10. **Each goes the way of a single one**: archive without home, look, list, project, files, databases, mail, report. **If something has to be decided, it waits for a person, and the next one goes on.** The queue's page shows what waits, what runs, what is here and what broke off, with the reason.
11. An account begins only if there is room for it, with the server's reserve.
12. **Names and customers**: each project has the account's name. The customer is nobody, or one for all chosen ones. They can be given to customers later, together.

### Files and mail

13. **`rsync` writes the files, as the project's user in its cage.** In between is a small program of ours in the cage, which passes the bytes on to the agent. The agent holds the connection. It runs only the command that it expects for this account, whatever the program in the cage asks for.
14. **On the old server, the account's own user reads its home, and not root.** Otherwise a customer could make a folder a link to another one's home or to `/etc`, and find that in their project here. Files that the user may not read do not come along, and the report counts them.
15. **What of the home comes along** is as in ADR-0060. cPanel's own folders are not fetched at all.
16. **Mail comes with `rsync`, too**, into the image, as the project's mail user. From there it goes the way of ADR-0061. No password of a mailbox is needed.

### Again, as often as one likes

17. **Fetch what has changed**, by a click or each night by itself, until *Go live*. Files become what they are over there, also those that were deleted. Databases are loaded again if their dump is another one. Mail adds what is new. That takes minutes where the first time took a day.
18. **What was made there meanwhile comes along**: sites, databases and their users, mailboxes and addresses, jobs, keys, FTP accounts, records of the DNS, and new passwords (Q3). It goes through the same doors as the first time, with the plan's limits. What was removed there is said, and stays here until somebody removes it.
19. **From *Go live* on, no file and no database is ever fetched again.** The old server's state would overwrite what people did here. Mail may still be fetched, as it only adds.

### Safety

20. **The old server is trusted to be the host's, and its content is not.** Whoever has a site there may have taken it over. All that comes is read as hostile: lists with limits for their size and form, archives by the [reader](0018-cpanel-account-archives.md), files as the project, mail as its mail user.
21. **The key is worth as much as the old server.** It lies on the new server where only root reads it, is not in the control plane, nor in any backup, and is gone when somebody takes the old server off the list. The console then says to take the line out over there, too.
22. Owners and administrators may connect servers and bring accounts, with a passkey just before. No program can.

### Other panels

23. The agent's part has an interface: list accounts, list packages, prepare an account, send its files and its mail. cPanel is its only one for now.

## Questions

| # | Question | Options | Decided as recommended |
|---|---|---|---|
| Q1 | **How does Innkeeper get in?** | (a) SSH as root alone. (b) SSH, and a token for WHM's interface, as the plan had it. | **(a)**. `whmapi1` gives the same on the command line. (b) is a second secret, a second port that firewalls close, and a certificate that is often not in order. |
| Q2 | **How do the files come?** | (a) `rsync` for homes and mail, and `pkgacct` for the rest. (b) Whole archives by `pkgacct`. | **(a)**. (b) needs twice the space on a full server, and each time all of it. |
| Q3 | **What about things that were made there after the first copy?** | (a) They come along with the next fetch. (b) They are listed, and somebody makes them by hand. (c) The project is made anew each time. | **(a)**. Weeks pass between the first copy and the switch. With (b), a mailbox is forgotten, and its mail is lost. (c) would throw away what the staff set right here meanwhile. |
| Q4 | **What do we test against?** | (a) A made-up old server: SSH, `rsync`, and programs with the names `whmapi1` and `pkgacct` that answer as the documentation says. (b) Nothing, and wait for pilot hosts. | **(a)**. It is what [D2](../p4-plan.md#decisions) decided. What real servers do otherwise shows with the first host, on accounts of their own. |

## In pull requests

1. This design.
2. The made-up old server, and the agent's way to a real one: key, fingerprint, lists.
3. One account from there: archive, files, mail, and all of it again.
4. The control plane: old servers, packages and plans, the queue.
5. The pages.
6. What was made there meanwhile.
7. The threat note, the guide, and the checks on both systems.

## What building it showed

- **As root, a customer's link would have led us into `/etc`.** A trial with `rsync` as root on the old server brought the whole of `/etc` along, as a folder in a home was a link to it. As the account's own user, only what that user may read comes (decision 14).
- **A dump is another one each time it is made**, as its last line has the date. The agent leaves that line out when it compares.
- **`rsync` gives folders the rights of the old system.** A home came with those that cPanel gives it, with which our web servers read nothing. The agent keeps the home's own, and gives the folders of sites theirs again after each fetch.
- **Whose word counts, if both sides changed something?** Innkeeper compares the account with what it had the last time (decision 18), and not with the project. So a mailbox that somebody removed here does not come back each night, and an address that somebody changed here stays. What changed on both sides stays as it is here, and is said.
- **One thing that cannot come must not hold up the rest.** A domain that somebody else has, or a plan that is full, is said, and tried again the next time.
- **After Innkeeper came back from a backup, nothing may be fetched.** The database may be a day old, and take a project for a new one that has been live since. The nightly fetch would have overwritten what its customers did.
- **The line for `authorized_keys` names no address if ours is a private one**, and Innkeeper knows no public one: the old server would keep us out.

## Alternatives considered

- **Innkeeper's agent on the old server.** It would have to run on systems that we do not support, as root, beside cPanel.
- **`rsync` as root here, and rights set afterwards.** `rsync` had [holes through which a server writes outside of the target](https://kb.cert.org/vuls/id/952657). As the project in its cage, that is the project's own problem.
- **Copying the databases' files.** Only between the same versions, and never from MySQL 8 to MariaDB.
- **Changing over account by account during the copy.** That is the switch, with its own questions: slice 6.
