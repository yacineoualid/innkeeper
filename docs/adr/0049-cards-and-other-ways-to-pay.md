# 0049. Cards and other ways to pay

- **Status**: Proposed (decided on 2026-12-27: the owner took the recommendations for all of P3; accepted with its merge)
- **Date**: 2026-12-27

## Context

The fifth slice of the [P3 plan](../p3-plan.md). Bills come by themselves since [ADR-0048](0048-subscriptions-that-renew.md), and are paid by bank transfer. After this slice, a customer pays them by card, Apple Pay, Google Pay, SEPA direct debit, PayPal and what else is usual where they live, now or by themselves each month.

The plan has decided the outline: the host has an account of their own at Stripe (D2), PayPal comes through it (D3), the card is entered in fields of Stripe's on a page of ours that has nothing else on it (D4), and Stripe Tax is for the USA alone (D5).

What we found out about Stripe since:

| What | So |
|---|---|
| **Programs that hosts install may not ask for the account's secret key.** Since September 2024, Stripe wants [restricted keys, or a sign-in through an app of its own](https://docs.stripe.com/stripe-apps/plugins/decide-migration.md) | The development plan has "Stripe connects through OAuth in about a minute". That needs a server of the project's in between, which we do not want. A restricted key it is |
| **Reads are rationed**: 500 for each payment in 30 days, and [10,000 a month](https://docs.stripe.com/rate-limits.md) at least | Asking each minute would be 43,200 a month |
| **A payment that was not answered is not a payment that failed.** [After an error 500, nobody knows](https://docs.stripe.com/error-low-level.md) | The way in which we ask has to be safe to repeat. See 9 |
| **A SEPA debit takes days**, and can be [taken back for eight weeks](https://docs.stripe.com/payments/sepa-debit.md) without a reason, and for 13 months if nobody agreed to it | A bill can be *on its way*, and can be open again long after it was paid |
| **What others got wrong.** In FOSSBilling, a real payment could pay [another customer's bill](https://cveawg.mitre.org/api/cve/CVE-2026-111051), messages about payments [could be made up](https://cveawg.mitre.org/api/cve/CVE-2026-42341), and [the amount was not looked at](https://cveawg.mitre.org/api/cve/CVE-2026-43928) | Nothing that comes from outside is believed. See 10 and 11 |

## Decision

### Connecting

1. **The host makes an account at Stripe, and a restricted key there** (Q1). The page in the console says which rights it needs and why, tries each, and names those that are missing. Stripe has no list of a key's rights to ask for, so Innkeeper tries each with a call that can do nothing, such as cancelling a payment that does not exist. A secret key (`sk_…`) is refused, with the reason: whoever has it can do anything with the account, such as paying all of the money out.
2. **The key is kept like other secrets**, sealed, and nobody can read it again. The guide says how to tie it to the server's address at Stripe, with an [access policy](https://docs.stripe.com/keys.md).
3. **With a test key, no real money moves**, and none is written into the books. The host picks one customer who then sees the new ways to pay. What this one pays is shown as a test, and the bill stays open (Q5).
4. **Which ways to pay there are, the host decides at Stripe.** Stripe shows each buyer those that suit their country, device and currency. Innkeeper has no list of its own that would grow old. A bank transfer stays possible for everybody.

### Paying

5. **Each bill has a link**, in the email and in the panel. It opens a page that says who is to be paid, for which bill and how much, and has Stripe's fields. **Nobody has to sign in** (Q4): the accountant of a firm has no account in the panel. Whoever has the link learns the number and the sum, and can do nothing but pay.
6. **The page has nothing on it but ours and Stripe's.** It is a page of its own, not a part of the panel. The browser is told to run scripts from the panel and from Stripe alone, and to talk to nobody but Stripe and the one service for paying. So even a script of Stripe's that went bad could not touch the customer's sites. The browser also [keeps it apart](https://html.spec.whatwg.org/multipage/browsers.html) from other windows of the panel.
7. **"Pay the next bills with this, too"** is a tick that nobody has set beforehand. Next to it stands what it means: who takes how much and when, and how to stop it. Innkeeper keeps the words, the time and the address from which it came. It is what a bank wants to see if somebody says later that they never agreed.
8. **Stripe keeps the card.** Innkeeper has Stripe's name for it, and what is shown: the kind, the last four digits and when it ends. **Each customer has one way to pay at most.** A new one takes the place of the old one. In the panel, the owners see it, change it and remove it.

### Money moves once

9. **First written down, then asked, then done.** Innkeeper writes an attempt into its database. Then it has Stripe make a payment that does nothing yet, and writes down its name. Only then is it carried out. If an answer is missing, it looks at that one payment and does not begin another. **A bill has one open attempt at most**, also with two windows open.
10. **One place books money.** Whether the browser says that it worked, or Stripe's list of events, that is only a reason to look. Innkeeper asks Stripe for the payment itself, and compares all of it with the attempt: the payment, the bill, the sum, the currency, and that it is real money. What does not fit is not booked, and the staff are told.
11. **Innkeeper asks, and Stripe does not call** (Q3): for what is new every ten minutes, and at once when somebody comes back from paying. So it works behind a firewall and at home, there is no address that anybody could send made-up messages to, and there is no second secret. That is about 4,500 questions a month. The list has what happened in the last 30 days, and Stripe says that [in rare cases something is missing in it](https://docs.stripe.com/events/how-events-work.md). So once a day Innkeeper looks at each payment that is not finished.
12. **What takes days is "on its way"**: the bill says so, with the day on which it began. It is not paid, and it is not late either.
13. **No extra charge for a way to pay.** For cards and SEPA it is [forbidden in the EU](https://dejure.org/gesetze/BGB/270a.html), and in Germany consumers must have one free way at least.

### Bills that are paid by themselves

14. **On the day on which a bill is due, its sum is taken** (Q2), from eight in the morning on in the seller's time. The bill, 14 days before, says so: "We will take €6.50 from your card ending in 4242 on 1 January." For something that a customer orders themselves in the panel, such as a bigger plan, it is taken at once, and the button says so.
15. **If it does not work**, the customer gets an email at once, with the reason in plain words and the link. If the bank wants to see them, as European rules allow it to, the link leads to just that. When to try again, and what happens then, is slice 6. This slice writes down what the bank said, so that it knows. After an answer such as *this card was stolen*, nobody tries again: card companies charge for that.
16. **It needs the bills to come by themselves**, and stops with them, also on a server that was rebuilt from a backup.

### Money that goes back

17. **The staff give money back** to where it came from, from a payment and up to its sum, as long as the customer has as much credit. Without credit, a credit note comes first, as before. A refund that fails days later is credit again, and the staff hear of it.
18. **If somebody takes a payment back through their bank**, the bill is open again, the fee of the bank is in the books, and the staff get an email with the last day to answer. They answer at Stripe. Nothing is suspended by it, and if the host wins, it is paid again.

### In the books

19. **What Stripe has is an account of its own**, one for each currency: money that belongs to the host and has not reached the bank. Fees and differences of exchange are accounts, too. What a customer pays counts in full. The fee is the host's cost.
20. **Each payout is taken apart**: which payments, refunds, taken back ones and fees it is made of. They have to be the sum that reaches the bank, to the cent. If the host uses the same Stripe account for something else, that is shown as *not from Innkeeper*.
21. **In the bank's file**, the transfer that comes from Stripe is recognised, and is no customer's payment.

### A server from a backup

22. **An older copy does not know what was paid since.** Before it takes money again, Innkeeper asks Stripe for all payments since the day of the copy, and writes down those for bills that it has. The rest is a list for the staff. Every payment carries the names of the attempt, the bill and the customer for that, and nothing personal.

    Refined while building it: it asks right after the restore, and not only before it takes money. Until it knows, nobody can pay through Stripe either, as a customer could pay a second time by hand.

### Taxes in the USA

23. **For buyers in the USA, Stripe Tax says what the tax is**, if the host turns it on: only for states where the host is registered, which is entered at Stripe. The bill has a line for each tax. It is asked before the bill is written, and told of the bill and of each credit note after that, so that the host's reports there are complete. **If it does not answer, no bill is written**, and it is tried again: a bill with a wrong tax cannot be changed. It costs [half a dollar for each bill](https://stripe.com/tax/pricing) in such a state, whichever way the customer pays.

    Refined while building it: the tax comes on top of every price, as is usual there. Nobody waits for Stripe while a customer's row is held: if a tax is missing, what was begun is undone, Stripe is asked, and it begins anew. Lists of what will be billed do not ask, and say *plus sales tax*. A firm whose tax number the staff accepted by hand is exempt. Work that people in the EU or the UK do for a consumer stays taxed at home. Such bills carry no data in the European format, which does not know these taxes.

### Other payment services

24. **What a payment service has to do is written down** as an interface, with Stripe as the first one behind it: connect and check, begin and finish a payment, keep and forget a way to pay, take money, give it back, and say what happened since. The guide for it is for whoever wants to write another.

## Questions for the owner (decided as recommended, 2026-12-27)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **How does a host connect Stripe?** | (a) With a restricted key that they make by hand, with our list next to it. (b) With an app of ours in Stripe's store, which makes the key with one click. | **(a) now, and (b) later.** An app needs an account of the project's own at Stripe, with a firm or a person behind it, and Stripe's review. That is yours to decide before 1.0. |
| Q2 | **When is the money taken?** | (a) On the day on which the bill is due. (b) At once when the bill comes, 14 days earlier. | **(a)**. It is when the period begins, and what people expect. They also have time to look at the bill. |
| Q3 | **How does Innkeeper hear what happened?** | (a) It asks, every ten minutes and whenever somebody comes back from paying. (b) Stripe calls the server (webhooks). (c) Both. | **(a)**. Nothing in this slice has to be known within seconds without the customer being there. (b) needs an address that all the world can reach, and forged messages are what others were attacked with. If a host with many thousands of payments needs it, it can come later. |
| Q4 | **Does somebody have to sign in to pay a bill?** | (a) No, the link is enough. (b) Yes. | **(a)**. Whoever wants to pay should be let. Even with somebody else's link they can only pay. |
| Q5 | **What does a test key do?** | (a) One customer whom the host picks can pay with test cards, and nothing is booked. (b) All is as with real money. (c) Test keys are refused. | **(a)**. With (b), money that does not exist would be in books that cannot be changed. With (c), the first try is with real money. |

## How

- `internal/pay` has the interface, and `internal/pay/stripe` a small client of our own, pinned to one version of Stripe's interface. It makes about 25 different calls. Stripe's library for Go would add about two megabytes, and we would still have to check each answer.
- `internal/billing` has the attempts, the run each hour that takes what is due, and the one place that books.
- The page for paying is a second page of the web app, `/pay/…`, with rules of its own for the browser. All other pages keep theirs, which allow nothing from outside.
- **A Stripe of our own for the tests**, in `internal/pay/stripe/stripetest`: it refuses what Stripe refuses, such as settings that it does not know, and it can be told to give no answer, to fail after the money moved, and to send things late, twice or not at all. It has cards with the numbers of Stripe's test cards, fees, payouts and a small page in place of Stripe's fields. What Stripe's documents do not say, such as in which order it checks things, only a real test account can show. So the same scenarios run against one before each release. It needs keys of the owner's.

## Pull requests

1. This design.
2. **Stripe connected**: the client, the made-up Stripe, the key with its check.
3. **Paying a bill**: the link, the page, attempts, and the new accounts in the ledger.
4. **A way to pay that is kept**, and bills that are paid by themselves.
5. **Money that goes back, payouts and fees**, and the bank's file.
6. **Taxes in the USA.**
7. After a backup, the interface written down, threat note, guide, browser test, server checks.

## Not in this slice

- **Trying again, reminders and suspending** (slice 6).
- **Paying in the shop** (slice 7), which uses the same page and the same fields.
- **More than one way to pay for a customer**, so that the second one is tried if the first one fails.
- **Answering a bank's question inside Innkeeper.** It has files and a form of its own for each reason. Stripe's page does it well.
- **PayPal without Stripe**, for hosts in the USA.
- **Parts of a bill**, or paying several with one click.

## Consequences

- A host needs an account at Stripe, which asks who they are, and has to be approved for some ways to pay, such as SEPA. That can take days. The guide begins with it.
- Hosts who take cards have duties towards the card companies, even if no card number reaches their server: a form each year (SAQ A), and a look at the server from outside [every three months](https://www.pcisecuritystandards.org/faqs/1604/) by a firm that they approved. That holds for every shop with card fields on its own page. The guide says what is asked, and what Innkeeper does for it.
- Stripe sees who pays, from which address and with which device, and uses that against fraud on its own account as well. The host's privacy policy has to say so. The guide has a text to begin with.
- Money can be missing after it was there. All pages that say *paid* have to be able to say something else later.
- Stripe changes its interface twice a year. We stay on one version, and move on purpose, with the scenarios.

## Alternatives considered

- **Stripe's page for paying** (Checkout), to which the customer is sent. Less for us to keep safe, no look from outside every three months, and Stripe would show it well. But the shop in slice 7 is on one page, and we would have both.
- **Stripe's bills and subscriptions**: [D2 of the plan](../p3-plan.md#decisions).
- **Stripe's library for Go.** Well made, with thousands of calls of which we need 25. It follows Stripe's versions, so a new one comes twice a year with changes in all places.
- **The card fields inside the panel.** Shorter for whoever is signed in. But then a script from outside would run where the customer's sites, files and databases are one click away.
