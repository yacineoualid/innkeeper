# Cards and other ways to pay

Your customers can pay their bills by card, Apple Pay, Google Pay, SEPA debit, PayPal and in the other ways that are usual where they live. For that, you need an account of your own at [Stripe](https://stripe.com). The money goes there, and from there to your bank. Stripe takes a fee for each payment, and Innkeeper takes nothing. A bank transfer stays possible for everybody.

How it is built, and why, is in [ADR-0049](../adr/0049-cards-and-other-ways-to-pay.md).

## Before you begin

- **Say who sells**, under *Sales → Seller*.
- **Make an account at Stripe**, in the country of the seller. Stripe asks who you are, and approves some ways to pay, such as SEPA debit, one by one. That can take some days, so begin early.
- **The panel needs its own address** with a certificate ([first server](first-server.md)). Without one, browsers show no fields for cards.

## Connect your account

1. In Innkeeper, open *Sales → Ways to pay → Connect Stripe…*. The page lists the rights that Innkeeper needs, and what each is for.
2. At Stripe, open the [keys of your account](https://dashboard.stripe.com/apikeys) and choose *Create secret key*, then the one whose rights you choose. It is a **restricted key**, and begins with `rk_`. Give it the rights of the list and no others.
3. Copy it, and the publishable key, into the two fields.

Innkeeper tries each right with a call that changes nothing, such as cancelling a payment that does not exist. If one is missing, the page names it. Add it at Stripe and choose *Check the key*.

**Never enter a key that begins with `sk_`.** Whoever has it can do anything with your account, such as paying all of the money out. Innkeeper does not take it, and keeps nothing of it.

### Tie the key to your server

Then a key that somebody stole is of no use to them. Make an [access policy](https://dashboard.stripe.com/api-access-policies) of the kind *IP addresses* with the public IPv4 address of the server on which the panel runs, and attach it to the key. If your server gets another address, change the policy first, or nobody can pay.

## What your customers see

Each bill has a link to a page for paying: in the email with the bill, in the panel on the bill's page, and in the console for you to copy. **Nobody has to sign in** to pay. Whoever has the link sees who is to be paid, the number of the bill and the sum, and can do nothing but pay.

Stripe shows each of them the ways to pay that suit their country, device and currency. You choose which there are [at Stripe](https://dashboard.stripe.com/settings/payment_methods).

| What the bill says | What it means |
|---|---|
| **Settled** | The money is at Stripe, and in your books |
| **On its way** | It was paid in a way that takes days, such as a SEPA debit. The bill is not late, and nobody can pay it a second time. If the bank refuses in the end, it is open again |
| **Open** | Nobody has paid it, or the bank refused. On the bill's page in the console, *Paying online* says what was tried, and what the bank said |

The page runs a program of Stripe's, as Stripe asks for. So it is kept apart from the panel: the browser lets it call nothing but Stripe and the one service for paying.

**If a customer cannot pay**, look at *Paying online* on the bill. If the fields for the card do not load, their browser may block `js.stripe.com`.

## How Innkeeper hears of a payment

It asks Stripe: as soon as the customer has paid, and every ten minutes for all others, such as those whose browser was closed too early. Stripe never calls your server, so you need no webhook.

**Innkeeper books only what it asked for.** If the sum, the currency or the bill of a payment is another one, it is not in the books. You get an email, and the payment is in a list under *Sales → Ways to pay*. Look at it at Stripe. Then write it down for the customer, or give the money back there.

If a bill was paid by transfer and by card at the same time, the second payment is the customer's credit, and pays the next bill.

## Try it without real money

Take the [keys for tests](https://dashboard.stripe.com/test/apikeys), which begin with `pk_test_` and `rk_test_`, or those of a [sandbox](https://docs.stripe.com/sandboxes.md). Then choose *Who tries it*: only this customer sees the new ways to pay. Make one for it, with your own address.

Nothing that is paid this way gets into your books, and the bill stays open. When you are done, disconnect the account, and connect it again with the keys for real money.

## Replace the key

Make a new key at Stripe, choose *Replace the key…* and enter it. Then remove the old one at Stripe. Do it at once if somebody could have seen it.

If Stripe does not take the key any more, the page says so, and since when.

## Disconnect

*Disconnect…* ends the payments that somebody began and did not finish, and makes Innkeeper forget the key. What is on its way goes on as soon as you connect the same account again. Customers can pay by bank transfer alone. What was paid stays in the books. Remove the key at Stripe, too.
