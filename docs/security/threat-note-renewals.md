# Threat note: renewals and endings

**Date**: 2026-12-27. **Covers**: bills that come by themselves, ending and changing what customers have, the page `/cancel` that needs no sign-in, other prices and reminders ([ADR-0048](../adr/0048-subscriptions-that-renew.md); `internal/billing`, `internal/sales`). Bills themselves are in the [note about bills](threat-note-billing.md).

## Assets

- **The money of customers**, which a bill asks for without anybody looking at it before.
- **The customers' sites and mail**, which stop when a contract ends.
- **The host's books**, which nobody may fill with nonsense, as nothing in them can be deleted.
- **Who is a customer here**, which is nobody's business.
- **The good name of the host's mail relay.**

Who attacks: somebody who wants to harm a customer by ending their contract, a customer who wants to have more than they pay for, a stranger with a script, and a fault of ours, which writes wrong bills to everybody in one night.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| **A fault bills the same time twice, or everybody for years** | The bill and the day until which it is billed are written in one transaction that holds the customer. Each run works from that day, and not from the clock. At most 40 periods come at once | `TestNoDayTwice` (two years with odd steps), `TestRenews` (four requests at the same moment) |
| **Things to try out become real bills** after an update | It is off until somebody turns it on. What customers had before has no day until which it is paid, and is not billed without one | `TestBilledTo` |
| **After a restore, bills are sent again**, under numbers that others have | A restore turns it off, and so does loading a copy that is older than 15 minutes. After a start, nothing is billed for five minutes: an update that fails goes back before that | `TestRebuildOnTheSameServer`, `TestSameServer`, `TestLoadCopy`; the browser test (a lost server) |
| One customer who cannot be billed keeps the others from it | Each has a transaction of their own. The reason is listed, and *Billing* hears of it once | `TestWhatCannotBeBilled` |
| **Somebody ends another one's contract on the public page** | The contract ends by itself only if the address is that of an owner of the customer, or the one for bills. All owners get an email at once, and can take it back until the last day. It ends with the period, or in a month, and then the project is suspended, and not removed. The staff can let it go on | `TestCancellationPage`, `TestCustomerEnds` |
| **The page tells who is a customer** | The answer has the same words for everybody, and comes before anybody looks for the address, so it takes as long. What was found is only in the email to that address | `TestCancelStranger` |
| **The page is used to send emails to strangers**, with words of the attacker's choice | Ten an hour from one network, and five a day for one address. Emails to addresses that nobody here knows are 50 at once and one a minute after that, and the rest wait. The words are 200 characters at most in each place, 1,000 for a reason, in plain text, below a sentence that says what it is | `TestCancelStranger` |
| Many cancellations bury the real ones in the staff's list | The same limits. Those that Innkeeper can enter by itself are not in it | `TestCancelStranger`, `TestCancellationPage` |
| The words of a stranger do harm in the console or in an email | React writes them as text. An address for an email link is encoded. Emails are plain text, and line breaks do not reach their headers | `RenewalsPage.test.tsx`, `TestFiles` in `internal/mailer` |
| **A customer gets back more than they paid**, by ending, changing and taking back in some order | What comes back is counted by days from the lines of the bills, and never more than what is left of a line | `TestEndAtRandom` (contracts that begin, end, go on again and are cut short at random) |
| **A customer fills the books**: each end that is taken back may leave a credit note and a bill | They can take back ten times for each thing. The staff can do it more often | `TestCustomerEnds` |
| A customer has a bigger plan without paying for it | So it is, until they are late with the bill. Then [it is suspended](threat-note-late-bills.md) | `TestSuspendedAndPaid` |
| A customer changes to a smaller plan and keeps what is too much for it | The project has to fit first. If the staff do it all the same, nothing can be added | `TestSmallerPlanLater`, `TestTooMuch` |
| A guest or a member ends a contract, or agrees to a price | Only owners of the customer have `billing.manage`. The staff cannot agree for them, nor can somebody who [looks as the customer](threat-note-customers.md) | `TestStrangers` with the whole contract, `TestHigherPrice` |
| **The host says that a customer agreed to a price, and they did not** | Who agreed, when and from which address is in the audit log, which is chained. Without an answer, the old price goes on | `TestHigherPrice` |
| Somebody of the staff ends all contracts, or raises all prices | It needs `sales.manage`. A price is only for those who have one certain price, after a look at how many that are, and can be stopped. Endings are one by one, each is in the audit log, and each customer hears of it | `TestPriceChangeStopped` |

## Known gaps (accepted for now)

- **Whoever knows a customer's address can end their contract**, as the address is all that the page can check. The law wants it to work without a password. All owners hear of it at once. But if the period ends on the next day, they may read it too late. The project's data stays, and the staff can let it go on.
- **The page's limits are in memory**, apart from the one for each address. A restart of the control plane forgets them.
- **An attacker with many networks** can fill the staff's list. There is no puzzle to solve on the page: German courts are strict about anything that stands between a consumer and the button.
- **A customer who is told of a higher price may not read it.** The guide says where telling is enough, and that a lawyer should look at it.
- **The words of the laws are in the code** (`web/app/src/lib/cancelWords.ts`), and a person has to follow the news. The next is on 14 January 2027.
