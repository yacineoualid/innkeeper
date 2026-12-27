# 0045. Products, prices, and who sells them

- **Status**: Proposed (decided by the owner on 2026-12-26, accepted with its merge)
- **Date**: 2026-12-26

## Context

The first slice of the [P3 plan](../p3-plan.md). Before anybody can be billed, Innkeeper has to know who sells, what, and at which price, and who has what since when. Everything after this slice stands on it: taxes, invoices, subscriptions, the shop.

What exists:

- **The setup asks a commercial host** for a legal name, an address, a tax number and a currency since P0, and does nothing with them.
- **Plans** ([ADR-0035](0035-plans-and-a-fair-share.md)) say what a project may have. They have no prices.
- **Places**: staff say how many projects of which plan a customer may have, and its owners make them. An order was to add places.
- **The role *Billing*** on the staff, which can only look so far.
- **The switch *commerce*** of the two commercial profiles, which shows nothing yet.

## Decision

### Money

1. **An amount is a whole number of the smallest unit, with its currency**: 1,190 and EUR is 11.90 euros. It is so in the database, in the contract, in Go and in the browser. There is no floating point number anywhere, and a test refuses one in the packages for money and sales.
2. **Not every currency has cents.** The yen has none, and the Tunisian dinar has three decimals. A table of all currencies of ISO 4217 comes with Innkeeper.
3. **Sharing an amount loses nothing.** Ten euros in three parts are 3.34, 3.33 and 3.33. The same rule holds wherever something is shared: days of a month, the tax on several lines, a discount over an order.
4. **Two currencies are never added.** The attempt is a mistake in the program, and is an error and not a number.

### Who sells

5. **Console → Sales → Seller** has what the setup asked, and what an invoice needs besides: the registration number, the bank account, an address for questions about bills. What was wrong can be corrected at any time. An invoice keeps what was right on its day (slice 3).
   - The address is in parts, as e-invoices need the city and the postcode apart. The setup has one text. So somebody looks through it once, and saves it.
   - It says where customers send their money. So saving it needs a recent passkey, and the audit log has the ends of the old and the new account number.
6. **One seller for an installation.** Several come with P4, for resellers. The tables have the seller's ID from the start.

### What is sold

7. **A product** has a name, a text for those who buy it, and one of three kinds:

   | Kind | What it does | For example |
   |---|---|---|
   | **Hosting** | A project with a plan of P2 | *Small*, 5 euros a month |
   | **Extra** | More of something for a project that is there | 10 GB, five mailboxes |
   | **Something else** | Nothing on the server; it is on the bill | An hour of work, moving a site |

   Domains come with slice 9.
8. **Prices** are for a currency and a period: once, or each month, quarter, half-year, year, two or three years. A price can have a fee at the beginning.
9. **Each currency has prices of its own**, which the host enters (Q1). Nothing is converted.
10. **A price says whether tax is in it.** Consumers in Europe read prices with tax, firms and most Americans without. Which one a shop shows is settled in slice 2. But each price has to say from its first day what was meant.
11. **A price is never changed. It gets a successor.** Who has a product keeps the price at which they took it (Q2). The host sees how many customers have which price. Raising it for those too is a step of its own, with a letter before it, and comes with the subscriptions in slice 4.
    - A plan's *limits* go on changing for all at once, as ADR-0035 has it. A better plan is a gift, a higher price is not.
12. **On the shelf**: a product is being prepared, on sale, for sale only to those whom the staff give it, or retired. Who has a retired one keeps it. A product that somebody has or had cannot be deleted, as its name is on their bills.
13. **Extras add to what the plan says.** 10 GB from the plan and two extras of 5 GB are 20 GB. An exception that staff made for a project replaces the plan's number, as before, and extras come on top of that. All of it goes through the one place that counts since P2.

### What a customer has

14. **A subscription** is a product that a customer has: since when, at which price, for which project. The staff can agree on another price for one customer; it stands beside the usual one, with who did it.
15. **Hosting gives a place.** The customer's owners make their project in it, as today, and the project belongs to that subscription from then on (Q3). So it is clear what ends when one of three ends.
    - *Places* that staff gave without a product stay, for hosts who sell nothing and for gifts. The page shows both.
    - A project that is there already can be put under a new subscription. This is how a host from P2 begins. It gets the product's plan.
   - From then on, the plan of the project is the product's, and the product's plan stays as long as somebody has it. Exceptions are possible as before. Another plan is another product; a customer changes over in slice 4.
   - Hosting that has a project does not end just so. Whoever ends it says that the project stays, or removes it before.
16. **A customer has one currency**, that of their first subscription. An invoice and what somebody owes cannot be in two. It can be changed once nothing is open.
17. **In this slice, staff give and end subscriptions by hand**, and nobody is billed. The customer sees what they have and what it costs.

### Terms

