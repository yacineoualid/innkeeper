# Another payment service

Innkeeper takes money through [Stripe](admin/cards.md). This is for whoever wants to write a second service, such as Mollie, Adyen or PayPal itself. How all of it works, and why, is in [ADR-0049](adr/0049-cards-and-other-ways-to-pay.md).

**Ask first**, in an [issue](https://github.com/yacineoualid/innkeeper/issues). So far there is one service, and nobody can choose between two. What that takes is small, and we do it together with the first one.

## What a service does, and what Innkeeper does

A payment service moves money, and says what it moved. It has no part in what is sold, what is owed, when something renews or what a bill says: a host can leave a service without losing any of it.

So the service has no subscriptions, no invoices and no reminders of its own in this. If the one that you have in mind can only take money with those, it does not fit.

## The interface

It is `pay.Service` in [`internal/pay/pay.go`](../internal/pay/pay.go), and each method says what it has to do. In groups:

| Methods | For |
|---|---|
| `Account` | Is the key good, whose is it, does real money move, and which rights are missing? |
| `Begin`, `Change`, `Look`, `Cancel`, `Checkout` | A payment that a customer makes in the browser |
| `Refusals`, and `Seen` in a payment | What makes an order look wrong: how often a try was refused, what the service thinks of it, and what the bank says of the card. What your service does not know stays empty, and then it is no sign |
| `Take` | A payment with a way to pay that is kept, while the customer is not there |
| `Payer`, `Keep`, `LookKept`, `LookWay`, `Forget`, `ForgetPayer` | Ways to pay that are kept |
| `GiveBack`, `FindRefund`, `LookRefund`, `LookDispute` | Money that goes back |
| `LookWarning` | What a bank says before it takes money back. If your service has none of this, never return such news |
| `Statement`, `PartsOf`, `LookPayout`, `Balance` | What the service has of the host's, and what it pays out |
| `News`, `Since` | What is new, and what was paid since a day |
| `Announce` | The address of the page for paying, if the service has to know it |

`pay.Taxes` is for a service that also knows the taxes of the USA. Leave it out if yours does not.

## Seven rules

1. **Two steps.** `Begin` makes a payment that does nothing yet. Innkeeper writes its name down, and only then can somebody pay it. If your service can only do both at once, it needs a way to ask later whether a payment with our key happened.
2. **The same thing twice is one thing.** Each method that moves something gets an ID of ours. Pass it on as the key that the service has for that. Innkeeper calls again after a lost answer, and relies on it.
3. **Say how sure you are.** `pay.ErrLater` means that it may have happened all the same. Never return it for a plain no, and never return a plain no after a line was cut.
4. **A bank's no is no error.** The payment says it, with `Refusal`: the reason, and what would help (`Again`, `Another`, `See`).
5. **Nothing that the service sends is believed.** No method takes a call from outside. Return names from `News`, and Innkeeper looks at each. If your service has only calls and no list of what is new, `News` can go through what changed since a time.
6. **Whole numbers, with their currency** (`money.Amount`). Services count currencies differently: see `count` and `amountOf` in [`internal/pay/stripe/amounts.go`](../internal/pay/stripe/amounts.go) for what Stripe does with the Icelandic króna.
7. **No client library.** Write the few calls yourself, with a version of the service's interface that is pinned. A library of a payment service is large, changes often and can do far more than Innkeeper should.

## In the browser

The fields for a card are the service's, inside our page, in a frame of its own. `Checkout` says which script to load and what to give it, and `Sources` where the browser may load from. No other place is allowed. The page's own side of it is in [`web/app/src/pay`](../web/app/src/pay), with one file for each service. A number of a card must never reach Innkeeper's own program, neither in the browser nor on the server.

## Tests

**Write the service a second time, made up.** [`internal/pay/stripe/stripetest`](../internal/pay/stripe/stripetest) is a Stripe that runs inside a test: it takes the same calls, refuses what the real one refuses, forgets answers when it is told to, and has cards that fail in each way. It found most of our mistakes, as it was written from the documentation and not from our client. With it, all tests of `internal/billing` can run against your service, too, and so can the [server checks](testing.md) with a real browser ([`test/stripe`](../test/stripe)).

Then try it once with the keys for tests of the real one, and say in the pull request what was different.
