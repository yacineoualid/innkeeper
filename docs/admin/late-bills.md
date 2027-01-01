# When somebody does not pay

Most people who do not pay on time have forgotten it, or their card has expired. Innkeeper writes to them, tries a card again, suspends what was not paid for, and in the end ends it, once you turn that on. The page is **Bills → Not paid**. The design is in [ADR-0050](../adr/0050-when-somebody-does-not-pay.md).

Each bill that is late shows **where it stands**: the letters that went out, the next one, the day on which what it is for stands still, and the day on which it ends. These are the days on which it happens, if nobody pays until then. If Innkeeper waits for something, the page says for what.

You need the role owner or billing on the [staff](staff-and-roles.md) to change something here.

## Turn it on

1. Enter first what was paid already: read [the bank's file](bills.md#payments), or write payments down by hand. The page lists all bills that Innkeeper takes for late.
2. Choose **Turn letters on…**, and say how many days after the due day the first one goes out. It begins with 3.
3. Say after how many days [something is suspended](#suspending-what-is-not-paid-for), and after how many more [it ends](#the-end). Or take these ticks away.
4. Choose **Turn them on**. For bills that were late before, the days begin today. Later, all of this is behind **How letters go out**.

It needs an [email relay](setup-and-settings.md#email-relay), and an address: that in the customer's billing details, or that of their owners. If nobody can be written to, you get an email, and the page says so.

## The letters

| Letter | When |
|---|---|
| **First letter**: perhaps it was overlooked | 3 days after the bill was due, or as you set it |
| **Second letter**: please pay now | A week after the first one went out |
| **Last letter** | A week after the second one, or on the day before something is suspended |

- Each has the bill as a PDF, the link for paying, and your bank account. They come in English or German, as the customer's bills do, from nine in the morning.
- **Each counts from the one before it.** If your relay was off for a week, the letters come a week later, and not all at once.
- **Answers come to you**, at the address under *Seller and taxes*.
- **If a bill is for no project**, such as for an hour of work, or about a small sum, you get an email a week after the last letter. Nothing more happens by itself. You can [give the bill up](bills.md#payments).

These do not count as late: money that is on its way, and payments that the customer has their bank look at.

**In Germany**, the first letter is a reminder in the sense of the law (*Mahnung*): the customer is in default from then on. Innkeeper adds no fees and no interest. From consumers, you may only ask for what the letter costs, and an email costs next to nothing.

## Suspending what is not paid for

14 days after the first letter, or as you set it, the projects that the bill is for are [suspended](suspending.md). Sites and programs stand still, nobody signs in, and mail that comes in is kept.

- **Each letter says the day.** There is always a week at least between the first one that says it and that day, and a last letter on the day before or earlier.
- **Only what the bill is for.** The customer's other projects go on.
- **Never on a Friday or a weekend, in the evening, or between 23 December and 2 January**, so that somebody can reach you.
- **Not for small sums.** You set from which sum on, in each currency. All that a customer is late with counts together. If less than a tenth of a bill is missing, it is only reminded of.
- **Once a week**, you get an email with what will be suspended, ended or removed until Sunday.
- **It is backed up** in the moment in which it is suspended, if there is a [place for backups](backups.md). Its people can [download what is in it](backups.md#taking-data-along), also while they owe something.

### Nobody is suspended who may have paid

It is time to suspend, and Innkeeper waits all the same:

| Why | What to do |
|---|---|
| **Your books may be behind the bank.** They must know the transfers until three days ago at least | [Load the bank's file](bills.md#load-the-banks-file), or enter what came and choose **All transfers until today are booked** |
| **A transfer of just that sum came**, and nobody has said whose it is | Say so under *Bills → Payments* |
| **Stripe has not answered for a day**, or Innkeeper was put back from a backup and still asks | Look at *Seller and taxes → Ways to pay* |

You get an email about it, once a week at most. If customers cannot pay you by transfer, because there is no bank account under *Seller and taxes*, the first one does not hold.

### It goes on with the payment

- **In the same moment** in which the payment is in the books: by card, that is within a second, at night too. The customer gets an email.
- **While a direct debit is on its way**, it runs. If the bank does not pay in the end, it is suspended again on the next day on which that can be, without new letters. After the second debit for a bill that the bank did not pay, it goes on only once the money is there.
- **To let it go on without money**, choose **Give more time…** for the bill. If you leave the customer out, all of theirs goes on.
- **If you suspended the project for something else, too**, such as spam, it stays suspended for that.

While something is suspended, no new bill comes for it, and the customer cannot order anything more. They can always end what they have. Letters about a second bill for the same project begin once the first one is paid.

## The end

45 days after a project was suspended for a bill, or as many as you set, what the bill is for ends.

1. **A week before**, the customer gets another letter with the bill. It says the day, and where they can download their data. If they pay by then, all goes on.
2. **On that day**, the contract ends. A credit note takes back what you billed for the time after it. The time until then stays owed, also the weeks in which the project was suspended. If you do not want that, [give the bill up](bills.md#payments) on its page.
3. **The project stays suspended**, now because its product has ended. If only an extra on the bill was not paid for, the extra ends, and the project goes on.
4. **You and the customer** get an email about it.

The same rules hold as for suspending: never by old books, and not on a Friday or a weekend. If they pay the bill later, that does not bring the contract back. Give them a product for the project, and it goes on as it was.

After the end, the project is [removed](renewals.md#removing-projects-whose-product-has-ended), if you turned that on.

## For one bill or one customer

These are in the list, and on the page of the bill.

- **Write to them now** sends the next letter today. Each customer gets one a day about a bill at most.
- **Give more time…** stops the letters until a day that you choose. If it is not paid by then, they begin anew.
- **Leave them out…** stops them for good, such as for somebody who pays once a year as agreed. Say why, so that your colleagues know.

## When a card is tried again

This holds for customers who have a [way to pay kept](cards.md#bills-that-are-paid-by-themselves), also if letters are off.

- **If trying again can help**, such as when there was no money, a card is tried again 3, 7 and 12 days after the first time. Then no more: the card companies charge for it.
- **If the bank says that it will never pay with it**, it is not tried again.
- **A direct debit is not sent in again.** Stripe's terms do not allow it.
- The customer gets an email after the first refusal, with the day of the next try. After that, the letters say it.
- **If they enter another card**, the page says which late bills are taken from it at once, and they agree to that.

If a card ends before the day on which a bill is due, the email with the bill says so. It is tried all the same, as banks often send a new card with the same number.

## After a restore

A [backup](recovery.md) does not know who has paid since. So a restore turns the letters off, and nothing more is suspended, ended or [removed](renewals.md#removing-projects-whose-product-has-ended). Enter what was paid, and turn them on again.

The threats and what is done about them are in the [threat note](../security/threat-note-late-bills.md).
