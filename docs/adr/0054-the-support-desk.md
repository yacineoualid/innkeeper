# 0054. The support desk

- **Status**: Proposed (accepted with its merge). The questions are decided as recommended, as the owner said for all of P3 on 2026-12-26
- **Date**: 2026-12-28

## Context

A customer who needs help writes an email to the host today, if they know the address. The host then looks for who that is, which project they mean, and whether something is wrong with it, each in another place of the console. This slice of [P3](../p3-plan.md#10-the-support-desk-l) brings both together: a **ticket** has the question, the answers, and beside them what Innkeeper knows about whoever asks.

It is a small desk of our own (D8 of the plan). What large teams need, such as targets for the time to answer, is not in it.

### What others do

- **WHMCS** has departments, each with a mailbox of its own, that it [fetches from](https://docs.whmcs.com/support/email-importing). There are priorities, statuses, notes, saved answers, merging, and copies to others. What it knows of the customer stands on another page.
- **Zendesk, osTicket and others** are programs for support alone. They know nothing about hosting. A host has to connect them.

### What went wrong with others

A support desk takes what strangers write, and shows it to the staff, who may do a lot. Four cases of the last years show where that breaks:

| | What happened | What we take from it |
|---|---|---|
| [osTicket, December 2026](https://www.csoonline.com/article/4257936/one-email-could-plant-a-rogue-osticket-admin-and-the-patch-wont-evict-it.html) | One email was enough to become an administrator. The name of somebody in its **Cc** line had a script in it, which ran as soon as one of the staff looked at the ticket | Everything that comes in is text, names too, and is shown as text |
| [Zendesk, 2024](https://gist.github.com/hackermondev/68ec8ed145fcee49d2f5e2b9d2cf2e52) | Somebody wrote in a customer's name, with themselves in Cc. From then on they read the whole ticket. The address for answers had the ticket's number in it, and those were counted up | Cc adds nobody. Nothing that one can guess leads to a ticket |
| [The "ticket trick", 2017](https://medium.com/intigriti/how-i-hacked-hundreds-of-companies-through-the-helpdesk-b7680ddc2d4c) | Somebody signed up elsewhere with the support address of a firm, and read the link to confirm it in their own ticket | A ticket that came by email is in nobody's panel, unless it is sure who wrote it |
| [Zendesk, January 2026](https://www.malwarebytes.com/blog/news/2026/01/spammers-abuse-zendesk-to-flood-inboxes-with-legitimate-looking-emails-but-why) | Tickets were made in the names of strangers, by the hundred. Each stranger got a confirmation, from a firm that spam filters trust | Nobody gets an automatic answer, unless it is sure that they wrote |

### What the rules want

- **A way to reach the host at which not only a program answers**: [Article 12](https://www.springlex.eu/en/packages/dsa/dsa-regulation/article-12/) of the EU's Digital Services Act, for every host. It is on the page for [reports](0052-strangers.md) already.
- **Automatic answers** have [rules of their own](https://www.rfc-editor.org/rfc/rfc3834.html): none to an email that is automatic itself, or that has no sender to go back to, and each says that it is one.
- **What people write is their data.** It is not kept for longer than needed, they get a copy, and it goes with their account.

### Which mailboxes a program can read

With a name and a password, a program still gets at most mailboxes of hosters, and at those of Innkeeper. Google wants an [app password](https://support.google.com/accounts/answer/185833), which firms can turn off for their people. Microsoft takes [no password any more](https://learn.microsoft.com/en-us/exchange/clients-and-mobile-in-exchange-online/deprecation-of-basic-authentication-exchange-online), but a sign-in for which each host would have to register Innkeeper there first. A mailbox at either can pass its emails on to one that can be read.

## Decision

### Asking for help

1. **The panel has a section *Help***: what one has asked, and **Ask for help**. A question has a subject, a text, files, and what it is about: a project, a domain or a bill, chosen from a list. All of a customer's people can ask. So can a guest of one project, about that one. It is there as soon as a host has customers, and can be turned off.
2. **Three subjects** instead of departments: *Something does not work*, *Bills and contracts*, *Something else*. The staff choose which of them they get emails about.
3. **What we know already stands right there.** If a site of the chosen project is down, or its last backup failed, the page says so with the time, and that the host knows. Many then need not ask.
4. **Whoever asked reads the ticket, and so do the owners of the customer** (Q5). Others of the customer's people do not: some questions are about bills, or about people.
5. **Something secret has a field of its own**, such as a password of another hoster for a move. It is sealed. The staff see it with a click, which is in the audit log, and it is erased when the ticket is closed. The field for the text says that no password belongs there.
6. **Three states**: it waits for us, it waits for you, it is closed. Whoever asked can close it, and so can the staff. If nobody answers for 14 days, it closes by itself, and an answer opens it again. A month after it was closed, an answer becomes a new ticket that knows the old one.
7. **Did that help?** When it is closed, the panel asks, with *Yes* and *No* and a line of text. That is not asked again.
8. **Whoever has no account writes an email.** The address stands in the shop. There is no form for strangers: it would send emails to whoever somebody enters.

### By email

9. **Innkeeper fetches from a mailbox** that the host names, once a minute, with POP3 and TLS (Q1). It can be one on this server or anywhere else. Several are possible, each for one of the three subjects. Settings has the address, the server and the password, which is sealed.
10. **It is tried out when it is entered.** Innkeeper sends an email to the address through its relay, and waits for it to arrive. That shows in a minute whether both ways work.
11. **Emails stay in the mailbox for 30 days**, and are deleted there afterwards. Each is taken in once. So nothing is lost when Innkeeper is put back from a backup: what came since is fetched again.
12. **Who wrote it is checked, and not believed** (Q2). The address in *From* is easy to make up. Innkeeper checks the signature (DKIM) with which most providers sign, and whether it is that of the sender's own domain. Only then is it sure. Then a ticket belongs to the customer whose confirmed address that is, and is in their panel. Otherwise it stands in the staff's list with *We do not know whether this is from them*, is in nobody's panel, and they can say whose it is.
13. **To which ticket it belongs** follows from the email that it answers: each that we send has a long random name of its ticket in it, where mail programs repeat it in an answer. The number in the subject counts only together with the address of somebody who takes part. What fits neither is a new ticket. If the name fits, but somebody else wrote, the staff see it, and the customer does not.
14. **Cc adds nobody**, and *Reply-To* is not looked at. Answers go to those who take part, at the address that they wrote from. The staff can add somebody by hand.
15. **Only text is kept.** From an email in HTML, Innkeeper takes the words, and writes the real address behind each link. There are no pictures from elsewhere, which would tell the sender that somebody reads. What is quoted from before is folded away. The whole email can be downloaded as a file, for whoever looks into something odd.
16. **Automatic emails get no answer**, and make no ticket if they answer one of ours. Whoever writes a first time gets a short confirmation with the number, if it is sure who they are, and once a day at most. More than 20 emails an hour from one address are kept back, and the list says so.
17. **Spam** that the mailbox's own server has marked stands aside, for 30 days. The staff can refuse an address or a whole domain from then on.
18. **Answers go out through the relay**, in full, with the host's name as the sender and the support address for the answer. So people can do all of it by email, and never sign in.

### Files

19. **Up to ten with each message, of 10 MB each and 25 MB together.** Programs, scripts, disk images and web pages (such as `.exe`, `.js`, `.iso`, `.html`, `.svg`) are not taken, also not inside of a ZIP archive, and the ticket says what was left out. Office files with macros neither.
20. **They are looked at first.** If the server has the [scanner for harmful files](0041-harmful-files-and-advice.md), each goes through it before anybody can have it. Without it, the page says that nobody has looked.
21. **Nothing is opened in the panel, but pictures.** A JPEG, PNG, GIF or WebP is drawn anew by Innkeeper, in a size for reading, so what was hidden in it is gone. All else can only be saved, and the browser is told not to run it.
22. **They are in Innkeeper's database** (Q3), so they are in its backups and come back with them. Half a year after a ticket is closed, its files are deleted.

### For the staff

23. **One list.** First what waits for the host, longest first. Before all of that stand tickets of customers whose site is down at this moment: Innkeeper sees that by itself. So nobody has to say how urgent they are, and nobody can say it falsely. The staff can put one on top, too.
24. **Who takes it.** *Take it*, or give it to somebody. If somebody else has begun an answer, the page says who and when. An answer that is not sent yet is kept, for each of the staff.
25. **Notes** are seen by the staff alone. They have a colour, a button and a place of their own, so that nobody sends one by accident.
26. **Answers that one writes often** are saved with a name and a language. They can have the customer's name, the ticket's number and the project in them.
27. **What belongs together.** Two tickets of one customer become one. The same answer can go to several at once, such as after a server was away: each gets it as their own.
28. **Beside the ticket** stands what Innkeeper knows: whose it is, since when, and their other tickets; their projects with their plan; what failed there in the last day, such as a site that was down, a backup, a job or mail that was stopped; their domains; and whether something is suspended or a bill is late. Each leads to its page. Sums are only for those who may see bills (Q4).
29. **Looking at the panel as they see it** is one click, with the ticket as the reason. It is the [same look](0034-customers.md) as before: it changes nothing, and the customer reads that it was.
30. **Somebody phoned?** The staff can write a ticket for a customer, who gets it by email and in the panel.
31. **Two permissions**: to read tickets, and to answer them. Owners, system administrators, billing and support have both. Auditors have neither.
32. **Emails to the staff** as each chooses: new tickets by subject, and answers in those that one has taken. The console's menu shows how many wait.

### What is kept

33. **Closed tickets are deleted after two years** (Q6). The host chooses between one and ten.
34. **They belong to the customer's data**: they are in *Download my data*, and go when the customer goes. If somebody deletes their account and the customer stays, their name goes, and what they wrote stays with the owners. Notes of the staff are in no download.
35. **The audit log** says who read something secret, joined or deleted tickets, and changed the mailbox. It has no word of what people wrote.
36. **The time until the first answer**, and whether it helped, are kept without names, for the numbers of the last slice.

## Questions for the owner (decided as recommended, 2026-12-28)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **How do emails come in?** | (a) POP3, from any mailbox. (b) IMAP, from any mailbox. (c) Straight from the mail server on this machine. | **(a)**. It is made for fetching. It is some ten commands, and Go's own library has what one needs for it. IMAP can do much more, and needs a large library that reads what a stranger's server sends. (c) helps only those whose mail is here, and those can use (a), too. |
| Q2 | **And if somebody writes without a signature?** | (a) The ticket is there, with a warning, and in nobody's panel. (b) It is refused. (c) It counts as theirs. | **(a)**. Some firms still do not sign. With (b), they hear nothing, or the wrong person does. (c) is how Zendesk was broken into. |
| Q3 | **Where are the files?** | (a) In the database, deleted half a year after the ticket is closed. (b) In a folder of the control plane. | **(a)**. A backup has them without another step, and they are never there without their ticket. It costs space: with 500 tickets a month and one screenshot each, about 1 GB in half a year. |
| Q4 | **What does the support see of money?** | (a) That a bill is late, or something is suspended for it. (b) All bills. (c) Nothing. | **(a)**. Half of the questions why a site is gone have this answer. What a customer pays is for those who do the billing, as [before](0045-products-prices-and-the-seller.md). |
| Q5 | **Who of a customer's people reads a ticket?** | (a) Whoever asked, and the owners. (b) All. (c) Only whoever asked. | **(a)**. With (b), a member reads what the owner writes about their bill, or about that member. With (c), nobody goes on when somebody is ill. |
| Q6 | **How long are tickets kept?** | (a) Two years after they are closed, and the host can change that. (b) For ever. | **(a)**. For ever is not allowed for data of people. Two years are enough to see that something comes back, and most claims are raised by then. |

## How

- `internal/support` has the tickets and the desk, with the contract `innkeeper.support.v1`: one service for customers, one for the staff.
- `internal/support/mailbox` fetches: a small POP3 client on Go's `net/textproto`, and the reading of an email. That has limits for everything: 25 MB, 10 levels, 100 parts. It takes text out of HTML with `golang.org/x/net/html`, and other character sets with `golang.org/x/text`. Both are there already, and so is `emersion/go-msgauth` for signatures.
- **Reading an email is the part that strangers reach.** So it has tests with odd and hostile emails, and is fuzzed.
- Tables: `tickets`, `ticket_messages` (also notes, and what is secret), `ticket_people`, `ticket_files`, `ticket_drafts`, `saved_answers`, `support_mailboxes`, `support_emails` (which were taken in) and `support_refused`.
- Emails leave with the words of the customer's language, English or German, as all others.
- The search is PostgreSQL's own, over subjects and texts.

## Pull requests

1. This design.
2. **Tickets**: asking, answering, notes, states, who takes it, emails to both sides. What the control plane does.
3. **The pages for that**, in the panel and the console.
4. **By email**: the mailbox, reading, who it is from, where it belongs, what is refused.
5. **Files, and something secret.**
6. **Beside the ticket**: what is known, looking as the customer, saved answers, joining, one answer for many.
7. Threat note, guide, browser test, server checks.

## Not in this slice

- **Targets for the time to answer**, turns between people, live chat, messages to phones, fields of one's own: P7.
- **Pages with answers, announcements, a status page**: slice 11. **Help from an AI**: slice 12.
- **Signing in at Google or Microsoft** for their mailboxes.
- **Splitting a ticket** into two. A new one is quickly written.
- **Tickets of a reseller's customers**: with resellers, in P4.

## Consequences

- The host has one place for questions, and the answer often stands beside them.
- From now on, strangers' emails are read by the control plane, which holds everything. Most of the care in this slice goes there.
- The database grows with files. Its page in Settings will have to show by how much.
- A host with a desk elsewhere does not have to use ours: without a mailbox, and with *Help* turned off, nothing of it is seen.

## Alternatives considered

- **A connection to Zammad, FreeScout or Zendesk.** Then the customer has two panels, the host two programs, and what Innkeeper knows has to be sent to the other one. For a team that has one already, webhooks come in slice 13.
- **An address for each ticket**, such as `support+K7Q2@…`. It would be sure without looking at the email's names, but many providers do not take such addresses, and whoever sees one can write into the ticket.
- **Trusting the note of the mailbox's server** about who wrote an email (`Authentication-Results`). Each server writes it in its own way, and one that writes none passes on what the sender has put there. Checking the signature ourselves works the same everywhere.
- **Showing emails as they look**, in a frame without scripts. It is nicer for newsletters, and support is not about those.
