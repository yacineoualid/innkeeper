# Bills and payments

What your customers owe you, what they paid, and the papers for both. Bills are under **Sales → Bills**, and those of one customer on the customer's page.

You write bills yourself for now. That they come by themselves, each month, is the next step of [the plan](../p3-plan.md).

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

**How bills are numbered**, on the same page, says what stands before the number, which one comes next, and how many days customers have to pay. Numbers follow each other without a gap. With `{year}` in the words before them, they begin at one again each year: `INV-{year}-` makes `INV-2027-0001`.

If you come from another program, go on where that one stopped, or begin with other words. A number that was given cannot come again. Credit notes have numbers of their own.

## Write a bill

On the customer's page, **New bill…**:

1. **Add what they have** puts a product on it, at the price that this customer pays. Or write a line yourself.
2. Say for which days a line is, if it is for some time. Tax offices want to know.
3. **Save the draft.** It has no number yet. You can change it, or throw it away.
4. **Issue it.** It gets its number and the date of today, and the tax is worked out for this day.

**From then on, nothing on it changes.** What it says of you and of the customer stays as it was, whatever changes later.

## Take a bill back

A bill is not deleted. **Take it back…** writes a credit note, for all of it or for a part of a line, with a reason that the customer reads. What they paid for it already is their **credit**: it pays their open bills, then the next one. Or you pay it out.

## Payments

**Write a payment down…** when the money is there. It pays the bill at which you did that, and then those that are due first. Too little leaves the rest open. Too much is credit, which the next bill uses by itself.

- **A payment was a mistake, or the bank took it back:** open **All that moved** on the customer's page, and **Take back…**. The bills that were paid last are open again.
- **You send credit back:** transfer the money yourself, and write it down with **Pay credit out…**.
- **Nobody will pay any more:** **Give it up…** on the bill. The bill stays as it is.

**All that moved** has everything that happened on the account, and who wrote it down. Nothing in it can be changed, not even in the database.

## A customer who goes

Bills stay, as the law wants them for years. A customer who owes something, or has credit, cannot be removed. Once it is settled, they can. Their bills are still under **Sales → Bills**, with the name that they had.

Keep [Innkeeper's own backup](recovery.md): the bills are in it.

## Who can do what

Owners and staff with the role *Billing* write bills and payments. Auditors read them. A customer's owners see their own bills in the panel, without drafts and without your notes.
