# When somebody does not pay

Most people who do not pay on time have forgotten it, or their card has expired. Innkeeper writes to them, and tries a card again, once you turn that on. The page is **Sales → Not paid**. The design is in [ADR-0050](../adr/0050-when-somebody-does-not-pay.md).

You need the role owner or billing on the [staff](staff-and-roles.md) to change something here.

## Turn it on

1. Enter first what was paid already: read [the bank's file](bills.md#payments), or write payments down by hand. The page lists all bills that Innkeeper takes for late.
2. Say how many days after the due day the first letter goes out. It begins with 3.
3. Choose **Turn them on**. For bills that were late before, the days begin today.

It needs an [email relay](setup-and-settings.md#email-relay), and an address: that in the customer's billing details, or that of their owners. If nobody can be written to, you get an email, and the page says so.

## The letters

| Letter | When |
|---|---|
| **First letter**: perhaps it was overlooked | 3 days after the bill was due, or as you set it |
| **Second letter**: please pay now | A week after the first one went out |
| **Last letter** | A week after the second one went out |

- Each has the bill as a PDF, the link for paying, and your bank account. They come in English or German, as the customer's bills do, from nine in the morning.
- **Each counts from the one before it.** If your relay was off for a week, the letters come a week later, and not all at once.
- **Answers come to you**, at the address under *Sales → Seller*.
- A week after the last letter, you get an email with those who still have not paid. **Nothing more happens by itself.** You can [suspend the project](suspending.md), or [give the bill up](bills.md#payments).

These do not count as late: money that is on its way, and payments that the customer has their bank look at.

**In Germany**, the first letter is a reminder in the sense of the law (*Mahnung*): the customer is in default from then on. Innkeeper adds no fees and no interest. From consumers, you may only ask for what the letter costs, and an email costs next to nothing.

## For one bill or one customer

- **Write now** sends the next letter today. Each customer gets one a day about a bill at most.
- **Give more time…** stops the letters until a day that you choose. If it is not paid by then, they begin anew.
- **Leave this customer out…** stops them for good, such as for somebody who pays once a year as agreed. Say why, so that your colleagues know.

## When a card is tried again

This holds for customers who have a [way to pay kept](cards.md#bills-that-are-paid-by-themselves), also if letters are off.

- **If trying again can help**, such as when there was no money, a card is tried again 3, 7 and 12 days after the first time. Then no more: the card companies charge for it.
- **If the bank says that it will never pay with it**, it is not tried again.
- **A direct debit is not sent in again.** Stripe's terms do not allow it.
- The customer gets an email after the first refusal, with the day of the next try. After that, the letters say it.
- **If they enter another card**, the page says which late bills are taken from it at once, and they agree to that.

If a card ends before the day on which a bill is due, the email with the bill says so. It is tried all the same, as banks often send a new card with the same number.

## After a restore

A [backup](recovery.md) does not know who has paid since. So a restore turns the letters off. Enter what was paid, and turn them on again.
