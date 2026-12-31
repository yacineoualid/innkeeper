# Reports of others

Sooner or later, something harmful is on a server on which others have something: a false page of a bank, somebody else's pictures, spam. Those who find it have to be able to tell you, and you have to answer. The design is in [ADR-0052](../adr/0052-strangers.md), decisions 21 to 25.

**In the EU, this is the law for every host, however small** (the [Digital Services Act](https://eur-lex.europa.eu/eli/reg/2022/2065/oj)): a way to report things that anybody finds and can use (article 16), an answer with the decision, reasons for whoever you suspend (article 17), and an address for the authorities and one for customers (articles 11 and 12). Innkeeper has the pages and the letters for it. Have a lawyer read them once, and what your terms say about it.

You need the role owner or system administrator on the [staff](staff-and-roles.md). The page is there as soon as others can have something on your server, whether or not you sell anything.

## The page

Anybody can open `/report` at your panel's address, such as `https://panel.example.com/report`, without signing in. It is in German and English. Links to it are at the foot of the shop and of the sign-in page, and on the page that visitors of a suspended site see.

**Put a link to it on your own website, too**, beside your imprint. If you name an address for abuse where you got your IP addresses, name this page there as well.

It asks what it is, for the addresses, what is wrong, and that whoever writes believes all of it. A name and an email address can be left out; then they hear nothing more from you.

## When one comes in

You and the others who look after projects get an email, unless you [turned that off](monitoring.md) under **Your account**. In a flood of reports, one email is about many. Whoever sent the report gets an email that it came in. Both need an [email relay](setup-and-settings.md#email-relay).

**Tickets → Abuse reports** in the console lists what waits. What can do the most harm comes first: abuse of children, false pages, harmful files. For each, you see:

- **where it is**. These are no links on purpose. Look at such a page only in a browser in which you are signed in nowhere;
- **whose it is**: the project and its customer, whether they are [new](customers.md#new-customers), and how many other reports there were about it. Innkeeper finds that when the report comes in;
- **who sent it**, if they said so. Do not tell the customer.

Look at it, and then choose:

| | When | What happens |
|---|---|---|
| **Suspend…** | It is there, and it is bad | You say why, as [below](#say-why). The project stands still within seconds, its owners get a letter, and whoever sent the report hears that you suspended it |
| **Dealt with otherwise…** | The customer has removed it, or you have | Whoever sent the report hears that it is removed or put right |
| **Nothing to do…** | You find nothing wrong | Whoever sent the report hears that, and what they can do if they see it otherwise |

If others wait about the same project, you can answer them in one step.

**Be quick.** You are not liable for what customers do as long as you do not know of it. From the report on, you know. A false page takes most of its victims in the first hours.

**If a site was broken into**, its owner is a victim as well. Suspend it, and [repair it together](suspending.md#repair-a-site-that-was-broken-into).

## Sexual abuse of children

- **Do not copy it, and do not send it to anybody**, not even as proof. In many countries, having it is a crime.
- Suspend the project. Do not remove it, and leave its files as they are.
- Tell the police at once. In the USA, the law wants you to tell the [CyberTipline](https://report.cybertip.org/).

In the EU, you also have to tell the police at once if you learn of any other crime that threatens somebody's life or safety (article 18).

## Say why

When you [suspend a project](suspending.md), whether for a report or for something that you found yourself, choose what is wrong:

- **somebody broke into it**;
- **it is against the law**;
- **it is against your terms**;
- **something else**.

For the two in the middle, the EU wants the customer to hear all of this, so the form asks for it: what happened, which law or which clause of your terms, why it applies, how you know of it, and for how long it is. The owners get a letter with that, in their language, and with what they can do if they think that you are wrong. It cannot be turned off for these two. The project's page shows it, too.

The letter does not name who reported it. Do not write it into the reason, either.

**Somebody who says that you are wrong writes to your address for customers.** Read it, look again, and answer. That has to be done by a person.

## Where others reach you

At the foot of **Abuse reports**, owners enter what the page shows:

| | |
|---|---|
| **Email address for customers** | Also for whoever thinks that a decision is wrong. A person has to read it. Without one, it is the address of [who sells](products-and-prices.md) |
| **Email address for the authorities** | For courts and offices of the EU and its countries. Without one, it is the one for customers |
| **Languages for the authorities** | At least one official language of the country in which you are, and one that many in the EU understand, such as English |

If you host for others and sell nothing here, there is no address until you enter one.

## Copyright in the USA

If you are in the USA, or have customers whose content somebody there could complain about, the law of the USA (title 17, section 512) keeps you from being liable for what customers copy, if you:

1. name an agent to the [Copyright Office](https://www.copyright.gov/dmca-directory/), and renew that every three years;
2. enter the same agent under **Where others reach you**, with their address and telephone number. The page then shows them;
3. act on reports quickly, and pass on what the customer answers;
4. have a rule for customers who do it again and again, tell them, and keep to it.

Reports about copyright then ask for all that this law wants, up to the signature. The letter to the customer says how they can object.

## What is kept

Names and addresses of those who sent a report are deleted a year after your decision, and the report after four years. The [audit log](staff-and-roles.md#the-audit-log) has who decided what.

## Good to know

- **Not every report is true.** Some try to get a competitor off the net. That is why a person decides.
- **From one network, 20 reports can come in at once**, then one every three minutes. Whoever has more reads your address for customers.
- **An IP address** says only that it is your server. Look at which project sends much, under [monitoring](monitoring.md) and in the [mail queue](mail.md#what-became-of-a-message).
- **Larger hosts have to do more**, such as a yearly report with numbers. In the EU, that begins with 50 people or 10 million euros a year.
