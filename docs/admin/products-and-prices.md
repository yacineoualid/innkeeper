# Products and prices

What you sell, at which prices, and as whom. It is under **Sales** in the console, for a commercial hosting service. A personal server has no such page.

**Nobody is billed yet.** Taxes, invoices, payments and the shop come one after the other, as [the plan](../p3-plan.md) has it. What you enter here is what they will use.

Owners and staff with the role *Billing* can change all of it. Auditors can read it. System administrators and support do not see prices ([staff and roles](staff-and-roles.md)).

## Who sells

**Sales → Seller** has what your invoices will say about you. It begins with what the setup asked. The setup has your address as one text, so put the postcode and the city into their own fields, look through the rest, and save it.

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
| **Something else** | Nothing on a server. It is only on the bill | An hour of work, moving a site |

The kind stays for ever; all else can change. The name will be on the invoice, and the description is for those who buy it.

**Who can get it** is one of four:

- **Being prepared**: nobody yet.
- **On sale**: everybody, once there is a shop. It needs a price.
- **On request**: customers to whom you give it.
- **Retired**: nobody any more. Who has it keeps it.

A plan with which something is sold cannot be removed.

## Prices

A product can have a price for each currency and each period: once, each month, every 3 or 6 months, each year, every 2 or 3 years.

- **Each currency has prices of its own.** Nothing is converted. You decide that something costs 5 euros and 6 dollars.
- **A setup fee** comes on top of the first payment.
- **Tax** is in the amount, or comes on top of it. Consumers in Europe have to read prices with tax. Firms usually compare prices without.
- Enter amounts without anything between thousands: `1190.00`, or `1190,00`. What could mean two things, such as `1,190`, is refused. Currencies have as many digits after the point as they really have: none for the yen, three for the Tunisian dinar.

**A new price is for those who take the product from then on.** Whoever has it keeps the price at which they took it, until you raise it for them on purpose. That will come with the billing. **Earlier prices** shows all that a product had, when, and how many still have it at each.

A changed *plan* is another matter: it holds for [all projects that have it](plans.md), at once. So does a change to what an extra gives.

## Give a customer a product

Open the customer under **Customers**. **What they have** lists their products, with prices for those who may see them. **Give them a product** adds one:

- **Hosting** gives them a place for one project, in which they [make it themselves](customers.md). Three projects are three products, so each can end by itself. Or choose a project that they have already: it belongs to the product from then on, and gets its plan. That is how you begin with customers from before.
- **An extra** is for one of their projects. It has more at once: what the extra gives comes on top of the plan, and of any exception you made.
- **Something else** is only noted.

**We agreed on another amount** is for a price that you made for this customer alone. It stands beside the usual one, with who agreed to it. You can agree on one later, too, or go back.

A customer pays in one currency for all that they have. The first product decides which.

**End** takes a product back:

- What an extra gave is gone at once. Nothing that is there is taken away: a project with more on its disk than its plan allows keeps it, and can add nothing.
- Hosting with a project in it asks first. The project can stay as it is, and belongs to no product any more. To have it gone, remove it before.

What somebody had stays in the list, and a product that anybody has or had cannot be removed. Retire it instead.

**Places for projects** on the same page are for projects without a product, such as gifts, or where you sell nothing.

## What customers see

A customer's owners have a page **What you have** in the panel: their products, prices, projects, and what they had. Members and those who only read see the projects, as before, and no prices. Nor do [your support and system administrators](staff-and-roles.md): they see on the customer's page what there is, without what it costs.
