# Bills and payments

What your customers owe you, what they paid, and the papers for both. Bills are under **Bills**, and those of one customer on the customer's page: the last three, and all of them behind **All, and a new one**.

You write a bill yourself, as below, or have them come by themselves before each new period: see [Renewals](renewals.md).

## The list

**Bills** says first what is owed, and how much of it is late. Two currencies are never added up. Then comes each bill in a line: whose it is, for what, from when, how it stands, and how much. Beside *Open*, *Late* and *Drafts* stands how many there are. **Find a bill** looks for a number, or for the name of a customer.

If several [firms](several-firms.md) sell here, **Sales of** at the top right says whose bills these are. It holds for all pages about money, until you choose another one.

## One bill

It opens as the paper that it is, as the customer gets it, and stays white in the dark. Beside it stands:

- **What happens with it**: when it was sent and to whom, by when it is to be paid, and all that comes if nobody does, each on its day. For one that is late, these are the [letters](late-bills.md), the day on which its project stands still, and the end of the contract. Who calls and asks *when will it be switched off?* gets a day.
- **Payments**: what was paid of it, the link with which it can be paid, and what was tried with a card.
- What you rarely need: to send it again, its data for programs, to take it back, and to give it up.

## Before the first bill

**Look whether Innkeeper's bills are enough in your country.** The page says what it knows. They can be used in Germany, Austria, the Netherlands, Ireland, the north of Europe, the UK, Switzerland and the USA. In these countries they are not enough, or not for all customers:

| Where | What is missing |
|---|---|
| Italy, Romania | Bills go through the state's platform, those to consumers included |
| Croatia, Hungary, Greece | Bills are reported to the tax office |
| Portugal | Only certified programs may write them |
| Poland, Belgium, from 2027 Slovakia | Bills to firms of the country go through a network. Consumers are not concerned |
| France | For consumers, the program needs a certificate or a statement by its maker, which Innkeeper does not have yet |

Then write the bills with another program, and use Innkeeper for the rest. The list is from December 2026, and such rules change several times a year. **Innkeeper is no tax adviser:** show yours a draft before you send the first bill.

You also need:

