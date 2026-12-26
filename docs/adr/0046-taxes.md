# 0046. Taxes

- **Status**: Proposed (decided on 2026-12-26: the owner took the recommendations for all of P3; accepted with its merge)
- **Date**: 2026-12-26

## Context

The second slice of the [P3 plan](../p3-plan.md). [ADR-0045](0045-products-prices-and-the-seller.md) left three things open: how much tax there is on a sale, whose it is, and what a price with tax in it means to somebody in another country. Invoices (slice 3) need the answers.

A small host in Europe meets all of this with its first customers abroad:

- **Hosting is an electronic service** for the tax office ([Implementing Regulation 282/2011](http://publications.europa.eu/resource/celex/02011R0282-20250414), annex I: "Website hosting and webpage hosting"). A consumer pays the tax of the country where they live ([VAT Directive](http://publications.europa.eu/resource/celex/02006L0112-20270101), article 58).
- **Up to 10,000 euros a year** of such sales to consumers in other EU countries, a seller in the EU may charge the tax of home instead (article 59c). Beyond it, the seller registers in each country, or once in the [One-Stop-Shop](https://vat-one-stop-shop.ec.europa.eu/one-stop-shop/declare-and-pay-oss_en). From 1 January 2027, whoever has registered there counts as having left the limit behind.
- **Work by people** is something else, such as moving a site by hand: consumers pay the tax of the seller's country (article 45).
- **A firm in another EU country** pays the tax itself (articles 44 and 196), if its VAT number is good. The seller is safe after a [confirmation of the number with name and address](http://publications.europa.eu/resource/celex/02011R0282-20250414) (article 18).
- **Small enterprises** charge no tax at home, and say so on the invoice (article 284 and following).
- **Consumers in the UK** pay the British tax [from the first sale on](https://www.gov.uk/guidance/vat-place-of-supply-of-services-notice-741a), those in [Switzerland](https://www.estv.admin.ch/de/mwst-steuerpflicht-auslaendische-unternehmen) and [Norway](https://www.skatteetaten.no/en/business-and-organisation/vat-and-duties/vat/foreign/e-commerce-voec/register/) theirs, from a turnover on.
- **In the USA**, each state decides whether hosting is taxed, and changes its mind: Texas taxes it, and [proposed in November 2026](https://content.govdelivery.com/accounts/TXCOMPT/bulletins/4332a84) to stop.

## Decision

### The rates

1. **The standard rates of Europe come with each release**, each with the day from which it holds. Those of the EU are taken from the [database of the Commission](https://ec.europa.eu/taxation_customs/tedb/) by a program (`make tax-rates`), which also says whether they are still right (`make check-tax-rates`). That is part of making a release. The UK, Switzerland with Liechtenstein, Norway, and the regions with a rate of their own (Madeira, the Azores, two villages in Austria, Réunion and its like) are entered by hand.
2. **A rate is a whole number of hundredths of a percent.** Finland has 25.5%.
3. **The host can enter rates**, for a country or a state, from a day on, for consumers alone or firms, too. They go before ours. So a change that comes between two releases waits for nobody, and hosts outside Europe can have their own.

### Whose tax it is

4. **One function decides**, from who sells, who buys, what, and on which day. It asks no server and no clock. A table of cases tests it, one for each rule, and thousands of made-up sales whose parts must add up.
5. **The seller says how they stand**: registered, a small enterprise, or where there is no such tax. Then whether they are in the One-Stop-Shop, and in which other countries they are registered. Until somebody said so, they count as registered at home, and as under the limit.
6. **What is sold** is an electronic service, but for products of the kind *something else* that people do. The host says which.
7. **What comes out**:

   | Who buys | From a seller in the EU |
   |---|---|
   | Anybody in the same country | The tax of home |
   | A consumer in another EU country | The tax of home; with the One-Stop-Shop, that of their country |
   | The same, for work by people | The tax of home |
   | A firm in another EU country, its number found good | None: it pays the tax itself |
   | The same, without a good number | As a consumer |
   | A firm outside the EU | None |
   | A consumer outside the EU | None; that of their country, where the seller is registered |

   A small enterprise charges none in place of the tax of home. Sellers in the UK, Switzerland, Norway and elsewhere have the same rules where they are the same, and their own where not.
8. **Places that are special**: a consumer in Monaco counts as one in France, one on the Isle of Man as one in the UK. The Canary Islands, Heligoland, Livigno, Åland and others belong to an EU country, but not to the area of its tax. Postcodes tell them apart. What may be owed there, Innkeeper does not know, and says so.
9. **Cautions.** Where a country may want the seller to register (such as the UK), the sale goes through without tax, and staff read why that may not be right. The shop will not offer such countries until the host says so (Q5).

### What a buyer pays

10. **A price with tax in it is what every consumer pays**, wherever they live (Q1). Five euros are five euros in Berlin and in Budapest; what stays with the host differs, as the tax inside does. Shops have to show consumers the whole price anyway ([Consumer Rights Directive](http://publications.europa.eu/resource/celex/02011L0083-20260927), article 6).
11. **Who pays no tax to the seller pays the price less the tax of home**, which is what the price was made with: a firm in France pays 4.20 for what costs 5.00 in Germany.
12. **A price without tax is the same for all**, and the tax comes on top.
13. **The tax is rounded to the nearest unit**, half a unit up. A credit takes back what the bill had. How lines add up on an invoice is settled in slice 3.

### Who buys

14. **Each customer has billing details**: a person or a firm, name, address, tax number. The customer's owners enter them in the panel, and staff on the customer's page (`billing.manage`). What an invoice says stays as it was on its day.
15. **A VAT number is checked with [VIES](https://ec.europa.eu/taxation_customs/vies/)**, the Commission's service, when somebody enters it and again before it is used. We keep what it says: the name, the address, the time, and the number of the question, which is the proof.
    - VIES is often out for one country or another. "Nobody can say now" is not "no": it is asked again by itself, and until then the firm pays as a consumer would.
    - Staff can accept a number by hand, with a reason (Q3).
    - Numbers of the UK, Switzerland and Norway are only looked at for their form.
16. **Where a consumer lives** has to be shown with two things that agree, or with one from somebody else, such as the bank, for sellers with less than 100,000 euros of such sales a year (articles 24b and 24f of the regulation). The billing address is one. The country of the card or the bank comes with the payments (slices 3 and 5), that of the internet address with the shop (slice 7). All of it is kept for ten years.

### What waits for the invoices

17. **The limit of 10,000 euros** is counted from invoices, so slice 3 does it: it tells the host at 80%, and changes to the buyers' own rates with the sale that goes over it (Q4).
18. **The figures for the One-Stop-Shop**, by country and rate, for a quarter, in euros at the European Central Bank's rate, and the list of sales to firms in other EU countries.
19. **When the tax is due**: for what is paid in advance, on the day of the payment.

## Questions for the owner (decided as recommended, 2026-12-26)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **A price with tax in it, for a consumer abroad** | (a) They pay the same. (b) The host gets the same, and the price differs by country. | **(a)**. One price on the page, in an advertisement and on a receipt. With Hungary's 27%, a host in Germany keeps 3.94 of 5 euros in place of 4.20. |
| Q2 | **Rates outside Europe** | (a) The host enters them; for the USA, Stripe Tax from slice 5 on. (b) We keep tables. | **(a)**. There are thousands in the USA alone, and a wrong one costs the host money. |
| Q3 | **A firm whose number VIES cannot check** | (a) It pays the tax until the number is found good, and staff can accept it by hand. (b) No tax at first, and a bill later if it was wrong. | **(a)**. A tax that was charged can be given back. One that was not is the seller's to pay. |
| Q4 | **At 10,000 euros a year** | (a) Innkeeper tells the host in time, and changes the rates with the sale that goes over. (b) It only tells. | **(a)**. The law asks for the other rate from that sale on, whether somebody reads their email or not. |
| Q5 | **Consumers where the seller should register first** | (a) Staff can sell to them, with a caution, and the shop offers it once the host agrees. (b) Nobody can. | **(a)**. Whether a country really wants it depends on turnover that Innkeeper does not know. |

## Pull requests

1. This design.
2. **The rates and the decision**, how the seller stands, rates of one's own, and the page *Sales → Taxes*, on which one can try a sale.
3. **Who buys**: billing details, VIES, and prices with their tax for each customer; threat note, guide, browser test.

## Not in this slice

- **The scheme for small enterprises in other EU countries**, with the number that ends in EX. A host in it can enter a rate of 0% for each of these countries.
- **The British tax office's check of numbers**, which wants an account of each host with it.
- **The rates on Greek islands**, which are lower for some things. We have not found that they hold for hosting.

## Consequences

- With each release, somebody runs the check of the rates. A test fails if a country of the EU has none.
- A host is told more than they may want to know. But it is said once, at the place where it matters, and each page works without reading it.
- Innkeeper can be wrong, and says so in the guide. A tax adviser looks at the cases before the first pilot host sends an invoice.

## Alternatives considered

- **Stripe Tax for all**: half a dollar for each sale, and nothing for whoever is paid by transfer ([D5 of the plan](../p3-plan.md#decisions)).
- **A library or a list of rates from GitHub**: there are several, kept by volunteers. The Commission's own database answers programs, and has the days.
- **Asking the database from each installation, every night**: one more thing that can be out, or wrong, on the day of the bill. A rate that is known in advance is in the release with its day.
