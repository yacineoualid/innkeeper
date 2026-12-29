# Threat note: mail

This note covers mailboxes and mail under the projects' own domains ([ADR-0037](../adr/0037-mailboxes.md)):
- domains, mailboxes, passwords and addresses (`internal/hosting/mail.go`, `mailsync.go`, `internal/hosting/post`);
- the records that mail needs, and the settings for mail programs (`mailrecords.go`, `internal/edge/mailsettings.go`);
- Postfix and Dovecot on the servers (`internal/agent/mailserver`, `internal/agent/mail.go`), and `ik-mail`, which stands beside Postfix (`internal/maild`);
- webmail ([ADR-0039](../adr/0039-webmail.md)): Roundcube for each project (`internal/agent/webmail`, `internal/agent/webstack/webmail.go`), and opening a mailbox from the panel (`internal/hosting/mailopen.go`, `internal/agent/mailserver/opened.go`);
- what sites and apps send (`cmd/ik-sendmail`), the relay, and mail in the backups (`internal/agent/restoremail.go`).

Spam is looked for ([ADR-0038](../adr/0038-spam-and-trust.md)), harmful files are not yet.

It is listed for the external security audit.

## Assets

- **What is in the mailboxes.** It opens other doors, too: who reads somebody's mail gets new passwords for everything that is bound to that address.
- **The names in which mail goes out.** Others believe the server that signs for a domain.
- **The good name of the server's address**, which all projects share. It is lost within an hour of spam, and comes back after weeks.
- **Passwords of mailboxes, and the keys that sign.**

Who attacks: the internet, on five open ports; somebody with the password of one mailbox; a program of a project, such as a WordPress that was broken into; a customer who wants the mail of another's domain; and whoever writes to a mailbox here.

## Threats and mitigations

### Whose mail

| Threat | Mitigation | Test |
|---|---|---|
| A customer adds a domain whose mail is somebody else's, and waits | Nothing comes in for a domain until its `MX` record leads here, as Innkeeper finds out itself. The name must not belong to another project here, under one lock with sites and zones | `TestMail`, `TestWhereMailLeads` |
| Mail that is sent from here to such a domain stays here, and somebody reads it | It goes to where the domain's `MX` record leads. Only a domain whose mail comes here gets it directly | `TestMail`; `post.sh post-early` |
| Somebody reads or changes another project's mailboxes, or puts another's mail back from a backup | Domains and mailboxes belong to a project, as all do. A restore names its mailbox by address, within the project | `TestStrangers`, `TestRestoreMailbox` |
| A customer's staff, or the host's, reads mail in the panel | The panel shows sizes and counts, and never a message. An administrator of the server can read all files, as on every server | – |
| A mail program opens the mailbox of somebody else by the name of a folder | Folders cannot lead out of the mailbox, and each project's mail belongs to a user of its own | `post.sh post-attacks` |

### Passwords

| Threat | Mitigation | Test |
|---|---|---|
| Passwords are guessed | Innkeeper makes them, with 99 random bits. One's own has at least 12 characters. A wrong one takes two seconds, and 30 within ten minutes ban the address on all servers ([Guard](threat-note-monitoring.md)). Many addresses that try a few each stay below that | `TestPasswords`, `TestMailSignIns`; `post.sh post-guess` |
| Lines in the log get somebody else banned | What strangers put into a user name counts for nothing: only the address that Postfix and Dovecot write themselves. Only lines of their own units are read | `TestReadMailSignIns` |
| A password is read on the way | Nobody can sign in without encryption. IMAP and POP3 are open only encrypted from the first byte, with TLS 1.2 or newer | `post.sh post-programs` |
| Passwords are read from the server or a backup | They are kept as bcrypt hashes. The files with these are root's and Dovecot's | `TestStore`; `post.sh post-projects` |
| A phone is lost | Each program can have a password of its own, and one click takes it back. Who is signed in with it is signed out | `TestMail`; `post.sh post-away` |

### What goes out

