# The shop

People order hosting for themselves, and pay for it, on pages of your panel at `/store` ([ADR-0051](../adr/0051-the-shop.md)). It is for a [commercial hosting service](products-and-prices.md), and closed until you open it.

> **Not for strangers yet.** Innkeeper does not look at who orders. Until [the next part of the plan](../p3-plan.md) brings that, open the shop only to people whom you know.

## What it needs

**Sales → Shop** lists what has to be there, and what of it is missing, with a link to where you see to it. As long as something is missing that nobody can do without, it cannot be opened.

| | What |
|---|---|
| **Nobody can do without** | Who sells, with an email address, and in the EU and the UK a telephone number. How you stand with the tax office. Hosting on sale, with a price in your currency. A bank account or Stripe, with which real money moves. An email relay, as the law wants each order confirmed. A name for the panel, so that browsers warn nobody. A server for sites that answers. [Bills that come by themselves](renewals.md), as an order says that it renews. Terms of service, and a privacy notice |
| **In the EU and the UK, too** | How consumers withdraw, and who you are |
| **Better with it** | An agreement on processing data, a word on accessibility, all of it in German and English, [a domain for the addresses of new sites](setup-and-settings.md#addresses-for-new-sites), and a place for backups |

The list looks at whether a text is there, and not at what it says.


## Opening and closing it

**Open the shop**, on the same page, has everybody find it at the address that stands there. Owners and staff with the role *Billing* can open and close it. Both are in the [audit log](staff-and-roles.md).

**Try it out first.** As long as it is closed, the same staff can order in it, and nobody else sees it. With a [Stripe account for trying out](cards.md), no real money moves. The customer and the bill of such an order are real, and the list of orders says *without real money*.

**Closing it** has new orders end at once. Those that somebody is paying at that moment are accepted.

## Your own site

You can link from your site straight to the order of one product. Open the shop, and copy the link of the button *Order*. Two things can be added to it:

| Added to the link | What it does |
|---|---|
| `period=year`, or `month`, `quarter`, `half_year`, `two_years`, `three_years` | How often it is paid is chosen already |
| `voucher=WELCOME` | The [voucher](products-and-prices.md#vouchers) is entered already |

For example: `https://panel.example.com/store/order/PRODUCT?language=en&period=year&voucher=WELCOME`. If something in a link does not hold any more, the page says so, and people can order without it.

## What people see

- **The products that are on sale**, with what is in them, the price, the fee at the beginning, and what a longer period costs by the month. Prices have the tax that a consumer in your country pays, except in countries where shops show prices without it.
- **One page to order**: how often it is paid, who they are, how they pay, and the sum. No account and no password. Somebody who orders for a firm enters its name and VAT number, and the sum follows [the taxes](taxes.md) of who they are and where.
- **Right above the button**, all that they agree to: what it is, what it costs now and later, that it renews by itself, and how it ends. The law of the EU wants it there, with a button that says *Order with obligation to pay*.
- **Your texts** at the foot of each page, and a way to [cancel](renewals.md).

It is in German and English. People get the one of their browser, and can switch. Bills and emails come in the same one. A product or a text that you have in one language only is shown in that one.

## What an order becomes

| How they pay | What happens |
|---|---|
| **Card**, or another way that is done at once | The order is accepted. They are a [customer](customers.md) with that product, have a bill that is paid, and get three emails: the confirmation with your texts as files, the bill, and the invitation to their panel. There they make their project |
| **Direct debit** | The same. The money comes about a week later. If you do not want to go ahead without it, turn on **Wait for the money of direct debits** |
| **Transfer** | They are a customer with a bill to pay. They can make their project once you have [entered the money](bills.md), and change to another product, too. If none comes in 14 days, the order lapses: a credit note takes back the bill, and they get an email |

- **Nobody is a customer before that.** Somebody who fills in the page and does not pay is in no list of customers, and leaves no number missing in your books. After a day, what they entered is deleted, and after a week the order itself.
- **They pay what the page showed.** If you change a price or a tax meanwhile, nothing is ordered, and the page shows the new one.
- **One order is one bill**, however often somebody clicks, and also if the line is cut in the middle.
- **Whoever orders twice is two customers.** The second invitation leads to the same account, so they see both in one panel.
- **What they paid with is kept** for the bills that come, as the page says. They can remove it in the panel.

## Orders

**Sales → Shop** lists them, once there are any.

| It says | What it means |
|---|---|
| **Accepted** | All is done. The customer and the bill are linked |
| **Debit on its way** | You chose to wait for the money, and it is not there yet |
| **Waits for a transfer** | The bill is with them. It is among your [bills](bills.md) |
| **Not paid** | Somebody is at it, or left. If a card was refused, it says why |
| **Nobody paid** | It is over |
| **Lapsed** | No transfer came in 14 days |
| **Look at it** | Money came that does not fit the order, for example after it was over. It says what to do. That should not happen |

## What it does not do yet

- The project is not made with the order. The customer makes it in the panel.
- Customers cannot order a second thing in the panel, and there is no page for [withdrawing](products-and-prices.md#withdrawal-within-14-days) yet. Those who write to you, you give the money back [by hand](cards.md).
- A product whose first period costs nothing cannot be ordered.
- Domains and extras are not in it.