- **who sells**, with your address, tax number and bank account ([Seller](products-and-prices.md#who-sells));
- **how you stand with the tax office** ([Taxes](taxes.md));
- **the customer's billing details**. Without a name and an address, a bill cannot be issued.

**Try it on a server that you throw away.** A bill that was issued stays for ever, also one to a customer who was only a test.

## Numbers

**How bills are made**, at the top of the list, says what stands before the number, which one comes next, and how many days customers have to pay. Numbers follow each other without a gap. With `{year}` in the words before them, they begin at one again each year: `INV-{year}-` makes `INV-2027-0001`.

If you come from another program, go on where that one stopped, or begin with other words. A number that was given cannot come again. Credit notes have numbers of their own.

The same window has the **language** of bills for customers who chose none, and the **time zone**, which decides on the day of a bill. Empty is that of your country.

## Write a bill

**Write a bill** in the list asks whose it is, and leads to that customer. On their page, it is **Bills → All, and a new one**, then **New bill…**:

1. **Add what they have** puts a product on it, at the price that this customer pays. Or write a line yourself.
2. Say for which days a line is, if it is for some time. Tax offices want to know.
3. **Save the draft.** It has no number yet. You can change it, or throw it away.
4. **Issue it.** It gets its number and the date of today, and the tax is worked out for this day.

**From then on, nothing on it changes.** What it says of you and of the customer stays as it was, whatever changes later.

## The paper

Each bill and each credit note is a PDF, made once and kept as it is. What it looks like does not change when you or the customer move, nor with an update of Innkeeper. Its fingerprint is in the audit log, so you can show years later that it is the same.

**It is an e-invoice, too.** Inside is the data that the European standard EN 16931 wants, in the format that Germany calls ZUGFeRD and France Factur-X. Bookkeeping programs read it. **Data for programs (XML)** gives it alone. Hosts outside Europe get a PDF without it.

**Languages** are English and German. Customers choose theirs in their billing details.

**By email** it goes to the address in the customer's billing details, or to their owners. The bill's page says when it went, or what was wrong. **Send it again** shows all emails with it, and sends one more. This needs [an email relay](setup-and-settings.md#email-relay) in the settings. Answers go to the email address of the seller.

**Copies** can go to five more addresses, such as a bookkeeper's: they are in the billing details, too. Whoever gets copies gets the bills, and no letters about what is [late](late-bills.md). They cannot sign in.

**In another currency** than that of your country, a bill also says its tax in yours, at the rate that the European Central Bank published last. Innkeeper asks the bank when you issue such a bill. If there is no rate, the bill waits.

Names in Latin, Greek and Cyrillic letters are fine. Others, such as Chinese, are question marks in the PDF for now, and right in the data.

## Take a bill back

A bill is not deleted. **Take it back…** writes a credit note, for all of it or for a part of a line, with a reason that the customer reads. What they paid for it already is their **credit**: it pays their open bills, then the next one. Or you pay it out.

## Payments

**Write a payment down…** when the money is there. It pays the bill at which you did that, and then those that are due first. Too little leaves the rest open. Too much is credit, which the next bill uses by itself.

- **A payment was a mistake, or the bank took it back:** open **All that moved** among the customer's bills, and **Take back…**. The bills that were paid last are open again.
- **You send credit back:** choose **Pay credit out…** among the customer's bills. What came by card goes [back to the card](cards.md#give-money-back). Otherwise transfer the money yourself, and write it down there.
- **Nobody will pay any more:** **Give it up…** on the bill. The bill stays as it is.

### Load the bank's file

Under **Bills → Payments**, so that nobody has to type payments in:

1. **Download the statement** of your account from your bank. The format CAMT.053 says the most. It is XML, or an archive (ZIP) of such files. A table (CSV) is fine, too. Stay with one of the two: Innkeeper cannot tell that a payment in one is the same as in the other.
2. **Load a file…** Of a table, Innkeeper asks what the columns are, and knows it the next time. A file has up to 3 MB, and an archive up to 16 MB in it.
3. **Look at these** comes first: what is not clear, each with what it may be. Choose **Yes, that one**, or **Another bill…**. Take money off the list that is **No customer's…**, such as from the tax office. Innkeeper forgets who sent it.
4. **These are clear** comes below, with a tick at each:
   - the transfer has the reference or the number of a bill, or
   - the amount is that of an open bill, and the name is the customer's, or the account paid for them before.
5. **Book** them, all with one click. What you have said yes to is among them.

On the same page is what came [through Stripe](cards.md#your-money-at-stripe), and what of it somebody has to look at.

The same payment is there once, also if it is in two files. What you paid yourself is counted, and not kept. A payment that you booked for the wrong customer goes back on the list: take it back on that customer's page, with the tick **It was somebody else's**.

### The code on the paper

Bills in euros, to an account in Europe, have a code. Many banking apps in Europe read it and fill in the transfer, with the reference. Customers see it in the panel, too. There is none for other currencies, and the Swiss QR bill is not there yet.

**All that moved** has everything that happened on the account, and who wrote it down. Nothing in it can be changed, not even in the database.

## Bills from before

A customer who [came from WHMCS](leaving-whmcs.md) can have papers that are called **Open from bill 90**. Bill 90 was written there, and this is what was still to be paid of it on the day of the move. It has the old number and its days, and is paid, reminded of and given up like any other.

It is no new bill. Its taxes are on the one that WHMCS wrote, so it is in no list for the tax office, not among [the numbers](numbers.md) of what you billed, and no credit note can take it back. If the bill was wrong, correct it there, and choose **Give it up…** here.

**If you pay your taxes when the money comes in**, and not when you bill, what is paid here for such a bill counts then. The tax is on the old bill. Ask your tax adviser how they want to have it.

## A customer who goes

Bills stay, as the law wants them for years. A customer who owes something, or has credit, cannot be removed. Once it is settled, they can. Their bills are still under **Bills**, with the name that they had.

Keep [Innkeeper's own backup](recovery.md): the bills are in it.

## What a customer sees

A customer's owners have a page **Bills** in the panel. It answers what people ask you most:

- **What was that for?** The bills of a year, each with what stands on it, whether it is paid, and its PDF. They choose other years above the list.
- **What comes next?** The next bill: how much, what for, and when it comes and is to be paid. Below it are those after it, for a year, as far as somebody can know that today. Another price, a change or an end that is known already is in it.
- **How do I pay?** The card or account that they [keep](cards.md), with *Another way* and *Stop it…*. If a card runs out before the next bill needs it, the page says so first.
- **What happens if I do not pay?** For a bill that is late, the page says why, and on which day what follows: when we try the card again, when a project is suspended, and when it ends. These are the days of [your settings](late-bills.md). Where you never turned those on, there are none. What is on its way, or what you gave more time, waits.
- **What your bills say**: their [billing details](taxes.md#who-a-customer-is).

Drafts and your notes are not there.

## Who can do what

Owners and staff with the role *Billing* write bills and payments. Auditors read them. A customer's owners see their own bills in the panel under **Bills**, with the papers and how to pay, without drafts and without your notes.

## The tax office

**Numbers → Books** has what your tax office and your bookkeeper want. Innkeeper adds it up. The return itself you send yourself, and **your tax adviser should look at the first ones**.

### The limit of 10,000 euros

If you are in the EU, consumers in its other countries pay the VAT of **your** country, up to 10,000 euros a year without tax. After that, they pay that of their own. Innkeeper counts for you:

- at 80%, it writes to the owners and to *Billing*;
- with the sale that goes over it, consumers pay the VAT of their country by themselves. A price with tax in it stays the same for them, so a little more or less of it is yours.

Then **register for the One-Stop-Shop** of your tax office, by the tenth day of the next month. What is counted is what programs did, such as hosting. Work by people does not count, and neither do firms with a good VAT number. If you turn **One-Stop-Shop** off under *Taxes*, although you are over the limit, the next sale turns it on again.

### The figures

Choose a quarter or a month:

| Table | For |
|---|---|
| For the One-Stop-Shop | What is due to each country, by rate, in euros. It takes the European Central Bank's rate of the last day |
| Corrections of quarters before | What you took back later. The One-Stop-Shop wants the quarter that it corrects |
| Firms in other countries of the EU | What firms bought that pay the tax themselves, by VAT number. In Germany, that is the *Zusammenfassende Meldung* |
| All bills of this time | By how they were taxed, by the day that is on them. For the VAT return at home |

**To which time does a tax belong?** In the first three tables, to the day on which the bill was paid, or to the end of what it is for, whichever comes first. A year of hosting that is billed in January and paid in May belongs to May. Figures of a time that goes on are not final, and the page says so.

### For the bookkeeper

**Download** gives an archive with `bills.csv`, `ledger.csv` and, if you want, all papers. The first one has a row for each bill and rate of tax, and credit notes are below zero, so that the columns add up. The second one has every movement of money with all of its sides, which are zero together. With German as the language of bills, the tables have semicolons and commas, as spreadsheets there want them.

| Account in `ledger.csv` | What it is |
|---|---|
| `receivable` | What customers owe you |
| `credit` | What you owe them: paid too much, or taken back |
| `income`, `tax` | Your sales without tax, and the tax on them |
| `bank`, `cash` | What came to you, and what you paid out |
| `gateway` | Your money at Stripe |
| `fees` | What Stripe keeps |
| `exchange` | The difference between the currency in which a customer paid and that of your account at Stripe |
| `elsewhere` | Money at Stripe that has nothing to do with Innkeeper |
| `written_off` | What you gave up |
