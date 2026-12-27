# Threat note: the shop

**Date**: 2026-12-27. **Covers**: ordering without a sign-in, what is made of an order, the account that follows, confirmed email addresses, ordering in the panel, and withdrawing ([ADR-0051](../adr/0051-the-shop.md); `internal/shop`, `internal/sales/{voucher,withdrawal}`, `internal/billing/{orders,withdraw}.go`, `internal/customers/ordered.go`, `internal/identity/addresses.go`, `internal/hosting/ordered.go`, `web/app/src/shop`). Cards and the payment service are in the [note about paying](threat-note-payments.md), bills and the books in the [note about bills](threat-note-billing.md), and accounts in the [note about accounts](threat-note-identity.md).

## Assets

- **The server**, on which a stranger gets a project within seconds, without anybody of the staff.
- **The host's money and books**: that what is ordered is paid, at the price that the host set, and that every bill has a number of its own.
- **Other people's sites.** Whoever knows an address of a customer must not be able to stop their site.
- **Who is a customer**, with their name, address and orders.
- **The panel**, which has the same web address as the shop.
- **What the law gives a customer**: the words above the button, the confirmation, the 14 days.

Who attacks: a stranger who wants hosting for nothing, or to send spam and phishing from it; somebody who tries out stolen cards or guesses vouchers; somebody who wants to harm a customer whom they know; a competitor who floods the shop; and chance: a line that is cut in the middle of an order, a server that comes back from a backup.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| A stranger orders at a price of their own, or without what they have to agree to | The page sends what it shows, and it is only compared: the control plane works out the sum, the words and the ticks anew. If anything differs, nothing is ordered | `TestWhatThePageShows`, `shop.sh shop-attacks` |
| An order counts as paid that is not | What the browser says is a hint to look. Innkeeper asks the payment service, and compares sum, currency and order. What does not fit is accepted by nobody, and the staff look | `TestOddPayment`, `TestDeclined` |
| Two customers, two bills or two sites come of one order: a click too many, a cut line, two runs at once | The names of the customer, the bill and the payment are made up with the order. All of it is made in one transaction that locks the order | `TestManyAtOnce`, `TestLineCutAfterwards`, `TestPaidOnce`; in the panel, `TestOrderAgain` with four clicks at once |
| Hosting for nothing: a debit that bounces, a transfer that never comes | With a transfer, nothing is made before the money is there, and nothing that was ordered can become something else. If the first debit bounces, the project is suspended at once. Whoever was a customer before has a late bill | `TestTransfer`, `TestFirstDebitBounces`, `TestAgainIsNotNew` |
| The project of an order takes more than was paid for, or reaches others | It is made like any other: its own user, the limits of its plan, in the cage. The order names only a product, how the site begins and a domain. A name for the project is made from the domain, and never one of the system's | `TestSiteOfAnOrder`, `TestOrderedNames` |
| Somebody orders with a domain that belongs to another customer, or to nobody here | A domain that a project has already is left out, and the staff hear of it. One that does not lead here gets no certificate and no visitors. **Orders with domains of others are for [slice 8](../p3-plan.md)** | `TestSiteWithoutItsDomain`, `TestSiteAtItsDomain` |
| The address of a new site looks like somebody else's, such as `paypal.sites.example.com` | It is made of two words of ours, and nobody can choose it. None is given twice, so nobody gets the visitors of a site that is gone. Search engines are told not to list it | `TestMadeUp`, `TestNewSites` |
| Somebody types the email address of another person: an account in their name, or a way into theirs | An address counts as somebody's only once they open a link that went there, while they are signed in. Until then, it lets nobody back in, and keeps nobody from it | `TestSomebodyElsesAddress`, `TestSeveralWithAnAddress` |
| Somebody guesses the page of an order, and reads who it was, or makes the account | The address has 122 random bits, and the number of the order does not lead there. It shows the product, the sum and the site, and neither the name nor the address of whoever ordered. The way into the account is there for a day, once, and only for what is paid | `TestAccountAfterThePayment`, `shop.sh shop-attacks` |
| Vouchers are guessed | Ten codes that do not exist, and one has to wait. A voucher with a number of uses is counted while nobody else can use it | `TestVoucherInTheShop`, `shop.sh shop-attacks` |
| A flood of orders fills the database, or costs money at the payment service | Ten orders at once from an address, then one in three minutes. All calls of strangers are limited for each address. Who it was is deleted after a day, and the order after a week | `TestManyOrders`, `TestForgotten`, `shop.sh shop-attacks` |
| The program of the payment service, or what somebody makes of it, reaches into the panel | The shop is a page of its own, without anything of the panel. The browser lets it call `ShopService`, and nothing else. Only the page for ordering loads the program. The account is made on another page | `TestShopPage` in `internal/core`, `shop.sh shop-pages` |
| Somebody who knows a customer's name and address withdraws from their contract, and their site is gone | What comes in without a sign-in is carried out a day later. The owners hear of it at once, at the address that the contract has, and stop it with one click. The staff hear that somebody tried | `TestWithdraw`, `TestNotTheirWithdrawal`, `TestRefusedAtTheLastMoment` |
| The page to withdraw says who is a customer | It answers alike, whatever was typed. What follows goes to the address that the contract has, and not to the one that was typed | `TestWithdraw`, `shop.sh shop-attacks` |
| The page to withdraw sends emails to strangers, with words that somebody chose | Ten in an hour from an address, and a few a day to one. Those to addresses that no customer has wait if they are too many | `TestWithdrawalPage` |
| Money goes back twice, or to somebody else | It goes back only to the card or account from which it came, up to what the credit note says and what is theirs. Each step is written down before the service hears of it, and has a key there | `TestWithdraw`, `TestWithdrawFromADebit`, `TestWithdrawInThePanel` |
| After a restore, bills get numbers that were used, or money that went back already goes back again | The shop is closed, and only the staff give numbers, until somebody has looked at them. Withdrawals wait, and the service is asked first what it did | `TestShopAfterARestore`, `TestNumbersWait`, `TestWithdrawAfterARestore` |
| A member of a customer's team orders at the owners' cost | Only owners can, and it is in the audit log who did. What the page shows is compared as in the shop | `TestWhoCannotOrderAgain`, `TestEveryMethodHasARule` |
| A visitor keeps a project running that is being suspended | Its sockets are closed before it is stopped, so that no request starts it again | `TestCloseSockets`, `TestSuspendedAccount`; found while trying this slice |

