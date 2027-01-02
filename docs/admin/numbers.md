# Numbers

There are two pages: one for sales, and [one for the support desk](#the-support-desk).

**Numbers** says how the business goes: what comes in each month, who left and why, what is open, and what is to come. Whoever may see sales sees it. The role *Support* does not.

What the tax office and your bookkeeper want is under [**Books**](bills.md#the-tax-office).

The page begins with a sentence on how it goes, and with the largest number: what comes in again each month, beside how that was at the end of the month before, and in the first of the last twelve months that is known. Below are what changed, what brings it, what is not paid, and what is to come. At its foot, **Month by month** has all of it in a table.

## What comes in again each month

It is what customers pay again and again, brought to a month, so that you can compare it: a contract for €120 a year counts as €10 a month.

- **Without tax.** If your prices have the tax in them, it is taken out.
- **What is paid once does not count**, such as moving a site, or the fee at the beginning.
- **A voucher counts as long as it holds.** Somebody who pays half for three months counts half, and all of it after that.
- **Whoever cancelled counts until their last day.** They pay until then. *Of it ends soon* says how much that is.
- **Whoever is suspended for a bill that is not paid** counts, too. *Of it is suspended, not paid* says how much that is.

**Each night, Innkeeper writes down how it is.** The last night of a month is what stays of it. So the page knows nothing from before you updated to this version, and a month in which the server was off is missing. Of each contract it keeps its number, that of the customer and an amount. It keeps no name, so it stays when you delete a customer.

**If you sell in several currencies**, each has its own numbers. In one sum they would rise and fall with the rate of exchange.

## What changed

The change from one month to the next has five parts:

| | |
|---|---|
| **New** | Customers who never paid anything again and again before |
| **Back again** | Customers who had left, and are here again |
| **Pay more** | A larger plan, one more extra, a voucher that ended, a higher price |
| **Pay less** | A smaller plan, or one thing less |
| **Left** | Customers with nothing any more |

Together they are the whole change, to the cent. The card has the last month in which anything changed, and **All months** leads to the others.

## What brings it

What each product brings each month, the most first, with how often customers have it and its part of the whole. Small ones are together under *All else*; all of them are in [the list of products](products-and-prices.md#products).

## Who left

The card says in which way the last thing of a customer's ended. *Did not pay* has those whose contract ended because nobody paid, see [Late bills](late-bills.md).

Below stands **what they wrote**. After somebody has ended something in the panel, it asks what was missing. Nobody has to answer, and it asks only once it is done: a customer who wants to leave must not be held up. The page `/cancel` has a field for the reason, too.

## Not paid yet

All bills that are not paid, by how many days they are late. Which ones they are is under [**Not paid**](late-bills.md).

## Billed, and come in

It is the first of the two tables of **Month by month**.

- **Billed** and **Credited** are what bills and credit notes of the month were for, without tax. A year that is billed at once is all in one month.
- **Came in** and **Went back** are what moved, with tax: to your bank, your cash box and the payment service, and from there back to customers. A payment that you entered by mistake and took back is in both.
- **The payment service kept** its fees.

Some of what came in is for the tax office. How much of it is under **Books**.

## What is to come

The bills of the next twelve months if everybody stays, as one sum. **By month** shows them one after the other. It is worked out by what writes the bills, so it knows of a higher price that you announced, of a smaller plan that begins with the next period, and of domains that renew once a year.

What ends on a day that is known is not in it from then on, nor what is suspended because a bill is not paid. **It is no promise**: nobody knows who will leave.

## The support desk

**Support → How it goes, in numbers** is for whoever may read tickets.

- **How many tickets came**, by email or in the panel, and what they were about. What you began yourself is beside it, and in none of the other numbers.
- **Within what time half of them had a first answer**, and nine of ten. An average would say less: one forgotten ticket spoils it. Nights and weekends count, as they do for whoever waits.
- **Within what time half of them had the last answer**, of those that are closed. When a ticket was closed says little, as most close by themselves some days later.
- **How many said that it helped.** Customers are asked once a ticket is closed, and few answer.
- **What became of the drafts of a model**, if [one writes some](support.md).

A ticket counts for the month in which it began. One that you joined into another is part of that one. One that you deleted is nowhere.

**There are no numbers for each person, and none will come.** Whoever is counted answers quickly, and not well. In some countries, such as Germany, you would also need the works council for that.

## Save it for a spreadsheet

**Save as a table** gives you the twelve months as a file (CSV), on both pages. If your browser is set to a language in which people write 12,50, so does the file, with semicolons between the cells. Times are in seconds there.

## For other programs

| | |
|---|---|
| `GET /api/v1/numbers` | The numbers of sales, for a program with *Bills and payments: See* |
| `GET /api/v1/numbers/support` | Those of the support desk, for one with *Tickets: See* |

See [Programs](programs.md).
