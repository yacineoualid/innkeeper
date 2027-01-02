# Products and prices

What you sell, at which prices, on which terms, and as whom. It is under *Money* in the console: **Products and plans**, and **Seller and taxes**, for a commercial hosting service. If you have customers already and want to begin, press [**Sell from this server**](setup-and-settings.md#sell-from-this-server) in the settings.

[Bills](bills.md) are written from what you enter here, and [come by themselves](renewals.md) if you want. You give customers what they have, or they order for themselves in [the shop](shop.md).

Owners and staff with the role *Billing* can change all of it. Auditors can read it. System administrators and support do not see prices ([staff and roles](staff-and-roles.md)).

## Who sells

**Seller and taxes → Seller** has what your invoices will say about you. It begins with what the setup asked. The setup has your address as one text, so put the postcode and the city into their own fields, look through the rest, and save it.

| Field | What to enter |
|---|---|
| Legal name | As it is in the register, or your own name |
| Name that people know | Your brand, if it is another name |
| Tax number | The VAT number if you have one, or another tax number |
| Registration | The number and the register, such as *HRB 12345, Amtsgericht Berlin* |
| Bank account | For customers who pay by transfer. An IBAN is checked: one that was mistyped is refused |
| Currency | New prices begin with it |

Saving asks for your passkey, if you have not used it for some minutes: whoever changes the bank account decides where your customers' money goes. The [audit log](staff-and-roles.md) has each change.

## Products

A product is one of three things:

| Kind | What it does | For example |
|---|---|---|
| **Hosting** | The place for a project with one of your [plans](plans.md) | *Small hosting*, 5 euros a month |
| **Extra** | More of something for a project that is there | 10 GiB, five mailboxes |
| **Something else** | Nothing on a server. It is only on the bill. Say whether people do it: that matters for the [tax](taxes.md#who-pays-what) | An hour of work, moving a site |

**Products and plans → Products** lists them, with what each costs in your currency, how many have it, what it brings you a month without tax, and who can get it. **New product** asks what it is, for its name, its prices, and who can get it. The kind stays for ever; all else can change. The name will be on the invoice, and the description is for those who buy it.

**Each product has a page of its own.** Choose its name:

- how many have it, what it brings each month, and how many of them end on a day that is known;
- **What it costs**, with **Change the prices** and **Earlier prices**;
- **What is in it**: the plan, or what there is more of. A change there holds at once for all who have it;
- **What people read**, in each language, and beside it how that looks;
- **Who can get it**;
- **Give it to somebody…** asks for the customer, and leads to their page, where you [give it to them](#give-a-customer-a-product).

**Who can get it** is one of four:

- **Being prepared**: nobody yet.
- **On sale**: everybody, in [the shop](shop.md). It needs a price.
- **On request**: customers to whom you give it.
- **Retired**: nobody any more. Who has it keeps it.

A plan with which something is sold cannot be removed.

### In German and English

A product can have a name and a description in the other language, too: under **Change the words**, at **In German, too** or **In English, too**. Customers read theirs in the panel, on bills, in emails and in the shop. Which one that is stands in their [billing details](taxes.md#who-a-customer-is). Whoever chose nothing reads your usual one, which you set under **Bills**.

What is there in one language only is shown in that one. Bills that are written already stay as they are.

## Prices

A product can have a price for each currency and each period: once, each month, every 3 or 6 months, each year, every 2 or 3 years.

- **Each currency has prices of its own.** Nothing is converted. You decide that something costs 5 euros and 6 dollars.
- **A setup fee** comes on top of the first payment.
- **Tax** is in the amount, or comes on top of it. Consumers in Europe have to read prices with tax. Firms usually compare prices without.
- Enter amounts without anything between thousands: `1190.00`, or `1190,00`. What could mean two things, such as `1,190`, is refused. Currencies have as many digits after the point as they really have: none for the yen, three for the Tunisian dinar.

**A new price is for those who take the product from then on.** Whoever has it keeps the price at which they took it, until you [change it for them](renewals.md#another-price-for-those-who-have-it) on purpose. **Earlier prices**, on the page of the product, shows all that it had, when, and how many still have it at each.

A changed *plan* is another matter: it holds for [all projects that have it](plans.md), at once. So does a change to what an extra gives.

## Give a customer a product

Open the customer under **Customers**. **What they have** lists their products, with prices for those who may see them. Behind **Sell, change or end something**, **Give them a product** adds one:

- **Hosting** gives them a place for one project, in which they [make it themselves](customers.md). Three projects are three products, so each can end by itself. Or choose a project that they have already: it belongs to the product from then on, and gets its plan. That is how you begin with customers from before.
- **An extra** is for one of their projects. It has more at once: what the extra gives comes on top of the plan, and of any exception you made.
- **Something else** is only noted.

**We agreed on another amount** is for a price that you made for this customer alone. It stands beside the usual one, with who agreed to it. You can agree on one later, too, or go back.

A customer pays in one currency for all that they have. The first product decides which.

**End** takes a product back:

- What an extra gave is gone at once. Nothing that is there is taken away: a project with more on its disk than its plan allows keeps it, and can add nothing.
- Hosting with a project in it asks first. The project can stay as it is, and belongs to no product any more. To have it gone, remove it before.

What somebody had stays in the list, and a product that anybody has or had cannot be removed. Retire it instead.

**Places for projects** on the customer's page are for projects without a product, such as gifts, or where you sell nothing.

## Vouchers

Codes with which somebody pays less. They are under **Products and plans → Vouchers**, and **New voucher** makes one ([ADR-0051](../adr/0051-the-shop.md)). People enter one in [the shop](shop.md), and you do when you give a customer a product.

| It takes off | For how long |
|---|---|
| **A part of the price**, such as 25 % | The first period, some periods, or as long as they have it |
| **An amount**, such as 4 euros of each price | The same |
| **The fee at the beginning** | Once |

- **Limits**, if you want some: only for some products, only if it is paid by the year, only for new customers, a number of uses, a first and a last day.
- **What a voucher promises cannot be changed.** Stop it, and make another one. Who has used it keeps what it promised, also after its last day.
- **The bill says it**: "Small hosting (bakery), less 50 % (WELCOME)", with the lower price. If they end it early, they get back a part of what they paid.
- **It ends if they change** to another product, or if you agree on a price with them.
- **Nothing to pay, no bill.** If the first month is free, the first bill comes for the second.

*New* is who never had anything here. Somebody with a second email address looks new.

## Your terms

**Seller and taxes → Terms** has your own texts, such as the terms of service or the privacy notice. Innkeeper brings none but [one of the law](#withdrawal-within-14-days): they have to fit your business, and a text that is wrong for your country is worse than none.

**Add a text** takes plain text. A line that begins with `#` is a heading, one with `-` an item of a list, and words between `**` are bold. Links stay text, with their address.

- **A version never changes** once it is published. To change a text, publish a **New version**. All earlier ones can still be read.
- **Holds from** is the day from which it holds, for example a month from now. Until then, the version before it holds. Days are those of UTC.
- **Ask customers to agree** has their owners asked in the panel, on their first page. Without it, they are only told. Which one you need is a question for your lawyer: it depends on the text, on what you change, and on the country.

With an [email relay](setup-and-settings.md#email-relay), the owners of all customers get an email about each new version.

**What they agreed to** on the customer's page has who agreed to which version, when, and from which address. That stays known as it was, also once the person or the customer is gone. Nobody on your staff can agree for a customer. Innkeeper turns nothing off for those who do not agree.

**Retire** has a text hold no longer. One that nobody agreed to is removed.

**What it is** says what a text is for, so that the shop knows where it belongs: at the foot of its pages, next to the order, or in the email that confirms one. There is one text of each kind, and any number of others.

**In German, too** has the same text in the other language. It is published with the version, and does not change afterwards either. Customers read the one of their browser, and can switch. If the two do not say the same, that is your risk: many contracts say which one counts.

### Withdrawal within 14 days

The EU has a [model text](https://publications.europa.eu/resource/celex/02011L0083-20220528) with which consumers are told how to withdraw, and a form for it. Whoever uses it as it is, and fills it in right, has told them what the law wants. So here, Innkeeper has a text for you: choose *Withdrawal within 14 days*, and **Begin with the EU's model text**. Your name, address, telephone number and email address are filled in, in both languages. If one of them changes, publish a new version.

It is the text for services, with the button to withdraw that shops need since June 2026. The page to which it leads [is there already](shop.md#withdrawing). For the UK, the law has [a model of its own](https://www.legislation.gov.uk/uksi/2013/3134/schedule/3), which speaks of cancelling.

### Which texts hosts usually need

This list is a beginning and no legal advice. Have somebody look at it who knows the law where you and your customers are.

| Where | Text | What for |
|---|---|---|
| EU | Terms of service | What you owe each other. They have to say what may not be hosted, and what you do about it ([Digital Services Act, article 14](https://streamlex.eu/articles/dsa-en-art-14/)) |
| EU, UK | Privacy notice | Which data of your customers you keep, what for, and for how long ([GDPR, article 13](https://gdpr-info.eu/art-13-gdpr/); [UK GDPR](https://www.legislation.gov.uk/eur/2016/679/article/13)) |
| EU, UK | Agreement on processing data | For the data of other people in your customers' sites and mailboxes ([GDPR, article 28](https://gdpr-info.eu/art-28-gdpr/); [UK GDPR](https://www.legislation.gov.uk/eur/2016/679/article/28)) |
| EU, UK | Withdrawal within 14 days | For consumers who buy at a distance ([Directive 2011/83/EU, article 9](https://www.legislation.gov.uk/eudr/2011/83/article/9); [UK, regulation 30](https://www.legislation.gov.uk/uksi/2013/3134/regulation/30)) |
| EU, UK | Who you are | Name, address, email, register and VAT number, easy to find ([Directive 2000/31/EC, article 5](https://lawplayer.com/eu/act/32000L0031); [UK, regulation 6](https://www.legislation.gov.uk/uksi/2002/2013/regulation/6)) |
| EU | Leaving for another host | The Data Act wants [terms for changing the provider](https://www.bundesnetzagentur.de/EN/Areas/Digitalisation/DataAct/background/3-provider/artikel.html) in contracts for cloud services, of small providers too. Whether your hosting is one is a question for your lawyer |
| USA | Terms of service | What you owe each other, and what may not be hosted |
| USA | Privacy policy | California wants one from every commercial site that [collects data of people there](https://oag.ca.gov/privacy/facts/online-privacy/privacy-policy) |
| USA | Copyright policy | Whom to write to about stolen works, and that you end the accounts of those who do it again and again. Both, and an [agent named at the Copyright Office](https://www.copyright.gov/dmca-directory/), are among the conditions for [not being liable](https://www.law.cornell.edu/uscode/text/17/512) for what customers upload |
| USA | Renewal by itself | What it costs, how often, and how to stop it, clear before they buy. [California](https://codes.findlaw.com/ca/business-and-professions-code/bpc-sect-17602/) wants consent to that apart from the rest, and other states have rules, too |

## What customers see

A customer's owners have a page **What you have** in the panel:

- each plan with its price, [their tax](taxes.md), and how much of the disk, the websites, the mailboxes and the databases their project uses;
- domains, extras and other things in one list, each with its price and until when it is paid;
- at the side, *Something more*: what you have [on sale](#products), and domains if you [sell them](selling-domains.md);
- your [terms](#your-terms), and what they had. If they have to agree to something, that comes first.

One of these things opens beside the list. There they [take another one](renewals.md#another-plan-or-period), end it, or withdraw from it if the law lets them. What they owe and paid, and their [billing details](taxes.md#who-a-customer-is), are under [Bills](bills.md#what-a-customer-sees).

Members and those who only read see the projects, as before, and no prices. Nor do [your support and system administrators](staff-and-roles.md): they see on the customer's page what there is, without what it costs.
