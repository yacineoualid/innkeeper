# 0061. Its mail

- **Status**: Proposed (accepted with its merge). The questions are decided as recommended, as the owner said for all of P4 on 2026-12-28
- **Date**: 2026-12-28

## Context

The third slice of the [P4 plan](../p4-plan.md#3-its-mail-m). An account of cPanel [becomes a project](0060-an-account-becomes-a-project.md), but its mail stays on the old server. Three things are missing:

- the mail that is in an archive;
- mailboxes of any other server, over IMAP;
- many mailboxes at once, from a list.

Mail forgives nothing. A page that is wrong for an hour is annoying. A lost message is lost, and nobody hears of it.

### What there is

- Mailboxes with Dovecot, one file for each message, and one user of the system for each project's mail ([ADR-0037](0037-mailboxes.md)). Mail for a domain is taken once its `MX` record leads here, and not before.
- Our own code that puts messages back into a mailbox from a backup. It adds those that are missing, and changes nothing that is there.
- Rules and answers while away, as Sieve scripts that webmail writes ([ADR-0039](0039-webmail.md)).

### Trials (2026-12-28)

With Dovecot 2.3.21 on Ubuntu 24.04. The old servers were another Dovecot, with 10,000 messages in eight folders, laid out as cPanel does it, and Cyrus 3.8 with 2,000.

| Tried | Result |
|---|---|
| Files of an archive put in place, with Dovecot's list of numbers (`dovecot-uidlist`) | All 10,000 messages have the same number, date and marks as before. Mail programs do not notice |
| The same without the list | Other numbers, so every mail program loads everything again |
| `doveadm sync -1 -R`, which the [documentation](https://doc.dovecot.org/2.3/admin_manual/migrating_mailboxes/) names for fetching again | 10,000 messages in 0.8 seconds, a second time in 0.3 |
| The same from Cyrus, after a message had come here and three there | **One of the three was lost, without a word.** Two different messages had the same number, and Dovecot took them for one. A full comparison did not bring it back |
| The same after messages were deleted on the old server | They were deleted here, too. An old server that is emptied would empty the mailbox here |
| `doveadm backup -R` into a folder of its own, as an ordinary user, with no server of ours running | An exact image, with numbers, dates, marks and folders. A wrong password leaves it as it was |
| The names of files after fetching | New ones. Nothing in them says which message of an archive it is |

## Decision

### From an archive

1. **For each domain whose mail was on the old server**, the project gets mail for that domain, with its mailboxes, addresses and rest. If the `MX` record leads elsewhere, such as to Google, its mail stays there, and the list says so.
2. **Mailboxes come with all of it**: folders, marks, dates, what one is subscribed to, and Dovecot's list of numbers. So mail programs do not load gigabytes again. They come in the same pass through the archive as the files, each written by the project's mail user, below its folder only.
3. **The size** is that of the old one. Where it had none, it is twice what is in it, at least the usual 1 GB, and at most what the plan has. Does it not fit, the list says so before.
4. **Passwords stay** (D6). Our mailboxes can have several, each with a name. The old one comes as *From the old server*, and the page says when it was last used. It can be taken away like any other.
5. **Forwarding** comes as addresses. On cPanel an address can have a mailbox *and* send copies on ([its documentation](https://docs.cpanel.net/cpanel/email/forwarders/): "both will receive mail"). Ours could not, and now can. What goes to a program or a file does not come along.
6. **The rest of a domain** (catch-all) comes, unless it was dropped or refused: here it is refused. If it went to the account's own mailbox, that comes as `anna@example.com`, after the account's name. It comes, too, if there are messages in it.
7. **Answers while away** become rules in the mailbox, with their text, their first and last day. They are answered once in three days here, and not each time. One without a mailbox does not come along: the list says to make one.
8. **The DKIM key comes along**, with its name, `default`. Then the record that is in the DNS stays right, wherever the DNS is, and both servers can sign.
9. **Records.** Where the DNS comes here, too, Innkeeper writes the records of the mail as for every domain. Those that led to the old server's mail are left out now. An SPF record of one's own stays: it lets the old server go on sending until everything is over.
10. **Nothing arrives here before the `MX` record leads here** (ADR-0037, decision 6). What came to the old server after the archive was made is fetched over IMAP, or in slice 6.
11. **Exim's filters are shown to a person**, as before.

### From any other server

12. **Fetch mail from another server** is beside each mailbox, for its people and for the staff: the server's name, the address there, and its password. TLS is needed, at port 993 or with STARTTLS at 143.
13. **It never writes into the mailbox itself.** Dovecot makes an exact image of the old mailbox, in a folder beside it that nobody uses. From there, our own code takes over:
    - **As long as nobody has used the mailbox here**, it becomes what the image is: with the same numbers, also with what was deleted, moved or marked there meanwhile.
    - **After that, only what is new is added**, and nothing here is changed or deleted. A message that was brought once and deleted here does not come back.
    - A mailbox that was filled from an archive counts as unused, too, until somebody uses it.
    - **New messages here get numbers that begin 10,000 further on.** The old server goes on numbering while the DNS changes, and so do we. Otherwise one number would mean two messages for a mail program that has seen both servers, and it would show the wrong one.
    - **An image is of one mailbox.** If somebody enters another one, it begins anew, and the mailbox here gets the messages of both.
14. **A message is known by what is in it**, not by a number or a name of a file. So nothing comes twice, whether it was in an archive or on the old server, and also if the old server numbers its messages anew.
15. **Both share the same files** (hard links). The image takes no space of its own.
16. **It can be repeated**, with one click, or by itself once an hour for up to 14 days. The password is kept sealed for as long, and goes when that is over. After 30 days without a fetch, the image goes, too, and so does what Innkeeper wrote down about it. A backup of the project does not have the password.
17. **Google** wants two-step sign-in and [a password for apps](https://support.google.com/accounts/answer/185833) for this. **Microsoft 365** [takes no passwords over IMAP](https://learn.microsoft.com/en-us/exchange/clients-and-mobile-in-exchange-online/deprecation-of-basic-authentication-exchange-online) any more, so nothing can be fetched from there this way. The page says so.

### Many at once

18. **A table with a mailbox in each line**: its address, and if one wants, its size, its password, and where to fetch from. It is pasted or read from a file, with commas, semicolons or tabs. One says what each column is; Innkeeper guesses it by the names or by what is in them, so tables of other panels fit, too. Before anything is made, a list shows what each line becomes, and what is wrong with it. Passwords that Innkeeper makes can be saved once as a table.

### Safety

19. **Whatever an old server says is hostile.** Dovecot's part runs as the project's mail user, in a sandbox without a network. A small program of ours is beside it in there, and gives it one connection: it speaks TLS, checks the certificate, and passes the bytes on. The connection itself is opened by the agent, outside, which decides where it may lead.
20. **Only to addresses that are public**, and only to the ports 993 and 143. Otherwise a customer could look around in the host's own network. The address is looked up once, and that one is connected to.
21. **The password** is in no command line and in no log. It goes into the sandbox by its standard input, and is only in a file in there, for as long as it runs.
22. **Limits**: two fetches at a time on a server, one for each project, twelve hours for each. A mailbox that is full takes no more, and says so.
23. **The list of numbers from an archive** is read by Dovecot as the project's mail user, like the messages. It cannot name files outside of its folder.
24. The staff and those who may manage the project's mail can do this. No key of a program can.

## Questions

| # | Question | Options | Decided as recommended |
|---|---|---|---|
| Q1 | **What does a second fetch do with a mailbox that is used here already?** | (a) Add only what is new. (b) Make it like the old one again. | **(a)**. With (b), a message that was answered here would vanish. |
| Q2 | **What fetches?** | (a) Dovecot, into an image of its own, and our code from there. (b) Dovecot, straight into the mailbox, as its documentation has it. (c) A program of our own that speaks IMAP. | **(a)**. (b) lost a message in the trial. (c) would have to learn all that Dovecot knows about bad servers. |
| Q3 | **May people fetch by themselves?** | (a) Yes, whoever may manage the project's mail. (b) Only the staff. | **(a)**. They know the password, and the host should not. |

## What building it showed

On 2026-12-28, the code of decisions 13 to 22 ran on Ubuntu 24.04 (Dovecot 2.3.21) and AlmaLinux 9 (2.3.16, without SELinux), against a Dovecot with cPanel's names for folders, and on Ubuntu also against Cyrus 3.8.

- 10,000 messages came in one to two seconds over the loopback, and were in the mailbox within another. Each had the same folder, number, marks, date, size and subject as on the old server. So it was after changes there. Fetching again takes less than a second.
- Dovecot leaves the file with the numbers at *next: 1*, and has the real one in its index, which does not come along. So *10,000 further on* goes by the highest number in the file.
- Dovecot expands `%` in the setting for the user name, and not in the one for the password. A trial with a password of odd characters showed it.
- systemd starts nothing as a user without a name, as projects' mail users are. So our program in the sandbox begins as root with no right but that of becoming this user, and does so before it reads anything.

## In pull requests

1. This design.
2. Addresses beside mailboxes, and the mail of an archive.
3. When a password was last used.
4. Fetching over IMAP: the agent's side.
5. Fetching in the panel, and mailboxes from a list.
6. The threat note, the guide, and the checks on both systems, with a second mail server that is not Dovecot (on Ubuntu; AlmaLinux 9 has the Dovecot only).

## Alternatives considered

- **imapsync**, a program in Perl that many use for this. It would bring another language with its modules to each server, for what Dovecot does already.
- **Fetching with the password of the old server's master user**, for all mailboxes at once. cPanel has none that a host could use.
- **Keeping the numbers when both sides have changed.** IMAP cannot do that: a number names one message for good.
