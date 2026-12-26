# 0039. Webmail

- **Status**: Proposed (decided by the owner on 2026-12-25, accepted with its merge)
- **Date**: 2026-12-26

## Context

The seventh slice of the [P2 plan](../p2-plan.md). There are mailboxes ([ADR-0037](0037-mailboxes.md)), and spam stays out of them ([ADR-0038](0038-spam-and-trust.md)). But whoever has no mail program at hand cannot read their mail, and nobody can sort it by rules, or have an answer sent while they are away.

The plan names Roundcube, which most hosts have. It is a good program with a long history of holes: its two releases of November 2026 [closed more than twenty](https://roundcube.net/news/2026/11/23/security-updates-1.6.22-and-1.7.7), and in other years it was one of the programs that states broke into. All that a stranger has to do is write to somebody who reads their mail with it. So the question of this slice is not how to install it, but **what somebody gets who breaks into it**.

### What a trial showed

With Roundcube 1.7.7 behind the edge, on Ubuntu 24.04 with PHP 8.4:

1. **It is light enough to have one for each project.** One takes about 8 MB while nobody is there, and 10 MB more for each visitor at work. The files, 26 MB, are there once. The first visitor waits 0.15 seconds, the next ones 0.01.
2. **It works without a database server**, with an SQLite file. It opens that file by itself for a mailbox that has none, so nobody has to be told of a new mailbox.
3. **Rules reach further than one thinks.** By itself, Dovecot lets everybody's rules send on what comes in, and refuse messages in a way that writes to whoever seems to have sent them. Both would go past what ADR-0037 and ADR-0038 decided. Dovecot can be told not to.
4. **One who guesses could stop it for all.** Dovecot makes everybody wait who comes from an address with wrong passwords, for up to 17 seconds, also with the right one. All webmail comes from the server's own address. So that is off, and the edge counts instead.
5. **Without more rules, its processes could speak to much of the server**: to the sockets of PostgreSQL and of the spam filter, and to each port that listens on the server itself. Nothing of that is needed.

## Decision

### Where it is

1. **`https://webmail.example.com/`, for each domain with mail.** Innkeeper makes the record by itself, as it does for `autoconfig.example.com`, and the edge gets the certificate. A site of one's own with this name comes first. People find it without a word from their host, and their browser keeps the password for their own domain.
2. **Never at the panel's address, nor at any other domain's.** A script that gets into one domain's webmail stays there.
3. If the domain's DNS is elsewhere, its page lists the record with the others. Without it there is no webmail for the domain, and the page says so.

### Who breaks in where

4. **Each project has a Roundcube of its own that runs**, from one copy of its files that only root can change: a PHP-FPM of its own, with a user of its own that has nothing else, in the sandbox that the database tools have. It starts with the first visitor and stops when nobody was there for 15 minutes. So a hole in Roundcube opens the mailboxes that are open in it at that time, of this project, and none of another customer's.
5. **It knows nothing by itself.** It signs in to Dovecot with what its visitor typed, and has no access to the mail's files, to other passwords, or to Innkeeper. Of the server's ports it reaches three: reading, sending and rules. It reaches no other server.
6. **Each mailbox has a file of its own with its settings and its contacts** (SQLite), not a table that all share. A hole in Roundcube's questions to its database finds only what the visitor has anyway. They are in the project's backups, as the rules are, come back with the mailbox, and go with it.
7. **What is not needed is off**: its installer, the plugins but for those named here, programs run by PHP, and pictures from elsewhere until one asks for them. A content security policy lets no script come from elsewhere, and none of a page's scripts fetch from there. Under which address somebody writes is `ik-mail`'s to check, as for each mail program (ADR-0037, decision 8).
8. **Innkeeper pins the release** with its sum, as with the database tools. A hole that Roundcube closes is a reason for a release of Innkeeper's.

### How one gets in

9. **With the address and a password of the mailbox**, by whoever has one. After 10 wrong tries in 5 minutes from an address, the edge answers, as with WordPress.
10. **From the panel without a password** (Q1): beside each mailbox is **Open webmail**. The agent gives the mailbox another password, which nobody sees, which works from the server itself only, and which is gone after 8 hours, or a minute after whoever opened it lost their access to the project. The browser gets a ticket for it, which is good once and for a minute. The audit log says who opened whose mailbox.

### Rules, and answers while away

11. **They are Sieve scripts in the mailbox**, edited in webmail, or by any mail program that knows ManageSieve once somebody asks for that (Q2). Dovecot runs them after Innkeeper's own, which sort out spam. What is in *Junk* gets no answer.
12. **Rules can sort, mark and delete. They cannot send a message on**: an address that leads elsewhere is made in the panel, where its sender is set right and spam is not passed on (ADR-0037, decision 10). Nor can they refuse messages, as that would write to strangers whose addresses others used.
13. **An answer while away** goes to each sender once in three days, never to lists and robots, and out through `ik-mail`, which signs it and counts it.

### In the server checks

14. On both systems: signing in and reading, writing and sending; a rule and an answer; opening from the panel, once; that one project's webmail gets at nobody else's files, passwords and sockets; and that it stops when nobody uses it.

## Questions for the owner (decided as recommended, 2026-12-25)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **Who may open a mailbox without its password?** | (a) The people of its project who may manage it, and the staff only in projects that no customer has. (b) The staff everywhere. (c) Nobody. | **(a)**. A firm has to get at the mail of somebody who is ill. The host has no business in a customer's mail, and in many countries it may not look. The audit log names whoever did. |
| Q2 | **Can mail programs change rules, too (port 4190)?** | (a) Not yet: only webmail. (b) Yes. | **(a)**. One more port that everybody reaches, for the few programs that know it. |
| Q3 | **Which webmail?** | (a) Roundcube. (b) SnappyMail. (c) One of our own. | **(a)**. SnappyMail is lighter, and has one maker and few releases. One of our own is a product for itself. |

## Pull requests

Each on top of the one before.

1. This design.
2. **Webmail**: Roundcube for each project, its address, signing in with a password and from the panel, rules and answers.
3. **Backups of rules and settings**, threat note, guide, server checks and the browser test.

## Not in this slice

- **Calendars and contacts for phones.** They get a design of their own once somebody asks.
- **Changing one's password in webmail.** Passwords are the control plane's, and whoever has only a mailbox has no way there yet.
- **One's own logo and colours.** They come with the host's own brand.

## Consequences

- Roundcube becomes something that Innkeeper has to follow closely. Its makers write to a list before they release, and the release itself is on GitHub.
- A project's webmail takes some memory while it is used, from what the project has, and none otherwise.
- Each domain with mail has one more name and one more certificate.

## Alternatives considered

- **One Roundcube for the server**, as phpMyAdmin is. Simple, and a hole in it would open the mail of all customers who are signed in.
- **In the project's own PHP**, as a site. The project's programs, such as a WordPress that was broken into, could then read everybody's passwords.
- **At the server's own name**, `https://host1.example.net/webmail`. It works without a record in each domain. But all domains would share one origin in the browser.
- **A Dovecot master password** for opening from the panel. It would open all mailboxes of all projects, and a webmail that holds it could, too.