| Threat | Mitigation | Test |
|---|---|---|
| Strangers send through here (an open relay) | Only what runs on the server and who signed in can. Everyone else can write to the mailboxes here, and to no one else | `TestFilter`; `post.sh post-in` |
| Somebody with a password writes as the boss | One can write as one's mailbox, and as addresses that lead to it. This is so for the envelope and for `From`, also if there are several | `TestMay`, `TestFilter`; `post.sh post-programs` |
| A project writes in another project's name | The kernel says which user has the connection. Another's address is turned into one of the project's own domains, and only these are signed | `TestOf`, `TestFilter`; `post.sh post-projects` |
| A site that was broken into sends spam | So many recipients an hour for each project and each mailbox, as the plan has it. Whoever writes to many who are not there, or sends much that looks like spam, is stopped at once ([ADR-0038](../adr/0038-spam-and-trust.md)). Port 25 of other servers is closed to projects in the plans that Innkeeper makes, so there is no way round | `TestLimit`, `TestStopsWhoWritesToNobody`, `TestStopsWhoSendsSpam`; `post.sh post-spammer`, `share.sh share-mail` |
| Somebody writes a false report, so that a domain's owner has their own mail refused, or lets fakes in | A report counts only if its sender proves who they are (DKIM, SPF or DMARC), and the page names them. It is read by `ik-mail`, which runs as a user of its own without the network: at most 16 MB once unpacked, with a time and a domain that fit, 100 a day and 600 in all for a domain. The agent takes nothing in the files for granted | `TestRead`, `TestStore`, `TestReports`, `TestReadMailReports`; `post.sh post-reports` |
| **Fetching from another server** ([ADR-0061](../adr/0061-its-mail.md)): that server attacks Dovecot with what it says | The Dovecot that fetches runs in a sandbox of its own as the project's mail user: without a network, without rights, and with nothing of the server in view but programs and one folder for the image. The mail server itself never talks to it | `internal/agent/mailfetch`, trial on both systems |
| What was fetched has links to other mailboxes or files | An image with anything but files and folders is not used at all. All work happens below the project's folder (`os.Root`), and no link is followed | `TestBringHostile` |
| Somebody looks around in the host's network by fetching | The agent connects, not the sandbox: only to ports 993 and 143, only to addresses on the internet, and not to the server itself. The name is looked up once | `TestWhereItLeads` |
| Somebody between the servers reads along | TLS 1.2 or newer, and a certificate that fits the name. Without encryption, no password is sent. With STARTTLS, nothing counts that was said before it | `TestFetch`, `TestFetchFails` |
| The password for the old server leaks | It reaches the sandbox by its standard input. No file outside, no command line and no message has it. The control plane keeps it sealed for 14 days at most, and gives it to nobody but the server. It is not in the project's backup | `TestFetchFails`, `TestDoveadm`, `TestFetchMail`, `fetch.sh` |
| A program with a key fetches somebody's mail, or makes mailboxes from a list | Neither is open to programs: only to people who may manage the project. A method is open to programs only if its contract says so | `internal/corecmd/programs_test.go` |
| Fetching keeps the server busy | Two at a time, one for each project, 12 hours at most, with lower priority and 1 GB of memory | `TestFetches` |
| The old server loses all mail, and the mailbox here with it | An empty old mailbox changes nothing here. Once somebody uses the mailbox, nothing in it is changed or deleted at all | `TestBring` |
| The panel shows when somebody reads their mail | It says on which day each password was last used, so that one can take back what nobody needs. The server keeps no time, no address and no count, and the day only as long as the password | `TestUsedPasswords` |
| Somebody learned a mailbox's password | More than 20 networks within an hour stop the mailbox. It sends again only once all its old passwords are gone | `TestStopsWhoseOthersKnowThePassword`, `TestLetSendAgain` |
| A project uses the server's own `sendmail`, which knows no projects | Postfix takes nothing there from anybody but root. In the cage, Innkeeper's program is in its place | `post.sh post-projects` |
| A project comes in by the door for forwarded mail, which is not looked at | `ik-mail` lets nobody in there but Postfix itself, by the user of the connection | `TestFilter`; `post.sh post-projects` |
| One message hides another one, which then seems to come from here (SMTP smuggling) | Postfix refuses lines that do not end as they must | `post.sh post-attacks` |
| Reports of failure are used to write to strangers, or go round for ever | Senders of forwarded mail have a seal and a date. One with a false seal is refused, and a report about a report is not made | `TestSeal`; `post.sh post-forward` |
| `ik-mail` does not run, and mail goes out unseen | Postfix then says "later" to everybody, and nothing is lost | `TestWhatPostfixRefuses`; `post.sh post-attacks` |
| Somebody learns where a sender lives | The address from which somebody signed in sends is left out of the message | `post.sh post-signed` |
| The relay's password goes to somebody else, or is read | It goes only over an encrypted connection to a server whose certificate has the relay's name. On the server, only root reads it, and it is in no log | `TestEnsure`; `post.sh post-relay` |

### On the server

| Threat | Mitigation | Test |
|---|---|---|
| A project's program reads the mail of its own project, such as after a break-in through a plugin | Mail belongs to another user than the project's programs, outside the home | `post.sh post-projects` |
| It gets at the mail server's sockets, queue, keys or tables, and so puts mail into a mailbox past the filter | All are closed to it, also those that Dovecot leaves open to every program of a server, and the list of who writes to whom | `post.sh post-attacks`, `post-projects` |
| It takes one of the ports | Ports below 1024 are root's | – |
| Somebody fills the disk with mail | Each mailbox has a size, a message at most 50 MB, and all of a project's mail counts towards its disk space | `post.sh post-full` |
| Somebody finds out who has a mailbox here | `VRFY` and `EXPN` are off. Whoever tries to write to an address hears whether it is there, as with every mail server | `post.sh post-attacks` |
| Postfix or Dovecot has a hole | Postfix's programs run as a user of its own, on Ubuntu in a folder that has nothing else. A mailbox's programs run as the user of the project's mail. Updates come with the system's | – (operational) |
| `ik-mail` has a hole: it reads what strangers write | It runs as a user of its own, locked in by systemd, without the network. It has the keys that sign, and no passwords and no mail | `packaging/systemd/innkeeper-mail.service` |
| The user of a project's mail puts links in the way of a restore | The agent works below that project's mail folder only, and never outside it, wherever a link leads | `TestReturnStaysInTheProjectsMail` |

