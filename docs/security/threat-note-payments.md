# Threat note: paying by card and in other ways

**Date**: 2026-12-27. **Covers**: the account at the payment service, the page for paying, ways to pay that are kept, money that is taken by itself and given back, the service's statement, and taxes in the USA ([ADR-0049](../adr/0049-cards-and-other-ways-to-pay.md); `internal/pay`, `internal/billing/{gateway,online,ways,returns,statement,missed,ustax}.go`, `internal/core/pay.go`, `web/app/src/pay`). Bills and the books are in the [note about bills](threat-note-billing.md), and what renews by itself in the [note about renewals](threat-note-renewals.md).

## Assets

- **The host's money at the payment service**, and the key with which one gets at it.
- **Customers' cards and accounts.** Innkeeper never has a number of one. It has the service's name for a card, its last four digits and when it ends.
- **That each customer pays what they owe, and once.**
- **The panel**, with sites, files and mail, which shares a web address with the page for paying.

Who attacks: somebody who steals the key or a passkey of the staff, a customer who wants a bill to count as paid, somebody who tries out stolen cards, somebody who changes the program that the payment service sends to browsers, and chance: a line that is cut, a server that comes back from a backup.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| A stolen key empties the host's account | Only restricted keys (`rk_`) are taken, with a list of rights that has no payout and no change of the bank account. The all-powerful one (`sk_`) is refused, and nothing of it is kept. The guide ties the key to the server's address | `TestGateway`, `TestMissingRights` |
| The key is read from the database, a backup or a log | It is sealed with the installation's key, which is not in the database, and bound to its row. Nobody can read it in the panel again, and errors do not have it | `TestGateway`, `pay.sh pay-kept` |
| Somebody with a stolen session puts their own account in the place of the host's | Connecting and replacing the key need a passkey used in the last 10 minutes. Another account than the one that is connected is refused until somebody disconnects. Both are in the audit log | `TestGateway`, `TestEveryMethodHasARule` |
| A customer has a bill count as paid without paying: a made-up answer in the browser, a made-up call to the server | What a browser says is a hint to look. Innkeeper asks the service itself, and books only what is paid, over the same sum, in the same currency, for the same bill and attempt. The service has no address here that it calls | `TestPayOnline`, `TestOddPayments` |
| Money is taken twice, or booked twice: two windows, two servers, an answer that is lost, a click too many | An attempt is written down before the service hears of it, and has a key there with which the same thing happens once. A bill has one open attempt at most, which the database sees to. There is one function that books, and it locks the attempt | `TestManyAtOnce`, `TestAnswersThatAreLost`, `TestPaidByItself` with lost answers |
| Money is taken again that came by transfer meanwhile, or that was paid since a backup | What is owed is looked at in the same transaction. After a restore, nobody can pay and nothing is taken until the service was asked what was paid since | `TestAnotherSumMeanwhile`, `TestPaidInAnotherWay`, `TestPaidSinceTheBackup`; the server checks lose a server after a payment |
| The program of the payment service, or what somebody makes of it, reaches into the panel | It runs on one page alone, which has nothing else on it. The browser lets that page call one service of three methods here, and no other. A window of the panel is cut off from it. No other page of the panel may load a program from outside | `TestPayPage`, `pay.sh pay-kept`, and a try in a browser in which the page calls the panel and holds a window of it |
| Somebody guesses the link of a bill, and reads whose it is | 122 random bits. A link shows the host's name, the number and the sum, and no name or address of the customer. It is not in search engines, and not kept by browsers. Calls without a sign-in are limited for each address | `TestLinksForPaying` |
| Somebody pays small bills with many stolen cards, to see which work | A link pays one bill, over the whole sum, once. Wrong tries are the service's to stop, which sees them for all of its customers. Orders by strangers come with a slice of their own | – |
| A way to pay is kept, or charged, without the customer's yes | Nobody sets the tick for them. The words, the time and the address are kept, and the text is that of the day. The customer sees it on each bill before, and stops it with one click. Only a link that the staff make lets somebody keep a way without a sign-in, for a week, once | `TestKeepWhilePayingABill`, `TestLinksForKeeping`, `TestOldBillsAreNotTaken` |
| A customer who is gone, or who stopped it, is charged all the same | The service is told to forget the way to pay, and is told again until it did. Innkeeper does not have it any more, whatever the service says | `TestWaysAreForgotten` |
| Somebody of the staff gives money to themselves | It goes back only to where a payment came from, up to its sum, and only what is the customer's credit. Who did it is in the audit log. To send it elsewhere, one needs the account at the service | `TestGiveBack` |
| A refund happens twice, or disappears | As with payments: written down first, with a key. One that the bank sends back is credit again, and the staff hear of it | `TestGiveBack`, `TestRefundAtStripe` |
| Customers take payments back through their banks, and nobody sees it | The bill is open again, the staff get an email with the last day to answer, and that customer's bills are not taken by themselves any more | `TestDisputedPayments` |
| The books and the service drift apart | Its statement is read every hour, each entry once, and what both have is shown side by side | `TestStatementInTheBooks`, `TestStatementInAnotherCurrency`, `TestNobodyHeard` |
| A bill has the wrong tax of a state in the USA, or none because the service did not answer | Then there is no bill. It is written only with an answer for just this sale | `TestTaxWithoutAnswer`, `TestTaxOfTexas` |

## What the service hears

The sum, the currency and the number of the bill; three random names, for the attempt, the bill and the customer; and what the customer enters in its own fields. For a way to pay that is kept, also the customer's email address, as some ways need one. For taxes in the USA, the address in the billing details, without the name. It sees the browser of whoever pays, and nobody else's.

## Known gaps (accepted for now)

- **Whoever controls the server can take money** from the ways to pay that are kept, up to what the key allows: that is what the key is for. They cannot pay it out to themselves. An alert at the service on unusual payments is the host's to set.
- **The host has duties towards the card companies**, though no number of a card reaches the server: a form each year, and a scan of the server from outside every three months ([guide](../admin/cards.md#what-the-card-companies-want-from-you)). Innkeeper does neither.
- **The program from the service is loaded as it is that day.** Its makers want it so, and it has no checksum. That is why it is alone on its page.
- **Two installations with the same account** book each other's payments, if they have the same bills, such as a copy of the server for trying something out. Take a key for tests there.
- **No real account was behind the tests**: they ask a made-up service that was written after the documentation. Before a release, the same runs once with keys for tests of the real one.
