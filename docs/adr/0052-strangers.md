# 0052. Strangers

- **Status**: Proposed (accepted with its merge). The questions are decided as recommended, as the owner said for all of P3 on 2026-12-26
- **Date**: 2026-12-27

## Context

With [the shop](0051-the-shop.md), anybody can have a project on the server within ten seconds of a payment. Until now, the guide said to let in only people whom one knows. This slice of [P3](../p3-plan.md#8-strangers-m) is what has to be there before a host opens a shop to everybody.

Four kinds of people come:

- **Most of them are customers.** They must not notice any of this, or as little as can be.
- **Some pay with the card of somebody else**, and want to send spam, keep a false page of a bank, or use the processor. The host loses the money, a fee for the dispute, and the good name of the server's address.
- **Some look for a way to the others** on the same server.
- **Somebody has a complaint** about what a customer does, and the law says how a host has to deal with it.

### What others do

- **Hosts report that a large part of new orders are fraud** once they are found. Spamhaus wrote in 2012 of [half of them at some hosts](https://www.spamhaus.org/resource-hub/service-providers/how-hosting-providers-can-battle-fraudulent-sign-ups/), and recommends to check who signs up, to keep a list of those who were found, and to have clear terms. Newer numbers for hosting are missing. For registrars of domains, [a study of 2025](https://arxiv.org/abs/2512.01391) finds that strict rules cut abuse by 63%.
- **Hetzner** [closes the ports for mail](https://docs.hetzner.com/cloud/servers/faq/) to new customers. After a month and a paid bill, they can ask for them.
- **WHMCS** has modules that ask MaxMind or FraudLabs about each order. They get the name, the address and the network of whoever orders, and give a number back.
- **Stripe** judges each card payment on its own, with what it knows from all its shops. It [refuses the worst](https://docs.stripe.com/radar/risk-evaluation) by itself, and lets those through that it calls *elevated*. Every account can read that word. The banks send [early warnings](https://docs.stripe.com/api/radar/early_fraud_warnings/object) when they hear that a card was stolen. If the host gives the money back then, there is no dispute, and no fee for one.

### What the law wants

- **Of every host in the EU**, however small, under the Digital Services Act:
  - a way to [report](https://streamlex.eu/articles/dsa-en-art-16/) what is against the law, electronically, with the address of it, why, the name and email address of whoever reports, and that they believe it. They hear that it came in, what was decided, and what they can do about that;
  - [reasons](https://streamlex.eu/articles/dsa-en-art-17/) for whoever is suspended for the law or the terms, on the day at the latest: what is restricted and for how long, the facts, whether somebody reported it, whether a program found or decided it, the law or the clause and why it applies, and what they can do about it;
  - [an address for the authorities](https://streamlex.eu/articles/dsa-en-art-11/) with the languages that it understands, and [one for customers](https://streamlex.eu/articles/dsa-en-art-12/) where not only a program answers;
  - [to tell the police](https://streamlex.eu/articles/dsa-en-art-18/) about a crime that threatens somebody's life.

  Small hosts are free only of the [yearly report](https://streamlex.eu/articles/dsa-en-art-15/).
- **In the USA**, a host is not liable for what customers copy if it has [named somebody at the Copyright Office](https://www.law.cornell.edu/cfr/text/37/201.38) to whom one can write, and acts on it. That is renewed every three years.
- **Whoever leaves.** The EU's Data Act has rules for changing the provider of a *data processing service*: notice of [two months at most](https://www.eu-data-act.com/Data_Act_Article_25.html), 30 days in which the data can be fetched afterwards, a [common format](https://www.eu-data-act.com/Data_Act_Article_30.html), and [no price for any of it](https://www.eu-data-act.com/Data_Act_Article_29.html) from 12 January 2027. There is no exception for small hosts. Changes are being discussed, and are not law. Whether web hosting is such a service is not settled. What it asks for is good for customers anyway.
- **People can have their data deleted**, but not [what the law says has to be kept](https://gdpr-info.eu/art-17-gdpr/), such as bills.

### What we found when we went through our own gaps

The threat notes list what was accepted as long as all customers are known. With strangers, these are not acceptable any more:

1. **What one project opens on the server's own address answers all of them.** A Redis without a password, a development server, a debugger: whoever is on the same server can use it.
2. **Projects reach the host's private network**, and the address `169.254.169.254`, at which cloud providers tell a server its secrets.
3. **A domain that leads here already can be added by whoever comes first.** If a customer has pointed theirs here and not entered it yet, or has left and not changed their DNS, somebody else gets their visitors and a certificate. [Research](https://blog.apnic.net/2024/07/09/unravelling-the-threat-of-hosting-based-domain-takeovers/) calls this one of the usual ways to take a domain over. For domains whose DNS is here, [ADR-0036](0036-dns.md) has closed it.
4. **Each mailbox has a limit of its own for mail.** Twenty of them send twenty times as much.
5. **Passwords of other servers can be guessed from here**, slowly enough for the limit on new connections.

### A trial: projects that do not reach each other

The firewall knows who sends something, and not who listens. So we tried a small program in the kernel (eBPF). It looks at each new connection over the loopback, asks the kernel whose program listens there, and lets it through if both belong to the same project, or if one of them is the server's own.

Two projects on Linux 6.18, IPv4, 5,000 connections and 20,000 single packets:

| | Before | With it |
|---|---|---|
| Within a project, and with the server's own programs | works | works |
| To another project, TCP and UDP, also by the server's outer address | **answers** | nothing comes |
| A new connection with its answer | 0.048 ms | 0.060 ms |
| A single packet with its answer | 0.041 ms | 0.042 ms |

The program is some hundred instructions, needs no other software, and stays when the agent stops. The kernel accepted the part for IPv6, too, but the container for the trial has none. The server checks have to show that, and the kernels of Ubuntu 24.04 and AlmaLinux 9.

## Decision

### Who orders

1. **Between the payment and the contract, Innkeeper looks at the order.** If nothing is strange, all goes on as before, in the same seconds. If something is, the order **waits for the staff**: no customer, no bill, no site.
2. **What is strange** is a list of plain signs, and no number that nobody can explain. One of the first kind is enough, or two of the second:

   | One is enough | Two of these |
   |---|---|
   | Stripe calls the payment *elevated* or worse | The card is from another country than the address |
   | The bank says that the number on the back of the card is wrong | It is a prepaid card |
   | The email address is one for a day, from [a public list](https://github.com/disposable-email-domains/disposable-email-domains) that comes with Innkeeper | The bank says that the postcode is wrong |
   | The third order within a day from the same network or with the same card, under another name | Three cards were refused before this one |
   | The domain has the name of a bank or a firm that is often imitated | |
   | Somebody with this address or card was refused, or took money back through the bank | |

   Refined while building it: who is on the list with their address or network cannot order at all, so only the card is a sign. How many cards were refused, Innkeeper asks Stripe at the moment of the payment.

3. **Nothing of this leaves the server.** Stripe knows the payment anyway. We ask no other service about people.
4. **Whoever ordered reads that it came in**, that somebody looks at it first, and how long that takes. They get an email with that. Neither says which sign it was.
5. **The staff get an email**, and find the order on top of the list, with its signs in words. **Accept**, and it goes on from there. **Refuse**, and the money goes back at once, with an email that says so and to whom they can write. If nobody does anything, the staff are reminded after a day, and after seven the money goes back by itself. Nobody's money hangs in the air for longer.

   Refined while building it: whoever ordered can cancel an order that nobody has looked at yet, on its page. The money of a direct debit goes back once it is here. After a restore, nothing goes back by itself, as somebody may have accepted the order since the backup.
6. **The host chooses**: orders with signs wait (that is how it begins), every first order waits, or none.
7. **A list of those from whom the host takes nothing**: an email address or its domain, a network, a card. Refusing an order offers to put them there. Each entry has a reason, and ends after a year unless somebody says otherwise.
8. **Whoever tries out cards** gets ten refusals for an order. Then its payment is ended, and that network cannot order for a day. Stripe's own fields have [guards against it](https://docs.stripe.com/disputes/prevention/card-testing), too. Prices for the USA, which cost the host something at Stripe, are worked out only for a full address, and so many a day.

### Small at first

9. **Who comes through the shop is new**, until their first payment is 30 days old, and nobody took it back, and the staff never suspended them (Q2). The staff can say earlier that they know somebody, or later. Customers whom the staff made, and all from before, are known.
10. **What is less meanwhile**: all mailboxes and programs of a project together can write to 100 recipients an hour, and mail to other servers goes only through ours. The panel says so, and until when. The shop says it before somebody buys.
11. **An eye on them**: if something keeps their share of the processor busy for three hours, the staff hear of it, as that is what digging for coins looks like. The nightly look for harmful files runs every hour for them.
12. **False pages**: that look knows a new sign, for all projects. A page that asks for a password, a PIN or a card, and has the name of a bank or of a firm that is often imitated in its title. The staff hear of it. The look does not know the domain: if the site really is that firm's, somebody says once that the page belongs there.
13. **If a bank warns that the card was stolen**, or takes the money back for fraud, a new customer's projects are suspended at once, by Innkeeper (Q3). The staff get one button that gives the money back and ends all of it, and one that lets it go on. With a customer whom one knows, the staff only hear of it. Stripe's key needs no other right for this than it has. After a restore, nobody is suspended by itself for this, as old warnings come again.

### Whose domain it is

14. **A domain that leads here before it was entered needs a proof**, if a customer enters it and did not have it here before. It is a record in its DNS, `_innkeeper.example.com`, with a word that Innkeeper makes for this customer. The site and its certificate wait for that, and so does its mail, if it is about that. The panel looks by itself. The staff can say that it is right. A domain whose DNS is to be here has the stricter rule of ADR-0036 already: no record can show anything there.
15. **If it leads elsewhere when it is entered, and here later, that is the proof.** Only its owner can do that. So for most people nothing changes.
16. **A domain that nobody has proven goes to whoever proves it.** Otherwise somebody could take the names of others only to keep them out. The record has the last word: it also takes a domain from somebody for whom it only came to lead here later, as they may have entered it to wait for that. A record that is gone from the DNS does not hold against one that is there. Whom the staff confirmed, only they can take it from.
17. **The same holds in the shop.** Without the proof, the site is at its made-up address, and the page of the order shows the record.

### Neighbours on the same server

18. **Projects do not reach each other** over the loopback or any address of the server, but for what goes through the front door. The program from the trial does that, on every server with customers. The agent puts it there, and looks after it. Whoever listens is known by their control group, and so is whoever asks: a user ID alone would let through what runs outside of its slice, or with one of the IDs that a container gives out. What has options in its header, or is neither TCP, UDP nor ICMP, is dropped, as we could not say for whom it is.
19. **Projects of customers do not reach private networks**, nor the addresses at which cloud providers tell a server about itself. The server's own addresses and its name servers stay open. A host whose customers need something there, such as a database, opens that address on the page of the firewall (Q5).
20. **Ten connections a minute** from a project to the ports at which others sign in: SSH, Telnet, Windows, remote desktops. That is enough to fetch code and to publish a site, and too few to guess passwords.

### Reports, and reasons

21. **A page `/report`** for everybody, in German and English, without signing in. It asks for the kind, the addresses, why, a name and an email address, and that they believe it. Without a name and an address one can send it too, and then hears nothing back (Q6). It is linked at the foot of the shop, the sign-in page, and the page of a site that is suspended.
22. **Innkeeper finds whose it is** from the address. The staff get an email and a list, with the project, the customer, whether they are new, and earlier reports. False pages come first.
23. **Each report ends with a decision**: suspended, dealt with otherwise, or nothing to do. Whoever reported gets it by email, with what they can do about it.
24. **Suspending asks why**, in four kinds: broken into, against the law, against the terms, or something else. For the two in the middle, it asks for all that the law wants, and writes the customer a letter with it. That is there for the staff's own finds, too. Whoever reported is not named in it.
25. **Two addresses**, for the authorities and for customers, with the languages, are entered on the page *Reports*, and stand on `/report`. (While building it: not with who sells, as hosts who have customers and sell nothing here need them, too. Without them, the page has the address of who sells.) For hosts in the USA, there is the name from the Copyright Office, and the words that the law there wants in such a report.

### Leaving

26. **"Take everything along"**: one archive for each project with its files, databases as SQL, mailboxes, DNS records as a zone file, and its settings as JSON, with a page that explains what is what. It is there for the owners at any time, for as long as the project is, and costs nothing. (While building it: it is made from the newest backup, so the host needs a place for backups. Whoever may download from backups can take it.)
27. **"My data"**: what Innkeeper has about a person, as a file.
28. **An account can be deleted** by whoever has it. If they are the last owner of a customer, that is closed first: its contracts have ended, its projects are gone, and nothing is owed. The page says what stands in the way, with a link to each. Bills stay for as long as the tax office wants, and the audit log keeps who did what under a number instead of a name.

## Questions for the owner (decided as recommended, 2026-12-27)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **When is the card charged if an order waits?** | (a) At once, and the money goes back if the order is refused. (b) It is only reserved, and charged when somebody accepts. | **(a)**. It is one way for cards, debits and all others. A refused order costs the host the fee of a payment, some 40 cents. With (b), whoever forgets to look for a week loses good customers' payments. |
| Q2 | **For how long is somebody new?** | (a) 30 days from the first payment. (b) Until the second bill is paid, which is a year for some. (c) 90 days. | **(a)**, as Hetzner has it. Most warnings of banks come within a month. |
| Q3 | **Does Innkeeper suspend new customers by itself** when a bank warns? | (a) Yes. (b) It only tells the staff. | **(a)**. It is nearly always right, and spam goes out at night. Nothing is deleted, and one click lets it go on. |
| Q4 | **Does whoever ordered learn why it waits, or was refused?** | (a) Only that somebody looks, and to whom they can write. (b) The sign, too. | **(a)**. A list of our signs is a manual for the others. |
| Q5 | **Are private networks closed to customers' projects?** | (a) Yes, and the host opens single addresses. (b) Only the addresses of cloud providers. | **(a)**. Few customers need it, and what stands there trusts whoever can reach it. |
| Q6 | **Does a report need a name and an email address?** | (a) No, but the page says what is lost without. (b) Yes. | **(a)**. The law wants that one can enter them. Somebody who has just nearly lost their savings should not have to. |

## How

- `internal/shop/signs.go` has the signs, as a function of what is known, with a table of tests. An order gets a state of its own, `review`. The adapter for Stripe returns what it says of a payment: risk, checks, the card's country, kind and fingerprint.
- `internal/shop/oneday` has the list of addresses for a day: 12,700 domains, free to use. A script fetches the newest one for each release.
- `organizations.new_until` says who is new. What is less for them is worked out where [plans](0035-plans-and-a-fair-share.md) are, in one place, so that nothing can be forgotten.
- Warnings of banks come with the news from Stripe. The key needs one right more for that, which is optional.
- `internal/hosting/whose.go` is asked before the edge gets a domain.
- `internal/agent/neighbours` has the program for the kernel, as instructions in Go. It is attached to the root of the control groups, where it applies to all networks on the server, containers included.
- `internal/reports` has the reports, with the contract `innkeeper.report.v1`. Reasons for suspending are rows of the suspension.

## Pull requests

1. This design.
2. **Orders that wait**: the signs, the staff's list, refusing with the money back, those from whom nothing is taken, card testers.
3. **Small at first**: who is new, less mail, an eye on the processor, false pages.
4. **Warnings of banks.**
5. **Whose domain it is.**
6. **Neighbours**: the program in the kernel, private networks, ports for signing in.
7. **Reports and reasons.**
8. **Leaving**: everything along, my data, deleting an account.
9. Threat note, guide, browser test, server checks.

## Not in this slice

- **Asking other services about people**, such as MaxMind. It can come as a plugin with P7, for hosts who want it and may do it.
- **A telephone number or an identity card.** Both keep good customers away, and are for sale to the others.
- **Free trials.** First we want to see what paid ones attract.
- **Counting reports for the yearly report** of larger hosts. The numbers are in the database.
- **Somebody from outside who tries to break out.** That comes before `v0.3.0`, with the exit check, and is the owner's to ask for.

## Consequences

- A host has work that they did not have: orders that wait, and reports. Both are lists with two buttons, and an email.
- Some good customers wait for a few hours. With the signs as they are, that should be few. The page of the shop counts how many of those that waited were accepted, so that a host sees whether they are too strict.
- What a project offers to another project on the same server over the loopback stops working. The way to do that is one project, or the front door.
- The rules about private networks can surprise hosts who already let projects use a database there. The update says so, and they open the address.

## Alternatives considered

- **A number for each order**, from 0 to 100. Nobody can say why it is 63, and staff learn to click it away.
- **A puzzle before the order** (CAPTCHA). Programs solve them better than people by now, most of them tell somebody else who visits, and they shut out people who cannot see or hear well.
- **A network of its own for each project** (network namespace). It separates more, and then nothing works as people expect: the database, the mail server and web apps would need bridges, and each site a way through. Containers have it already.
- **Marks on sockets and rules of the firewall.** Marks are used by others, such as VPNs, and the firewall cannot compare two of them on the kernels that we support.
- **Asking everybody for a proof of their domain**, as mail services do. For most, changing the DNS is the proof, and one record less to explain.
