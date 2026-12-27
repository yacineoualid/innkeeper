# 0050. When somebody does not pay

- **Status**: Proposed (accepted with its merge). The questions are decided as recommended, as the owner said for all of P3 on 2026-12-26
- **Date**: 2026-12-27

## Context

Bills come by themselves since [ADR-0048](0048-subscriptions-that-renew.md), and are paid by themselves since [ADR-0049](0049-cards-and-other-ways-to-pay.md). What happens when they are not paid is still work by hand: somebody has to look at the list, write, wait, and suspend the project ([ADR-0044](0044-suspending-a-project.md)). [P3's plan](../p3-plan.md) has this as slice 6.

Most people who do not pay do not mean to. A card has expired, there was no money on the account on that day, or the email went to somebody who has left the firm. They should be told in time, and it has to be easy to put right. And a host must not live from hand to mouth because of the few who never pay.

### What others do

| Product | What it does |
|---|---|
| [WHMCS](https://docs.whmcs.com/system/automation/automation-settings) | Three reminders, a fee, and days until a service is suspended and ended. It tries a card every day until it works, as delivered |
| [Upmind](https://docs.upmind.com/using-upmind/how-subscription-cancellation-works/what-happens-when-clients-dont-pay.md) | Its example: suspended after 7 days, ended after 14, removed after 30 |
| [Hetzner](https://docs.hetzner.com/general/billing-and-account-management/billing-at-hetzner/payment-overview) | A reminder after 10 days. Locking is decided for each case, and is undone by itself with the payment |
| [Hostinger](https://www.hostinger.com/support/8291133-how-to-restore-an-expired-hosting-plan/) | Ended after 30 days, and then without backups |

What people complain about in all of them is the same: suspended although they had paid, suspended on a Friday evening, suspended for a few cents, and data that is gone.

### What the card companies and the law say

| Where | What |
|---|---|
| **Visa** ([rules of October 2026](https://usa.visa.com/dam/VCOM/download/about-visa/visa-rules-public.pdf)) | After answers such as *stolen* or *no such account*, never again. After others, up to 20 times in 30 days. If a card that is kept is refused, the customer has to be told in writing, and has at least **7 days** to pay in another way |
| **Mastercard** (from [others](https://docs.solidgate.com/payments/card-payments/recover-revenue/merchant-advice-codes/), its own rules could not be read) | The bank's answer says when to try again, or never to |
| **Direct debits** | [Stripe's terms](https://stripe.com/legal/sepa-direct-debit) do not allow to send in the same debit again. Its documents say one may. We go by the terms |
| **Germany, being late** | It [begins with a reminder](https://lxgesetze.de/bgb/286) after the day on which it was due |
| **Germany, fees** | From consumers, only what the letter itself costs. The Federal Court found [€2.50 too much](https://www.iww.de/fmp/quellenmaterial/id/210113). An email costs next to nothing |
| **Germany, locking** | Not for a small part that is missing. A court threw out a web host's words that let it [lock at once](https://www.it-recht-kanzlei.de/zahlungsverzug-webhosting-vertrag.html), and end after 20 days, whatever the sum was. For telephones, the law wants [two weeks of warning in writing](https://lxgesetze.de/tkg/61) |
| **Germany, ending** | A measure is the law on rent: [two months](https://www.gesetze-im-internet.de/bgb/__543.html) that were not paid |
| **UK and USA** | Between firms in the UK, [8 % above the bank's rate](https://www.gov.uk/late-commercial-payments-interest-debt-recovery/charging-interest-commercial-debt) and a fixed sum. In the USA, what the contract says and the state allows |
| **EU, the data** | Whoever keeps data for somebody [gives it back or deletes it](https://gdpr-info.eu/art-28-gdpr/) at the end, as they choose. Those who want to move to another provider have [at least 30 days](https://externer-datenschutzbeauftragter-dresden.de/gesetze/en/data-act/p-25) to fetch it. Whether that holds for somebody who did not pay is open |

A lawyer should read the usual days and words before `v0.3.0`, with the others of P3.

## Decision

### The days

1. **These are the usual days**, and the host can change each of them, or say *never*:

   | Day | What happens |
   |---|---|
   | 0 | The bill is due. If a way to pay is kept, the money is taken |
   | 3 | **First letter**: it is not paid, here is the link, and on which day the project will be suspended |
   | 10 | **Second letter**, a week before that day |
   | 16 | **Last letter**: tomorrow |
   | 17 | **Suspended**: 14 days after the first letter |
   | 62 | **Ended**: 45 days after that. So two months were not paid |
   | 92 | **Removed**, with a last backup, 30 days after the end |
   | 122 | That backup is gone, too |

2. **A letter comes before each step, and the steps count from it.** Nobody is suspended before 7 days at least have passed since a letter that said the day, whatever the host sets. If a letter could not go out, or Innkeeper was off for a week, the days begin later. A step is never skipped to catch up.
3. **It is off until the host turns it on** (Q1). The page says before that who would get a letter now. For what was late already, the days begin on that day.
4. **Before it is too late:** if the card that is kept ends before the next bill is due, the customer hears of it with that bill, which comes two weeks ahead.

### Trying again

5. **What the bank answers decides.** If trying again can help, it is tried 3, 7 and 12 days later, and no more. If the bank says that it will never work, or wants to see the customer, it is not tried again. If the customer adds another way to pay, that one is used at once.
6. **A direct debit is not sent in again by itself.** The customer gets the link.

   Refined while building it: whoever enters another card on the page for that agrees to a sentence that names the late bills and their sums, and only then are they taken from it. Trying again goes with bills that are paid by themselves, also if letters are off.
7. **The customer hears of the first refusal at once**, as today, and of the next ones with the letters above. Nobody gets two emails on one day about one bill.

### Suspended

8. **Only what the bill is for is suspended** (Q2): the projects with the product, or with an extra, that was not paid. The customer's other projects go on. A bill for something else, such as an hour of work, suspends nothing. The staff get it on their list.
9. **Small sums suspend nobody.** The host sets from which sum on, for each currency. It begins with 5.00. All that is late counts together. And if less than a tenth of a bill is missing, it is reminded of, and that is all.
10. **These are not late:**
    - money that is on its way, such as a direct debit that takes days;
    - a payment that the customer has their bank look at. The staff decide what happens. If the bank gives it back to them for good, the days begin then;
    - a bill for which the staff gave **more time**, until that day;
    - a customer whom the staff **leave out**, with a note why.
11. **From Monday to Thursday, from nine in the morning**, in the seller's time, and not between 23 December and 2 January. When something goes dark, there has to be somebody to talk to.
12. **Nobody is suspended by old books.** That is what hosts get wrong most: the money is there, and nobody has entered it.
    - If the payment service gave no answer for a day, or Innkeeper is still catching up after a restore, all wait.
    - If a transfer of just that sum came, and nobody has said yet whose it is, that one bill waits.
    - If customers can pay by transfer, the books have to know the bank up to three days ago. They know it from the bank's file, or because somebody says *All transfers are booked* on the page. If not, all wait, and the staff get an email that says so.
13. **A project has its reasons side by side.** The staff may have suspended it for spam, and then it is not paid either. It goes on when no reason is left. So paying does not free somebody who sends spam, and staff do not have to think of the bill.
    Refined while building it: a second bill for a project that is suspended already is quiet. Letters that threaten with what has happened are of no use, and whoever pays the first bill would find the project still closed. Its letters begin once the first one is paid.
14. **While it is suspended**, no new bill is written for it. The customer cannot order anything more, such as a new project or a bigger plan, until it is paid. They can end what they have at any time.

### It goes on

15. **With the payment, in the same moment.** Whichever way the money comes, it is booked in one place, and what is paid goes on in the same transaction. By card, that is within seconds, at night too. With a direct debit it goes on when it is on its way. If the bank then sends it back, the project is suspended again without beginning anew.
16. **The page and the email say so**, and from when on the next bill is.
17. **The staff can let it go on without money**, and say until when.

### The end

18. **After the days, it ends** (Q4), like something that the staff end: with a letter a week before, and a credit note for the days after the end that were billed. What was used stays owed. The staff see it in the list, and can write it off as today.
19. **A project whose product has ended is removed after some days**, also if the customer ended it themselves, which slice 4 left open. They get a letter a week before. It is removed as today: with a last backup, which is kept for 30 days and from which it can come back.
    - **Without a place for backups, nothing is removed by itself.** The same if the last backup fails. The staff hear of it.
    - With the project go its domains' records and its mailboxes. The letter says so.
20. **Its people can take their data with them** until then (Q5): files, databases and messages from its latest backup, which is made when it is suspended. That holds for projects that are suspended for a bill, or because the product ended. If the staff suspended it for what is in it, they look first, as before.

### In the console

21. **The page *Not paid*** lists each bill that is late, with the sum, the days, what was sent, what comes next and when. For each, there is *Give more time*, *Remind now* and *Leave out*. Each week, those who do the billing get an email with what will be suspended, ended and removed in the next seven days.
22. **No fees and no interest** (Q3). The guide says what the law allows, and staff can bill it by hand.
23. **All of it is in the audit log**, with the bill.
24. **On a server from a backup it is off**, like the bills. An older copy does not know who has paid.

## Refined while building the end

- **The end asks for up-to-date books too.** Decision 12 was written for suspending. An end is harder to take back, so the same holds for it.
- **What the bill is for ends, and nothing else.** If that is only an extra, the project goes on without it. A later payment does not bring back what has ended, as the credit note has settled the time after it.
- **Removing has its own switch**, on the page *Renewals*. It also holds for what customers ended themselves, so it does not belong to the letters. For projects whose product ended before it was turned on, the days begin on that day.
- **Nothing is removed without a last backup, without somebody who was written to, or while the staff have a reason of their own.** The page says which of them it is. If a last backup fails, the staff get one email, and it is not tried again by itself.
- **Mailboxes can be downloaded from a backup.** They could only be put back. Without it, a customer who moves would lose their mail.
- **Downloading is a permission of its own**, `backups.take`. The people of a project keep it while the project is suspended for a bill or an ended product, and lose it if the staff suspended it.

## Refined while writing the threat note

- **A restore turns removing off, too.** The older copy may not know that a customer has taken a product for the project since. If it is turned on again, the days and the letter begin anew.
- **A debit on its way lets a project go on twice for a bill.** After two that the bank did not pay, only the money itself counts. Otherwise somebody could go on for ever with an account that is empty.

## Questions for the owner (decided as recommended, 2026-12-27)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **Does it begin by itself?** | (a) The host turns it on, and sees before who is late. (b) It is on with the bills. | **(a)**. On the first day, a host may find bills that were paid long ago, and never entered. |
| Q2 | **What is suspended?** | (a) Only what was not paid for. (b) All that the customer has. | **(a)**. An agency with 40 projects does not lose 39 for one that is late. And it is what the law allows without a doubt. |
| Q3 | **Fees and interest?** | (a) None by itself. (b) A fee with the second letter. | **(a)**. From consumers in Germany, nothing to speak of may be asked. Elsewhere it is a dispute for a few euros. It can come later, for firms. |
| Q4 | **Does it end by itself?** | (a) Yes, after the days, with letters before and a last backup. (b) It stays suspended until the staff end it. | **(a)**. With (b), projects of people who are long gone fill the servers, and personal data stays for years without a reason. *Never* can be chosen. |
| Q5 | **Can somebody who owes money take their data with them?** | (a) Yes. (b) Only once they have paid. | **(a)**. The data are theirs, and may be their own customers' data. Holding them back makes nobody pay who cannot. |

## How

- `internal/billing/unpaid` counts the days: a function without a database, from a bill, its payments and the settings to the next step. The run each hour does what is due for each customer, in one transaction that holds the customer.
- `invoices` stay as they are. A table of its own says for each bill which step it is at, when each letter went out, until when it has more time, and which projects it suspended.
- `hosting_accounts` gets its reasons as a table: from the staff, for a bill, or because the product ended. What the agent and the edge get stays one word, *suspended*.
- `ledger.Post` is the one place in which money is booked. What was paid is looked at after it in the same transaction, wherever it is called from.
- Letters are in German and English, from the host, as those with bills are.

## Pull requests

1. This design.
2. **Letters and trying again**: the days, the settings, the page *Not paid*, more time, cards that end.
3. **Suspended, and going on**: reasons side by side, what is suspended, old books, what cannot be ordered.
4. **The end**: ending, removing, taking the data along.
5. Threat note, guide, browser test, server checks.

## Not in this slice

- **Fees, interest and collection agencies.** The list can be read in the console, and through the interface for programs in slice 13.
- **Paying in parts**, agreed with the customer. *More time* does for the most part of it.
- **Text messages and calls.** Later, if hosts ask for it.
- **Domains that are not paid** (slice 9). They have days of their own, which the registries set.
- **Traffic and other use** that costs more than the plan.

## Consequences

- A host who enters transfers by hand has to say every few days that all are booked. Otherwise nobody is suspended. That is on purpose.
- Four months pass between a bill that is not paid and the day on which nothing is left. A host who wants it shorter can set that, but never to less than a week between the first letter and the day on which something is suspended.
- Somebody can live for 17 days in each period without paying, and pay on the last day each time. The list shows who does.
- Suspending and going on becomes something that happens every day, and not only in an emergency. It has to be quick for a hundred projects in one hour.

## Alternatives considered

- **Days since the bill was due, and nothing else**, as others have it. If the server or the relay was off for a week, somebody would be suspended whom nobody had told.
- **Reminders before the bill is due.** The bill itself comes 14 days ahead, and says the day.
- **A slower or marked site instead of a closed one**, such as a banner *not paid*. That tells the visitors about something between the host and the customer.
- **Suspending all by hand, with a list.** It is what small hosts do, and *never* in the settings gives them that.
