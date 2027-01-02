# Cards and other ways to pay

Your customers can pay their bills by card, Apple Pay, Google Pay, SEPA debit, PayPal and in the other ways that are usual where they live. For that, you need an account of your own at [Stripe](https://stripe.com). The money goes there, and from there to your bank. Stripe takes a fee for each payment, and Innkeeper takes nothing. A bank transfer stays possible for everybody.

How it is built, and why, is in [ADR-0049](../adr/0049-cards-and-other-ways-to-pay.md).

## Before you begin

- **Say who sells**, under *Seller and taxes*.
- **Make an account at Stripe**, in the country of the seller. Stripe asks who you are, and approves some ways to pay, such as SEPA debit, one by one. That can take some days, so begin early.
- **The panel needs its own address** with a certificate ([first server](first-server.md)). Without one, browsers show no fields for cards.

## Connect your account

1. In Innkeeper, open *Seller and taxes → Ways to pay → Connect Stripe…*. The page lists the rights that Innkeeper needs, and what each is for.
2. At Stripe, open the [keys of your account](https://dashboard.stripe.com/apikeys) and choose *Create secret key*, then the one whose rights you choose. It is a **restricted key**, and begins with `rk_`. Give it the rights of the list and no others.
3. Copy it, and the publishable key, into the two fields.

Innkeeper tries each right with a call that changes nothing, such as cancelling a payment that does not exist. If one is missing, the page names it. Add it at Stripe and choose *Check the key*.

**Never enter a key that begins with `sk_`.** Whoever has it can do anything with your account, such as paying all of the money out. Innkeeper does not take it, and keeps nothing of it.

### Tie the key to your server

Then a key that somebody stole is of no use to them. Make an [access policy](https://dashboard.stripe.com/api-access-policies) of the kind *IP addresses* with the public IPv4 address of the server on which the panel runs, and attach it to the key. If your server gets another address, change the policy first, or nobody can pay.

## What your customers see

Each bill has a link to a page for paying: in the email with the bill, in the panel on the bill's page, and in the console for you to copy. **Nobody has to sign in** to pay. Whoever has the link sees who is to be paid, the number of the bill and the sum, and can do nothing but pay.

Stripe shows each of them the ways to pay that suit their country, device and currency. You choose which there are [at Stripe](https://dashboard.stripe.com/settings/payment_methods). Apple Pay and Google Pay are only shown on pages that Stripe knows. Innkeeper tells it the address of your panel by itself, for which the key needs the right *Payment Method Domains*. If Stripe does not show one of them, *Seller and taxes → Ways to pay* says why. Choose *Check the key* to have Stripe look again.

| What the bill says | What it means |
|---|---|
| **Settled** | The money is at Stripe, and in your books |
| **On its way** | It was paid in a way that takes days, such as a SEPA debit. The bill is not late, and nobody can pay it a second time. If the bank refuses in the end, it is open again |
| **Open** | Nobody has paid it, or the bank refused. On the bill's page in the console, *Paying online* says what was tried, and what the bank said |

The page runs a program of Stripe's, as Stripe asks for. So it is kept apart from the panel: the browser lets it call nothing but Stripe and the one service for paying.

**If a customer cannot pay**, look at *Paying online* on the bill. If the fields for the card do not load, their browser may block `js.stripe.com`.

## Bills that are paid by themselves

A customer can have one way to pay kept: with a tick while they pay a bill, or in the panel under *Bills → How you pay*, with *Pay them by themselves*. From then on, Innkeeper takes the sum of each bill on the day on which it is due, from eight in the morning on in your time.

- **The bill says so before.** Its email names the way to pay and the day, in place of your bank account.
- **It is their choice.** Nobody sets the tick for them. Innkeeper keeps the words that they agreed to, when and from which address. A bank may ask for it if somebody says that they never agreed. It is deleted 14 months after they stopped.
- **What they order themselves is paid at once**, such as a bigger plan. The page says so.
- **Bills that were late before they agreed** are taken at once if they enter it on a page of its own: that says which ones, and they agree to it. If they keep it while they pay a bill, they pay the others with one click.
- **They change or stop it at any time** in the panel. You can stop it for them on their page in the console, or make a link on which they choose another one. Stripe forgets the old one.

Stripe has the number of the card. Innkeeper has Stripe's name for it, the last four digits, and when it ends. If a bank sends a new card, Stripe often hears of it, and the next bills are paid with the new one.

**It needs [bills that come by themselves](renewals.md)**, and stops with them.

### If the bank refuses

The customer gets an email at once, with a link to pay the bill:

| What the bank says | What the email says |
|---|---|
| It wants to see the customer, as European rules let it | Confirm it here. One click on the page, and the bank asks |
| The card was stolen, has ended, or may not be used any more | Pay in another way, and have that one kept |
| Something else, such as that there is no money | Pay it here, also in another way |

If it can help, a card is [tried again](late-bills.md#when-a-card-is-tried-again), three times at most. Who has not paid is under *Bills → Not paid*, where you can also have [letters](late-bills.md) sent.

## How Innkeeper hears of a payment

It asks Stripe: as soon as the customer has paid, and every ten minutes for all others, such as those whose browser was closed too early. Stripe never calls your server, so you need no webhook.

**Innkeeper books only what it asked for.** If the sum, the currency or the bill of a payment is another one, it is not in the books. You get an email, and the payment is in a list under *Seller and taxes → Ways to pay*. Look at it at Stripe. Then write it down for the customer, or give the money back there.

If your server was off for more than a month, Stripe has forgotten its news. Then Innkeeper finds what was paid, given back and taken back on Stripe's statement.

If a bill was paid by transfer and by card at the same time, the second payment is the customer's credit, and pays the next bill.

## Give money back

Only a customer with credit gets money back. If they do not have to pay for something any more, [take its bill back](bills.md#take-a-bill-back) first: what they paid for it is their credit then.

On the customer's page, behind **Bills → All, and a new one**, choose *Pay credit out…*, and where the money goes: back to the card or account that a payment came from, up to what was paid with it. Stripe sends it, and it takes some days until the customer sees it. **You do not get the fee for the payment back.**

- **If their bank does not take it**, such as for an account that is closed, the money is their credit again, and you get an email. That can take some days. Ask them how they want to have it.
- **If you give money back at Stripe itself**, Innkeeper hears of it and books it. If the customer had no such credit, they owe it now, and you get an email. Take the bill back that it was for.

Refunds by card are possible for a long time, and those of other ways for 180 days or less. If Stripe does not do it any more, it says so, and nothing has moved. Then send the money by transfer.

## If a bank warns you

Visa, Mastercard and JCB tell Stripe early when somebody says that they did not pay with their card. Often that is weeks before the bank takes the money back. **If the money went back in full by then, the bank does not take it**, and Stripe takes no fee for that. Visa counts the warnings themselves, and looks closer at shops with many of them ([how](https://docs.stripe.com/disputes/measuring)). So look at a warning on the day on which it comes. You get an email, and it stands on top of *Seller and taxes → Ways to pay*, and on the customer's page.

| Who | What happens by itself | What you can do |
|---|---|---|
| **A [new customer](customers.md#new-customers)** | All of their projects are suspended at once, and their card is not kept any more. They get an email that says so, that Innkeeper did it by itself, and how to reach you | **Give the money back, and end it…**, or **Let them go on** |
| **A customer whom you know** | Nothing | Ask them: often, somebody of the family paid, or did not know your name on the statement. If they did not pay, take the bill back, and [give the money back](#give-money-back). Then choose **All is well** |

**Give the money back, and end it…** does all of it in one step. What they paid online goes back to where it came from. Their bills are taken back with credit notes, and all that they have ends today. Their [domains](selling-domains.md#ending-a-domain-and-withdrawing-from-one) go back to the registry. Their projects stay suspended until you remove them, in case that somebody asks you about them. The shop looks twice at whoever comes with the same card.

**Let them go on** is for a warning that was wrong. All runs again within a minute, and they get an email.

If the bank takes the money back from a new customer because of fraud, without a warning before, the same happens.

## If somebody takes a payment back

Everybody can tell their bank to take a payment back: for some months with a card, and for eight weeks with a SEPA debit, there without a reason. If they never agreed to the debit, it is 13 months. You get an email at once.

| What the page says | What it means |
|---|---|
| **The bank asks** | It wants to know something, and has taken nothing yet. If you give the money back now, it does not go on |
| **Taken back** | The bank has the money, and Stripe takes a fee for it, about 20 euros for a card. You can answer once, at Stripe, until the day that the page says |
| **You answered** | The bank decides. That can take two to three months |
| **You have it again** | You won |
| **Lost** | You lost, did not answer, or it was a debit, to which nobody can answer |

**In Innkeeper, the bill is open again**, and the customer's way to pay is not kept any more. A bill that was taken back is never taken by itself again, also not from another card that they keep later. Their projects go on, unless they are [new and it is fraud](#if-a-bank-warns-you). **Speak with them first:** often they did not know your name on the statement of their card. If you win, the bill is paid again.

## Your money at Stripe

*Seller and taxes → Ways to pay* shows what you have at Stripe, and each payout to your bank with what it is made of: payments, what you gave back, what was taken back, and Stripe's fees. Innkeeper reads Stripe's statement every hour, and *Ask Stripe now* does it at once.

**What a customer pays counts in full.** A bill of €50 for which Stripe keeps €1 is paid, and your sales are €50. The fee is a cost of yours. It is in the books, and Stripe has bills for it.

- **You use the account for something else, too:** that is *Not from Innkeeper*. It is no sale here, and the sums are right all the same. What was in the account before you connected it is the same.
- **You make payouts by hand:** then Stripe does not say what they are made of. The sum is in the books.
- **The books have another sum than Stripe:** the page says so. Something of the statement may still wait. If it stays so for a day, compare the account `gateway` in [`ledger.csv`](bills.md#for-the-bookkeeper) with the statement at Stripe.
- **Other currencies:** Stripe exchanges what is not in the currency of your bank account. The difference is an account of its own in the books.

**In the bank's file**, Innkeeper knows a payout by its sum and its day, and says so. It is in the books already. Book it like the others, and the page shows it as arrived.

## After a restore

[A backup](recovery.md) does not know who paid since it was made. So Innkeeper asks Stripe first, right after it was put back. **Until it has the answer, nobody can pay through Stripe, and nothing is taken**: somebody may have paid already. That takes some seconds, or longer if Stripe does not answer. The page says so.

- **Payments for bills that the backup has** are booked by themselves. The bills are settled then.
- **Payments for bills that you wrote after the backup** are in a list on the same page, and you get an email. Write each of these bills again, with the number that it had ([how](renewals.md#after-a-restore)). Then say whose payment it is.
- **Payments for orders in the shop after the backup** are in that list, too, with the number of the order. Those customers are gone, and so are their sites, if you lost the server as well. Their name and address are with the payment at Stripe. Make them customers again, with the product and the bill, or give the money back at Stripe, and write to them.
- **What you gave back since** is booked, too. If the credit note for it is gone, the customer owes the sum, and you get an email: write the credit note again.
- **Warnings of banks** since then come again. You hear of them, and nobody is suspended by itself, as you may have decided already.
- **Whoever had a card kept since** has to do so again. If somebody stopped it since, Stripe has forgotten the card, so nothing is taken.

## What the card companies want from you

No number of a card reaches your server: the fields for it are Stripe's. All the same, whoever takes cards has two duties under their rules ([PCI DSS](https://www.pcisecuritystandards.org)), as the fields are on a page of yours:

- **A form each year**, the shortest one (SAQ A). Stripe [helps with it](https://docs.stripe.com/security/guide) in your account.
- **A scan of your server from outside [every three months](https://www.pcisecuritystandards.org/faqs/1604/)**, by a firm that the card companies have approved. It costs money. Ask Stripe what they want to see from you.

Keep the panel [up to date](updates.md), and let only people into the [staff](staff-and-roles.md) who need it. The page for paying is kept apart from everything else on the server ([how](../security/threat-note-payments.md)).

## What to say to your customers

Your [privacy policy](products-and-prices.md) has to say that Stripe is there. A text to begin with, which somebody should read who knows the law where you are:

> You can pay by card and in other ways through our payment service Stripe. What you enter for that goes to Stripe directly, and we do not see the number of your card. Stripe hears the sum and the number of the bill from us, sees the address and the kind of your device, and uses that to recognise fraud, also for its own purposes. If you have a way to pay kept, Stripe also gets your email address, and we keep the last digits, the date until which it is good, and your consent. Details are in Stripe's privacy policy: https://stripe.com/privacy

## Try it without real money

Take the [keys for tests](https://dashboard.stripe.com/test/apikeys), which begin with `pk_test_` and `rk_test_`, or those of a [sandbox](https://docs.stripe.com/sandboxes.md). Then choose *Who tries it*: only this customer sees the new ways to pay. Make one for it, with your own address.

Nothing that is paid this way gets into your books, and the bill stays open. When you are done, disconnect the account, and connect it again with the keys for real money.

## Replace the key

Make a new key at Stripe, choose *Replace the key…* and enter it. Then remove the old one at Stripe. Do it at once if somebody could have seen it.

If Stripe does not take the key any more, the page says so, and since when.

## Disconnect

If Stripe says [the taxes for buyers in the USA](taxes.md#buyers-in-the-usa), turn that off first.

*Disconnect…* ends the payments that somebody began and did not finish, and makes Innkeeper forget the key. What is on its way goes on as soon as you connect the same account again. Customers can pay by bank transfer alone. What was paid stays in the books. Remove the key at Stripe, too.
