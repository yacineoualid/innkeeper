# Numbers

**Sales → Numbers** says how the business goes: what comes in each month, who left and why, what is open, and what is to come. Whoever may see sales sees it. The role *Support* does not.

What the tax office and your bookkeeper want is under [**Books**](bills.md#the-tax-office).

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

Together they are the whole change, to the cent.

## Who left

The table says in which way the last thing of a customer's ended. *Did not pay* has those whose contract ended because nobody paid, see [Late bills](late-bills.md).

Below stands **what they wrote**. After somebody has ended something in the panel, it asks what was missing. Nobody has to answer, and it asks only once it is done: a customer who wants to leave must not be held up. The page `/cancel` has a field for the reason, too.

## What customers owe

All bills that are not paid, by how many days they are late. Which ones they are is under [**Not paid**](late-bills.md).

## Billed, and come in

- **Billed** and **Credited** are what bills and credit notes of the month were for, without tax. A year that is billed at once is all in one month.
- **Came in** and **Went back** are what moved, with tax: to your bank, your cash box and the payment service, and from there back to customers. A payment that you entered by mistake and took back is in both.
- **The payment service kept** its fees.

Some of what came in is for the tax office. How much of it is under **Books**.

## What is to come

The bills of the next twelve months if everybody stays. It is worked out by what writes the bills, so it knows of a higher price that you announced, of a smaller plan that begins with the next period, and of domains that renew once a year.

What ends on a day that is known is not in it from then on, nor what is suspended because a bill is not paid. **It is no promise**: nobody knows who will leave.

## For other programs

A program with *Bills and payments: See* gets the same at `GET /api/v1/numbers`, see [Programs](programs.md).
