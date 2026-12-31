# Threat note: bills that nobody pays

**Date**: 2026-12-27. **Covers**: letters about late bills, trying a card again, projects that are suspended for a bill, what ends and is removed, and data that people take along ([ADR-0050](../adr/0050-when-somebody-does-not-pay.md); `internal/billing/{late,stopped,ended}.go`, `internal/billing/unpaid`, `internal/hosting/suspend`, `internal/backups`). Bills are in the [note about bills](threat-note-billing.md), cards in the [note about paying](threat-note-payments.md), and how contracts end in the [note about renewals](threat-note-renewals.md).

## Assets

- **The customers' sites, mail and data.** This is the first part of Innkeeper that takes them away by itself.
- **The host's good name** with customers who have paid.
- **The host's money**, and the time of their staff.
- **Whether somebody pays their bills**, which is nobody else's business.

Who attacks: a customer who wants to go on without paying, somebody who wants to harm a customer or to get at their data, and somebody with a stolen passkey of the staff. The most likely cause of harm is none of them. It is a fault of ours, or books that are behind the bank.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| **Somebody who has paid is suspended**, as nobody has entered it yet | The books have to know the bank's transfers until three days ago, Stripe has to have answered within a day, and no transfer of just that sum may wait. Otherwise everybody waits, and the staff get an email | `TestOldBooks`, `TestStripeIsSilent`, `TestOldBooksKeepItFromEnding` |
| **Somebody is suspended without knowing why** | Never before a week after a letter that said the day went out. Each step counts from the letter before it, and not from the bill. If a letter could not be sent, the days stand still | `TestNobodyIsSurprised` (3,000 made-up bills), `TestLettersThatDoNotGoOut` |
| **A fault suspends everybody in one night** | It is off until the host turns it on, and says first how many bills are late. Bills from before that day count from it. It suspends from nine to four, Monday to Thursday, when somebody is there. Once a week, the staff read what comes | `TestLetters`, `TestSuspending`, `TestWeekAhead` |
| **After a restore**, those who have paid since are suspended, or a project is removed that has a product again | A restore turns letters, suspending and removing off. If the host turns them on again, the days begin anew, and so do the letters | `TestNothingIsRemovedAfterARestore`, `TestLoadCopy`; the browser test (a lost server) |
| Somebody pays, and it stays dark | All changes of the package go through one place, which lets go on what is paid for in the same transaction. A test reads the code to see that it stays so | `TestAllGoThroughTx`, `TestSuspendedAndPaid`; the browser test on a server |
| **Paying frees a project that the staff suspended**, such as for spam | Reasons stand side by side. A payment takes away its own only | `TestSeveralReasons`, `TestReasonsSideBySide` |
| **A customer goes on for ever without paying**, with a direct debit that bounces each time: a project runs while the money is on its way | That works twice for a bill. After that, only the money itself counts | `TestDebitsThatBounce`, `TestDebitThatFails` |
| A customer who does not pay orders more, or makes new projects | Not while they have something that is suspended or ended for a bill that is still owed | `TestSuspendedAndPaid`, `TestTwoMonthsWithoutPaying` |
| **Data is lost for a few euros** | Two months go by, with at least five letters. The end only suspends. Removing is off until the host turns it on, has an email a week before, and never happens without a last backup that worked, from which the project can come back for 30 days | `TestTwoMonthsWithoutPaying`, `TestRemovalWaits`, `TestEndedProject` |
| **A project is removed that the staff need as evidence**, such as one that sent spam | Not while the staff have a reason of their own | `TestRemovalWaits` |
| A suspended project is a way to get at its data | Its people can only download, from its backups, with a permission of its own. Everything else stays closed to them: files, terminals, databases, mailboxes. Links work once, for a minute, in the browser that asked | `TestSuspendedProject` tries all methods of the contract as each kind of person |
| **Its people take along what nobody should pass on**, such as a page for stealing passwords | If the staff suspended it, they cannot download | `TestSuspendedProject` |
| Somebody guesses at mailboxes in a backup, or gets at another project's | The backup itself says which mailboxes it has, and each project has a backup store and a password of its own | `TestDownloadBackup`, `TestBackupDownload` |
| Visitors of a site read that its owner has not paid | The page says that the site is not available, and nothing else, as for any other reason | the browser test (`suspend.sh suspended`) |
| A card is tried until the card companies fine the host | Three more times at most, and not at all if the bank says never. A direct debit is not sent in again | `TestTriedAgain`, `TestAgain` |
| More is taken from a new card than the customer agreed to | The sentence names each late bill, and only these are taken | `TestOnlyWhatTheyAgreedTo` |
| Somebody of the staff has a customer suspended, or lets a friend go on | It needs `billing.manage` to give time or leave somebody out, and `sales.manage` for the days. Each has a line in the audit log, with the reason for time and for leaving out | `TestMoreTime`, `TestLeftOut`, `TestEveryMethodHasARule` |
| **A customer reads what the staff wrote about them**: why they have more time, or are left out, or that we wait for the bank | `ReadAhead` answers with days, and with three reasons that are about the customer: the money is on its way, their bank looks at a payment, they have more time. Nothing else of the staff's list is in it | `TestAheadSaysWhatIsTheirs` |
| **The panel says another day than the letters**, and somebody pays too late | Both come from the same rules. A test goes through each day of a late bill, and compares what the customer reads with what happens | `TestAheadOfALateBill` |

## Known gaps (accepted for now)

- **Whoever always pays nine tenths of a bill** is only reminded of the rest. The staff get an email about each such bill, and decide.
- **Whoever pays by card and then has the bank take it back** goes on until the bank has decided, which can take two months. The staff hear of it on the same day, and can suspend the project themselves.
- **The staff with `sales.manage` can turn on removing**, though they may not remove a project themselves. It takes at least a week, an email to the owners and a backup that worked.
- **A letter that arrives nowhere counts as sent** once the relay has taken it. The page shows what the relay said.
- **The words of the letters and the days** were written after the law of Germany and the usual practice of others. A lawyer should read them once.
