# P4 · Moving here, and resellers: the plan in slices

**Status**: accepted. The owner took the recommendations D1 to D9 on 2026-12-28, and on the same day those of all slices to come: each design decides its questions as it recommends, and says so.

After P3 a new host can live from Innkeeper. But most hosts are not new. They have servers with cPanel, customers in WHMCS, and customers who are resellers themselves. P4 brings them here, with all that they have. The [development plan](02-development-plan.md#113-milestone-contents-and-exit-criteria) sets its scope and its exit:

> **Exit**: 200 real cPanel accounts from volunteer hosts move with over 99% passing the automated comparison; one real WHMCS database (with permission) reconciles to the cent.

There is a reason to do it now. By [the lists for 2027](https://webhosting.today/2026/10/08/plesk-whmcs-and-cpanel-cost-up-to-20-percent-more-in-2027/), a server with 300 accounts costs 187 dollars a month for cPanel, 11% more than in 2026, and WHMCS costs from 40 dollars a month for up to 250 clients to 2,400 without a limit.

The rules are those of the plans before: vertical slices, in order, each with its design first, its guide, its threat note where it is sensitive, and its checks on Ubuntu and AlmaLinux. Five are added:

- **The old server stays as it was.** Innkeeper reads there. It deletes nothing, ever. What it changes for the switch, it can change back with one click.
- **What does not come along is said before.** Each move begins with a list: this comes, this comes changed, this does not. Nothing is left out in silence.
- **Everything can be done twice.** A move that broke off goes on. Doing it again makes no second customer, no second bill and no second charge.
- **The checks need neither cPanel nor WHMCS.** They have ones that we made up, from their public documentation and from reports of hosts (D2).
- **It is the data of other people.** Archives and databases stay on the host's own servers. They never come into the repository, to us, or to a provider of AI.

## We must not use cPanel or WHMCS to build this

This changes what we had planned. The licences of both forbid to "use the Software to develop any application having the same primary functions as the Software": [cPanel & WHM](https://www.cpanel.net/wp-content/uploads/2026/11/cPanel-WHM-EULA-incl-cPanelAI-1126.pdf) in section 2.4.4, [WHMCS](https://www.whmcs.com/license/) in section 2.3.4. A trial may be used only "to review and evaluate the Software". Innkeeper has the same functions. So **nobody of the project installs either of them for this**, not even for made-up data. Until now, [ADR-0018](adr/0018-cpanel-account-archives.md) and the status page proposed a trial of cPanel for that. They no longer do.

A host who moves their own accounts to another product is something else. Other panels [read cPanel's archives](https://enhance.com/docs/migrations/cpanel-importer), too, and cPanel [describes what is in them](https://docs.cpanel.net/knowledge-base/backup/backup-tarball-contents/). How we get to know the rest is D2. Whether these sentences mean more than that for us, or less within the EU, is a question for the lawyer whom [`v0.3.0` waits for](STATUS.md#what-v030-waits-for) anyway.

## Before P4 starts

- `v0.1.0`, `v0.2.0` and `v0.3.0` are released. The slices can be built before that, as those of P3 were. But **no host moves real customers here before `v0.3.0`**.
- **For the owner, soon, as it takes time**:
  - **Two or three hosts with cPanel, and one with WHMCS**, who want to move and let us learn from it. The pilot hosts of P3 may be the same. For the exit they need 200 accounts together. First, each only runs a program that reads, and sends us its report without names (D2).
  - **The lawyer's question** above.

## Decisions

| # | Question | Decided as recommended |
|---|---|---|
| D1 | **What comes first?** (a) cPanel, then resellers, then WHMCS. (b) WHMCS first. (c) Resellers first. | **(a)**. A host can try the new server with a few accounts, while WHMCS stays as it is (D4). Resellers come before WHMCS, because many clients there *are* resellers, and would have no place to go to. |
| D2 | **How do we learn what real archives and databases look like?** (a) The host runs our reader on their own server. It writes a report of the form only: which files there are, which fields, how many of what. No names, no content, no passwords. They read it and send it. (b) Hosts send us archives. (c) We make our own, with a trial. | **(a)**. (c) is [forbidden](#we-must-not-use-cpanel-or-whmcs-to-build-this). (b) would give us the emails of strangers. (a) is slower, as each misreading takes a round with a host. |
| D3 | **What becomes of the bills in WHMCS?** (a) What is open, and the credit that customers have, come into the ledger as they stand on the day of the switch. All older bills can be looked at, and are no part of the books. (b) Everything is booked again, from the first bill on. | **(a)**. That is how a business changes its bookkeeping, too. The sums are compared for each customer, to the cent. (b) would write years into our books that were reported to the tax office from others, and would have to repeat every mistake that was ever made in them. The host keeps the old database for as long as their tax office may ask. |
| D4 | **Hosts who move slowly.** For months, some servers are here and some still have cPanel. (a) WHMCS goes on billing, and a module of ours lets it make, suspend and end projects here. When the last server is moved, WHMCS follows. (b) Innkeeper bills at once, and learns to run accounts on cPanel servers. (c) Neither. | **(a)**. It is small, as the interface for programs is there since P3, and a host can try Innkeeper without touching their billing. (b), which the [matrix](03-feature-parity-matrix.md) had, is a lot of work for something that everyone wants to be rid of. |
| D5 | **What may Innkeeper do on the old server?** (a) Read at any time. For the switch, and only after a click: change DNS records there, and lead visitors on to the new server. (b) Only read. | **(a)**. Then nobody meets an error while the world hears of the new address, and a switch that went wrong is taken back within minutes. It needs root on the old server. With (b), the host does those steps by hand, which stays possible. |
| D6 | **Passwords.** (a) Mailboxes, databases and FTP keep theirs, where the form of the hash allows it. People get an invitation to the panel, with a passkey. (b) All new. | **(a)**. Otherwise every phone and mail program of every customer asks for a new password on the same morning. The old password of a mailbox stands in its list with the date when it was last used, and the host can ask for it to be changed later. For the panel, passkeys stay the only way in ([ADR-0009](adr/0009-identity-passkeys-and-sessions.md)). |
| D7 | **FTP and WebDAV**, which came from P2 to here. (a) FTP with encryption, as a small program of our own. It is off until the host turns it on, and each file goes through the project's cage, as in the file manager. WebDAV waits until somebody asks. (b) Both. (c) ProFTPD. (d) Neither: SFTP only. | **(a)**. FTP is for the habits and programs that people bring along. ProFTPD had to mend [an SQL injection and a use after free](https://github.com/proftpd/proftpd/blob/1.3.9/RELEASE_NOTES) in this one version. A [library in Go](https://github.com/fclairamb/ftpserverlib) speaks the protocol, and what may be reached is decided by the kernel, as everywhere here. The WebDAV that Go has is, in its own words, ["not hardened against malicious clients"](https://pkg.go.dev/golang.org/x/net/webdav). FTP without encryption is refused. |
| D8 | **Who is paid when a customer of a reseller buys?** (a) The reseller, who has their own shop, bills, taxes and account with Stripe. The host bills the reseller. (b) The host, who passes on the reseller's share. | **(a)**. The contract is with the reseller, so the bill must be, too. Two companies of one host need the same, so it is built once. With (b), the host holds money that belongs to others. The rules for that are strict, and the development plan has it [after 1.0](02-development-plan.md#114-cut-or-deferred-until-after-10). |
| D9 | **May customers bring their own site?** (a) Yes, if the host allows it: they upload the backup that cPanel gives each customer. (b) Only the staff. | **(a)**. It is the first question of everyone who changes their host. The [reader](security/threat-note-cpmove.md) was written for archives of people who mean harm, and the project's limits hold. |

Releases are as in P3: `v0.4.0-alpha.1` and so on, after each slice.

## The slices

Sizes as before: **S** is about one pull request, **M** two or three, **L** four or more.

### 1. What is in real archives (M)

The design is [ADR-0059](adr/0059-what-is-in-real-archives.md). It is built, in two pull requests that go to `main` by themselves, right after `v0.1.0`. One for each round of reports follows.

- `ik cpmove form FILE` writes the report of D2: names of files and fields, how many, which kinds of hashes. A host can read all of it before they send it. The tests try to find a name, an address or a password in it.
- **The same for a WHMCS database**: which tables and fields, how many rows, which kinds of values. It is needed only in slice 12, but so each host is asked once, and early.
- Split archives are joined. The other forms of compression are looked at again.
- What the reports show is mended in the [reader](admin/cpanel-archives.md), and [ADR-0018](adr/0018-cpanel-account-archives.md) can be accepted.
- **Archives that we make up**, in the forms that the reports show, for all later checks. A made-up WHM, which answers as the [documentation of its interface](https://api.docs.cpanel.net/) says, comes with slice 5.

### 2. An account becomes a project (L)

The design is [ADR-0060](adr/0060-an-account-becomes-a-project.md). It is four pull requests after the design.

- From an archive on the server: first the list of what comes along, then the click. Uploading in the browser comes with slice 8.
- **Its files**, written by the project itself in its cage. Devices and set-user-ID bits stay behind. Links come as they are, and lead nowhere that the project may not go.
- **Its domains as sites**, with their certificates, so that HTTPS works from the first second, and with the PHP version. Sites that need PHP 5 get 7.4, and the list says that they will probably not work.
- **Its databases**, loaded as the project's own user and never as an administrator, with their users and passwords. A server with MySQL 8 may have sort orders and hashes of passwords that MariaDB does not know. The design says what becomes of those.
- **Its old paths go on working.** `/home/anna/public_html` stands in thousands of settings files. Files keep their places, and a home that was elsewhere is shown at its old place, too.
- Jobs and SSH keys. DNS zones, with the records that led to the old server changed, and all others kept.
- The customer is there already, is made, or comes later.

### 3. Its mail (M)

- Mailboxes with all mail, folders, marks and passwords (D6); forwarding, catch-all addresses, automatic answers, and the DKIM keys. [Enhance's importer](https://enhance.com/docs/migrations/cpanel-importer), for one, leaves out catch-all addresses and automatic answers. Exim's filters are shown to a person, as the archive's reader does.
- **From any other server, by IMAP**, with the address and the password. It can be repeated, and brings only what is new. Dovecot, which we have, [does that](https://doc.dovecot.org/latest/core/man/doveadm-sync.1.html).
- **Many mailboxes from a list**: a table with names and sizes.

The design is [ADR-0061](adr/0061-its-mail.md). It is five pull requests after the design.

### 4. FTP (M)

The design is [ADR-0062](adr/0062-ftp.md). It is three pull requests after the design.

- Encrypted FTP as in D7: accounts with a password of their own and one folder, who is connected, and a click that ends it. Off until the host turns it on; then the ports are opened, too.
- The accounts of an archive come along with their passwords.
- It comes before the great move. Otherwise somebody would have to make each account by hand afterwards.

### 5. From a running server (L)

The design is [ADR-0063](adr/0063-from-a-running-server.md). It is six pull requests after the design.

- Connected with a key over SSH: which accounts there are, their size, their PHP, which packages, who belongs to which reseller, and **what will make trouble**.
- **Packages become plans**: Innkeeper proposes one for each, and the host decides once.
- **Many at once**, in a queue, with a limit so that the old server does not suffer, and a report for each.
- The first copy runs for days if it has to, while the old server goes on. After that, only what has changed is fetched, as often as one likes.

*After this slice, a host has all accounts on the new server, and can look at them, while nobody has noticed anything.*

### 6. The switch (L)

The design is [ADR-0064](adr/0064-the-switch.md). It is six pull requests after the design.

- **Before and after**: Innkeeper fetches pages of each site from the old and from the new server, with the same name, and compares them: the answer, the title, the text, pictures that are missing, errors of PHP. What differs is shown side by side to a person. It tries a sign-in to a mailbox and compares how many messages there are. This is the comparison that the exit counts.
- The last copy, with a short pause for what writes, so that no order in a shop is lost.
- **The records** are changed where the zone is. The time that others remember them is made short a day before. If the zone is elsewhere, the customer gets a letter that says what to enter.
- Whoever still comes to the old server is led on to the new one, visitors and mail alike.
- **Back again**, with one click, for as long as the old account is there. What was written here in the meantime is said before.

*After this slice, a host can leave cPanel.*

### 7. Innkeeper behind WHMCS (S)

- A module for WHMCS (D4): it makes a project for an order, changes the plan, suspends, goes on, ends, and signs a customer in to the panel. It uses the [interface for programs](admin/programs.md), and a key that can do only that.
- We write it from [their documentation for developers](https://developers.whmcs.com/). Our checks call it as WHMCS would. The first real try is on a pilot host's own test copy.

### 8. Bringing one's own site (S)

- Customers upload the backup of their old host into a project of theirs (D9), and see the same list, the same comparison, and what to do with their domain.
- The shop asks *Do you have a website already?*, and offers it after the order.

### 9. Several names (M)

- **Brands**: a name, a logo, colours whose contrast is checked, the panel's address with its certificate, the sender of emails, the names of the name servers, the help pages, the status page, and the page for suspended sites.
- An installation with one brand looks as it does today. The colours and the logo of the host, which the matrix had in P7, come with this.

### 10. Resellers (L)

- **A reseller is a customer who has customers.** They see and run those as the staff does: projects, plans, suspending, tickets, looking at the panel as the customer sees it. They never see the host's others, or another reseller's. There is one level: a reseller cannot have resellers.
- **A plan for resellers**: how much space, how many projects and customers, and what they may offer. Whether they may promise more than they have is for the host to say.
- Tickets go to the reseller, who can pass them on to the host.
- The test that a stranger reaches nothing has a new kind of stranger, for each of the 560 or so methods.
- **Many at once**: projects and customers can be given to a reseller, or to another customer, together, and domains can be changed together. So the resellers of a server that has moved already get theirs back.

### 11. Several sellers (L)

- Each brand can have a seller of its own: a second company of the host, or a reseller (D8). Each has its own products, terms, taxes, series of bills, books, account with Stripe and figures. The tables [have had the seller](adr/0045-products-prices-and-the-seller.md) since P3's first slice.
- No sum is ever made across two sellers, and no key of one is seen by the other.
- A reseller's shop, under their own address.
- Resellers who have a billing program of their own get keys for it, and the module of slice 7.

The design is [ADR-0069](adr/0069-several-sellers.md). It is five pull requests after the design.

*Built.* There is a [threat note](security/threat-note-several-sellers.md), and two guides: [several firms](admin/several-firms.md), and [resellers who sell](admin/resellers-who-sell.md).

*After this slice, a host with resellers can leave WHM.*

### 12. Reading WHMCS (L)

The design is [ADR-0070](adr/0070-reading-whmcs.md). It is five pull requests after the design.

- From a copy of its database, in the forms that slice 1 has shown: the versions 8, 9.0 and 9.1. Since 9.0, [bills are no longer changed, and credit notes are written](https://docs.whmcs.com/releases/9-0/9-0-release-notes/), so there are at least two forms.
- **The try**: it changes nothing here, and can be repeated each day. It says how many clients, products, services, domains and open bills there are, what becomes of each, what a person has to decide, and what does not come along.
- **The sums**, for each client and currency: what they owe, what credit they have, and what they will be billed in the next twelve months. They have to agree with those of WHMCS, to the cent.
- Card numbers that WHMCS keeps itself are never read.

*Built.* There is a [threat note](security/threat-note-old-billing.md), and a guide: [leaving WHMCS](admin/leaving-whmcs.md). No real database was read yet.

### 13. Moving over from WHMCS (L)

The design is [ADR-0071](adr/0071-leaving-whmcs.md). It is eight pull requests after the design. It does less than this in one place: tickets, help pages and news stay in WHMCS, to read.

- Clients with their contacts, products with their prices, and services with their **own** price and next date, joined to the projects that are here already. Domains, if they are at a registrar that we know. What is open, and credit (D3). Old bills and tickets, to read. Help pages, news and texts, to look through.
- **Saved cards go on working**, if the host keeps their account with Stripe. WHMCS's interface says what leads to them (`GetPayMethods`). A host who changes the account can [copy the cards there](https://docs.stripe.com/get-started/data-migrations/pan-copy-self-serve.md), and gets a list of the new names. Subscriptions at PayPal cannot move: those customers get a letter.
- **The day**: WHMCS is stopped, read for the last time, and compared; then the customers get their invitation. The first bills are written, and looked at by a person before they go out. Nobody is charged on the first day by itself.
- Old addresses of the client area lead to the new pages. WHMCS stays, to read.
- **Back again** is possible until the first bill has gone out.

*Built.* The [threat note](security/threat-note-old-billing.md) and [the guide](admin/leaving-whmcs.md#6-the-day-of-the-move) have it all. No host has left a real WHMCS with it yet.

*After this slice, a host can leave WHMCS.*

### 14. The exit check, and v0.4 (M)

The design is [ADR-0072](adr/0072-the-exit-check-of-p4-and-v0.4.md). It is five pull requests after the design, as the check found things to mend first.

- The way of a host who moves, by the guide, against the made-up cPanel and WHMCS, on both systems: 200 made-up accounts of all kinds, with resellers, and a year of bills.
- **Then for real**, with the volunteer hosts: 200 accounts, over 99% of which pass the comparison, and one WHMCS database that agrees to the cent.
- What they find is mended before `v0.4.0`.

*Built, but for what only real hosts can do.* [The exit check](testing.md#the-exit-check-of-p4) moves the made-up host, and the year of bills is a [Go test](testing.md#the-year-of-a-made-up-host). [The guide](admin/moving-your-business.md) has the whole way in its order, and at its end a host can save a report without names of how it went. [What `v0.4.0` waits for](STATUS.md#what-v040-waits-for) is in the status.

*After this slice, a host can move here with everything.*

## What comes later

| What | When |
|---|---|
| Plesk, DirectAdmin and other panels, by the same way | After 1.0, as the development plan has it. Slice 5 keeps the source behind an interface |
| Other billing programs than WHMCS | Once hosts ask |
| Mailing lists of Mailman, and calendars and contacts | Not moved. The list says so, and the files can be fetched from the archive |
| WebDAV (D7) | Once somebody asks |
| Money that the host collects for resellers (D8) | After 1.0 |
| Affiliates and vouchers' history of WHMCS | P7, with affiliates |
| Moving projects between servers of Innkeeper | P5 |
| Archives in cPanel's form, for customers who leave | Once somebody asks. All that is theirs can be taken along since P3 |

## Risks

- **We build for something that we may not try ourselves.** The reports of hosts are the only look at the real thing until slice 6. So slice 1 needs hosts at once, and what the reader does not know, it shows and does not guess.
- **An account that moved wrongly is a customer who leaves.** Hence the comparison, the way back, and one server first with accounts of friends.
- **Money.** A bill that is written twice, or a card that is charged twice, on the first day, costs more trust than all the rest wins. So the first bills go out by hand.
- **Archives are hostile**, and so is a WHMCS database: every client could write into it. The rules of ADR-0018 hold for both.
- **Resellers touch every question of who may see what**, which P2 answered for one level. That is the riskiest change for safety in P4, and the person from outside who looks before `v0.3.0` should look again.
- **Nothing is released yet.** P2 and P3 wait in pull requests, one on top of the other, and P4 would be put on top. The longer that goes on, the later we hear from real people, and the more a change at the bottom costs. The release of `v0.1.0` helps P4 more than any of its slices.
- **Review time** stays the pace-setter.
