# Resellers who sell

Your [reseller](resellers.md) looks after websites here, and writes the bills for them somewhere else. With your word, they can do that here, too: with products, a shop, bills, payments and books of their own ([ADR-0069](../adr/0069-several-sellers.md)). **They are the seller, and not you.** Their customers have a contract with them, pay them, and read their name on the bill. You sell your reseller a plan, as before.

The first part of this page is for you, the host. [The second](#for-the-reseller) is for your reseller: send it to them.

## For the host

### Allow it

On the page **Resellers**, change the plan of theirs: tick **They may have a name of their own**, and then **They may sell to their customers here**. It counts at once for everybody who has that plan. Whether they do so is up to them.

What you allow stays the limit. **What they have sold counts, also if it is not made yet.** When their projects or their disk space are used up, their shop offers nothing that needs more of it. So nobody pays them for something that your server then does not make.

### What you see, and what you do not

| You see | You do not see |
|---|---|
| Their customers, by name, with their people, projects and websites | What these have bought, for how much, and what they owe |
| That the reseller sells, as whom, and whether their shop is open | Their products, prices, vouchers, bills, books and numbers |
| In the audit log, who did something about their sales, and what kind of thing | What it was about, and for how much |
| That a website stands still for a bill that was not paid, with the number of that bill | The bill |
| The name of a product, where somebody looks at the place that came with it | Its price |

You need the fourth to answer when somebody asks why a website is down. All of it is in your database, of course, and on your server you can read that. Your console does not show it, and your programs do not hear of it.

**The money never comes to you.** They connect their own account with Stripe, or have people pay to their bank. Their key is stored sealed, as yours is, and shown to nobody.

### Your part

- **Their customers' addresses and bills are on your server.** So you process data for your reseller, now also this. It belongs into the contract that you have with them.
- **Emails go through your relay**, or one of theirs. If yours stands still, so do their bills.
- **Backups** are yours. After a [restore](recovery.md), each firm here has to look at its numbers of bills before it goes on, so tell them.

### Stop them, or take the right away

If you [stop a reseller](resellers.md#if-a-reseller-does-not-pay), or take *They may sell* out of their plan, their shop closes, and they sell nothing new. An order that waits can only be refused.

**What runs, runs on**: their customers' websites, bills, reminders and payments. These people have paid, or will. The reseller goes on reading their sales, and does what these need.

### Take their customers over

Somebody gives up their business, or does not answer any more. Then their customers need somebody.

On the page of a customer, choose **Take them over…**, or tick several on the page **Customers**. Whoever has something from the reseller stays, unless you tick **End what they have from** the reseller. With it, today:

- the contracts with the reseller end. **You do not take them over**: that takes the word of all three, and Innkeeper cannot know what was paid already;
- **their websites and mailboxes go on**, with the limits that they have. What stood still for a bill of the reseller's goes on, too;
- nobody writes a bill or a credit note in the reseller's name. What was still to be paid, or was paid for a time to come, is between those two;
- each customer gets one email: that you look after them from now on, what has ended, and that you will say what it costs. **Do that**, as nobody bills them until you give them a product of yours.

**If the reseller sells in a program of their own**, such as [WHMCS](whmcs.md#for-a-reseller), it is the same: tick it, and what that program sold here is yours to look after. It finds nothing of these customers any more.

If they knew the panel by the name of the reseller, they [need new passkeys](brands.md#give-a-customer-another-brand).

**Whoever has no customers any more can stop being a reseller.** Their firm stays, as the law wants its books kept for years. Their owners still sign in, find **What you sold**, and can take the books along. So such a customer cannot be removed.

The threats and what is done about them are in the [threat note](../security/threat-note-several-sellers.md).

## For the reseller

Your host lets you sell here. Then your customers order at your address, get their bills from you and pay you, and their website is there a minute later.

### Before you begin

You become a seller, with all that belongs to it. Your host does not do these for you, and neither does Innkeeper:

- a **tax adviser** who says which taxes you charge, and whether [these bills are enough in your country](bills.md#before-the-first-bill);
- **terms, a privacy notice, and a page that says who you are**. What Innkeeper writes by itself, you should have read as well;
- an **account at [Stripe](https://stripe.com)**, if people are to pay by card. With a bank account alone, they send transfers;
- **somebody who looks each day** at orders that wait, and at questions.

The guide [Your first sale](first-sale.md) is written for hosts. Steps 3 to 7 are the same for you.

### Begin

1. Give yourself [a name, an address and a sender](resellers.md#a-name-of-their-own), under **Name and look**, if you have none.
2. Under **Sell here**, choose **Sell here as …**. That is for an owner of yours, with their passkey.
3. Go through the pages: **Seller**, **Taxes**, **Products**, **Terms**, **Ways to pay**, **Renewals**, **Not paid**. A product of the kind *Hosting* has one of your own [plans](plans.md).
4. Under **Shop**, give new sites **a domain of yours**. Until a customer brings their own domain, their site is at a name below it. At the provider of its DNS, enter the record with the star first, as the domain has to lead here before it is taken. Best is one that you use for nothing else ([why](setup-and-settings.md#addresses-for-new-sites)).
5. The same page says what your shop still needs. Then open it. It is at your address, with `/store` at the end.

**Only your owners see money**, and hear of it: emails about orders that wait, or a card service that does not answer, go to them. Which ones they want is under **Your account**. Members go on looking after customers and projects.

### What is different from a host's

- **You sell hosting, extras and what you do by hand.** Domains and plans for other resellers are your host's.
- **If your shop shows less than you have on sale**, your projects or your disk space are used up. The page *Shop* says so. What you have sold and is not made yet counts. The overview says how much is left, and your host can give you more.
- **A customer who wants a larger plan** needs room for that, too.
- **Your host does not see what you sell**, and not for how much. They see your customers, their projects and websites, and that one stands still for a bill of yours, with its number.
- **If your host stops you**, your shop closes. All that you have sold goes on, and so do its bills.
- **If your host takes a customer over**, what they had from you ends on that day. Their bills stay in your books. If they have paid you for a time to come, give that back: open the bill, and **take a part of it back**. They do not find you in their panel any more, so write to them yourself.
- **If you give it up**, you still sign in, and find your bills and books under **What you sold**. Keep them for as long as your country says.

**Programs of yours** can work with it: one for the books that fetches your bills, or a billing program that you have already. See [Your resellers' programs](programs.md#your-resellers-programs).