## What others hear

- **The payment service**: the sum, the number of the order, three random names, and the email address if the way to pay is kept. Whoever does not become a customer is forgotten there, too.
- **The tax offices of the EU**: the VAT number that a firm enters.
- **Whoever runs the DNS of the customer's domain**: that somebody looks where it leads.

## Known gaps (accepted for now)

- **Nobody looks at who orders.** A stranger with a stolen card gets a project that can send mail, as much as the plan has [in an hour](threat-note-mail.md), and that can show a page of phishing until somebody complains. Slice 8 brings scores, a review and lists. Until then, the guide and the page say: open the shop only to people whom you know.
- **A domain that leads here already can be ordered by anybody.** If a customer has pointed theirs at the server and not entered it yet, somebody else can take it with an order. The staff can take it away again. Slice 8 asks for a proof.
- **Whoever reads the emails of a customer** can confirm their address. That is what an address is worth everywhere. A passkey is still needed to sign in.
- **A withdrawal by somebody who can read the customer's email** is noticed by nobody within the day. They could as well end the contract.
- **Public holidays are not known.** If one is the last of the 14 days, the page says a day too early that it is over. The staff can still carry it out.
- **No real payment service, bank or registrar** was behind the tests. Before `v0.3.0`, the same runs once with keys for tests of the real one.
