# 0084. The host's money: what is owed, where a late bill stands, and what was set up once out of the way

- **Status**: Accepted (2027-01-01). The owner asked for all the slices that are left to be drawn and then built, without waiting for a look in between. The screens are on the canvas.
- **Date**: 2027-01-01

## Context

On most days, money looks after itself. Bills come by themselves ([ADR-0048](0048-subscriptions-that-renew.md)), letters go out to those who do not pay ([ADR-0050](0050-when-somebody-does-not-pay.md)), and cards are taken. What is left for a person is small: an order with something strange about it, a transfer that fits no bill, somebody who calls and asks for more time.

The pages did not look like that. *Not paid* began with a form of nine fields about letters, and the bills stood below it. *Seller*, *Taxes* and *Ways to pay* were forms that are always open, though most hosts fill them in once. A bill was seven boxes, one below the other, and what would come of it was one sentence. There was no list from which one could write a bill. Whose sales one looks at, if several firms sell here ([ADR-0069](0069-several-sellers.md)), was a box of its own on every page.

## Decision

1. **Each page says in its first line how things are, and then lists what there is.** What was set up once stands behind a button, and is said in sentences: *You charge 19% VAT in Germany*, with *Change* beside it. No form is open that nobody asked for.
2. **Whose sales these are is said once**, at the end of the line of tabs, and only if several firms sell here. A reseller who sells has the same pages for their own customers, and reads nothing of the others.
3. **Bills are one dense list**: who, for what, how it stands, and how much, with *All*, *Open*, *Late* and *Drafts*. Beside each choice stands how many there are. `InvoiceService.CountInvoices` counts them in one look, with what is owed in each currency. Two currencies are never added up. *Write a bill* asks for the customer first.
4. **A bill is shown as the paper that it is**, and stays white in the dark, as the customer gets it. Beside it stand what happened, what comes next, what was paid, and what one can do.
5. **All that comes of a late bill is said, each step with its day**, on the list and on the bill (`LateBill.ahead`).
   - It is worked out with a copy of the bill, step by step, by the rules by which the letters then go out. A test lets 2,000 made-up bills go through all of it, day by day, and compares.
   - What customers read on their own page ([ADR-0082](0082-the-rest-of-the-customers-pages.md)) comes from the same place now, so the two cannot say different days.
   - While somebody else has to decide first, such as their bank, there are no days. If the staff gave more time, the days are those after it.
6. **Payments begin with those that a person has to look at**, each with what it may be and a button for that. Those that fit one open bill in every way stand below, with a tick at each, and are booked with one click.
7. **Orders and the shop are two pages.** The first has who waits for an answer, with why, and then all others. The shop's rules, what it still needs, and from whom one takes nothing are on the second.
8. **Products are a list with their prices, how many have them, and what they bring.** Each has a page of its own, with an address: what it costs, what is in it, what people read, how it looks in the shop, and who can get it. What it brings is as in the numbers ([ADR-0058](0058-the-numbers-the-exit-check-of-p3-and-v0.3.md)): without tax, a year as a twelfth. These say now how many of each end soon.
9. **Nothing about the money itself changes.** When bills come, what letters say, when something is suspended and what is booked stay as they are. No price changes for somebody who has the product without a letter, and no bill that somebody got is deleted.
10. **All addresses stay**, such as `/console/sales/not-paid`. *Shop* stays at `/console/sales/shop`, and the orders are at `/console/sales/orders`.

## Consequences

- The first pull request has what the server learns. The pages come in three more: bills, what is sold, and the rest.
- No migration. Counting 50,000 bills took 0.27 seconds on the machine on which we build.
- Who waits for an answer with an order is found under *Orders* now. Emails about it lead there.

## Alternatives considered

- **One page with everything about money**, and a search. Bills are looked at every day, taxes once a year. They would be in each other's way.
- **Saying only the next step of a late bill**, as until now. Whoever calls and asks *when will it be switched off?* wants the day, and the host had to count.
- **Booking a transfer by itself as soon as it fits.** The bank's file is loaded by a person, and they see with one look what is booked. Money that was booked wrongly is a letter to somebody who has paid.
- **A new table for how many bills are open.** It would have to be right after each payment. The ledger has it already.
