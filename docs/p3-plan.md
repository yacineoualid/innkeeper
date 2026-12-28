# P3 · Commerce and support: the plan in slices

**Status**: accepted. The owner took the recommendations D1 to D9 on 2026-12-26, and later that day those of all slices to come: each design decides its questions as it recommends, and says so. The second language (D9) is German ([ADR-0047](adr/0047-invoices-and-the-ledger.md), Q1). All fourteen slices are built, as pull requests one on top of the other (2026-12-28). What `v0.3.0` still waits for is [in the status](STATUS.md#what-v030-waits-for).

After P2 a host can let customers in whom they know. P3 lets them live from it: sell to people whom they do not know, take their money, write their invoices, and answer their questions. The [development plan](02-development-plan.md#113-milestone-contents-and-exit-criteria) sets its scope and its exit:

> **Exit**: pilot hosts (ideally one in the USA and two in Europe) sell, bill, collect, suspend and support customers on one server; order to live site in under 60 s; ledger property tests pass.

It is the largest milestone so far. WHMCS, which it replaces, has grown for twenty years. So this plan does two things: it puts the parts in an order in which each is of use by itself, and it [cuts](#what-comes-later).

The rules are those of the [P1](p1-plan.md) and the [P2 plan](p2-plan.md): vertical slices, in order, each with its design first, its guide, its threat note where it is sensitive, and its checks on Ubuntu and AlmaLinux. Four are added:

- **Money is exact.** Amounts are whole numbers of the smallest unit, each with its currency. Every movement is in a ledger that always balances, and the database refuses one that does not. Tests make up thousands of orders, payments, refunds and mistakes, and look whether the sums are right.
- **Nothing is charged twice, and nothing is forgotten.** Each payment has a key of its own, so that asking again does nothing. What a payment service tells us is only a hint to look: Innkeeper asks the service itself before it believes that somebody paid.
- **The checks need nobody's account.** They bring a payment service, a registrar and a tax office of their own, made up as the DNS and the mail world of P2 are. Before a release, the same runs once against the test accounts of the real ones.
- **Whoever sells nothing sees nothing of it.** A personal server has no shop, no prices and no new program that runs.

**Innkeeper is not a lawyer or a tax adviser.** It gives hosts what the rules ask for, and says which rule that is. Their terms, and whether their invoices are right, are theirs. The guides say so at each place.

## Before P3 starts

- `v0.1.0` is released, and P2 is merged.
- `v0.2.0` is released, after [two things on a rented server](testing.md#the-exit-check-of-p2).
- **For the owner, soon, as it takes time**:
  - **Find the pilot hosts.** The exit needs people who sell with it for real. They help most if they see the slices as they come.
  - **A Stripe account**, whose test mode is free, and an account with a registrar that has a test environment (D7).
  - **A tax adviser** who looks at a dozen invoices once, before a pilot host sends the first one.

## Decisions

| # | Question | Decided as recommended |
|---|---|---|
| D1 | **What comes first?** (a) Prices, invoices and subscriptions, paid by bank transfer; then cards, then the shop. (b) The shop. (c) The support desk. | **(a)**. A host with customers from P2 can bill them after four slices, long before there is a shop. A shop without invoices sells what nobody can bill. |
| D2 | **Who keeps subscriptions and invoices?** (a) Innkeeper, and a payment service only takes the money. (b) Stripe, with its Billing and Invoicing. | **(a)**. Then a customer who pays by transfer, one who pays by card and one who changes from one to the other are the same, all invoices are in one series, and a host can leave Stripe. (b) would save us work, and costs hosts [0.7% of what they bill](https://stripe.com/billing/pricing) besides the card fees. The price of (a) is that every mistake is ours, hence the first two rules above. |
| D3 | **PayPal**, which the development plan has as a second service of its own. (a) Through Stripe at first. (b) Our own connection now. | **(a)**. Stripe takes PayPal, renewals included, for [businesses in the EU but Hungary, the UK, Switzerland, Norway and Liechtenstein](https://support.stripe.com/questions/paypal-payment-method-availability), and not for those in the USA. So European hosts have it at once, and our own connection comes later, for the others. |
| D4 | **Where does somebody enter their card?** (a) In fields of Stripe's inside our own page. (b) On a page of Stripe's, to which we send them. | **(a)**. A shop on one page, and a site that is live within a minute, need it. No card number reaches the server either way. But with (a), the host has to be sure that [no script on their page can be turned against it](https://blog.pcisecuritystandards.org/faq-clarifies-new-saq-a-eligibility-criteria-for-e-commerce-merchants). So the page for paying has nothing on it but ours and Stripe's, and the browser is told to run nothing else. |
| D5 | **Taxes.** (a) Europe built in, as tables that come with each release, and the USA through Stripe Tax for those who need it. (b) Stripe Tax for all. (c) A merchant of record, who sells in their own name. | **(a)**. VAT in Europe is a rate for each country and a few rules. In the USA, each state has its own for hosting. Stripe Tax costs [half a dollar for each sale](https://stripe.com/tax/pricing) where the host has to collect. (c) takes the whole burden off a small host and costs [3.5% more](https://stripe.com/managed-payments/pricing); Stripe's own is a preview still. It can come later as another way to be paid. |
| D6 | **E-invoices.** (a) Invoices have every field that the European standard asks for, and can be had as a PDF with the data inside (Factur-X) and as XML. Sending them over the national networks comes later. (b) With the networks. (c) PDF only. | **(a)**. The rules are for invoices between firms of one country, and come [country by country](https://docs.invopop.com/compliance/europe), each with a network of its own. In [Germany](https://docs.invopop.com/compliance/germany), a firm with up to 800,000 euros a year may send others until the end of 2027, and Factur-X counts as an e-invoice there. In France, all have to send them from September 2027. **In Belgium they have to since January 2026**, over Peppol: a Belgian host needs another program for those until we have it. |
| D7 | **Which registrars first?** (a) One for Europe and one for North America. (b) All three of the development plan. (c) One. | **(a)**: Openprovider and [OpenSRS](https://support.opensrs.com/support/solutions/articles/201000063061). Two that differ as much as these show whether our side holds for others, and a third then is a small step. Both have an environment to test in. If you already have an account with [CentralNic Reseller](https://kb.centralnicreseller.com/how-to/building-your-integration/rest-api-integration-guide/), take that one for Europe. |
| D8 | **The support desk.** (a) A small one of our own: tickets in the panel and by email. (b) A connection to one that exists. | **(a)**. What makes it worth having is what stands beside the ticket: the customer's sites, what failed today, their unpaid invoice. What large teams need, such as targets for the time to answer and turns between people, waits until one asks. |
| D9 | **Languages.** The development plan has eight of them in P7. (a) What buyers and customers read about money comes in more than one now: shop, checkout, invoices, emails and texts of the host's own. The rest of the panel in P7. (b) All in P7. | **(a)**. Somebody who sells to consumers in France or Germany has to speak their language in the shop. English, and one more to show that it works. **Which one is yours to say.** |

Releases are as in P2: `v0.3.0-alpha.1` and so on, after each slice. `v0.3.0` itself is the first **beta**, once the pilot hosts have sold with it for a while.

## The slices

Sizes as before: **S** is about one pull request, **M** two or three, **L** four or more.

### 1. What is sold, and by whom (M)

The design is [ADR-0045](adr/0045-products-prices-and-the-seller.md). It is three pull requests after the design: money with the seller and products, what a customer has, and the terms.

- **The seller**: legal name, address, tax numbers, currency, and what must stand on an invoice. The setup asks for some of that since P0.
- **Products**: a plan of P2 with prices, for each currency and each period; a fee for the setup; things to add, such as more space. They are on sale, hidden, or for those who have them only.
- **Terms**: the host's own texts, with their versions, and who agreed to which one when.
- Staff give a customer a product by hand. It takes the place of P2's *places*, which stay for hosts who sell nothing.

### 2. Taxes (M)

The design is [ADR-0046](adr/0046-taxes.md). It is two pull requests after the design: the rates with the decision on each sale, and who buys. What is counted from invoices moved to slice 3: the limit of 10,000 euros, and the figures for the One-Stop-Shop.

- Prices with or without tax, as each country's buyers expect them.
- **Europe**: the rates of the EU, the UK, Switzerland and Norway; the place where a buyer lives, with the evidence for it; the threshold of [10,000 euros a year](https://www.vatcalc.com/eu/eu-vat-on-b2c-digital-services-after-1-july-2021-moss-oss/), below which a small host charges their own country's tax; and the figures for the One-Stop-Shop.
- **Firms**: their VAT number is checked with VIES or the British tax office. VIES gives [a number for each question](https://ec.europa.eu/assets/taxud/vow-information/swagger_publicVAT.yaml), which is kept as the proof. When these do not answer, which happens, nobody waits: it is asked again later.
- Everywhere else, the host enters a rate, or none.

### 3. Invoices and the ledger (L)

The design is [ADR-0047](adr/0047-invoices-and-the-ledger.md). It is four pull requests after the design: the ledger with bills and payments, the paper, the bank's file, and what the tax office wants. **In some countries a host cannot simply write bills with a new program**: Italy, Portugal, Croatia, Hungary, Romania, Poland, Belgium, Greece, and France for consumers. The design has the list, and Innkeeper will say so. For the pilot hosts, that means to look first in Germany, Austria, the Netherlands, the UK, Switzerland and the USA.

- **The ledger**: two sides to every movement, and nothing in it is ever changed.
- **Invoices** with numbers without gaps, a PDF, and the data of the European standard ([EN 16931](https://docs.invopop.com/compliance/europe)); what is wrong is mended by a credit note. The design begins by comparing the libraries that there are, such as [GOBL](https://github.com/invopop/gobl), with writing it ourselves.
- **Bank transfer**: the invoice has a reference and a code that banking apps read. Staff enter what came, or load the bank's file, and Innkeeper finds the invoices that it pays.
- Payments that are too small or too large, refunds, and credit that a customer has.
- The customers' section *Invoices* in the panel, and emails.

### 4. Subscriptions (L)

- What somebody has, until when, at which price, and what comes next. It renews by itself: an invoice some days before, and one for all that renews on that day.
- **Another plan** at once, with what is left of the old one counted by days.
- **Ending it**, now or at the end of its time. In Germany, consumers must have [a button for it on the site](https://www.gesetze-im-internet.de/bgb/__312k.html), with words that the law gives, and get a confirmation at once.
- Prices that rise: who hears of it when.

*After this slice, a host with customers from P2 can bill them, and be paid by transfer.*

### 5. Cards and other ways to pay (L)

- Stripe (D2 to D4): cards, Apple Pay, Google Pay, SEPA, PayPal and what else is usual in a country.
- A way to pay is kept for the next time, by Stripe, and Innkeeper has only its name. Renewals are charged while nobody is there. If the bank wants to see the customer, they get a link.
- Refunds, and payments that somebody takes back through their bank.
- What Stripe pays out is compared with the ledger, to the cent.
- Stripe Tax for the USA (D5).
- The interface for payment services, written down, so that others can add theirs.

### 6. When somebody does not pay (M)

- Reminders before a card expires and after a payment failed, and when it is tried again. What the bank said decides that.
- Then the project is [suspended](adr/0044-suspending-a-project.md), and goes on within seconds of the payment. After some weeks it ends, with a last backup.
- The host sets the days, and can leave a customer out.
- The rule of P2 stays: mail still comes in while a project is suspended.

### 7. The shop (L)

- **One page**: the plan, a domain, who you are, how you pay, and the sum with its tax. An account is made with a passkey, without a password.
- **Then the site is there**: the account, the certificate and WordPress, with what is being done shown as it happens. From paying to a live site in under 60 seconds is part of P3's exit, so it is measured from this slice on.
- Vouchers.
- Links that lead straight to a product, for hosts who have a site of their own.
- **Consumers in the EU can withdraw** within 14 days. Since [19 June 2026](https://www.hoganlovells.com/en/publications/eu-consumer-protection-law-update-new-mandatory-withdrawal-button-what-online-traders-need-to-know) that takes a button, too.
- The shop follows the accessibility rules that apply to shops in the EU since June 2025.

### 8. Strangers (M)

Until now we told hosts to let in only people whom they know. A shop ends that. On the day it opens, the first orders are often from people with stolen cards, who want to send spam, dig for coins or keep a false bank page.

- Orders that look wrong wait for the staff: what Stripe thinks of the card, many orders from one place, an address for one day.
- **A new customer's project begins small**: little mail, and a look at what it does with the processor. This grows with time and paid invoices.
- **A form for those who report something**: a false page, stolen pictures. In the EU, a host has to have [a way to report](https://streamlex.eu/articles/dsa-en-art-16/) what is against the law. Whoever suspends a customer for that, or because it is against their terms, has to [give reasons](https://streamlex.eu/articles/dsa-en-art-17/): what happened, on which ground, and what the customer can do about it. [Small hosts](https://streamlex.eu/articles/dsa-en-art-19/) are not left out of either. The suspension of P2 has a place for the reasons; here it learns to ask for all of them.
- **Leaving**: a customer takes along all that is theirs, and can have their account deleted. What the tax office wants kept, is kept. The EU's Data Act has [rules for changing the provider](https://www.pinsentmasons.com/out-law/guides/switching-porting-rules-eu-data-act), for small ones too; from 12 January 2027 it may cost nothing. Changes to it are being discussed.
- Our list of [known gaps](security/threat-note-customers.md#known-gaps-accepted-for-now) is gone through again, now with strangers in mind. Somebody from outside should try to break out before `v0.3.0`.

### 9. Domains (L)

- Two registrars (D7), behind one interface that others can use for theirs.
- Search with prices, registering, moving a domain here and away, renewing, and what happens to one that expired.
- What the registrar charges, and what the host adds.
- A new domain has its name servers, its DNSSEC and its site at once, through P2's DNS.
- Holders have to confirm who they are, and some endings want more.

### 10. The support desk (L)

- Tickets in the panel, and by email to an address of the host's, with attachments that are looked at first.
- For the staff: who takes it, notes that customers do not see, answers that one writes often, and what belongs together.
- Beside it: the customer's projects, what failed there today, their invoices, and a look at the panel as they see it.

### 11. Answers before the question (M)

- A knowledge base with a search, which offers its pages while somebody writes a ticket.
- Announcements.
- A status page, fed by P1's checks, which stays up when the server does not.

### 12. AI for support (M)

- Drafts of an answer from the ticket, the knowledge base and what P2's assistant can see. A person reads and sends them.
- What a ticket is about, how urgent it is, its language, and a summary of a long one.
- Mends that a person agrees to, such as a new start of a service. P2 left that out until we know how often the assistant is right.
- Names for a domain, in the shop.
- A ticket is written by a stranger. What it can make a model do is in P2's threat note, and grows here.

### 13. For other programs (M)

- The interface of the panel for programs of others: REST, with its description, and keys that may do only some things ([ADR-0002](adr/0002-api-contract.md) promised it for P3).
- Webhooks, signed.
- How to write a payment service or a registrar for Innkeeper.

### 14. The numbers, the exit check, and v0.3 (M)

- What comes in each month, who leaves, what is open, and what the tax office and the bookkeeper want to have.
- The way of a new host: from an empty server to the first sale, by the guide, with a clock.
- The pilot hosts sell with it. What they find is mended before `v0.3.0`.

## What comes later

The development plan names more for P3, and WHMCS has more. This waits, so that the rest gets done:

| What | When |
|---|---|
| Sending e-invoices over Peppol and the national networks (D6) | After `v0.3`, Belgium first |
| Our own connection to PayPal, for hosts outside Europe (D3); GoCardless, Mollie and others | P7 |
| A merchant of record (D5) | P7, or once hosts ask |
| Paying by use, such as traffic or hours of an app | P6, with the apps |
| Plans for resellers, and several brands in one installation | P4 |
| Free trials | Once *Strangers* has shown what they attract |
| Quotes, gift cards, affiliates, letters to those who left the shop, comparing prices | P7 |
| Buying inside somebody else's page; until then, links | P7 |
| Phone messages, live chat, targets for the time to answer, turns between people | P7 |
| A third registrar, and five more | P7 |

## Risks

- **Money that is wrong costs trust at once**, and tax that is wrong costs the host money. So slices 2 to 5 have the strictest tests of the project, and somebody who knows the subject looks at the results.
- **The rules change while we build.** Tax rates and what the law asks for have dates in the data, not in the code. Each design looks at the rules anew.
- **We depend on services that change** their interfaces and prices. Behind each is an interface of ours, and the checks have a made-up one that we control.
- **Strangers.** The day a shop opens, the server gets its first real attackers. Slice 8 is for that, and it comes before any pilot host opens a shop to the public.
- **It is a lot.** After slice 4, 7 and 10 there is something whole each time. If it takes too long, the later ones can move without harm to the earlier.
- **Review time** stays the pace-setter.
