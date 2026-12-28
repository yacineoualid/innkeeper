# Threat note: strangers

**Date**: 2026-12-27. **Covers**: orders of people whom nobody knows, their first 30 days, whose domain it is, what projects reach of each other and of the host's own network, reports from anybody, and leaving ([ADR-0052](../adr/0052-strangers.md); `internal/shop/signs.go`, `internal/oneday`, `internal/billing`, `internal/hosting/claims.go`, `internal/agent/neighbours`, `internal/agent/outbound.go`, `internal/reports`, `internal/leaving`). The guides are [the shop](../admin/shop.md#orders-that-wait-for-you), [customers](../admin/customers.md), and [reports](../admin/reports.md). What people order, and how it is paid, is in [the shop's threat note](threat-note-shop.md). How projects are kept apart on the disk and in memory is in [the one on isolation](threat-note-isolation.md).

## Assets

- **The good name of the server's addresses.** Once they are known for spam, no customer's email arrives any more, for weeks.
- **The host's standing** with their payment service, their provider and the law. Too many payments taken back, or a false page that stays up, can end their business.
- **People elsewhere**: those whose card it is, whose password a false page wants, and who get the spam.
- **Other customers' domains and programs** on the same server, and the host's own network.
- **Who reported something**, who may fear whom they reported.
- **What is kept about people**, and their right to have it and to have it deleted.

