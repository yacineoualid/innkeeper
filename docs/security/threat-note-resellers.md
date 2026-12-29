# Threat note: resellers

**Date**: 2026-12-29. **Covers**: customers who have customers, what they may have, their name, their tickets, what they buy, and being stopped ([ADR-0068](../adr/0068-resellers.md)). Resellers who sell to their customers here, and their programs, are in [several sellers](threat-note-several-sellers.md).

Until now, there were two kinds of people: the staff, who may touch everything, and customers, who may touch what is theirs. A reseller stands between them, and does with some customers what the staff do with all. So the danger is a method that was written for the staff, opened for resellers, and forgets to ask **whose**. The second danger is somebody who buys this in the shop in order to have many accounts at once.

**We take a reseller for a stranger who has paid.** The host may know them well, but the shop sells to everybody.

## Reaching what is not theirs

| Threat | Mitigation | Test |
|---|---|---|
| A reseller opens a customer, project, plan, brand or ticket of the host, or of another reseller | One check, before any method runs: it finds out whose the thing is that a call names. For anybody else, it does not exist | `TestResellers` calls every method as three people of a reseller, with things of everybody else; `resellers.sh reseller-attacks` on an installed server |
| A method for the staff is opened by mistake | It is closed to resellers unless the contract says otherwise. Whatever says nothing of whose it is about stays with the staff | `TestResellers` with all methods; the contract's tests in `internal/auth` |
| A call names two things, one of theirs and one of somebody else | Each has to be theirs | `TestResellers`; `reseller-attacks` moves a project to a stranger's customer |
| A list shows more than it should | A list for a reseller names them, and the query asks for theirs. Without the name, it is refused | `TestResellers` looks for others in what each list says; `TestListOfReseller` |
| A reseller gives themselves more: a larger plan, places, a new date | In what is their own, they are a customer like any other. Plans for resellers are the staff's | `TestResellers`; `reseller-attacks` |
| Their customer reaches the reseller, or other customers of theirs | A customer's role is worth nothing there | `TestCustomersOfAReseller`; `reseller-attacks` |
| A customer goes to somebody else, and the old reseller still gets in | Whose somebody is, is looked up with each call. What they wrote for themselves about tickets does not go along | `TestGoesToSomebodyElse`, `TestCustomerGoes`, `TestResellerLooks` |

## What is the host's comes through

| Threat | Mitigation | Test |
|---|---|---|
| A reseller's customer reads who the host is | Pages and emails have the name of the reseller's brand, as with [several names](threat-note-brands.md) | browser test; `brands.sh brand-pages` and `brand-emails` with the reseller's customer |
| They read the host's terms, or leave a card for its bills | The host sells them nothing. If their reseller sells here, that is what they see, and otherwise nobody there has the rights for it, whatever their role. Whoever was the host's customer before still reads old bills | `TestWhatTheHostSells`; `reseller-attacks` |
| They cancel or withdraw at the address of a reseller who sells nothing here, and believe that the reseller knows | These pages take nothing there, and nothing links to them | `TestNothingIsSoldAtAReseller`; browser test |
| A reseller sees servers, or the host's plans | The largest project has numbers, and not the name of the host's plan. Lists for resellers leave servers out | `TestReadReseller`, `TestListOfReseller` |
| Their customer hears how much a reseller has, and that it is used up | The answer says only that there is no room at the moment, and whom to ask | `TestPlacesOfResellers` |
| What a customer writes about their reseller goes to the host, or the other way round | A ticket belongs to whoever looks after the customer. *Pass it on* makes another one, of which the customer hears nothing | `TestTicketsOfAReseller`, `TestPassOn`; browser test |

## Using it to harm

| Threat | Mitigation | Test |
|---|---|---|
| Somebody buys it with a stolen card, and has a hundred accounts for spam | Whoever is new stays small, and so does everybody below them: less mail, less of the processor. Strangers' orders are looked at as before | `TestNewReseller`, `TestResellerNeverPays` |
| The bank says that the card was stolen, and the accounts below go on | All below a new reseller is suspended with them | `TestStolenCardOfReseller` |
| Somebody orders with a bank transfer, and uses it before the money is there | A stranger is a reseller only once it is | `TestResellerByTransfer` |
| A name of their own looks like a bank | It is refused if it is like one on a list of names that are often imitated. What is not on that list gets through: see [known gaps](#known-gaps-accepted-for-now) | `TestBrandOfAReseller`, and `TestInText` in `internal/imitated` |
| They take the name of somebody else's domain for their panel | It has to lead to this server first, and no customer can have it as a site | `TestBrandOfAReseller`; the browser test tries before it leads here |
| They send emails through the host's relay in the name of anybody | Only from the domain of their panel's address, or above it, and never above what one can register | `TestSenderOfAReseller` |
| A relay of their own is an address inside the host's network, and the answers tell what is there | It has to be on the internet. The address is looked at when the connection is made, and not only when it is entered | `TestSenderOfAReseller` |
| They fill the server | How many projects, how much disk space together, and how large one can be. What a new plan or project would need is counted under a lock | `TestRoomOfResellers`, `TestPromisingMore`, `TestPlansOfResellers` |
| They write to strangers, with invitations | 20 open and 50 a day for each customer, and only so many new customers within an hour | `TestInvitationLimits`, `TestCustomersOfReseller` |

## Being stopped

| Threat | Mitigation | Test |
|---|---|---|
| A reseller who does not pay goes on through a page that somebody forgot | While stopped, only what reads is left, and answering tickets. All other methods are refused in one place | `TestStoppedReseller` calls all of them; `resellers.sh reseller-held` |
| Their customers make new projects meanwhile | They make nothing new either. What is there goes on | `TestNothingNew` |
| One click of the staff takes a hundred websites off by mistake | It is a click of its own, says how many websites of how many customers it stops, and one click takes it back | `TestSuspendBelow`; browser test |
| A reseller lets go on what the host suspended | Each reason is taken away by whoever gave it | `TestSuspendingFromTwoSides`, `TestStopReseller` |

## Known gaps (accepted for now)

- **Whoever gets into a reseller's account has all of their customers**: files, databases, mail. It is so with the staff's accounts as well, and there the same helps: passkeys, a fresh touch before what is sensitive, and the audit log.
- **A reseller reads what their customers have.** That is what looking after them means. A customer sees who looked at their panel, and when.
- **Memory and processors have no sum for one reseller.** Fifty projects that are allowed two processors each can want a hundred at once. The kernel shares them out fairly by project, and not by reseller.
- **The list of names that are often imitated is short**, and knows no local bank. Look at the names of new resellers under **Brands**.
- **At the address of a reseller who does not [sell here](../admin/resellers-who-sell.md), there is no imprint of theirs.** Many countries want one. They link it on their own website.
- **The host cannot be hidden from a reseller**, and only as far as [with every brand](../admin/brands.md#what-it-does-not-hide) from their customers.
