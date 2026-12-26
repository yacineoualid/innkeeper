# 0038. Spam and trust

- **Status**: Proposed (decided by the owner on 2026-12-25, accepted with its merge)
- **Date**: 2026-12-26

## Context

The sixth slice of the [P2 plan](../p2-plan.md). Mail comes and goes ([ADR-0037](0037-mailboxes.md)), but nobody looks at what comes in, and all that keeps a broken site from sending spam is a limit of 500 recipients an hour.

There are two sides to it:

- **What comes in.** Without a filter, a mailbox of some age is of no use. Most of all mail on the internet is spam.
- **What goes out.** All projects share the server's address. Providers count what their people call spam: Google asks senders to [stay below 0.1 percent and never reach 0.3](https://support.google.com/a/answer/14229414?hl=en). One site that is broken into can have everybody's mail refused for weeks.

`ik-mail` already sees every message, coming and going, before Postfix takes it (ADR-0037, decision 2).

### What a trial showed

With Rspamd 4.3 on Ubuntu 24.04 and AlmaLinux 9 ([`spikes/spam`](../../spikes/spam/README.md), [the numbers](#the-trial)):

1. **It needs about 125 MiB**, with one process that does all the work and a small Redis for what it learned. That is six times what Postfix and Dovecot need, and less than one busy WordPress.
2. **It is fast.** 4 ms for a message, besides what it asks the DNS. One process looks at 250 messages a second.
3. **It learns well, but only from 200 messages of each kind on.** After 600 of each, it knew 286 of 300 spam messages that it had never seen, and called one of 300 good ones spam.
4. **It waits for the DNS.** Where nobody answered, each message took 8 seconds.

## Decision

### What comes in

1. **Rspamd looks at all mail that comes in**, from its makers' packages, as those of Ubuntu are years behind. `ik-mail` asks it over a socket and decides. So there is one place that knows what becomes of a message, and Rspamd's own settings stay small.
2. **It asks a resolver of its own**, Unbound from the system, on the server alone. Lists of known senders of spam do not answer those who ask through a big public resolver: Spamhaus [says so](https://www.spamhaus.org/resource-hub/dnsbl/using-our-public-mirrors-check-your-return-codes-now/). They also want the server's address to lead back to its name, which mail needs anyway. Where the network lets nobody ask the DNS directly, Rspamd asks the system's resolver.
   **Nothing goes to Rspamd's makers.** They run a store of others' spam and lists of their own. These are [free only for non-commercial use](https://docs.rspamd.com/other/usage_policy/) and below 5,000 questions a day, and they want to be asked before Rspamd is built into something. So Innkeeper turns all of them off. The owner can write to them, and they can be turned on later.
3. **Three things can become of a message.** Clear spam is refused, and whoever sent it hears that. What looks like spam goes into the mailbox's folder *Junk*. All else goes to the inbox. Nothing is thrown away without a word. A message with a program as an attachment is refused as well, as the big providers do.
4. **Each mailbox chooses how strict that is**: careful, normal, strict, or not at all. And it can name senders and domains that always come in, or never. One that always comes in must be proven by its signature or SPF, as anybody can write a name.
5. **Nobody is made to wait** (Q1). *Greylisting*, telling unknown senders to come again, keeps some spam away, and holds up every sign-in code by minutes.
6. **It learns from what people do.** A message that somebody moves into *Junk* is spam, and one that they take out is good. A mailbox can teach 50 messages a day, so that nobody spoils it for the others. What it learned stays on the server and is not in the texts: words are kept as numbers. Dovecot brings the message to a socket of `ik-mail`'s, where the kernel says whose mailbox it is.
7. **Addresses that lead to others pass no spam on.** What would go into *Junk* is refused there. To the next provider, it would come from us. Reports of failure are passed on all the same, as they often have the spam in them that they are about.
8. ***Junk* is emptied after 30 days.**
9. **If Rspamd does not answer within ten seconds, mail comes in unlooked at.** A full inbox is better than lost mail. The console says so after five minutes, as for the other services.

### What goes out

10. **How many recipients an hour** a project's programs and each of its mailboxes can write to is in the plan: 100, 300 and 1,000 in those that Innkeeper makes. 500 stays the limit without a plan.
11. **A sender that behaves like a spammer is stopped** (Q2). Three things show it:
    - others refuse a third of all recipients, and at least 30, within an hour. That is what an old list of addresses looks like;
    - at least 20 messages within an hour look like spam to Rspamd, and they are at least half. Only those to other servers count: a form that robots fill in, and that writes to the site's own mailbox, does no harm;
    - a mailbox sends from more than 20 networks within an hour. That is a stolen password.

    The server decides that by itself, from its own logs, so that it also does so while the control plane is away. A stopped mailbox or project can receive, and cannot send. What still waits for others is held back. Its owner and the staff get an email that says why, with examples.
12. **Letting it send again is one click**, for the staff at any time, and for the customer once a day. Before a stolen mailbox can, it needs new passwords.
13. **Reaching the limit is not a reason to stop**, but the owner hears of it, as with other limits (ADR-0035).

### What became of a message

14. **The section Email says what became of each message** of the last days: it arrived, it waits and why, it was refused and in which words, or it went into *Junk*. One can look for an address. Customers see what is from or to their own domains.
15. **It is read from the server's journal when somebody asks.** Nothing about mail is stored besides, and what the journal forgets is forgotten.
16. **For the staff, the console shows the queue**: what waits, for whom and why. They can have it tried at once, or delete it.

### The good name

17. **Every six hours, Innkeeper asks whether the server's address is on a list** (Q3): Spamhaus, SpamCop, and PSBL. The server itself asks, as they do not answer large public resolvers. If it is, there is an alert with a link to where one asks to be taken off.
18. **Reports of others are read.** Providers send daily reports about who sends in a domain's name (DMARC), and about encryption (TLS). They go to `mail-reports@` the domain, which `ik-mail` takes in itself, and keeps on the server. Only those count whose senders prove who they are. The page shows for 30 days which servers sent in the domain's name, how many messages, and whether they passed. That is what one needs to know before a domain asks others to refuse fakes (`p=reject`), and the page says when the time has come, and does it.

### In the server checks

19. On both systems: spam is refused, sorted and learned from; a list of a mailbox; an address that leads on; mail while Rspamd is away; a project that writes to an old list of addresses, and a stolen mailbox, are stopped and let go again; what became of a message; and a report.

## Questions for the owner (decided as recommended, 2026-12-25)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **Greylisting?** | (a) Off, and no setting. (b) On. | **(a)**. It holds up codes and links that people wait for, and big senders come from another address each time. Rspamd does well without. |
| Q2 | **What happens to a sender that behaves like a spammer?** | (a) It is stopped at once, and people hear of it. (b) People hear of it. | **(a)**. An hour at night is enough to put the address on lists. The signs are chosen so that a newsletter to people who want it does not show them. |
| Q3 | **Which lists?** | (a) The three that matter and are free to ask in small numbers. (b) Dozens, as some checkers have. | **(a)**. Nobody refuses mail for most of the others, and an alert for them costs people's time. |

## Pull requests

Each on top of the one before.

1. This design, with the trial.
2. **What comes in**: Rspamd and Unbound, the three outcomes, *Junk*, strictness and lists of a mailbox, learning.
3. **What goes out**: limits in the plan, stopped senders with their emails, and letting them go.
4. **What became of a message**, and the queue.
5. **The good name**: lists, and reports of others.
6. **Threat note, guide, server checks**, and the browser test.

## Not in this slice

- **Viruses and harmful attachments**: with harmful files in slice 9. Programs are refused already.
- **An email each day about what is in *Junk*.** Mail programs show it, and webmail will.
- **A filter for whole domains or projects.** Each mailbox has its own; a new one gets *normal*.
- **MTA-STS and DANE.** The reports about encryption come first.

## Consequences

- Rspamd's makers become one more source of packages, next to those of PowerDNS and PHP. On AlmaLinux it needs libraries from EPEL, which PHP brought already.
- A server with mail needs some 150 MiB more. On the smallest servers that is a good part of what there is, so the server's page can turn it off.
- A shared server's filter learns from all of its people. What is good mail to one is spam to another, so a mailbox's own lists go first.
- Without what Rspamd's makers offer, less spam is known at first. What people teach the filter makes up for it.
- Spamhaus's lists are free [for small amounts and not for everybody](https://www.spamhaus.org/organization/dnsblusage/). A host with many mailboxes needs a contract with them. The guide says so.
- Innkeeper stops senders by itself. That will be wrong at times, so what it saw has to be easy to see, and the way back short.

## Alternatives considered

- **SpamAssassin.** The older one, in both systems. Slower by far, with a process for each message at a time, and what others now write for Rspamd is not there.
- **Rspamd as Postfix's own filter**, beside `ik-mail`. Then two programs would decide, and a mailbox's lists would have to be translated into Rspamd's settings.
- **Sorting by rules in Dovecot alone.** It is where *Junk* is filled in the end, but what is refused must be refused before Postfix takes it.
- **A Redis for all projects.** It would come with P3 perhaps. This one belongs to Rspamd, on a socket that nobody else reaches.

## The trial

On 2026-12-26, with [`spikes/spam`](../../spikes/spam/README.md): Rspamd 4.3.4 with Redis 7.0 on Ubuntu 24.04; on AlmaLinux 9 the same version with Redis 6.2 was installed and took the same settings. The messages are from SpamAssassin's public corpus, which is 20 years old: good for speed and for learning, not for how well today's spam is known.

| | |
|---|---|
| Memory when idle, with one working process | 115 MiB |
| After some thousand messages | 125 to 130 MiB |
| Without its fast search for patterns (Hyperscan) | 9 MiB less, and as fast with these messages |
| With a second process for Postfix, as it is shipped | 140 MiB |
| 400 messages, one after the other | 2.1 s, half of them within 4 ms |
| 400 messages, eight at once | 1.5 s |
| 300 unseen good ones, after 600 of each kind were learned | 298 called good, 1 spam, 1 neither |
| 300 unseen spam ones | 286 called spam, 5 good, 9 neither |
| The same after 200 of each | Nothing yet: some were there twice, and it waits for 200 different ones |
| What Redis needs for that | 11 MiB for 1,000 messages |

Not tried: what the lists on the internet add, as the machine of the trial cannot ask them; the server checks can.
