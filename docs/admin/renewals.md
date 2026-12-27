# Renewals and endings

What customers have comes again, each month or each year, until somebody ends it. Innkeeper writes the bills for it by itself, once you turn that on. The page is **Sales → Renewals**.

## Turn it on

Until you do, nothing is billed by itself. So first:

1. Make sure that [a first bill by hand](bills.md#before-the-first-bill) looks right, with your tax adviser if you have one.
2. **Say until when things are paid.** What customers got before you turned it on is in a list. For each, Innkeeper guesses the end of the period that goes on, counted from the day on which they got it. Correct the days, and save them. What you leave empty is not billed, and stays in the list.
3. **Look at the next 30 days.** They show each bill that would come, on which day, for whom, for what and how much.
4. **Turn them on.** The page says how many bills go out at once.

From then on, what you give a customer is billed at once, with the fee at the beginning. If it is not to be, take the tick **Bill it now, and before each new period** away.

## What happens then

- **Periods are those of the calendar.** Who began on 5 March has a period until 4 April. Who began on 31 January has the next ones on 28 February and on 31 March. Days are those of [your time zone](bills.md#before-the-first-bill).
- **A bill comes 14 days before a period begins**, or as many days as you choose, up to 60. It is to be paid by the first day of the period, or later if you give more time to pay.
- **All that a customer has and that renews on the same day is on one bill.**
- **An extra goes with its project.** It renews on the same day as the hosting. If somebody takes it later, its first period is shorter, and costs as much less.
- **The bill goes out by email**, if there is a [mail relay](setup-and-settings.md), like one that you issue yourself.
- **What costs nothing is on no bill.**

A bill that you write yourself counts, too. If it is for what the customer has, with a first and a last day, the next one comes for the time after it.

### Change the day

**Billed until…** on the customer's page says another last day that is paid. The next period begins on the day after, also in the months after it. So you can give somebody a month for nothing, or move all that they have to the first of the month. It cannot be a day before the end of a bill that is there: [take that back](bills.md#take-a-bill-back) first.

## If somebody cannot be billed

Mostly, their billing details are missing. Then:

- the page lists them under **Could not be billed**, with the reason;
- the owners of this installation and those with the role *Billing* get an email, once for each reason;
- Innkeeper tries again each hour, and the others are billed all the same.

Nothing else happens to the customer by it. Once the reason is gone, **Try again** bills them at once, for all the time since.

If the server was off for some time, all that was due since then comes with the first look, on one bill for each customer.

## After a restore

[A backup](recovery.md) does not know the bills that you sent after it was made. Innkeeper would send them again, under the same numbers. So a restore turns automatic billing off, and the page says from when the backup is.

1. Look up the last bill and the last credit note that you sent, such as in the outgoing mail or at a customer's.
2. Enter the numbers after them in [the settings of bills](bills.md#numbers).
3. Say until when those customers are billed, with **Billed until…**.
4. Turn it on again.

Keep the PDFs of the lost bills: they are valid, and your bookkeeper needs them.

## Ending

### By the customer

A customer's owners end something under **What you have**, with **End…**. The page says until when they have it, what happens to the project, and what comes back. One more click, and it is done. Until the last day, **Let it go on** takes it back.

| Who | Until when they have it |
|---|---|
| **A firm** | The end of the period that goes on |
| **A consumer in their first period** | The same. If that is longer than two years, two years |
| **A consumer after that** | A month from today, or the end of the period if that comes first |

Consumers are all who did not say that they are a firm in their [billing details](products-and-prices.md). The month after the first period is what [German law](https://www.gesetze-im-internet.de/bgb/__309.html) asks for. If you sell elsewhere, take the tick away under **What ends**. Then all customers have it until the end of the period.

Innkeeper counts from the day on which you gave it to them. If somebody had it with you for longer than that, end it for them on the right day.

### By you

**End…** on the customer's page has three ways: as if they ended it today, on a day of your choice, or now. For the last two, you say whether the project stays, and whether the money for the time after comes back.

### What happens

1. **At once**, all owners of the customer get a confirmation by email, with the day. If a bill for the next period is there already, a credit note takes it back.
2. **Until the end of the last day**, nothing changes. A bill comes only for days until then.
3. **After it**, the [project is suspended](suspending.md), and its people read why. Extras for the project end with the hosting. What was billed for later days comes back by days.
4. **The project stays where it is**, with its data and backups, until you or the customer remove it. If you give it another product, it goes on.

### Money back

Credit pays the customer's open bills first. If something is left, and they have nothing any more, you get an email, and the page lists it under **Money to send back**. Transfer it, and write it down with [**Pay credit out…**](bills.md#payments).

## Who can do what

*Billing*, *Administrator* and *Owner* turn it on, change days, bill at once and end things. *Support* sees no prices, and not this page. Of a customer's people, only owners see until when each thing is billed, and end it.
