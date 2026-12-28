# Threat note: bills and payments

**Date**: 2026-12-26. **Covers**: the ledger, bills, credit notes, payments, the papers, the bank's file, and the figures for the tax office ([ADR-0047](../adr/0047-invoices-and-the-ledger.md); `internal/ledger`, `internal/billing`, `internal/pdf`, `internal/qr`, `internal/bankfile`, `internal/tax/ecb`). Who sells, prices and taxes are in the [note about sales](threat-note-sales.md). What renews and ends by itself has [a note of its own](threat-note-renewals.md). Cards and other ways to pay have [theirs](threat-note-payments.md), and so do [bills that nobody pays](threat-note-late-bills.md).

## Assets

- **The money that customers owe**, and that which they paid.
- **The bills** as they were issued. The host has to show them to the tax office for eight to ten years.
- **What is on the host's bank statement**: names and accounts, also of people who are no customers.
- **Customers' names, addresses and tax numbers.**

Who attacks: a customer who wants to owe less or to read others' bills, somebody who writes a bank transfer or a name that does harm where it is read, somebody with a stolen passkey of the staff, and a host who is tempted to change what the tax office will read.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| A bill is changed after it was issued, by a fault or on purpose | Triggers of the database refuse any change of a bill, its lines, its taxes and its paper. A credit note takes it back. The hash of each paper is in the audit log, which is chained | `TestInvoice`, `TestPaper` |
| A bill disappears, or a number is missing | Numbers are given in the transaction that issues, so there is no gap. A bill cannot be deleted. A customer who is removed leaves theirs behind, and the shop cannot be closed once there are bills | `TestNumbersHaveNoGaps`, `TestCustomerIsGone`, `TestCustomerWithProducts`, `TestSellFromHere` |
| Money appears or disappears by a fault | Each movement has sides that are zero together, and the database refuses any other. It only grows. What is owed is always the sum, and nowhere else | `internal/ledger`, `TestMadeUpYears` with nine sums after each of 250 steps |
| A payment is booked twice: two clicks, a request that is sent again, two of the staff, the same file twice | Each payment has a key, and each entry of a bank's file, too. An entry is locked while it is booked | `TestPayments`, `TestBooksEntries` |
| Two payments at once pay the same bill twice | Whoever changes a customer's account holds the customer's row until the end | `TestNumbersHaveNoGaps`, `TestBooksEntries` |
| A customer reads the bills or papers of another one | All of it is asked for by customer, and somebody else's does not exist for them. Drafts, notes of the staff and what became of emails are for the staff | `TestStrangers` with the whole contract, `TestPaper`, `TestEmails` |
| A customer writes a transfer with the number of somebody else's bill | It pays that bill, which harms nobody. If the numbers of two customers are in it, Innkeeper asks | `TestFindsBills` |
| A guess is wrong, and money goes to the wrong customer | A guess that is not clear has no tick. Only a person books, and the payment goes back on the list if it was somebody else's | `TestFindsBills`, `TestWrongCustomer` |
| A bank's file does harm: huge, broken, an archive that unpacks to gigabytes, entities in XML | 3 MB for a request, 16 MB unpacked, 50,000 entries. Go's XML reader has no entities of the file's own, and fetches nothing. Random files were thrown at the reader | `TestUnpack`, `FuzzFiles` |
| A name such as `=HYPERLINK(…)` becomes a formula in the bookkeeper's spreadsheet | Texts that begin like one get an apostrophe in front | `TestExportBooks` |
| A name or a text breaks out of its place in the PDF, or in the data inside | Letters are written as numbers of the font, never as text of the file. All text in XML is escaped | `TestFile`, `TestPapers` |
| A name gets more into an email: other addressees, other headers | Line breaks go, and addresses are parsed before they are used | `TestFiles` in `internal/mailer` |
| Emails with bills go to a wrong address | To the one in the billing details, which only the customer's owners and the staff with `billing.manage` change, or to the owners. The bill's page shows where each went | `TestEmails` |
| Customers pay into somebody else's account, because the bill has it | The account is the one that [only a fresh passkey changes](threat-note-sales.md). It is in the audit log, and on each paper as it was that day | `TestSeller` |
| Somebody between here and the European Central Bank changes the rates | HTTPS. The rate and its day are on the bill, for people to see | – |
| Names from the host's private statement stay in the panel | What went out is counted, and not kept. Of money that is no customer's, name, account and text are deleted | `TestBooksEntries` |

## Known gaps (accepted for now)

- **Whoever controls the server controls the books.** Root can take the triggers away. The audit log would show another hash, if somebody kept a copy of it elsewhere, such as in [the backups](threat-note-backups.md). A time stamp by somebody else, as some countries ask for, is not there.
- **What comes in each month is the most delicate number of a firm** ([ADR-0058](../adr/0058-the-numbers-the-exit-check-of-p3-and-v0.3.md)). Whoever may see sales sees it, and so does a program with *Bills and payments: See*. Such a program can read every bill anyway, and add them up itself.
- **What is written down of each month** has IDs and amounts and no names. It stays when a customer is deleted, and then nothing says any more whose it was, apart from the audit log as long as that is kept.
- **Names of payers are kept** with the payments that were booked, as books have to be. Nothing deletes them after the years that the law asks for.
- **The statement by the maker that France wants** for programs with which consumers are billed is not there ([ADR-0047](../adr/0047-invoices-and-the-ledger.md), decision 18).
- **The figures are help, and no tax return.** The guide asks to have an adviser look at the first ones.
- **An email is not a letter with proof.** The page says that the relay took it, and not that somebody read it.
