# Resellers

A web designer makes twenty websites a year, and wants to look after their hosting, too. Then that designer is a **reseller** with you: a customer who has customers of their own on your server ([ADR-0068](../adr/0068-resellers.md)). They add these, give them projects and plans, answer their questions, and can do all of it under a name of their own. You keep the server, and say how much of it is theirs.

A reseller's customer cannot be a reseller, too. There is one level, and no more.

**Customers → Resellers** in the console is there in an installation [that sells](setup-and-settings.md#profiles).

## A plan for resellers

It says how much one reseller may have, on the page **Resellers**:

| | |
|---|---|
| **Customers**, and **Projects** | How many, of all their customers together. Empty for no limit |
| **Disk space** | Of all these projects together |
| **The largest project that they can make** | One of your own plans. No project below them gets more than it, of anything: memory, sites, databases, mailboxes and all else |
| **They may promise more disk space than that** | Most customers use less than their plan says. Without the tick, the plans of all their projects have to fit into the disk space. With it, what is used has to. If it does not, they can make nothing new. No site stops for it |
| **They may have a name of their own** | See [below](#a-name-of-their-own) |
| **They may sell to their customers here** | With a shop, bills and books of their own. See [Resellers who sell](resellers-who-sell.md) |

If you change the plan, that counts at once for everybody who has it. What is there already stays, also if it is more. Only a smaller *largest project* reaches what is there: each project below them gets no more than that from then on.

**Memory and processors have no sum.** Each project has its limits, but there is none for all projects of one reseller together. So let the largest project, times the number of projects, be something that your server can live with.

## Make somebody a reseller

- **By hand**: on the customer's page, under **Let them sell in turn**, choose the plan.
- **In the shop**: a [product](products-and-prices.md) of the kind **Being a reseller** has a plan for resellers. Whoever orders it and pays by card is a reseller at once, and with a transfer as soon as the money is there. Another plan and the end are changes of that product.

**Give them customers who are yours now** on the page **Customers**: choose **Give some to a reseller…**, tick them, and say who looks after them from now on. For projects without a customer, do the same under **Accounts**. The page says for each whether it worked. A customer who has products, open bills or orders with you stays with you until these are over. You take customers back the same way, or on their page with **Take them over**. If their reseller [sells to them here](resellers-who-sell.md#take-their-customers-over), you say whether that ends.

A customer who goes to somebody else keeps their projects as they are. If the reseller has a name of their own, their people [need new passkeys](brands.md#give-a-customer-another-brand), and get an email about it.

**From an old server**: if it had resellers, the page of [that server](moving-a-server.md) lists them with the accounts that were theirs. Choose who each of them is here, and one click gives them these projects.

## What they can do

They sign in as before, and find **Your customers** beside their own projects: the pages that you know, with what is theirs.

| | Owner | Member | Read only |
|---|---|---|---|
| See their customers, projects and tickets | yes | yes | yes |
| Add customers and projects, change them, suspend them, answer tickets | yes | yes | no |
| Plans, the people of their customers, the name and look | yes | no | no |
| Sales, [if they sell here](resellers-who-sell.md) | yes | no | no |
| [Programs](programs.md#your-resellers-programs) and webhooks | yes | no | no |

- **Plans** are theirs. They make as many as they like, each at most as large as you allow.
- **They suspend** a project as you do, and only they let it go on. If you have suspended one, only you do. Both can be so at the same time.
- **They can look as one of their customers.** Their customer sees who did, as with you.
- **Many domains at once**: a [new address, or another record](domains.md#the-same-change-in-many-domains), in all that they tick.

They never see your servers, your other customers, your plans, your sales, or the audit log. Reports about a website below them come to you, as you are the one with the server. Domains that you register, and moves from other servers, are not for resellers yet.

**Their programs** can work with Innkeeper as yours do, such as [a WHMCS of their own](whmcs.md#for-a-reseller). They reach the reseller's customers alone ([more](programs.md#your-resellers-programs)).

**You see and can do everything**, also with their customers. On the page **Customers**, each has the name of whoever looks after them.

**You sell nothing to their customers.** A reseller's customer finds none of your products and terms, and gets no bill of yours. The reseller can [sell to them here](resellers-who-sell.md), if you allow it. If they do not, there is no shop at their address, and no page to cancel a contract, as Innkeeper knows of none.

## A name of their own

If their plan allows it, a reseller gives themselves a name, a look and an address for the panel, under **Name and look**. It works like [your brands](brands.md), and all their customers belong to it. These find nothing of you there, but for [what a brand does not hide](brands.md#what-it-does-not-hide). Without a name of their own, their customers see yours.

What could harm you or others is stricter than with yours:

- **The address has to lead to your server first**, before they can take it. Nobody gets a name that belongs to somebody else.
- **Your relay sends for them only from the domain of that address**, or one above it. For any other, they enter a relay of their own, which has to be on the internet.
- **A name that looks like that of a bank or a large company is refused.**

They themselves go on signing in at your address, as they are your customer.

## Tickets

What their customers ask, they answer, under their name. You read these tickets under **Resellers’** in the list, they do not count as waiting for you, and you do not answer there.

**Pass it on** asks you, from the page of the ticket. That is a ticket of its own between them and you. Their customer hears nothing of it, and gets the answer from them.

If the customer answers an email instead of writing in the panel, that goes to the address under *Where its customers write to*, and not into the ticket.

## If a reseller does not pay

Their customers have perhaps paid, but them, and not you. So this goes in two steps:

1. **The reseller is stopped.** For a [bill that is not paid](late-bills.md), Innkeeper does it on the day that the letters say. They still see everything and answer tickets, but nothing new is made any more, by them or by their customers, and they change nothing. If they [sell here](resellers-who-sell.md#stop-them-or-take-the-right-away), their shop closes, and what they have sold goes on. **Every website goes on.** Once the money is there, it is over by itself.
2. **You suspend what is below them, if you want to**: on their page, **Suspend the projects of their customers**. First it says how many websites of how many customers that stops. The people of these projects read your reason in the panel, so say there whom they can ask. One click lets all of them go on.

You can stop a reseller by hand as well, for any reason that you write there.

**One case is different.** If a bank says that a card was stolen, and the reseller is [new](shop.md), all below them is suspended at once: whoever pays with a stolen card has made these customers up. You look at it, and let it go on if all is well.

**If their product ends** while they still have customers, they stay stopped, and you get an email. Take these customers over, or give them to somebody else. Whoever has no customers any more is no reseller any more, and stays your customer.

## Before you begin

- **Have a contract** with your reseller that says who answers for what: who may be a customer, who takes a website down after a report, what happens to the customers when it ends. Innkeeper does not write one for you.
- **You answer for your server** to the authorities, whoever put a website there.
- If a reseller's customers buy from them, the reseller needs terms, an imprint and bills of their own: [here](resellers-who-sell.md), or elsewhere.

The threats and what is done about them are in the [threat note](../security/threat-note-resellers.md).
