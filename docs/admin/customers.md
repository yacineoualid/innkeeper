# Customers, their people and guests

A **customer** is a company, or a person, that has projects on your server. Its people sign in to the Customer panel, see these projects, and nothing of other customers or of your servers. The design is [ADR-0034](../adr/0034-customers.md).

A **guest** is let into one project only, such as whoever builds the theme. That works on a personal server too, where there are no customers.

**For now, only let in people whom you trust.** Each project is apart from the others, and its [plan](plans.md) says what it may have and use of the server. But that is new, and nobody has tried yet to break it on purpose.

## Add a customer

**Console → Customers** is there if the installation's [profile](setup-and-settings.md) is one with customers. A personal server can [let customers in](setup-and-settings.md#let-customers-in). Owners and system administrators of the [staff](staff-and-roles.md) can change it; the others see it.

1. Choose **New customer**, there or on the [overview](overview.md). Enter the name, and the email address of whoever decides there.
2. Say where they begin: **With nothing yet**, or with a project of one of your [plans](plans.md). Its name is made from theirs, and you can change it. Nothing is billed by this.
3. Choose **Add customer**, and confirm with your passkey.
4. The owner gets an invitation. With an [email relay](setup-and-settings.md#email-relay), it goes out by email. Without one, the window shows a link once, for you to send over a channel that you trust.

The link works once, for 7 days. Whoever opens it makes a passkey, or signs in with the one they have. There are no passwords.

## Find one among many

The list has a line for each: who decides there, which plans and domains they have, what they pay a month, how many sites, since when, and what needs you. Those who need you come first. A click on the head of a column sorts by it, and a second one turns it round.

- **All**, **New**, **Owe something** and **Stand still** show only these. Each is there if there is somebody like that.
- **Find a customer** takes a part of their name, or of the name of whoever decides there. For a site, a bill or an address, use [Find or do](find-or-do.md).
- What they pay a month is without tax, and as it was last night, with what came or ended since. Only those who may see bills see sums.
- **Give some to a reseller…** has boxes to choose several ([more](resellers.md)).

## The page of a customer

It begins with what needs you: a site that does not work, or a question that waits. Then it has their projects with all sites, what they have and what it costs, their last bills, what they asked, and their people.

**See what they see** shows you [their panel](#see-what-a-customer-sees), and **Write to them** begins a ticket.

The pages behind it have the rest, such as all bills, other terms and programs. At the foot is what one rarely needs: another name, [looking closer](#new-customers), and **Remove this customer**, which works once they have no project.

### A note for all of you

**Only for you** is for what one has to know before one writes or calls, such as *On the phone in the morning, and prefers French*. There is one for each customer, with who wrote it last. Whoever answers tickets can change it. What is about one question belongs into the notes of that ticket.

**Write nothing there that you would not say to them.** They do not see it in their panel. But it is about a person, and whoever asks you what you keep about them has a right to read it. The [audit log](staff-and-roles.md#the-audit-log) says who changed it, and not what it said. It is deleted with the customer.

A [reseller's](resellers.md) people have a note of their own about their customers. Neither of you reads that of the other.

## Give it projects

On the customer's page, under **Projects and sites**, make a **new project** with one of your [plans](plans.md), or choose one that is there already and **give it** to the customer. **Move** gives a project to another customer, or back to you.

When a project moves, whoever could touch it before cannot any longer, its guests included. SSH keys stay, as programs may use them: look at them in the project, under **Files → Other ways in**.

Only the staff change a project's plan and limits. Without a plan, a project has no limit on sites, domains, databases, containers and SSH.

### Places: customers make projects themselves

Under **Places for projects**, at the side of the customer's page, say how many projects of each [plan](plans.md) the customer may have, such as three of *Small*. Its owners then have **New project** in their panel. They choose a name and a plan with a free place, and Innkeeper chooses the server.

- Every project of the customer's with that plan takes a place, also those that you made or moved.
- At the end of such a project's overview, owners have **Remove…**. It is backed up a last time first, if there is a [place for backups](backups.md), and goes once that is done. You can put it back for 30 days. Its place is free as soon as it is gone.
- Projects that are in no place, such as those with limits of their own, only you can remove.
- **Fewer places take nothing away.** A customer with three projects and two places keeps all three, and can make no more.
- A customer can make 20 projects within a day.

A plan for which somebody has places cannot be removed.

## New customers

Whoever comes through the [shop](shop.md) is new for 30 days, from their first payment on. Meanwhile:

- **They send less mail.** All mailboxes and programs of a project together can write to 100 recipients an hour, whatever its plan says. That is plenty for the mail of a small firm, and useless for spam. Programs send only through the server's own [mail server](mail.md), and not directly. The shop says so before they buy, and the project's page says until when.
- **Their files are looked through every hour** for [harmful ones](harmful-files.md), and not only at night. If one looks harmful, you hear of it, too.
- **You hear of it if something keeps the processor busy.** If a project uses 80% of its share for three hours, you get an [alert](monitoring.md#alerts). It looks like that if somebody digs for coins. The customer does not see it.

The customer's page says until when they are new. If you know somebody, choose **We know them**, and all of this ends at once. If you suspend a project of theirs, they stay new for 30 days more.

**If a bank warns that their card was stolen**, Innkeeper suspends their projects at once, and asks you what to do ([more](cards.md#if-a-bank-warns-you)).

Customers whom you added yourself are never new. If you have doubts about one, choose **Look closer for 30 days** at the foot of their page.

## Who may do what

| | Owner | Member | Read-only |
|---|:-:|:-:|:-:|
| See the projects, their sites, apps, logs, numbers and backups | ✓ | ✓ | ✓ |
| Change them; files, terminal, SSH keys, databases, downloads | ✓ | ✓ | |
| See who else is there | ✓ | ✓ | |
| Invite, change roles, remove; let guests in | ✓ | | |
| Make and remove projects in the customer's places | ✓ | | |

The page **People** says that in plain words: an owner has *Everything, and the bills*, a member *Everything, but not the bills*, and with read-only they *Only look*.

A guest is a member, or read-only, in one project. An owner lets them in on the same page, with **Let somebody in** and *One project, and nothing else*. The list has them with the project that is theirs. In a project of your own, which no customer has, guests are under **Files → Other ways in**.

**Change** beside a name has what they may do, a link for lost passkeys, and **Take all of it back**. Whoever is removed loses access at once. The SSH keys that they added are named there, to remove too.

One person can be in several customers, be a guest elsewhere, and be on your staff, with one passkey for all. A customer always keeps an owner.

A customer can have 20 invitations open, and send 50 a day. They go out through your relay, so this keeps it from being used to write to strangers.

## What they see

Customers and guests sign in at the same address as you, with their passkey. You land in the console, they in the Customer panel. [Its menu](the-menu.md#for-your-customers) is that of their project. It has the page **People** for owners and members, and under their name **Your account**, with their passkeys and a way to leave. Whoever has several projects changes between them at the top of the menu, where each says whose it is.

What a role does not include is not shown, and refused if somebody asks for it all the same. Nobody sees your server's name, your other customers, or where your backups go.

## Domains beside those of others

A customer cannot add a name **below or above one that somebody else has** here, such as `login.example.com` where another customer has `example.com`. Many domains lead all names below them to the same server. Then visitors, and a certificate, would go to the wrong customer. The same goes for:

- the names above the panel's own, such as `example.com` for `panel.example.com`. A name below it no site can have;
- names below which everybody can have one, such as `co.uk` or `github.io`;
- domains of a removed project of somebody else, while it can [come back](backups.md).

They are told to ask you, or to [show that the name is theirs](#whose-domain-it-is) if the other customer never did. You see whose the other name is, and can **add it all the same**, on the site's page. Do so if both belong together, or if you give customers names below your own domain. What is below a name that a customer has is theirs then.

## Whose domain it is

Many domains lead to a server for years after their owners have left it. Whoever enters such a name next would get its visitors, its certificate and its mail. So a customer has to **show that a domain is theirs, if it led here before they entered it**. Until then, nothing is served under it, and it has no mail here.

They show it with a record in the domain's DNS. The site's page has it to copy: a `TXT` record with the name `_innkeeper.example.com`, and a word that is made for this customer. Innkeeper looks for it every minute at first, and **Look now** does so at once. It holds for all names below the domain, and the record can go again.

**Most people notice nothing of this.** They enter their domain while it leads to their old provider, and change its DNS then. Only its owner can do that, so it shows the same.

- **You can say so instead.** If you know that it is theirs, choose **I know that it is theirs** next to the record. What you add to their sites yourself needs nothing.
- **Nobody keeps others from their domain by entering it first.** If somebody else has entered it and never showed the record, the owner gets the domain with theirs. It leaves the other site at once, with its `www.`, and that customer gets an email.
- **If a domain is sold**, the new owner gets it in the same way, as soon as the old record is gone from its DNS. If both are there, the first one keeps it, and they have to ask you.
- **If you give a project to another customer**, its domains go with it.
- **After a customer has removed a domain**, it stays theirs for three months. After that, they have to show it again if it still leads here.

Your own projects need none of this. For domains whose [DNS is here](domains.md#who-may-have-which-domain), there is another rule.

## What projects reach of each other

**Nothing, but for what goes through the front door.** All projects share the server's own network. Without more, a Redis or a test server that somebody starts in their project would answer all others. Once a project on a server is a customer's, the server keeps the programs of all its projects apart: only the project itself reaches what it opens there, and so do Innkeeper and you.

- **Sites reach each other** as from everywhere else, by their domains.
- **Databases, mail and all else that is the server's own** answer as before. That is what runs as a service. What you or others on the staff start by hand over SSH, such as a tunnel, is closed to projects, too.
- **If two projects belong together**, such as a shop and its search, make them one project, or let the one talk to the other's domain.
- For the program that asks, it looks as if nobody were there: a connection ends after its time is up.

A small program in the server's kernel does this. If a server cannot have it, as in some containers that are sold as servers, its projects say so on their page. What they do not reach outside is in the guide to the [firewall](firewall.md#what-customers-projects-reach-inside).

## See what a customer sees

Somebody asks for help, and you want to see their panel as they do. On the customer's page in the console, choose **See what they see**, and say why. The panel opens in this browser tab as for somebody of the customer's who only reads. A bar at the top says whose panel it is.

- It ends with **Back to the console**, or after an hour.
- You can change nothing meanwhile, whatever your role is, and see no files, secrets and terminals. To change something for them, go back and do it as yourself.
- Your other tabs stay as they are.
- All of the [staff](staff-and-roles.md) can look.

**It is no secret.** The customer's owners see on their page **People** who looked, when, and the reason, for 90 days. It stands under **What happened lately**, too, with the name of your house in place of the person's. The [audit log](staff-and-roles.md#the-audit-log) keeps it for good.

## Who gets which emails

With an [email relay](setup-and-settings.md#email-relay), people hear when something is wrong with what is theirs:

| | You and your administrators | A customer's people |
|---|---|---|
| A site is down, or its certificate could not be renewed | of your own projects | of theirs |
| A project is full | of your own projects | of theirs |
| A [limit](plans.md#see-what-a-project-uses-and-what-it-reached) did harm, such as visitors who were turned away | of your own projects | of theirs |
| A backup failed, or there was none for a day | of your own projects and of Innkeeper; of customers' projects if these are many (three, or a quarter of them) | of theirs |
| Backups are gone or damaged | of all projects | – |
| A server or a service is down, a disk is full, an update failed | yes | – |
| Somebody [reported](reports.md) something that is hosted here | yes | no: you decide first, and then they hear why |

A customer's owners get these emails unless they turn them off. Members can turn them on. Guests get none. Everybody chooses under **Your account**, at *What we write to you about*.

The console shows you everything, also what only customers got an email about. As long as a customer has no owner yet, its projects count as yours.

Customers read what is wrong with their project, but not the names of servers or of the place where backups go.

## When somebody has lost their passkeys

With an [email relay](setup-and-settings.md#email-relay), your customers' people and their guests help themselves. They choose **Lost your passkeys?** on the sign-in page and enter their address. An email comes with a link, which works once, for 30 minutes. With it they make a new passkey, and are signed out everywhere else. A second email tells them that this happened, and what to do if it was not them. An address gets three such emails an hour.

The page says the same for every address, so nobody learns from it who has an account.

This works only for an address that somebody has shown to be theirs. Those who came in with a link from an email have done so. Whoever made their account [on the page of an order](shop.md#their-account) opens the link in the email for it. Until then, the page **People** says *Address not confirmed yet*, and no link can be sent there. If somebody without a confirmed address has lost their passkeys, make a link on the server, as below, and be sure that it is them.

Whoever can read somebody's emails can get in this way. A customer who does not want that turns it off, on the page **People**: **If somebody loses their passkeys**. Then:

- the customer's owners have the link sent to their people and guests, with **Change** beside the name, and **They have lost their passkeys**;
- to an owner, only you send one, on the customer's page in the console.

Without a relay, or for somebody on your [staff](staff-and-roles.md#recover-an-account), the link comes from the server:

```bash
sudo -u innkeeper innkeeper-core recovery-url --email anna@example.com
```

## When somebody leaves

**Remove** takes their role away. Their next click is refused, and what they have open, such as a terminal, a download or phpMyAdmin, closes within half a minute.

The page lists the **SSH keys** that they added, marked to be removed too. Leave out those that a program needs.

What Innkeeper cannot take back is what they know. Change the passwords of [databases](databases.md) that they used, and look at the administrators in [WordPress](wordpress.md).

Their account stays, as it may be used elsewhere.

## When something is wrong with a project

You can [suspend it](suspending.md): nothing of it runs, and nothing of it is lost. Its people read why, and change nothing until you let it go on.

## When somebody wants to leave altogether

Under **Your account**, at *Your data*, everybody finds:

- **Download my data**: a file with all that Innkeeper has about them. The EU's data protection law gives everybody a right to that (articles 15 and 20 of the [GDPR](https://eur-lex.europa.eu/eli/reg/2016/679/oj)). If somebody asks you by letter instead, tell them where it is. Their tickets are in it. [Your note](#a-note-for-all-of-you) about them, your notes in the tickets, and what you have elsewhere, such as in your emails, are not: you have to add those yourself.
- **Delete my account…** If they are the last owner of a customer, that is closed with it. So these things have to be done first, and the page says which, with a link to each: its projects are removed, its products have ended, no order is open, every bill is paid, and no money is left that is theirs.

What goes: their name, email address, passkeys, sessions and choices, and with the customer its address, its ways to pay (also at the payment service) and who is in it. They get an email that it is done.

What stays, and why:

| | |
|---|---|
| Bills, with the address on them | The tax office wants them, in Germany for eight years. The GDPR allows it (article 17 (3) (b)) |
| Who agreed to which terms | It shows what was agreed, for as long as somebody can go to court about it |
| Backups of removed projects | Until they are [too old](backups.md#removing-a-project) |
| The audit log | It has a number instead of the name: **Deleted user 1a2b3c4d**. What was done to customers or people before that has their names as they were then |

The last owner of the host itself cannot delete their account. Make somebody else an owner first.

## Remove a customer

A customer without projects can be removed, at the bottom of its page, once its products have ended, no order is open and its bills are settled. Its people lose their access. If one of its removed projects comes [back from its backups](backups.md) later, it is yours.

## The audit log

Who added, renamed or removed a customer, gave it places, made, moved or removed a project, invited or removed somebody or changed a role is in the [audit log](staff-and-roles.md#the-audit-log).