Who attacks: somebody with stolen cards who needs a server for a day, for spam, a false page or to dig for coins. They order at night, in numbers, and with programs. A customer who looks around on the server. Somebody who wants a competitor off the net, and reports them. Somebody who has a customer's session, for a minute.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| A stolen card buys a server | Before an order is accepted, it is looked at for [signs](../admin/shop.md#orders-that-wait-for-you): what the payment service says, an address for a day, the third order from the same place, a domain with the name of a bank, and others. If one weighs, nothing is made until somebody of the staff says yes. After a week without an answer, the money goes back | `TestSigns`, `TestWhichOrdersWait`, `TestNobodyLooks`; browser test |
| Somebody tries out a list of cards in the shop | After ten refused tries, an order is over, and nobody orders from there for a day | `TestCardTesters` |
| Whoever was refused comes back | The staff put their address, network or card on a list. They read to whom they can write, and not what gave them away | `TestUnwelcome`, `TestRefuse` |
| The bank warns only later that the card was stolen | The projects of a new customer stand still within a second, by themselves. One button gives the money back and ends all of it | `TestWarnedNewcomer`, `TestEndWarned` |
| Spam in the first hours | Who is new writes to 100 recipients an hour with all that they have, and nothing leaves on port 25. All mail goes [through the server's own mail server](threat-note-mail.md), whatever the plan says | `TestNewcomers` |
| Digging for coins | A project has its share of the processor, and no more. If a newcomer uses most of it for hours, the staff hear of it | `TestBusyNewcomers` |
| A false page of a bank | New customers' sites are looked through for pages that ask for a password under a name that is not theirs. The staff hear of it at once. Anybody can report one, and it is on top of the list | `TestFalsePageAlert`, `TestReport`; browser test |
| Somebody enters the domain of another who has pointed it here already, and gets its visitors, its mail and a certificate for it | A domain that leads here before it was entered needs a record in its DNS. Until then, there is no site, no certificate and no mail under it | `TestComesHere`, `TestLeftDomain`, `TestLeftMail`; `shop.sh shop-waits` |
| Somebody enters many domains of others, only to keep them out | A domain that nobody has proven goes to whoever proves it. The record has the last word | `TestTakenBack` |
| A program in one project reaches that of another, such as a Redis without a password | A program in the kernel looks at who asks and who listens, by their control groups, and drops what is for another project. Two ways round it are closed: coming from the port of a connection that was just closed, for which the kernel first names nobody, and coming to meet a connection that a program is just opening | `TestNeighbours` in the kernel of both systems; `share.sh share-apart`, `process-attacks`, `container-attacks` |
| A project reaches the host's own network, or what a cloud provider tells a server about itself, often with keys | Both are closed to customers' projects, but for addresses that the host opens. Whoever resolves names there answers on port 53 alone | `TestInsideRules`; `share.sh share-apart` |
| A project guesses passwords on other people's servers | It makes ten connections a minute to where others sign in | `TestInsideRules`; `share.sh share-apart` |
| Somebody reports a competitor, and their site is gone | A person decides, always. The customer hears why, and to whom they write if it is wrong. The page shows how many earlier reports there were, and how many of them ended with a suspension | `TestReport` |
| The page for reports sends emails to strangers, with words that somebody chose | The email has the report's number, and nothing that was entered. The full text is only on the page, for whoever wrote it | `TestReport`; `shop.sh shop-reports` |
| A flood of reports hides the one that matters, or fills the staff's mailbox or the disk | Twenty at once from a network, then one in three minutes, and a bound for all together. After three emails in a short time, the next one is about all that came since. What can do the most harm is on top | `TestFloods`, `TestOrderAndForgetting`; `shop.sh shop-reports` |
| A click in the list of reports opens the harmful page, with the staff's session | Reported addresses are text, and no links. The email to the staff does not have them, which also gets it past filters | `Reports.test.tsx` |
| The customer learns who reported them | No letter and no page of theirs says it. A project's backup, which they can read, does not even have that there was a report | `TestReport`, `TestProjectConfigurationHasEveryTable` |
| A report is about the wrong project, and that one is suspended | The closest match only: whoever has the site, and not whoever has the domain above it. If there are several, the staff have to choose | `TestWhose`, `Reports.test.tsx` |
| Whoever reported is told that something is suspended which is not | Only those reports get the same answer in one step whose projects all stand still | `TestOthers` |
| Somebody with a session for a minute takes all that is kept about a person, or deletes their account | Both need a passkey used within the last ten minutes. Deleting also needs the address typed, and is told by email | `TestDeleteAccount`, `TestEveryMethodHasARule` |
| Somebody opens an account with another's address, and gets what is kept about them | An address counts only once they have opened a link that went there | `TestMyData` |
| What somebody takes along has passwords or secrets of others in it | It has what the panel shows them, and that has none. What the database keeps sealed is searched for in a test | `TestAlong` |
| Half of an archive is taken for all, and the rest is deleted | An archive that breaks off does not open, also if that shows only at its very end | `TestDownloadAll` |
| Somebody leaves to get rid of what they owe | Bills, products and orders have to be settled first. Bills stay | `TestInTheWay` |
| Something about a person is forgotten when they want to see it | A test follows the database's foreign keys, and fails for a new table that is neither in the file nor has a reason why not | `TestMyDataHasEveryTable` |

## What others hear

- **Nobody is asked about the people who order.** The payment service judges each payment, as it does anyway. The list of addresses for a day comes with Innkeeper.
- **Whoever reported** hears the decision, and nothing about the customer.
- **The customer** hears what happened, and not who said it.

## Known gaps (accepted for now)

- **Nobody from outside has tried to break out of a project yet.** All that keeps projects apart was tested by those who built it. Somebody else has to try before `v0.3.0`.
- **Whoever does nothing strange gets in.** A patient thief with a card from the right country, an ordinary address and a harmless domain has a small server for some hours. What they can do with it is bounded as above.
- **False pages are found by what they look like.** One that is only shown to visitors from a certain country, or after a click in an email, is found by those who report it.
- **Unix sockets in the abstract namespace** are not covered by the program in the kernel. Few programs listen there.
- **Programs that the staff start by hand** over SSH are closed to projects, and so is what is forwarded there. That is on purpose, and can surprise.
- **What is in the project's own files about people**, such as the customers of a shop, is the customer's to look after. Innkeeper does not know it.
- **Old backups** have what was deleted since, until they are too old.
- **The audit log keeps names in what was written before**, such as an invitation to an address. It cannot be changed, as each entry seals the one before.
- **The usual texts were not read by a lawyer**: the page for reports, the letters, and what the guides say about the laws of the EU and the USA.
