# Threat note: several sellers

**Date**: 2026-12-29. **Covers**: several firms that sell on one server, resellers who sell here, their programs, and customers who go from one to the other ([ADR-0069](../adr/0069-several-sellers.md)). What resellers can do besides is in [a note of its own](threat-note-resellers.md).

Until now, there was one seller. Whatever is about money was the host's, and nobody had to ask whose. Now there can be many: firms of the host, and resellers, each with bills, books, taxes, and a key at Stripe. Three things can go wrong:

- **Something forgets to ask whose it is**, and takes the first one. The code compiles, and is right on every server with one firm. So we look for this with machines, and not with care.
- **Two firms get mixed up**: a number, a name or a bank account of one on the bill of the other. No tax office takes that.
- **Somebody reads what another one earns.** The host and a reseller are each other's supplier and customer, and both want the same people.

**We take each reseller for a stranger who wants to know what the host and the other resellers sell**, and the host's staff for people who are curious.

## Something forgets whose it is

| Threat | Mitigation | Test |
|---|---|---|
| A query sums over all firms, or finds something of another one | Each that is about money names the firm, or one thing that belongs to it. A test reads all queries, and all calls of them. Each exception has a reason beside it | `internal/sellers/forgotten_test.go` |
| Code asks for *the* seller, and gets the first | There is no such function any more. Whoever needs one says of what | it does not compile |
| A job that runs each hour does it for one firm, or does it for all with the rules of one | It goes through all firms, each with its own days, language and rules. One that fails does not keep the others waiting | `TestTwoFirms`, `TestResellerIsStopped` |
| Two firms get in each other's way, somewhere where nobody looks | Two firms live side by side through five months, and each has to read the same on every page and in every letter as when it is alone. One of them is a reseller's in the last round | `TestTwoFirms` |
| The database gets something that belongs to two | It refuses it: a product of one firm for a customer of another, a payment of one for a bill of another, a reseller's firm at somebody else's brand | `internal/sellers`, the migrations' triggers |

## Reading what others earn

| Threat | Mitigation | Test |
|---|---|---|
| A reseller reads or changes what the host or another reseller sells | Before a method runs, one check finds out which firm a request is about, by all that it names. A reseller has theirs, and no other exists for them | `TestResellerSells` calls every method about money, as four people; `resellers.sh reseller-sells` on an installed server |
| The host reads what a reseller sells | The same check: a role on the staff is good for the firms of the host alone. The answer says that it is between others | `TestHostSeesNoSales`; `reseller-sells` as the owner of the host |
| It leaks some other way: the audit log, webhooks, programs, a ticket's side, a list of customers | The log says who did what kind of thing, for whom, and keeps the rest back. What happened is marked with its firm. Beside a ticket, bills are only for whoever wrote them | `TestHostSeesNoSales`, `TestWhatResellersHear`; browser test |
| A request names things of two firms, so that the check looks at one and the method uses the other | Whatever a request names has to be of one firm, or nothing happens | `TestSalesOfAFirm`, `TestResellerSells` mixes things of two |
| A page in the browser shows one firm what it has read of another | Whatever is shown for a firm asks for that one and keeps its answers apart. Who somebody works for comes from the frame of the console, and is not read anew inside | `Firms.test.tsx`, `ResellersSell.test.tsx` |
| Members of a reseller, who look after websites, read what customers pay | Money is for the reseller's owners | `TestResellerSells`; `ResellersSell.test.tsx` |
| A firm's key at Stripe is used for another, or read | Each is sealed with the ID of its own row, and no method returns it. One account at Stripe belongs to one firm | `TestOneAccountForEachFirm`; `reseller-sells` |

## The wrong name on a bill

| Threat | Mitigation | Test |
|---|---|---|
| A bill has the number, name or bank account of another firm | All of it is taken from the firm to which the bill belongs. Each has its own row of numbers | `TestTwoFirms` with the same numbers in both; browser test |
| A customer has gone to another firm, and something happens to an old bill | It stays with the firm that wrote it: the credit note, the email with it, the money that a bank takes back, and the warning of a bank. What the new one sells is not touched | `TestFromFirmToFirm` |
| Somebody pays the wrong one | Each bill has the account of its own firm. Money that came to one firm cannot be booked for somebody who only has to do with another | `TestFromFirmToFirm`, `TestTwoFirms` |
| Somebody cancels or withdraws at the address of the wrong firm, and believes that it is done | It is written down there, nothing ends, and that firm's people hear that they do not know them | `TestWithdrawAtTheOtherFirm` |

