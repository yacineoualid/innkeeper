# 0048. Subscriptions that renew

- **Status**: Proposed (decided on 2026-12-26: the owner took the recommendations for all of P3; accepted with its merge)
- **Date**: 2026-12-26

## Context

The fourth slice of the [P3 plan](../p3-plan.md). A customer has products at a price ([ADR-0045](0045-products-prices-and-the-seller.md)), and staff can bill them ([ADR-0047](0047-invoices-and-the-ledger.md)). But somebody has to think of it each month. After this slice, a host with customers from P2 can bill them without doing anything, and be paid by transfer.

What comes again by itself also has to end, and there the law has a lot to say, above all where consumers are the customers:

| Where | What it asks |
|---|---|
| **Germany**, [§ 312k BGB](https://www.gesetze-im-internet.de/bgb/__312k.html) | If contracts can be concluded on the site, a button **"Verträge hier kündigen"** that is always there, a page with five things and no more, a button **"jetzt kündigen"**, and a confirmation at once, by email, with the time. If it is missing, consumers can leave at any time without notice |
| | **Not behind a sign-in**: so the [reasons of the law](https://dserver.bundestag.de/btd/19/308/1930840.pdf) and the [court in Nuremberg](https://www.gesetze-bayern.de/Content/Document/Y-300-Z-GRURRS-B-2024-N-22885). In Berlin, a court ruled in November 2025 against **a web host** that asked for a customer number and a password. The [Federal Court decides on it on 14 January 2027](https://www.bundesgerichtshof.de/SharedDocs/Pressemitteilungen/DE/2026/2026133.html) |
| **Germany**, [§ 309 no. 9 BGB](https://www.gesetze-im-internet.de/bgb/__309.html) | In a host's terms for consumers: two years at most at first. After that, it goes on only so that they can leave **at any time with a month's notice**. No silent second year. No court has said that this holds for web hosting. We act as if it did |
| **France** ([INC](https://www.inc-conso.fr/content/vous-pouvez-resilier-votre-contrat-dabonnement-en-quelques-clics), [Service-Public](https://www.service-public.gouv.fr/particuliers/vosdroits/F33991?lang=fr)) | Ending online in three steps, without having to make an account. Before a year renews, an email one to three months ahead, or the customer can leave at any time and is paid back |
| **UK**, [from 1 January 2027](https://www.legislation.gov.uk/uksi/2026/1365/made) | For new contracts with consumers: a reminder about every six months, two before a year renews, ending online at any time, and a notice of the end within a day |
| **California, New York** ([§ 17602](https://california.public.law/codes/business_and_professions_code_section_17602), [§ 527-a](https://www.nysenate.gov/legislation/laws/GBS/527-A)) | Ending online, a reminder each year, 15 to 45 days before a year renews, and 7 to 30 days before a price changes |
| **EU**, proposed in [November 2026](http://publications.europa.eu/resource/cellar/ce41d25c-de86-11f1-ba80-01aa75ed71a1.0001.02/DOC_1) | Reminders and ending online for all. No law yet |
| **A higher price** | In Germany, silence is no consent ([Federal Court, 2021](https://www.beck-aktuell.de/heute-im-recht/rechtsprechung/bgh-klausulierte-zustimmungsfiktion-fuer-unbeschraenkte-agb-aenderung-von-banken-unwirksam-2021-04-27)), and since then the courts have thrown out the clauses of [Netflix and Spotify](https://www.vzbv.de/urteile/preiserhoehungen-bei-netflix-und-spotify-sind-unwirksam) and, in October 2026, of Amazon Prime. Safe is what the customer agrees to. In France and the UK, a contract without an end can change with fair notice and the right to leave |

The French code itself could not be read (its site refuses programs), so the French rows are from official pages about it.

## Decision

### Times

1. **A subscription has periods of the calendar**, each beginning on the day of the month on which it began. Who began on 31 January pays on 28 February, and on 31 March again. Days are those of the seller's time zone.
2. **It knows until when it is billed.** The next period begins on the day after. That one date decides everything: what is billed next, what is left if it ends, and whether a period was billed already.
3. **An extra goes with its project**: it renews on the same day as the hosting. Its first period is shorter, and costs as much less, by days.

### Bills that come by themselves

4. **Some days before a period begins, it is billed**, 14 as a rule. The bill is to be paid by the first day of the period, or later if the host gives more time.
5. **All that a customer has and that renews on the same day is one bill.** So are the first periods of what they take together.
6. **What is new is billed at once**: its first period, with the fee at the beginning, and things without a period, such as an hour of work. Staff can take the tick away.
7. **Nothing is billed twice.** The bill and the new date are written in one transaction, which holds the customer. A run that fails half-way has done nothing for this customer, and the others go on.
8. **What cannot be billed is said.** If the billing details are missing, or a rate of exchange, the console lists it with the reason, and those who do the billing get an email. Innkeeper tries again each hour. Nobody loses their site by it.
9. **It is off until the host turns it on** (Q1). What customers have since slice 1 has no date yet. So the page asks **until when each is paid**, with a guess, and shows what will be billed in the next 30 days. From then on, new ones get their date by themselves.
10. **What comes next** is a list in the console, for all customers and for each: the day, what, and how much.

### Ending

11. **It ends at the end of the period that goes on**, as a rule, also if that is tomorrow. Until that day everything goes on, and the customer can take it back. If the bill for the next period is there already, it is taken back at once.
12. **Consumers can leave earlier once their first period is over**: at any time, with a month's notice (Q2). What they paid beyond that day comes back by days, as a credit note, on the day after the last one. For firms, it is the end of the period. A first period of more than two years binds for two.
13. **Three ways to end it:**
    - **In the panel**: *End…* on the page *What you have*. It says the day, and what happens to the project. One more click, and it is done. No questions, and no offers to stay.
    - **Without signing in**: the page `/cancel` ("Verträge hier kündigen"). It has the five things that the law names, and nothing else. A link to it is at the foot of every page of the panel and of the sign-in page.
    - **By the staff**, now or on a day, with or without money back.
14. **A page that everybody can open is not proof of who somebody is.** What comes in there is confirmed at once, to the address that was entered, word for word and with the time. If that address is one of a customer's owner, or that for bills, and the contract is clear, it is entered by itself, and all owners hear of it and can take it back. Otherwise it is in a list for the staff, who are told. Nobody learns from the page whether there is such a customer.
15. **At the end, the project is suspended** and belongs to no product. If it gets another one, it goes on. Extras for it end with the hosting. The staff can also let it run on without a product. Of a suspended project ([ADR-0044](0044-suspending-a-project.md)), the data is still there, and mail comes in. When it is removed is a matter of slice 6, which has the same question for those who do not pay.
16. **A confirmation** goes out each time, with the day of the end.

### Something else instead

17. **Another plan, at once.** What is left of the old one comes back by days as a credit note, and the new one is billed for the same days. The credit pays the bill. So both papers say what happened, and the day of renewal stays.
18. **Something smaller begins after the last day** that the customer would have if they ended it today, unless staff do it at once: what was paid for was wanted. *Smaller* is what costs less by the month. If the project does not fit, it says what is too much.
19. **Customers do this themselves** (Q3), for products that are on sale.
20. **Another period** of the same product, such as a year in place of a month, begins with the next one.
    What comes in the place of something is an entry of its own that follows the old one, so that each bill is for one of them. The contract goes on since the first of them, and there is no fee at the beginning again.

### A higher price

21. **The host raises a price for those who have it**, as a step of its own: which customers, from which renewal, and the new amount. It is never before the time of notice has passed: 30 days as a rule, and never in the middle of a period.
22. **Who has to agree?** (Q4) The host chooses for each time: *they agree, or it stays as it is*, or *they are told, and can leave*. For consumers of a seller in Germany or Austria, only the first one can be chosen.
23. **The email** says the old price, the new one, from when, and how to leave. Who agreed, when, is kept, like an agreement to the terms.
24. A price that goes down needs nobody's consent.

### Reminders

25. **Before a period of half a year or more renews**, the customer hears of it, with the amount, the day, and how to end it: 45 days ahead as a rule. That is within the time that France and the American states ask for. For months, once in half a year.
26. **The host can change the days**, and the page says what the law wants where its customers are. Emails about contracts cannot be turned off by the customer's people.

## Questions for the owner (decided as recommended, 2026-12-26)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **Does billing begin by itself?** | (a) The host turns it on, and sees before what will be billed. (b) It is on with the update. | **(a)**. Whoever has given products to try things out would otherwise send real bills to real people on the next morning. |
| Q2 | **When can a consumer leave a contract that was paid for a year?** | (a) In the first year, at its end. After that at any time, with a month's notice and the rest paid back. (b) Always at the end of what was paid. | **(a)**, everywhere. It is what German law asks for, and it is fair elsewhere. A host outside Germany can choose (b). |
| Q3 | **Who may change to another plan?** | (a) The customer's owners, for what is on sale, and the staff. (b) Only the staff. | **(a)**. It is what people come to a panel for at eleven at night. They get a bill for it, and slice 6 has what happens if they do not pay. |
| Q4 | **A higher price for those who have the product** | (a) With consent, or with notice, as the host chooses, and only with consent for consumers in Germany and Austria. (b) Always with consent. (c) Always with notice. | **(a)**. Firms and most countries live with fair notice. In Germany, a price that rises by silence is no price at all, and has to be paid back. |

## How

- `subscriptions` gets the day until which it is billed, the day of the month, the day on which it ends with who said so and when, and what comes in its place. A table of changes has all that happened to it.
- `internal/sales/period` counts the calendar. The run is a job that goes each hour, in `internal/billing`, with one transaction for each customer.
- The page `/cancel` is public, and limited like the sign-in. Its words are in German and English, those of the law in each.
- Emails come in the customer's language, from the host, as those with bills do.

## Pull requests

1. This design.
2. **Bills that come by themselves**: dates, the run, the settings, what comes next.
3. **Ending**, in the panel and by the staff, with the confirmation.
4. **The page `/cancel`**, which needs no sign-in.
5. **Another plan or period.**
6. **Other prices** for those who have a product, **and reminders**.
7. Threat note, browser test, server checks.

## Not in this slice

- **Paying by card** (slice 5), and what happens when somebody does not pay (slice 6).
- **The button to withdraw** within 14 days, which the EU has since June 2026 ("Vertrag widerrufen"): it is for contracts that were concluded online, and those come with the shop (slice 7).
- **The UK's second time to withdraw**, 14 days after each year that renews. It is for new contracts from 2027 on, and comes with the shop, too.
- **Trials and vouchers** (slice 7).
- **Paying for what was used**, such as traffic (after `v0.3`).

## Consequences

- A host who turned it on has to look at the list of what could not be billed. The page and the email say so.
- Money comes back more often than in other programs: for the rest of a year, and with each change of plan. Each of it is a paper of its own.
- If the Federal Court allows a sign-in on 14 January 2027, the public page stays all the same. Whoever lost their passkey must be able to leave.
- The words of the laws are in the code, and somebody looks at them with each release.

## Alternatives considered

- **One day of the month for all customers**, as telephone companies have it. One run and one evening of work for the host, but each customer's first bill would be for an odd time, and all payments would come on one day.
- **Bills after the time**, for what was used. Hosting is paid in advance everywhere, and a bill for a month that is over is harder to collect.
- **Lines below zero on one bill** for a change of plan, in place of a credit note. The European standard for e-invoices allows them, many programs that read bills do not, and in some countries it is not clear what they are.
- **The cancellation page inside the panel alone.** Shorter to build, and what the web host in Berlin did.
