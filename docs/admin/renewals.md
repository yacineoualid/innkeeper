# Renewals and endings

What customers have comes again, each month or each year, until somebody ends it. Innkeeper writes the bills for it by itself, once you turn that on. The page is **Bills → Renewals**.

## Turn it on

Until you do, nothing is billed by itself. So first:

1. Make sure that [a first bill by hand](bills.md#before-the-first-bill) looks right, with your tax adviser if you have one.
2. **Say until when things are paid.** What customers got before you turned it on is in a list. For each, Innkeeper guesses the end of the period that goes on, counted from the day on which they got it. Correct the days, and save them. What you leave empty is not billed, and stays in the list.
3. **Look at the next 30 days.** They show each bill that would come, on which day, for whom, for what and how much.
4. **Turn automatic bills on…** The window says how many bills go out at once.

From then on, what you give a customer is billed at once, with the fee at the beginning. If it is not to be, take the tick **Bill it now, and before each new period** away.

The page then says how many bills are due within 30 days, and what they come to. **How it works here**, at its foot, has what you set up once, each in a sentence with its own **Change…** or switch: how many days before a period a bill comes, when customers are [reminded](#reminders), whether consumers can leave early, what comes back to whoever withdraws, and when a project is removed whose product has ended.

## What happens then

- **Periods are those of the calendar.** Who began on 5 March has a period until 4 April. Who began on 31 January has the next ones on 28 February and on 31 March. Days are those of [your time zone](bills.md#before-the-first-bill).
- **A bill comes 14 days before a period begins**, or as many days as you choose, up to 60. It is to be paid by the first day of the period, or later if you give more time to pay.
- **A [domain](selling-domains.md#each-year) is billed by a day of its own**: 30 days before its registrar has to know that it goes on, and it is to be paid 10 days before that.
- **All that a customer has and that renews on the same day is on one bill.**
- **An extra goes with its project.** It renews on the same day as the hosting. If somebody takes it later, its first period is shorter, and costs as much less.
- **The bill goes out by email**, if there is a [mail relay](setup-and-settings.md), like one that you issue yourself.
- **What costs nothing is on no bill.**

A bill that you write yourself counts, too. If it is for what the customer has, with a first and a last day, the next one comes for the time after it.

### Change the day

**Billed until…** at a product on the customer's page, behind **Sell, change or end something**, says another last day that is paid. The next period begins on the day after, also in the months after it. So you can give somebody a month for nothing, or move all that they have to the first of the month. It cannot be a day before the end of a bill that is there: [take that back](bills.md#take-a-bill-back) first.

## If somebody cannot be billed

Mostly, their billing details are missing. Then:

- the page lists them under **Could not be billed**, with the reason;
- the owners of this installation and those with the role *Billing* get an email, once for each reason;
- Innkeeper tries again each hour, and the others are billed all the same.

Nothing else happens to the customer by it. Once the reason is gone, **Try again** bills them at once, for all the time since.

If the server was off for some time, all that was due since then comes with the first look, on one bill for each customer.

## After a restore

[A backup](recovery.md) does not know the bills that you sent after it was made. Innkeeper would send them again, under the same numbers. So a restore turns automatic billing off, and with it the [letters about late bills](late-bills.md), [removing projects](#removing-projects-whose-product-has-ended) and carrying out [withdrawals](shop.md#withdrawing). It also closes [the shop](shop.md), and customers can do nothing in the panel that takes a bill or a credit note. You can still write some by hand. The page says from when the backup is.

1. Look up the last bill and the last credit note that you sent, such as in the outgoing mail or at a customer's.
2. Enter the numbers after them under [**How bills are made**](bills.md#numbers).
3. Say until when those customers are billed, with **Billed until…**.
4. Turn it on again. If Stripe is connected, Innkeeper has [asked it what was paid since](cards.md#after-a-restore) before it takes any money.
5. Open the shop again, under **Orders and shop → Shop**.

Whoever was paying an order at the time of the backup is seen to once bills are on again. Transfers for orders do not lapse until then.

Keep the PDFs of the lost bills: they are valid, and your bookkeeper needs them.

## Another plan or period

**Change…** puts something else in the place of what a customer has. Owners of the customer do it themselves, under **What you have** with **Take another plan**, for hosting that is [on sale](products-and-prices.md) in their currency. You do it on the customer's page, also for what is *on request*. For extras and other things, only the period can change.

| What | From when |
|---|---|
| Another product that costs at least as much a month | **At once.** What is left of the old one comes back by days with a credit note, and a bill comes for the new one. With the same kind of period, it is for the days until the next renewal, which stays as it is. With another one, a new period begins today |
| A cheaper one, and another period of the same product | **After the last day** that the customer would have if they [ended it](#ending) today. Until then, they can take it back |

- There is no fee at the beginning again, and the contract does not begin anew: a consumer who could leave with a month's notice still can.
- **A price that you agreed on is for the old product only.** Agree on it again, if you want to.
- **If the project has more than the new plan allows**, such as sites or disk space, the page says what, and the customer has to make room first. With the tick **At once**, you do it all the same. Nothing is taken away, but nothing can be added.
- Exceptions of the project's own go with the old plan. Extras stay.
- If nobody said [until when it is paid](#turn-it-on), only the plan changes, and you write the bills.

A customer has the bigger plan before they paid the bill. That is so on purpose: they need the room now.

## Another price for those who have it

A [new price](products-and-prices.md) of a product is for those who take it from then on. To change it for those who have it already:

1. Save the new price at the product.
2. Open **Earlier prices** there. At each one that somebody still has is **Change it for them…**.
3. Choose the day. The price is for periods that begin on it or later, and nobody pays it in the middle of one. A higher price needs 30 days.
4. **Ask them**, or **tell them**:

| | What happens | Where it can be used |
|---|---|---|
| **Ask** | They pay the old price until an owner of the customer agrees, in the panel | Everywhere |
| **Tell** | They pay the new price, unless they leave before | With firms, and in countries where fair notice is enough, such as the UK. Ask your lawyer |

In Germany, silence is no consent: courts have thrown out the clauses of Netflix, Spotify and Amazon Prime, and hosts had to pay money back. So Innkeeper **asks consumers of a seller in Germany or Austria in any case**. A lower price needs nobody's consent.

5. **See whom it is about** says how many are asked and told. Whoever has a price of their own, or no day until which it is paid, is left out. Then **Write to them** sends the emails.

What becomes of it is under **Bills → Renewals**: who agreed, who said no, and who has not answered. **Stop it** leaves everybody at the old price who was not billed at the new one yet. If somebody does not agree, you can go on with the old price, or [end their contract](#by-you) for the end of a period.

Who agreed, and when, is in the audit log. If somebody agreed on the telephone, use **Agree on a price…** on their page.

## Reminders

Customers hear by email before something renews that they pay for half a year or longer: what it is, when it renews and until when, what it costs, and the last day on which they can end it. It comes **45 days before**, or as many as you choose, up to 90. That is right for France, which wants it one to three months before, and for California and New York, which want it 15 to 45 days before.

Consumers also hear twice a year of what they pay by the month or quarter, as the UK asks for from 2027 on. Both need a [mail relay](setup-and-settings.md), and come only once [bills come by themselves](#turn-it-on).

## Ending

### By the customer

A customer's owners end something under **What you have**, with **End it…**. The page says until when they have it, what happens to the project, and what comes back. One more click, and it is done. Until the last day, **Let it go on** takes it back. They can do that ten times for each thing. After that, you do it for them.

| Who | Until when they have it |
|---|---|
| **A firm** | The end of the period that goes on |
| **A consumer in their first period** | The same. If that is longer than two years, two years |
| **A consumer after that** | A month from today, or the end of the period if that comes first |

Consumers are all who did not say that they are a firm in their [billing details](products-and-prices.md). The month after the first period is what [German law](https://www.gesetze-im-internet.de/bgb/__309.html) asks for. If you sell elsewhere, take the tick away under **What ends**. Then all customers have it until the end of the period.

Innkeeper counts from the day on which you gave it to them. If somebody had it with you for longer than that, end it for them on the right day.

### Without signing in

At the foot of the panel and of its sign-in page is a link, **Verträge hier kündigen**, or **Cancel contracts here**. It leads to the page `/cancel`, on which people end a contract without an account. German law ([§ 312k BGB](https://www.gesetze-im-internet.de/bgb/__312k.html)) asks for such a page from whoever has consumers conclude contracts on their site, and names the words on its buttons and what it may ask. If it is missing, consumers can leave at any time without notice.

**Put a link to it on your own website, too**, with those words, where people can always see it: `https://panel.example.com/cancel`. The page is in German if you are in Germany or Austria, and can be switched to English.

What comes in there:

- **They get a confirmation at once** by email, with what they wrote, the day and the time. The page shows the same, to save as a file. For the email, you need a [mail relay](setup-and-settings.md).
- **If it is clear which contract they mean, it ends by itself**, by the same rules as in the panel. For that, the email address has to be that of an owner of the customer, or the one for bills, and the contract has to be named by its project, a domain or the product, or be their only one. All owners of the customer get an email about it, and can take it back.
- **If not, you hear of it**, by email and on the page under **Cancellations that need you**. That is also so for one *without notice*, as somebody has to judge the cause. End the contract on the customer's page. They get the day by email. Then choose **Done**.

Do not let these wait. In doubt, a contract ends on the first day that is possible, counted from the time at which the cancellation came in.

Somebody who ordered in the last 14 days can do more than cancel: [withdraw](shop.md#withdrawing), and get their money back. The link for that is beside this one.

The page does not say whether there is such a customer. From one network, ten can come in an hour, and for one address five a day.

> Whether a host may ask for a sign-in, the German Federal Court decides on [14 January 2027](https://www.bundesgerichtshof.de/SharedDocs/Pressemitteilungen/DE/2026/2026133.html). Innkeeper asks for none.

### By you

**End…** at the same place has three ways: as if they ended it today, on a day of your choice, or now. For the last two, you say whether the project stays, and whether the money for the time after comes back.

### What happens

1. **At once**, all owners of the customer get a confirmation by email, with the day. If a bill for the next period is there already, a credit note takes it back.
2. **Until the end of the last day**, nothing changes. A bill comes only for days until then.
3. **After it**, the [project is suspended](suspending.md), and its people read why. Extras for the project end with the hosting. What was billed for later days comes back by days.
4. **The project stays where it is**, with its data and backups, until it is [removed](#removing-projects-whose-product-has-ended). The customer can still look at it and [download what is in its backups](backups.md#taking-data-along), but not change or remove it. If you give it another product, it goes on.

### Removing projects whose product has ended

They are listed under **Bills → Renewals**, whether the customer ended the product, you did, or [nobody paid](late-bills.md#the-end). They stay until you remove them, or turn on **Remove them after some time** under **How it works here**. It begins with 30 days after the end. For projects whose product has ended before, the days count from today.

1. **A week before**, the owners get an email with the day, and where they can download their data.
2. **On the day**, Innkeeper makes a last backup, and removes the project once that worked. You can [bring it back](backups.md#removing-a-project) for 30 days.

**Keep it longer…** gives one more time, such as for a customer who asks for it. Before it is removed after all, the owners get another email.

It is not removed, and the page says why, if:

- there is no [place for backups](backups.md), as nothing of it could come back then;
- its customer has no owner who could be written to;
- you [suspended it](suspending.md) for something else, too. You may still need what is in it;
- the last backup did not work. You get an email. Innkeeper does not try again by itself.

### Money back

Credit pays the customer's open bills first. If something is left, and they have nothing any more, you get an email, and the page lists it under **Money to send back**. Transfer it, and write it down with [**Pay credit out…**](bills.md#payments).

## Who can do what

*Billing*, *Administrator* and *Owner* turn it on, change days, bill at once and end things. *Support* sees no prices, and not this page. Of a customer's people, only owners see until when each thing is billed, and end it.