## A reseller who sells

| Threat | Mitigation | Test |
|---|---|---|
| They sell what they do not have, and customers pay for nothing | What is sold counts at once as if it were made. A shop offers nothing for which there is no room, and says no again when somebody orders | `TestResellerHasRoom`; browser test |
| They sell on after the host has stopped them | The shop is closed, and what could sell something asks once more before it does. Orders that wait can only be refused, and the money goes back | `TestResellerIsStopped` |
| The host stops them, and customers who have paid lose their websites | Stopping ends nothing that runs. Bills, payments and reminders of what is sold go on | `TestResellerIsStopped`, `TestStoppedReseller` |
| They suspend the host's customers for bills of their own | A bill reaches only the projects of its own customers, and only as long as the reseller looks after these | `TestTakeOver` |
| New sites of their customers are at the host's domain, or at one that is somebody else's | Theirs are below a domain of their own, or at `sslip.io`. It has to lead here before it is taken. Nobody else may have it, or what is above it | `TestNewSitesOfAReseller` |
| Somebody makes the reseller a seller without their knowing, and the law holds them to it | Only an owner of theirs can begin it, with a passkey. The host cannot | `TestBeginToSell`; `reseller-sells` |

## Taking customers over

| Threat | Mitigation | Test |
|---|---|---|
| The host takes customers away, contracts and all, with one click too many | Whoever has a contract stays, unless the staff tick that it ends. That takes a passkey, and is in the audit log | `TestTakeOver`; browser test |
| Papers appear in the name of a reseller who knows nothing of it | None are written. The contract ends, and money that is open stays between the two | `TestTakeOver` |
| Websites go down, as the reseller's bill is not paid, or as the contract is over | They go on, with the limits that they have, for as long as the host wants | `TestTakeOver` looks for 45 days |
| Books are gone, and the tax office asks | The firm and its books stay, and its owners read them, also once they are no reseller. Whoever has books cannot be removed | `TestFormerReseller`, `TestFormerCustomer` |

## Programs of a reseller

| Threat | Mitigation | Test |
|---|---|---|
| A key reaches what the reseller cannot | To the check, the program is an owner of the reseller, and what is ticked comes on top. One place says who works for a reseller, people and programs | `TestProgramsOfResellers`, `TestProgramsThatSell`; `resellers.sh reseller-key` |
| A call that names nobody answers for everybody | What can say whose it is, is filled in with the reseller. What cannot is refused. **Our first version forgot the second half**, and showed the sites of all customers: the test found it before anybody else | `TestProgramsOfResellers` calls each method without a name |
| Somebody breaks into the reseller's WHMCS, and has the key | It makes and ends what it has sold there, and nothing else, and no more than the reseller may have. What it ends has a last backup, if there is a place for backups. The host can stop it, and whomever it let in is out | `TestSoldByAReseller`; browser test |
| The reseller goes, and a key of theirs still works | Their programs and webhooks go with them, and do not come back. A customer who goes is out of them at once | `TestProgramOfAStoppedReseller`, `TestSoldByAReseller` |
| A webhook reaches into the host's network | Only the host can allow that, for its own | `TestWhatResellersHear` |

## Known gaps (accepted for now)

- **Whoever has the server has all of it.** The host's database holds the names, bills and sealed keys of its resellers, and the host has the key to open them. The console keeps this from the staff, and not from somebody with root. The [guide](../admin/resellers-who-sell.md) says so to both.
- **The host reads the number of an unpaid bill** for which a website stands still, and the name of the product where a place came with one. Without the first, nobody could say why a site is down.
- **There is no role for one firm alone.** Staff with *Billing* see all firms of the host.
- **A reseller can bill anything they like.** Innkeeper does not look at their prices, their terms, or whether there is a firm of that name. A customer who is cheated has a contract with somebody whom the host knows, and that is why the host should.
- **Two at once can go a little too far**: if two customers of a reseller take a larger plan in the same second, they may together have more disk space than the host said. The next one is refused.
- **What a customer has paid for a time to come** is not given back when the host takes them over. Innkeeper tells them, and the two have to see to it.
