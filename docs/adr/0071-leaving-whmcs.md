# 0071. Leaving WHMCS

- **Status**: Proposed (accepted with its merge). The questions are decided as recommended, as the owner said for all of P4 on 2026-12-28
- **Date**: 2026-12-30

## Context

The thirteenth slice of the [P4 plan](../p4-plan.md#13-moving-over-from-whmcs-l). The [try](0070-reading-whmcs.md) says what would become of each client and of the money. Now it is done: one day WHMCS writes the last bill, and the next one comes from Innkeeper.

For the customers it has to be a small thing. Their sites run here already. They keep their price and their day, their card goes on being charged, and what they owe or have stays. They get one letter: *this is where you find it all now*.

For the host it is the most dangerous day of all of P4. Two things would cost more trust than the rest wins: **a bill or a charge that comes twice**, and **a customer who is forgotten**, whose domain then ends. So the plan wants that nobody is charged on the first day by itself, that a person looks at the first bills, and that there is a way back.

### What we can build on

| | |
|---|---|
| Products, each with its counterpart; clients, with who they are here; services, with their project | Decided in the try, and kept |
| A contract with its own price that is paid up to a day | There for [domains that customers had before](0053-domains.md). For the rest, the parts are there |
| What is owed hangs on a bill, and the books balance, or the database refuses | [ADR-0047](0047-invoices-and-the-ledger.md). There is no way to enter that somebody owes something without a bill |
| Bills are written by themselves only once the host turns that on, and the page shows the next ones | [ADR-0048](0048-subscriptions-that-renew.md) |
| A card at Stripe that somebody has saved | A customer there (`cus_…`) and a way to pay (`pm_…`). Innkeeper needs no more than these two names |

### What WHMCS says of saved cards

The plan had left this open. Its [interface](https://developers.whmcs.com/api-reference/getpaymethods/) has `GetPayMethods`, which returns the ways to pay of a client, each with a `remote_token`. For Stripe, the example is `{"customer":"xxx","method":"xxx"}`: just the two names that we need. For a bank account at another service, it is that service's own number. Whoever has these names can do nothing with them without the host's key at Stripe.

[Stripe](https://docs.stripe.com/get-started/data-migrations/pan-copy-self-serve) copies customers and cards from one account to another, if both are the host's. The customers keep their names, and the cards get new ones.

### How WHMCS is stopped

Bills, charges, reminders and suspensions there come from [a job that runs every few minutes](https://docs.whmcs.com/9-0/system/automation/automation-settings/), and that the host has set up on the server. Without it, nothing happens by itself. We found no switch that turns all of it off. [Maintenance mode](https://docs.whmcs.com/9-0/clients/the-client-area/maintenance-mode/) closes the client area and the shop. The pages for the staff and the interface go on.

## Decision

### Each client in one step

1. **There is no big import.** Each client comes in a step of their own, which is done as a whole or not at all: who they are, their projects, their contracts, what is open, their credit, their card, their old bills. It is one transaction of the database.
2. **Each step looks at itself before it ends.** With what then stands in the database, and not with what was planned, Innkeeper works out what this customer owes, what credit they have, and what is billed in the coming year, with the code that writes the bills. **If one of the three is not what the try has said, to the cent, the step is undone**, and the client is listed with the difference. (What WHMCS calls *Collections* or *Payment Pending* is not among what they owe: it stays there until somebody says what came of it.)
3. **What was done is written down**, by the numbers of WHMCS: client 12 is this customer, service 4711 is that contract. So a move that broke off goes on, and doing it again makes nothing twice. Unlike the try, this stays: the old bills lead there, and the old addresses.
4. **The host says who comes**: first one, whom they know, then ten, then all. It runs in the background, can be stopped, and nobody else is kept waiting.
5. **Nobody hears of it.** No customer gets an email because of the move. Programs and webhooks of the host hear of each new customer and contract as always.

### The day

6. **Only with the last database.** The page leads through it, and does not go on before each is done:
   - *Ready*: nothing is left to decide. The firm has its name and its texts, the products have their plans, and customers have an address to which a bill can be written. What is missing is listed, with whose it is.
   - *Stop WHMCS*: the job is taken out on its server, and maintenance mode is on. The host says that this is so. Innkeeper cannot see it.
   - *The last dump*, made after that. It has to be from this day. Only this one brings the old bills.
   - *Compare*: how far the sums can be believed, and WHMCS's own word.
   - *Move*: one, some, all.
   - *Look at the first bills*, and turn renewals on (11).
   - *Write to the customers* (19).
7. **From the first step on, every day counts**: nobody bills, and nobody renews a domain. The page says which domains end within the next 30 days, and brings these clients first.

### Contracts

8. **A contract has the price and the day that the service has there.** It is paid up to the day before the next due date, and began when it began there. So for consumers the first term does not begin anew, and nobody pays a fee for setting up. The product's price in the shop is one thing, and what this customer pays is another ([ADR-0045](0045-products-prices-and-the-seller.md), decision 14).
9. **What the try proposes and we cannot do is mended there**, and not on the day. A domain that was billed for two or three years at a time is billed each year, for its part of the price. Something that is billed once, on a day to come, is a question. (While building it: no question is needed. A contract for that day gets its bill some days before it, as all others do.) An addon never becomes one of our extras for a project by itself, as these are another thing. (Two more while building it: somebody is a reseller only once here, so whoever has two such accounts there goes on paying for both, and the second one adds nothing to their plan. What somebody has cancelled comes with its last day.)
10. **The project is taken from WHMCS.** What the [module](0065-behind-whmcs.md) has suspended for a bill that is not paid stays suspended for that bill here, and goes on once it is paid. From then on, the module's program can do nothing with it any more.

### The first bills

11. **A person looks at them.** Innkeeper writes no bill before the host has turned renewals on, and the page for that shows the next ones. If they are on already, as the host sells here, the page of the move shows what will be billed in the next 30 days, before anybody comes.
12. **No card is charged for what was due before the move.** What is due later is charged on its day, as before: the customer has the bill.
13. **Letters about late bills count anew from the day of the move.** Otherwise everybody who is late would hear from us on the first morning, and somebody's site would be closed on the second.

### What is open, and credit

14. **Each open bill comes with its number, its day and what is still to be paid** (D3 of the plan). In the books it is an opening entry: customers owe more, and the other side is *opening*, an account of its own. It is not income, and no tax: both were counted when WHMCS wrote it. So it is in no list for the tax office, and it is not one of our numbers.
15. **It gets no new paper with taxes on it.** Two bills with the same tax for the same thing can mean that it is owed twice. The customer sees what is open, and of which bill. They pay it like any other. What the host gives back of it is corrected in WHMCS, and written off here.
16. **Credit is an opening entry, too.** Then it is used for the next bill, as always. (While building it: here nobody has credit beside an open bill, and much relies on that. So it pays what is open at once, the oldest bill first, as soon as both were compared with WHMCS.)
17. **Old bills are there to read**, for each customer who comes: number, days, lines, sums, and whether it was paid. They are text from WHMCS, no paper, and in none of our sums. The papers themselves stay where they were written. (While building it: the last database brings those of all clients, and whoever comes finds theirs. Those of whoever stays go with what was read.)

### Cards

18. **A card comes along if WHMCS and Stripe both know it.** With a key that may read ways to pay, Innkeeper asks WHMCS for the two names, and then the host's account at Stripe whether they belong together. Only then it is the customer's card here.
    - If the card has another name in this account, because Stripe copied it, it is found by the customer's name, its last four digits and when it ends.
    - What is at another service than Stripe, or in WHMCS itself, does not come. The letter tells those customers that they have to enter a card.
    - **Innkeeper never deletes a customer at Stripe whom WHMCS made**, as long as the move can be taken back.
    - (While building it: the cards are asked for after the step, for all who are here at once, and as often as the host wants. So the key for WHMCS is needed for some minutes only, and a card that does not come keeps nobody. The card is looked for among those that Stripe has for that customer, so one question answers both whether it is there and whether it is theirs. One that has run out does not come.)

### The letter

19. **The host sends it, once they have looked**, to one, to some, or to all. It says in the customer's language where everything is now, whether their card came along, what is open, and that there are no passwords any more. It has an invitation for the first owner that holds for 14 days. A list shows who has not come yet, and they can be written to again. (While building it: whoever gets in here by themselves already gets the letter without an invitation, as they sign in as always. The host can add some words of its own, and sees a letter before any goes out. Writing again is for whoever got theirs three days ago or earlier; their old link ends with it.)
20. **Many letters go out slowly**, about ten a minute. A provider of email who sees six thousand at once takes them for spam.
21. People whom the module had made, and who never signed in, get an invitation like anybody else. (While building it: the account that the module made, and that nobody ever used, goes when the invitation goes out.)

### Domains

22. **A domain comes if it is in the host's account at a registrar here.** Its year is that of the registrar. If WHMCS has it paid for longer than it is registered, the host has to renew it first: somebody has paid for a year that nobody has bought. If it is registered for longer than it is paid, the list says so.
23. If the registrar does not answer, the client comes without the domain, and it is tried again. The list has it until then. (While building it: every hour, and whoever does not want to wait gives it to them under *Sales → Domains*. A domain that costs nothing there costs nothing here, and one that is not to be renewed comes with its last day.)

### Back again

24. **A client goes back as long as nothing has happened here**: no bill, no payment, no ticket, nobody who has accepted the invitation, and no domain that was renewed. Their contracts go, their projects are WHMCS's again, their card is forgotten here and stays at Stripe, and the opening entry is taken back. A customer whom the move had made goes, too.
25. With whom something has happened, the page says what. These the host has to end by hand, and there will be few on the first day. Then the job on WHMCS's server is turned on again.

### Old addresses

26. **The addresses of the client area lead to the new pages.** Whoever opens `/clientarea.php`, `/viewinvoice.php?id=90` or `/cart.php?a=add&pid=3` here gets to the panel, to that bill, or to that product. So the host can take the old name along, such as `billing.example.com`, as the address of their brand. Or they leave it to WHMCS, and enter ours for its maintenance mode. (While building it: the address of a brand cannot be changed on the day, as passkeys belong to it. A site with the old name that leads every path to the panel does the same. So all addresses of a panel know those of WHMCS, in whichever folder it was.)
27. **WHMCS stays to read**, for the staff. The guide says how to give it another name, and for how long one needs it.

### Who may

28. Owners and *Billing*, with a passkey used just before for each of these: to move, to go back, to write to all. Each client's step is in the audit log. No program can do any of it.

## Questions for the owner (decided as recommended, 2026-12-28)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **How do clients come?** | (a) One by one, each as a whole, checked, or not at all. (b) All at once, and everything rests until somebody says go. | **(a)**. With (b), every part of Innkeeper that bills, reminds, charges, renews or writes would have to know of customers who are not quite there yet. One that forgets it writes to thousands. |
| Q2 | **What of the tickets, help pages and news?** | (a) They stay in WHMCS, to read for the staff. (b) They come along. | **(a)**, which is less than the plan said. We found no public description of these tables, and the interface gives one ticket per call. An old ticket helps the staff more often than the customer. Help pages have to be read again anyway, as they describe WHMCS. The page says how many tickets are open: they are answered before the day. |
| Q3 | **Which old bills?** | (a) All of the clients who come. (b) Those of the last two years. | **(a)**. A customer who needs one for their tax office needs an old one. |
| Q4 | **How do cards come?** | (a) By WHMCS's interface, and checked at Stripe. (b) By the email address, at Stripe. (c) Everybody enters theirs again. | **(a)**. With (b), whoever has the same address in two places gets somebody's card. With (c), those who read their emails late find their sites closed. |
| Q5 | **When do customers hear of it?** | (a) When the host sends the letter. (b) With the move. | **(a)**. Then somebody has looked at it before thousands do. |
| Q6 | **Is an open bill written anew?** | (a) No: an opening entry with its old number. (b) Yes, and it is cancelled in WHMCS. | **(a)**. It is what bookkeepers do, and nobody pays tax twice. |

## How

- **`internal/oldbilling`** gets the move: `Carry` for one client, the list of what is ready, the way back. The tables `old_moves` (a firm's day), `old_clients` (who came, waits, or went back), `old_moved` (a thing there, and what it is here), `old_products`, and `old_bills` (to read).
- **`internal/sales`** gets `Bring`: a contract with a price that need not be on offer, and paid up to a day. **`internal/billing`** gets the opening: the kind of paper `opening`, the account and the movement with that name, and the look at a customer's year from what is in the database. Every query about bills says whether it means these as well, and a test reads them all.
- **`internal/domains`** splits what it does to give a domain: first ask the registrar, then write, so that the second half fits into the client's step.
- **The last dump** is read by the same process as the try, which also returns the bills with their lines. Its command in the guide gets one more table, for the addresses to which copies of bills go.
- **`internal/core`** answers the old addresses.

## Pull requests

1. This decision.
2. **Mended in the try**: domains of several years, what is billed once, dates of the registrar, copies of bills, and what is not ready.
3. **The opening in the books**, and contracts that are paid up to a day.
4. **The step of one client**, its look at itself, the memory, and the way back.
5. **Domains, and old bills** from the last dump.
6. **Cards.**
7. **The letter.**
8. **The pages**: the day in the console, old bills in the panel, and the guide.
9. Old addresses, the threat note, the server checks on both systems.

## Not in this slice

- **Tickets, help pages, news, quotes, affiliates** (Q2). Vouchers that somebody has on a contract come as its price.
- **Cards outside Stripe.** They come with other payment services, in P7.
- **Resellers who leave a WHMCS of their own**, as in the slice before.
- **Moving a few clients while WHMCS bills the others.** It would work only if nobody forgets to close these there, and the first who is billed twice is one too many.

## Consequences

- The host has a day of work, and most of it is looking. For a host with 6,000 clients, the move itself takes an hour or two, as it asks Stripe and the registrar for each.
- There is a second kind of bill in the books, and each new query has to say what it does with it.
- As with the try, we have never seen a real database. The look at itself (2) means that what we have misunderstood ends in a list, and not in a customer's bill.

## Alternatives considered

- **Taking what is owed as a sum for each client.** It is one entry instead of ten, and the customer cannot see any more which bill it is, nor pay just one.
- **Leaving open bills in WHMCS until they are paid.** Then two programs take money for months, and each reminds of what the other has.
- **Reading the names of cards from the database.** We found no public description of the tables that have them. The interface is described field by field, and a key for it can be limited to reading them.
