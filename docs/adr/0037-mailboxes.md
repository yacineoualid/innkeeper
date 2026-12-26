# 0037. Mailboxes

- **Status**: Proposed (decided by the owner on 2026-12-25, accepted with its merge)
- **Date**: 2026-12-25

## Context

The fifth slice of the [P2 plan](../p2-plan.md): people have mailboxes under their own domains, and what sites and apps send arrives.

What exists:

- **The programs are chosen** (D2 of the plan): Postfix and Dovecot, as both systems ship them.
- **The roles `mail-mx`, `mail-store` and `mail-out`** do nothing yet. A personal server has all of them.
- **Setup checks what mail needs** ("Email health"): whether port 25 to others is open, and whether the server's name and address match.
- **Innkeeper's own notices** go through a relay that somebody enters (ADR-0028).
- **Projects cannot send at all.** PHP's `mail()` finds no program. Projects with a plan do not reach port 25 of others (ADR-0035).
- **Domains are safe from the neighbours**, and their records can be here (ADR-0034, ADR-0036).

This slice is about mail that comes and goes. Spam is the next one, webmail the one after.

### What a trial showed

On Ubuntu 24.04 and AlmaLinux 9 ([`spikes/mail`](../../spikes/mail/README.md), [the numbers](#the-trial)):

1. **They are small.** Postfix and Dovecot need 15 MiB when nothing happens. A hundred mail programs that wait for new mail need 10 MiB more, once Dovecot lets waiting ones share a process. As it is shipped, it would be 160.
2. **Postfix can ask a small program of ours** for everything that is Innkeeper's: which domains and addresses there are, where they lead, and who may send. A new mailbox is there at once, without a new start. (Which domains there are, Postfix remembers for up to 100 seconds, so the agent tells it to look again. The browser test found that.) While that program is away, Postfix says "later", and nothing is lost.
3. **The kernel says which project a program belongs to** when it connects to the mail server on the same machine. So projects need no password to send, and cannot send as another.
4. **A full mailbox can be refused before the message is taken.** So nobody gets a report of failure for a message that they never sent.
5. **Forwarding needs a sender of our own.** Otherwise the next server sees mail for `far.example` that comes from here, and refuses it. Reports of failure still find their way back.

## Decision

### The programs

1. **Postfix and Dovecot of the system**, with its security updates. The agent installs them with the server's first mail domain, and writes all of their settings. If another mail server is there, it changes nothing and says so.
2. **`ik-mail`, a small program of ours beside them**, with a user of its own. It answers Postfix's questions, sees each message that goes out, and signs it. It reads one file that the agent writes, so mail works without the agent and the control plane.
3. **Only encrypted.** Mail programs use ports 993 (IMAP), 995 (POP3) and 465 (sending). 587 with STARTTLS is there for older ones. Nobody signs in without encryption. Between servers it is used wherever the other one can.
4. **One name for all** (Q1): the server's host name, such as `host1.example.com`, is where all domains' mail goes to, what mail programs connect to, and what the server calls itself. Its address has to lead back to it, which big providers [ask for](https://support.google.com/mail/answer/81126). The edge gets its certificate, and the agent gives it to both programs when it is renewed. A server without a host name of its own can have no mail, and the panel says what to do.

### Domains

5. **A project gets mail for a domain** under the same rules as for sites and DNS: not beside those of others, and counted by the plan.
6. **Nothing changes until the domain's `MX` record leads here.** Until then, what is sent *from* here to `anna@example.com` goes to where the domain's mail is now, and not into a new, empty mailbox. That is the usual way to lose mail while moving. Innkeeper looks every five minutes, and later every hour. A server that sees the new record before us is told "later", and comes back.
7. **The records are set where the DNS is here**, as those of sites are: `MX`, SPF, DKIM, DMARC, and those with which mail programs find their settings. One's own records come first. If there is an SPF record already, the page says what to add to it, as there can be only one. Where the DNS is elsewhere, the page shows each record, and whether it is there.
8. **DMARC begins with `p=none`**, which asks others for nothing but satisfies those that want a record. The page says how to make it stricter.

### Mailboxes and addresses

9. **Mailboxes with a size of their own**, 1 GB unless one says otherwise, at most what the plan has. `anna+shop@` arrives at `anna@`. All of a project's mail counts towards its disk space, too.
10. **Addresses that forward** to one or more others, here or elsewhere, and one mailbox or address that takes all the rest of a domain, if somebody wants that. All else is refused at the door.
11. **Passwords are made by Innkeeper** (Q2), one for each program or device, up to ten for a mailbox. Each has a name and can be taken back alone. Whoever wants to type one of their own can, from 12 characters on. They are shown once and kept as hashes.
12. **Mail is not in the project's home**, but in a folder that its programs do not reach. A broken site must not read its owner's mail, which has the new passwords of half their accounts. Each project's mail has a user ID of its own, so Dovecot's processes for one project cannot read another's either.
13. **One file for each message** (Maildir). It is what can be put back one by one, and what a backup can read while mail comes in.
14. **Mail programs find their settings** by the domain's records and by a page that the edge serves (Thunderbird and others). For iPhones and Macs there is a profile to download. Outlook [no longer looks](https://docs.directadmin.com/other-hosting-services/email/autodiscover.html) for mailboxes of this kind, so the panel shows the settings to type.

### Sending

15. **From a mailbox**: its own address and those that lead to it, nobody else's. From where somebody wrote is left out of the message, as that is often their home's address.
16. **From a site or an app**: over port 25 or 587 of the server itself, or with PHP's `mail()` and a `sendmail` in the project. No settings, no password: the kernel says who it is.
17. **What a site sends in a stranger's name is turned round** (Q3). Contact forms like to send as the visitor, `anna@gmail.com`. No big provider takes that any more. It goes out as *"Anna via example.com"* from an address of the project, with Anna in *Reply-To*. So it arrives, and an answer goes to her.
18. **Each message is signed** (DKIM) for the domain that it is from, with a key for each domain that Innkeeper makes and keeps sealed.
19. **Directly or through a relay.** Where the hoster closes port 25, or the address has a bad name, all mail goes through the relay of the settings. It goes out over IPv4 only: IPv6 addresses need a matching name even more, and few have one.
20. **At most 500 recipients an hour** for each mailbox and each project. The next slice makes that a setting, and looks closer.
21. **Failed sign-ins count for Guard** (ADR-0029), like those over SSH.

### Backups and the end

22. **Mail is in the project's backups.** One mailbox or one folder can be put back beside what is there: only messages that are missing are added.
23. **A mailbox that is removed** stays in the backups. A removed project's mail goes with it, and comes back with it.

### In the server checks

24. On both systems, with a second mail server of the test's own: mail in, out and forwarded; full, unknown and wrong addresses; what a mail program does; a contact form; a stranger who wants to send through here; a project that tries for the mail of its owner and of another; signatures checked; and a mailbox put back.

## Questions for the owner (decided as recommended, 2026-12-25)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **What name do mail programs connect to?** | (a) The server's own name, for all. (b) `mail.` of each domain. | **(a)**. There is one certificate, and one name that has to match the address. With (b) each domain needs a certificate and a record, and all of it breaks when a customer's DNS does. Mail programs find the name by themselves. For those who move from cPanel, where (b) is usual, P4 can add these names. |
| Q2 | **Who chooses the passwords?** | (a) Innkeeper makes them, one for each program, and people may type their own from 12 characters on. (b) People choose one for all. | **(a)**. Most mailboxes are broken into with a password that was used elsewhere, too. With one for each program, a lost phone is one click. |
| Q3 | **What about messages in a stranger's name?** | (a) Turn them round, with the stranger in *Reply-To*. (b) Refuse them. (c) Send them as they are. | **(a)**. With (b) the contact forms of many sites fail, though loudly. With (c) they fail without a word, as the others throw them away, and the server's good name suffers. |

## Pull requests

Each on top of the one before.

1. This design, with the trial.
2. **Mail on the server**: the contract, the store, the services, `ik-mail`, Postfix, Dovecot, the certificate, the firewall and monitoring.
3. **The section Email**: domains with their records and whether they lead here, mailboxes, addresses, passwords, and settings for mail programs.
4. **Mail from sites and apps**: `sendmail`, turned-round senders, the relay, the limit, and Guard.
5. **Backups of mail**, and one mailbox or folder put back.
6. **Threat note, guide, server checks**, and the browser test.

## Not in this slice

- **Spam**: what comes in is not looked at yet. That is slice 6, and until then the guide says so.
- **Webmail, rules for sorting, and answers while away**: slice 7.
- **Lists, shared folders, calendars and contacts.** They get a design once somebody asks.
- **Moving mailboxes from another server**: with the import from cPanel (P4). Mail programs can do it until then.
- **Mail for projects on several servers.** A project's mail is on its own server.

## Consequences

- One more program of ours is in the way of all mail. It is small and does one thing, and Postfix waits for it when it is away.
- The server's address gets a reputation, good or bad, that all projects share. Until slice 6 there is a limit, and no more.
- A server with mailboxes cannot be thrown away and made again as easily as one with sites. Backups count more than before.
- The plan's number of mailboxes is a new limit, and plans that exist have none set.

## Alternatives considered

- **Tables in files, made by the agent**, which Postfix reads. Each change needs a new start of parts of Postfix, and rules such as "`+` and then all the rest" need more tables than they are worth.
- **Rspamd from now on, for signing.** It comes with the next slice. It needs its makers' packages on AlmaLinux and a good deal more memory, and signing must not depend on whether somebody wants a spam filter.
- **Mail in the project's home**, as cPanel has it. Simple to count and to back up, and readable for every script on the site.
- **A mailbox format with fewer files** (`mdbox`). Faster with very large mailboxes, but a copy of it while mail comes in can be broken, and single messages cannot be put back.

## The trial

On 2026-12-25, with the settings in [`spikes/mail`](../../spikes/mail/README.md): Postfix 3.8.6 and Dovecot 2.3.21 on Ubuntu 24.04, Postfix 3.5.25 and Dovecot 2.3.16 on AlmaLinux 9. The same settings work on both, but for Postfix's compatibility level, and SELinux.

| | Ubuntu 24.04 | AlmaLinux 9 |
|---|---|---|
| Memory when idle | 15 MiB | 20 MiB |
| A hundred mail programs that wait | 10 MiB more | 12 MiB more |
| The same with Dovecot's own settings: a process for each connection | 160 MiB more | not measured |
| 500 messages from 5 senders at once, until they are in the mailbox | 1.9 s | 2.5 s |
| Signing in, with the encrypted connection | 10 to 20 ms | 15 to 20 ms |
| A wrong password | 1.5 to 2 s | 1.5 to 2 s |

What it showed besides:

- **A mailbox that is full** refuses at once: `552 5.2.2 This mailbox is full`. So does an address that does not exist, and a stranger who wants to send through here.
- **What is forwarded** goes through Postfix a second time, where its sender becomes `SRS0=…@host`. A report of failure to that address finds the first sender, and one with a false seal is refused. A message without a sender, which is itself such a report, must be left as it is, or it goes round until it is thrown away.
- **SELinux** refuses two things: Postfix our program's sockets, and Dovecot a folder that is not labelled as a mail store. A label and one rule are enough.
- **AlmaLinux's Dovecot** does not say anything before it has a certificate, which it makes at its first start. So the agent makes the hashes of passwords without it.
- **Waiting programs**: after a few seconds, Dovecot closes the process of a program that only waits, and one process watches for all of them. The encrypted connections stay in two processes, as `service_count = 0` has it. Dovecot's makers call that the fast way, and one process for each connection the safe one. With 1.3 MiB for each phone, only the fast one fits small servers.

Not tried: what big providers say to mail from a new address, which the exit check of P2 has; and iPhones and Outlook themselves.