18. **The host's own texts**, such as the terms, the privacy notice, or the agreement on processing data for others. Each has versions, with the day from which it holds. An old version stays readable for those who agreed to it.
19. **Who agreed to what** is written down: the person, for which customer, which version, when, and from which address. A new version either asks its owners to agree when they come next, or only tells them. The host chooses which. Only the customer's owners can agree (`terms.agree`), and nobody on the staff for them. What they agreed to, and their names then, stay when they are gone.
   - Whoever is asked agrees to the version that holds, not to an older one. Once that is settled, they are asked about one that is still to come.
   - Nothing is turned off for those who do not agree. What follows from that is for the host to decide.
20. **Innkeeper brings no legal text** (Q4). The page lists which texts a host in the EU, in the UK or in the USA usually needs, and what each is for.

### Where it is, and who may

21. **Console → Sales**, only where commerce is on. *Settings → Profile* gets **Sell from this server**, for hosts who have customers and want to begin. The way back is there while no customer has a product.
22. **Two permissions** for what is sold, `sales.read` and `sales.manage`, and a third for what a customer pays, `billing.read`, which the customer's owners have for their own. Owners and *Billing* have both, and *Auditor* has the first. System administrators and support see what a customer has, but no prices (Q5).
23. **The panel** has *What you have* for a customer's owners: the products, their prices, the terms. Members see the projects, as today, and no prices.

### How

- A new package `internal/money`, and `internal/sales` for the rest, with the contract `innkeeper.sales.v1`.
- Tables: `sellers`, `products`, `product_prices` (which are only added to), `product_extras`, `subscriptions`, `terms`, `term_versions`, `agreements`. `hosting_accounts` gets the subscription that it belongs to.
- **Prices and agreements cannot be changed in the database either.** A trigger refuses it, as with the audit log.

### In the checks

24. **Money**: tests make up amounts, currencies and ways to share them by the ten thousand. Parts always add up to the whole, no part is off by more than one unit, and the order does not matter.
25. **The whole contract as a stranger** (P2) covers the new methods. A customer never reads another's price, nor that somebody else has one.
26. **The browser test**: a host fills in who sells, makes a product in two currencies with an extra, gives it to a customer, raises the price for new ones, and the customer sees the old one, makes a project in it, and agrees to the terms.

## Questions for the owner (decided as recommended, 2026-12-26)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **Prices in several currencies** | (a) The host enters each. (b) One is entered, and the others follow the exchange rate. | **(a)**. A price is a decision: 5 euros, 5 dollars, 4 pounds. With (b), a customer's price changes each month without anybody wanting it, and rounds to 5.37. |
| Q2 | **A new price: who pays it?** | (a) New customers. The others keep theirs until the host raises it for them, with notice. (b) All, from their next bill. | **(a)**. What a running contract costs is a matter of the terms and of each country's law. So a higher price should be a step that the host takes on purpose, and not what happens when somebody edits a product. |
| Q3 | **How many projects does a hosting product give?** | (a) One. Who needs three has three. (b) As many as the product says. | **(a)**. Each can then be upgraded, ended or suspended by itself, and the bill says what each costs. Packages for agencies come with the resellers in P4. |
| Q4 | **Do we bring texts for the terms?** | (a) No, only a list of what is needed. (b) Yes, as templates. | **(a)**. A text that is wrong for a country is worse than none, and nobody here can keep them right. |
| Q5 | **Who sets prices?** | (a) Owners and *Billing*. (b) System administrators, too. | **(a)**. That is what the role *Billing* was made for. Whoever runs servers need not see what a customer pays, and sees which products they have. |

## Pull requests

Each on top of the one before.

1. This design.
2. **Money, the seller, and products** with their prices: contract, database, and the console's pages.
3. **What a customer has**: subscriptions by hand, extras, projects that belong to them, and the page in the panel.
4. **Terms**, with who agreed; *Sell from this server*; threat note, guide, and the browser test.

## Not in this slice

- **Billing anybody.** There are no periods that end, no invoices and no payments yet (slices 3 to 5).
- **Tax**: rates, countries, and the customers' own addresses and tax numbers (slice 2).
- **The shop** (slice 7) and vouchers. A product's text is for the shop already.
- **Other languages** for products and terms. The tables have room for them; the pages come with slice 3, which needs them for invoices.
- **Stock** ("only 50 of these") and products with choices, such as a server with 4 or 8 GB. Two products do the same.

## Consequences

- The words are fixed from here on: *product*, *price*, *subscription*. The contract of P3 is built with them.
- A host has to enter prices for each currency, and look after them.
- Old prices stay for ever. With many changes, the list of who pays what gets long. That is the truth, and the page groups it.
- *Places* and *subscriptions* both give projects. The panel makes one list of them, so that customers need not know the difference.

## Alternatives considered

- **Prices as a part of plans.** Fewer things, but then an extra or an hour of work has no place, two products cannot have the same plan at different prices, and a personal server's plans would have prices that nobody uses.
- **Products and prices in Stripe**, read from there. Whoever is paid by transfer needs them, too ([D2 of the plan](../p3-plan.md#decisions)).
- **Decimal numbers** (`numeric`) for amounts. The database can do it exactly, but JavaScript and JSON cannot, and somebody would round somewhere on the way.
- **Extras as exceptions** that staff enter. Exceptions are absolute, so the second extra would undo the first, and nobody could tell what was bought.
