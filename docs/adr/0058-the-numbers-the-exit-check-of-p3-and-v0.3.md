# 0058. The numbers, the exit check of P3, and v0.3

- **Status**: Proposed (decided as recommended, as the owner said for all of P3 on 2026-12-26; accepted with its merge)
- **Date**: 2026-12-28

## Context

The fourteenth and last slice of the [P3 plan](../p3-plan.md). It has three parts there:

- what comes in each month, who leaves, what is open, and what the tax office and the bookkeeper want to have;
- the way of a new host, from an empty server to the first sale, by the guide, with a clock;
- the pilot hosts, who sell with it before `v0.3.0`.

What the tax office and the bookkeeper want is there since slice 3 ([ADR-0047](0047-invoices-and-the-ledger.md)): the figures of a quarter, and an archive with all bills. What is missing is what the host asks on a Monday morning: **does it grow, who has left and why, who owes me something, and how quickly do we answer?**

WHMCS has [a long list of reports](https://docs.whmcs.com/system/reports), each a page of its own. Its forecast assumes that everything renews, and its report of open bills sorts them by how late they are. What it does not say by itself, others sell: how much comes in again each month, and how that changes.

P3 is done when this is true ([development plan](../02-development-plan.md)):

> Pilot hosts (ideally one in the USA and two in Europe) sell, bill, collect, suspend and support customers on one server; order to live site in under 60 s; ledger property tests pass.

## Decision

### What comes in

1. **One page, *Numbers*, under Sales**, for whoever may see sales. It has the last twelve months, as a chart and as a table, and can be saved as a table for a spreadsheet.
2. **What comes in again each month** is reckoned from what customers have now (Q1), and not from bills: each running contract with what they pay for the next period, brought to a month. A year counts as a twelfth of its price, and what is paid once does not count. Tax is no income, so it is taken out. What a voucher takes off is taken off as long as it holds. This is [what others count, too](https://docs.stripe.com/billing/subscriptions/analytics), and the careful way of doing it.
3. **It counts until it has ended.** Stripe drops a contract in the moment in which somebody cancels. Here it stays until its last day, as the customer pays until then. Beside it stands how much of it ends soon, and how much of it is not paid at the moment.
4. **What changed from one month to the next** has five parts that add up: customers who are new, who are back, who have more, who have less, and who have left.
5. **Each night writes down how it is** (Q2). A price that has changed is not in the contract any more, so last month cannot be reckoned again today. The last night of a month stays. Kept are IDs and an amount, and nothing of people. It stays when a customer is deleted.
6. **Each currency for itself** (Q3). Two currencies in one sum rise and fall with the rate of exchange, and nobody knows whether it was that or the customers.

### Who leaves

7. **How many of those who had something a month ago have nothing now**, and what they paid. And in which way it ended: they cancelled, they withdrew from the contract, they did not pay, the host ended it, or a bank warned of a stolen card.
8. **What they wrote when they cancelled** stands below, the newest first. That says more than any share. The panel asks for it only once it is done, and nobody has to answer: whoever wants to leave is not held up.

### What is open, and what is to come

9. **What is owed**, by how late it is: not due yet, up to 30 days, up to 60, up to 90, and more. With how many bills and how many customers.
10. **What was billed and what came in**, by month, from the bills and the ledger: billed without tax, what was credited, what came in, what went back, and what the payment service kept.
11. **What each product brings**: how many have it, and what comes in for it each month.
12. **What is to come** in the next twelve months, if everybody stays. It is reckoned with the same function that writes the bills, so it knows of prices that will rise, vouchers that end, and domains that renew once a year.

### The support desk

13. **A page *Numbers* there, too**: how many tickets were new, how they came and what about; within what time half of them had a first answer, and nine of ten; how long until the last one, as tickets close by themselves only days after it; how many customers said that it helped; and what became of the drafts of a model.
14. **For the team, and not for each person** (Q4). Whoever wants to count the answers of single people is [monitoring their staff](https://www.betriebsrat.de/betriebsratslexikon/br/technische-kontrolleinrichtungen): in Germany the works council has a say in that. And people who are counted answer quickly, and not well.

### For other programs

15. Both can be had [with a key](0057-for-other-programs.md), so a host can bring them into a report of their own.

### The exit check

16. **From an empty server to the first sale, by the guide, with a clock.** A new guide, *Your first sale*, goes the way: install, who sells, taxes, a product, the texts, the payment service, the shop. The check does what the guide says, in a browser, on Ubuntu 24.04 and AlmaLinux 9, and says how long each part took (`make sale-check`). It changes when the guide does, as with [P1](0030-the-exit-check-and-the-first-release.md) and [P2](0043-the-exit-check-of-p2-and-v0.2.md).
17. **Then it goes on as a host's month does.** A stranger orders and pays by card: **the site has to be there within 60 seconds**, or the check fails. They ask for help, and get an answer. The next bill comes by itself, and cannot be taken from the card. The project is suspended, they pay, and it goes on. The numbers then have to say all that.
18. **The ledger holds under chance.** There are tests which make up contracts, endings and payments, and look whether every sum still adds up. One more lets a whole made-up host live through more than a year, day by day, with everything that slices 1 to 9 can do. After each day, the ledger, the bills and the numbers have to agree.

### v0.3

19. **Until the pilot hosts have sold with it, it is `v0.3.0-alpha.N`** (Q5). `v0.3.0` is the first **beta**. What a beta promises stands in [what alpha means](../alpha.md): updates keep the data, and what is in `/api/v1` stays or is announced.
20. **What only the owner can do before that** stands in one list, in [the status](../STATUS.md): the accounts for trying out at the payment service and the registrars, the lawyer and the tax adviser, the message to the big mail providers, and somebody from outside who tries to break in.
21. **What a host has to do before they sell** stands in the guide, at its beginning, and not in ten places: whom to ask, what to sign, and what to read.

## Questions for the owner (decided as recommended, 2026-12-28)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **From what is the income of a month reckoned?** | (a) From what customers have. (b) From the bills. | **(a)**. A year that is paid at once would be a mountain in January and nothing until December. What was billed stands beside it. |
| Q2 | **Where does last month come from?** | (a) Written down each night. (b) Reckoned anew from the contracts. | **(a)**. (b) is wrong as soon as one price has changed. |
| Q3 | **Several currencies?** | (a) Each for itself. (b) All in the host's own. | **(a)**, for the reason in decision 6. The figures for the tax office are in euros, as they have to be. |
| Q4 | **Numbers for each person at the support desk?** | (a) No, for the team. (b) Yes. | **(a)**, for the reasons in decision 14. |
| Q5 | **What is `v0.3`?** | (a) An alpha until pilot hosts have sold with it, and then a beta. (b) A beta at once. | **(a)**. We have never seen a real card, a real registrar or a real customer. |

## How

- **`internal/billing`** has the numbers, beside what writes the bills. Migration 00132: `income_months`, `income_marks` (month, contract, customer, product, currency, amount for six years without tax, whether it is unpaid or ends) and `income_ends` (contract, customer, when, how). The amount is for six years, as everything that one can sell, from a month to three years, goes into that without a rest. It is divided by 72 only where it is shown.
- **The tax inside a price** is taken out with the decision that the customer's next bill would have. Whoever cannot be decided, such as in the USA without an answer of the tax service, counts with the price before tax, which prices there are anyway.
- **All else is reckoned when somebody asks**: from the bills, the ledger, the contracts and the tickets. Closed tickets are kept for a year at least, so twelve months are always there.
- The contract gets `ReadNumbers` and `ReadSupportNumbers`, both for programs, too.
- **The check** builds on `test/server/late.sh`, which lets bills grow old in the database. The clock of a server is never changed.

## Pull requests

1. This design.
2. The numbers of sales.
3. The numbers of the support desk, the table to save, and the guide.
4. The year of a made-up host.
5. The first sale: the guide and the check.
6. `v0.3`: what alpha and beta mean, the guides, the status.

## Not in this slice

- **What a customer is worth over the years**, groups by the month in which they came, and what each server costs and brings. A host with fifty customers learns nothing from them. They come with P7.
- **Reports by email**, and reports that one puts together oneself. A program can do both with a key.

## Consequences

- The numbers begin with the night after the update. Before that, there is only what bills and the ledger say.
- Whoever sees what comes in sees the most delicate number of a firm. The role *Support* does not.
- The checks on GitHub get two more machines for about half an hour each.
