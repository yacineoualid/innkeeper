# 0069. Several sellers

- **Status**: Proposed (accepted with its merge). The questions are decided as recommended, as the owner said for all of P4 on 2026-12-28
- **Date**: 2026-12-29

## Context

The eleventh slice of the [P4 plan](../p4-plan.md#11-several-sellers-l). A host has bought another firm, which still writes its own bills. Or a [reseller](0068-resellers.md) wants to sell to their customers: today they do that with a program of their own, or by hand. In both cases there are **two firms on one server**, each with prices, terms, taxes, numbers on its bills, books, and an account with Stripe.

The owner has decided that the contract of a reseller's customer is with the reseller, who is paid and writes the bill ([D8](../p4-plan.md#decisions)). So this is built once, for both.

What must not happen is easy to say. A bill of one firm with the number, the name or the bank account of another is wrong before every tax office. A sum over two firms is a sum of nothing. And a reseller who can read what another one earns will not stay.

### What is there

The tables [have had the seller](0045-products-prices-and-the-seller.md) since P3's first slice, and all code has taken the one that there is. A count, table by table and call by call:

| | |
|---|---|
| Tables around money that say whose they are | 13, such as bills, numbers of bills, taxes, the bank's files, the account with Stripe |
| Those that lead to one of these | 26, such as payments by card, letters, and domains |
| Those that say nothing | 25, such as products, terms, vouchers, cancellations, the numbers of each month, and people whom nobody wants as customers |
| Places in the code that ask for *the* seller | 69 |
| Queries that take the first one | 6 |
| Methods about money, of 678 in all | 154. 42 of them name a customer. With the others, nothing says which firm is meant |

So a part is ready, and nothing says where the rest is forgotten: a query without the seller compiles, and is right on every installation with one.

### How others do it

WHMCS has one seller for an installation, and [says itself](https://requests.whmcs.com/idea/multi-company-support) that several would mean large changes. Whoever has two firms has two installations, or [an add-on of somebody else's](https://www.docs.modulesgarden.com/Multibrand_For_WHMCS) with a name, numbers of bills and ways to pay for each brand. Resellers get a WHMCS of their own [from some hosts](https://www.inmotionhosting.com/reseller-hosting/reseller-whmcs), with the plan and for up to 250 customers: one more program with updates, passwords and customers' data for each of them.

## Decision

### What a seller is

1. **A seller is a firm that sells here.** Each has its own: name, address and tax number; products, prices, vouchers; terms and texts; taxes; numbers of bills; bills, books and exports; bank and account with Stripe; when it reminds and suspends; its shop, orders, and whom it does not want; and its numbers. No sum is made over two of them, anywhere.
2. **A brand has one seller**, and a seller can have several brands (Q1). The first brand has the first seller, which is the one of today. An installation with one looks as it does now.
   *(Added while building: at the first brand, which is the installation itself, the first firm always sells.)*
3. **Whom a customer buys from is up to their brand**, and is not asked anywhere. Whoever orders at an address orders from the firm that sells there. The page and the bill say which.
4. **A brand changes its seller only while nobody there has a contract.** Contracts do not move from firm to firm with a click. The same holds for a customer who goes to a brand of somebody else: they go once nothing runs and nothing is owed. What they had stays with the firm that sold it, and they can still read it.
5. **What a customer entered for their bills stays behind** when they go to another firm: address, tax number, card. The next one asks again. What is on old bills is on them already.
   *(Added while building: something can still come up with the firm from before, such as money that a bank takes back. So a customer has an account with each firm, and the staff see the old one as long as something is open there.)*

### Forgetting is an error

6. **There is no more *the* seller.** The function that returned it goes. Code says whose it means: of this customer, of this bill, at this address, or the one that a request names. Whatever does not say it does not compile.
7. **Every row knows its seller, or leads to exactly one**, and the database refuses what mixes two: a subscription of one firm for a customer of another, a payment of one for a bill of another.
   *(Added while building: an account at Stripe is one firm's. A second one cannot connect it, as all that moves there would be in the books of both.)*
8. **A test reads all queries.** One that returns many rows about money names the seller, or stands in a list with the reason why not. Whoever writes a new one hears of it.
9. **Two sellers side by side, and each of them alone.** Two made-up firms live through the same months in one installation, with the same customers, products and vouchers by name. In the end, each has to read the same as when it lives alone: bills, books, numbers, letters, the bank, Stripe. *(Changed while building: these months follow a script, and not chance as those of the [test year](0058-the-numbers-the-exit-check-of-p3-and-v0.3.md) do. What happens has to be the same both times, or nothing can be compared.)*

### The second firm of a host

10. **Console → Sales → Another firm**: who it is, and which brand it sells at. From then on, Sales has a choice of the firm at its top, and each page shows one.
11. **The staff see all firms of the host**, as their role says. A role for one firm alone is not in this slice.
    *(Added while building: the pages do not name the firm one by one, as one of them would forget it. All that is shown inside a firm asks for that one, and what was read of one is never shown for another. Emails to the staff say which firm they are about.)*
12. **Domains are sold by the first seller only**, for now (Q5).

### A reseller who sells

13. **A plan for resellers says whether they may sell here.** They need a name of their own for it (Q3): address, sender and bill have to be theirs.
14. **Their owners get *Sales* in the console**, with the same pages, for their one firm. Members and readers do not see money.
    *(As built: an owner of the reseller begins it, with their passkey, as they are a seller before the law from then on. The host cannot do it for them.)*
15. **They sell hosting with their own plans**, within what the host lets them have. If that is used up, a product with a project is not on offer, and nobody pays for what cannot be made.
    *(As built: what is sold and not made yet counts as if it were there. So does the difference if a customer takes a larger plan.)*
16. **They connect their own account with Stripe, and their own bank.** The host never holds their money, and sees no key.
17. **New sites need a domain of theirs** for their first address, as those of the host would name the host.
    *(As built: until they have entered one, new sites are at `sslip.io`, as with a host who has none. The domain has to lead here before it is taken, and nobody else here may have it or what is above it.)*
18. **The host does not see their sales** (Q2): no price, no bill, no customer's debt. It sees whether they sell, and can stop it. Then their shop closes, as nothing new can be made. **What runs, runs on**: bills of their customers still come, as these still have their websites.
    *(Added while building: the host does read that a website stands still for a bill, with its number, as somebody will ask why it is down. In the audit log, it reads who did what kind of thing, and nothing of what it was about.)*
19. **What the staff hear of today, they hear of**: an order that waits, a card service that refuses its key, a cancellation. The emails go to the reseller's owners.
20. **If a reseller goes**, the host takes their customers over (Q4): the reseller's contracts end on that day, the websites go on without one, and the host gives them products of its own. The reseller can read and export their books after that, as the law wants them kept.
    *(As built: that is a choice of its own, and without it whoever has a contract stays. Nothing is written in the reseller's name, so there are no credit notes: what is open is between those two. Nothing of a project stands still for a bill of somebody who does not look after it any more, and no reminders go out. A customer whose firm has books cannot be removed.)*

### Programs of theirs

21. **A reseller can have programs with keys**, which may do with their customers what their owners can, within what is ticked. So a WHMCS of their own can make projects here with [the module](0065-behind-whmcs.md), as a host's can.
    *(As built: they have webhooks, too, on the internet alone. A call that could say whose something is, and does not, is about the reseller. A list that cannot say it is refused, as it would be of everybody's. A reseller's owners look after the programs of their customers as the host does. Program and webhooks go with the reseller. A customer who goes to somebody else is out of all programs of the one before.)*

### Whose thing it is

22. **The contract gets the words**: a seller, and each thing that belongs to one, such as a product, a bill or an order. The check of [ADR-0034](0034-customers.md) finds whose it is before a method runs. For money, being on the staff is not enough: the firm has to be one of the host's.
    *(As built: a request about sales names the firm, or something of one, or else a customer. If it names two firms, nothing happens. If it names none, it is about the first one. A test goes through all methods.)*
23. **The strangers in the test get money.** The one who calls every method now does so as the owner of a reseller who sells, with bills of the host, of their own, and of another reseller.

## Questions (decided as recommended, 2026-12-28)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **What decides which firm sells?** | (a) The brand. (b) Each product. (c) Each customer. | **(a)**. People know whom they are dealing with by the address, the name and the emails. With (b), one basket has two contracts, two bills and two texts to agree to. With (c), a page cannot say who sells before somebody signs in. |
| Q2 | **Does the host see what a reseller sells?** | (a) No. (b) Yes, like projects. | **(a)**. The host needs to see websites, as it runs them. It needs no prices for that. The reseller's customers are also customers whom the host could win: nobody shows their price list to their supplier. |
| Q3 | **Can a reseller sell without a name of their own?** | (a) No. (b) Yes. | **(a)**. A shop at the host's address, with the host's name in every email and somebody else on the bill, is what one is warned of. |
| Q4 | **What becomes of a reseller's contracts when the host takes the customers over?** | (a) They end, and the host makes new ones. (b) They go over to the host. | **(a)**. A contract goes to somebody else only if all three agree. Innkeeper cannot know whether they did, and what they had paid the reseller already. |
| Q5 | **Can every seller sell domains?** | (a) Only the first, for now. (b) All. | **(a)**. It takes an account with a registrar, prices for each ending, and duties towards the registries. Resellers in WHM do not have it either. The tables are ready for (b). |

## Pull requests

Each on top of the one before, as before.

1. This design.
2. **Every row has its seller**: the database, the code that asks whose, the test of all queries, and the year with two. Nobody sees a difference yet.
3. **The second firm of a host**: the contract and the check, a brand's seller, the choice in the console, each shop with its goods, and customers who go from one to the other.
4. **Resellers who sell**: what the host allows, their pages, their goods, who hears of what, stopping, and taking over.
5. **Programs of a reseller's.**
6. **Threat note, guide, browser test, server checks.**

## Not in this slice

- **Passing on a share**: a host who sells and pays the reseller a part. It means holding money that belongs to others ([D8](../p4-plan.md#decisions)).
- **Staff for one firm alone**, and **domains of other sellers**.
- **The host's bill by what a reseller has used**, such as one price for each project. They buy a plan for resellers.
- **A reseller's reseller**, as before.

## Consequences

- Each new table around money needs its seller, and each new query names it. Two tests say so.
- Whoever has two firms with two accounts at Stripe gives both keys to one program. Each is sealed for its seller.
- A reseller has to know what a shop needs: terms, an imprint, taxes. The guide of [the first sale](../admin/first-sale.md) becomes theirs, too.
- The host is the processor of the data of a reseller's customers, now also of their addresses and bills. The guide says that this belongs into the contract.

## Alternatives considered

- **A database, or a schema, for each seller.** Then nothing can mix. But a customer, their project and what suspends it are in one place for all, and each migration would run once for each reseller.
- **Rules of PostgreSQL for each row** (*row level security*), by a setting of the connection. It catches what is forgotten when it runs, and by returning nothing: a job that finds no bills looks like one without work. We take the compiler and the tests, which say it loudly and before.
- **The seller as a hidden part of the context**, so that nothing has to be changed. That is what forgets: a job for all customers would run for whoever was there first.