### Webmail

Roundcube shows what strangers write, in the browser of whoever reads it, and has had holes in most years. So this takes one for granted: somebody runs code in it.

| Threat | Mitigation | Test |
|---|---|---|
| Code in one customer's webmail reads the mail of another | Each project has one of its own that runs, as a user of its own. It has the passwords of those who are signed in to it, and nobody else's | `TestSyncWebmail`; `post.sh post-webmail` |
| It reads mail past Dovecot, passwords, or a project's files | Of the server's files it sees its own code, which it cannot change, and its project's settings. The mail's files, the homes, and Innkeeper's and Dovecot's settings are not there for it | `post.sh post-webmail` |
| It attacks the server's other programs, or sends spam past the filter | It reaches three ports of the server, for reading, sending and rules, and no other server. It sees no sockets but the journal's. What it sends goes through `ik-mail`, which counts it for the mailbox | `TestOutboundRules`, `TestWebmail`; `post.sh post-webmail` |
| A program of the project does what webmail can | The user of a project's webmail is another than the project's. Its files and its socket are closed to the project | `post.sh post-projects` |
| A message has a script, which reads what else is in the mailbox | Roundcube takes scripts out. If one gets through, the policy of the page lets it load nothing from elsewhere and fetch nothing there. It still acts as the reader, and could hide what it learned in the address of a picture | – (Roundcube's own tests) |
| Pictures in a message tell its sender that it was read | They are loaded only once somebody asks | – |
| A script in one domain's webmail gets at another's, or at the panel | Each domain has its own address, and so its own cookies | `TestSyncWebmail` |
| Passwords are guessed | The edge answers after 10 tries in 5 minutes from an address. Roundcube takes a password only in the form that the edge counts. Dovecot sees only the server's own address there, so it makes nobody wait for another's wrong passwords, and Guard bans nobody. The doors of webmail are closed to the projects' programs | `TestWebmailSignIns`; `post.sh post-webmail` |
| Somebody opens a mailbox from the panel who should not | It takes the right to manage the project. The staff can do it only where there is no customer. It is in the audit log | `TestOpenMailbox`, `TestStrangers` |
| Such an opening is used again, or stays open | The ticket is good once, for a minute. The password behind it is known to nobody, works from the server itself only, and is gone after 8 hours, or a minute after whoever opened it lost their access | `TestTickets`, `TestWebmail` (`mailserver`), `TestOpenMailbox`; the browser test |
| Somebody signs a victim in to a mailbox of their own, to read what they write there | A ticket works only for whoever sends it from the address after `#`, and what was open before is closed. Who is signed in is on each page | – |
| Rules send everything on to a thief who knew the password for a minute | Rules cannot send messages on, nor refuse them. Dovecot says no, whoever wrote the rule | `post.sh post-webmail` |
| Answers while away go round for ever, or to whoever a spammer names | One in three days for each sender, none to lists and robots, and none for what is in Junk. They have no sender, so that nothing answers them | `post.sh post-webmail` |
| Holes stay open | Roundcube is pinned with its sum, and its makers' notices are followed. A fix is a release of Innkeeper's, which the console offers | `TestDownloadPinned` |

### Settings for mail programs

| Threat | Mitigation | Test |
|---|---|---|
| Somebody makes a page at `autoconfig.` of a domain that is another's | The edge answers there itself, for domains with mail here alone, and knows nothing of who has a mailbox | `TestMailRoutes`; `post.sh post-settings` |
| Text in an address of such a page runs in the browser, or gets into a profile | It is an email address of that domain, or nothing, and is written as text | `TestServeMail` (edge) |

## Known gaps (accepted for now)

- **Harmful files** are refused by their names and by what the filter knows of them. A scanner is slice 9.
- **No second step at sign-in**: mail programs know only passwords, and webmail takes the same ones.
- **Whoever breaks into a project's webmail** can read the mail of that project's people who sign in from then on, until it is mended.
- **All projects share one address** to send from. One that is on a blocklist holds up the mail of all.
- **Mail is not encrypted on the disk**, nor from server to server if the other one cannot. Backups are.
- **MTA-STS and DANE** are not used when sending: somebody on the way who can change connections can have a message sent in the open.
- **Outlook's own search for settings** (`autodiscover`) is not answered. People enter them by hand.
- **The external audit has not been.** It comes before 1.0.
