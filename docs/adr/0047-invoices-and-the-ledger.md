# 0047. Invoices, payments and the ledger

- **Status**: Proposed (decided on 2026-12-26: the owner took the recommendations for all of P3; accepted with its merge)
- **Date**: 2026-12-26

## Context

The third slice of the [P3 plan](../p3-plan.md). Innkeeper knows what is sold ([ADR-0045](0045-products-prices-and-the-seller.md)) and how it is taxed ([ADR-0046](0046-taxes.md)). Now somebody has to be billed, and what they pay has to find its bill.

What the law asks for, in the EU, the UK and Switzerland alike:

- **What is on an invoice** ([VAT Directive](http://publications.europa.eu/resource/celex/02006L0112-20270101), article 226): both sides with their addresses and tax numbers, a number, the day, what was sold and for which days, the net for each rate, the tax, and why there is none.
- **Numbers one after the other.** The Directive wants a sequence, and [France](https://bofip.impots.gouv.fr/bofip/140-PGP.html) and [Spain](https://www.boe.es/buscar/act.php?id=BOE-A-2012-14696) one without gaps.
- **Nothing is changed or deleted.** A paper of its own corrects an invoice, and names it (article 219).
- **They are kept**: eight years [in Germany](https://www.gesetze-im-internet.de/ustg_1980/__14b.html), ten for the One-Stop-Shop.
- **The tax in the seller's own currency**, if the invoice is in another one (article 230), at the European Central Bank's rate if they like.

**And in some countries that is not enough.** There, a host cannot simply write bills with a new program:

| Where | Why |
|---|---|
| **Italy** | An invoice goes through the state's exchange, SdI, also one to a consumer. Another one counts as not issued |
| **Portugal** | Only certified programs may be used, from 50,000 euros a year on or once one uses a program at all |
| **Croatia, Hungary, Romania** | Invoices are reported to the state at once or within days, those to consumers included |
| **Poland, Belgium**, from 2027 **Slovakia** | Invoices to firms of the country go through KSeF, or over Peppol. An email is none |
| **Greece** | Invoices are reported to myDATA, and those to firms go through providers |
| **France** | A program with which consumers are billed needs a certificate, or [a statement by whoever makes it](https://bofip.impots.gouv.fr/bofip/10691-PGP.html). Free programs are named in it. Invoices to French firms go through a platform, for small hosts from September 2027 |
| **Spain** | From October 2028: chained records and a code on each invoice ([Verifactu](https://www.boe.es/buscar/act.php?id=BOE-A-2023-24840)) |

A host in **Germany, Austria, the Netherlands, Ireland, the north of Europe, the UK, Switzerland or the USA** can begin. In Germany, invoices between firms have to be e-invoices from 2027 or 2028 on, and one that comes by email is enough.

## Decision

### The ledger

1. **Every movement of money has two sides or more, which are zero together.** What a customer owes grows as the income and the tax do. What the bank has grows as a customer's credit does. That credit then pays bills.
2. **It only grows.** A mistake is taken back by another movement, which names the one that it undoes. The database refuses any other change, sides that are not zero together, and a side that is added later.
3. **Nothing happens twice.** Each movement has a key that says what it is about. The same request again does nothing.
4. **What is owed is not written down anywhere else.** It is the sum of the ledger, each time.

### Invoices

5. **A bill is a draft until it is issued.** A draft can be changed and thrown away. Issued, it has its number and its day, and both sides as they were then. Nothing on it changes any more, and the database sees to that, too.
6. **The number is given in the transaction that issues the bill.** If that fails, the number is still free, so there is never a gap. The host chooses what stands before it, such as `INV-2027-`, and where it begins.
7. **A credit note takes a bill back**, or a part of it, with a number of its own. What was paid already is the customer's credit, which pays their next bill or is paid out.
8. **The tax is counted once for each rate**, and not for each line. For prices with tax in them it is taken out of their sum, and what is left is shared by the lines, so that the lines are the net to the cent. The European standard allows for this: its rules have a tolerance where the tax is compared with the rate.

### The paper

9. **One file for people and programs**: a PDF with the data of the European standard EN 16931 inside ([Factur-X, or ZUGFeRD](https://www.ferd-net.de/en/downloads/publications/details/zugferd-26-english)). In Germany that is an e-invoice already. The data can be had as a file of its own, too.
10. **We write the PDF ourselves.** It has text, lines, a few fonts and a file inside. The libraries for that are either large, or cannot write what archives ask for (PDF/A-3). One that can is weeks old. The checks have it judged by two programs that others wrote ([Mustang](https://www.mustangproject.org/) and veraPDF).
11. **The paper is made once**, when the bill is issued, and kept as it is, with its hash in the audit log. So it is the same in ten years, whatever the program looks like then.
12. **In the customer's language**: English, and German as the second one (Q1).

### Payments

13. **By bank transfer**, in this slice. Each bill has a reference that banks check ([ISO 11649](https://en.wikipedia.org/wiki/Creditor_Reference)), and for euros a code that banking apps read. Staff write down what came, or load the bank's file, and Innkeeper finds the bills: by the reference, by the number, and by the amount if only one fits. What is not certain is asked.
14. **Money finds its bill**: the one that is named, and then those that are due first. What is too little leaves the rest open. What is too much is credit.
15. **A payment can be taken back**, as banks do, or if it was a mistake. The bills that were paid last are open again.
16. **Refunds and what nobody will pay** are movements of their own.

### Where it may be used

17. **Innkeeper says it before the first bill** (Q2): the page of who sells, and that of the bills, name the rule of the host's country, with a link. The host decides. The list is in the code with its sources, and is looked through with each release.
18. **France**: what its law asks of a program (data that cannot be changed, is kept, and can be handed over) is what decisions 2, 5 and 11 do. The statement itself is for whoever stands behind Innkeeper to give, after a French adviser has looked at it. Until then the page says that it is missing.

### What the tax office wants

19. **The limit of 10,000 euros** a year of electronic services to consumers in other EU countries is counted from the invoices, this year's and last year's. The host is told at 80%, and with the sale that goes over it, consumers pay the tax of their own country.
20. **The figures for the One-Stop-Shop** for a quarter, by country and rate, in euros at the European Central Bank's rate of its last day; the list of sales to firms in other EU countries; and all bills and movements as a file for the bookkeeper.
21. **The tax of a bill belongs to the day on which it was paid**, or to the end of what it is for, whichever comes first. So is the law from 2027 on for the One-Stop-Shop.

## Questions for the owner (decided as recommended, 2026-12-26)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **Which language comes second** (D9 of the plan)? | (a) German. (b) French. (c) Spanish. | **(a)**. Germany is the largest market for hosting in the EU, and a host there can use Innkeeper's bills as they are. The next slice needs German anyway: the law has the words for the button with which one ends a contract. In France and Spain, the bills need more than a translation. Another language is a file with words. |
| Q2 | **In a country where our bills are not enough** | (a) Say so clearly, and let the host decide. (b) Refuse to write bills. | **(a)**. A host in Italy may have customers abroad only, or write the bills elsewhere and use Innkeeper for the rest. Nobody should find out from a tax inspector, though. |
| Q3 | **Before somebody paid: a bill, or an announcement of one?** | (a) The bill at once. (b) A paper without a number, and the bill once it is paid. | **(a)**. It is what the law knows, and what firms can book. If nobody pays, a credit note takes it back. |

## Pull requests

1. This design.
2. **The ledger, bills, credit notes and payments**, with the console's pages.
3. **The paper**: PDF with its data, German, emails, the customer's page, and the rate of the day.
4. **The bank's file**, and the code for banking apps.
5. **What the tax office wants**: the limit, the figures, the files; threat note, guide, browser test.

## Not in this slice

- **Bills that come by themselves**, each month: slice 4. Here, staff write them.
- **Sending over Peppol and to the states' platforms** ([D6](../p3-plan.md#decisions)): after `v0.3`, Belgium first.
- **XRechnung**, which German authorities want. It needs more fields than others have.
- **The Swiss QR bill.** The reference and the account number are on the bill.

## Consequences

- The database refuses to delete a customer's bills. A customer who goes leaves them behind, with the name that they had.
- An installation that was used to try things out has these bills for ever. The guide says to try on a server that is thrown away.
- With each release, somebody looks at the list of countries. It changes several times a year.

## Alternatives considered

- **[GOBL](https://github.com/invopop/gobl)**, which knows the rules of many countries. It is good, and brings twenty packages and a way of its own to see an invoice. What we need of EN 16931 is one format. For Peppol and the states' platforms it is worth another look.
- **A sequence of the database for the numbers.** It leaves a gap whenever something fails.
- **Only what is owed in a column**, as most small programs have it. It is right until the first mistake, and then nobody knows why it is wrong.
