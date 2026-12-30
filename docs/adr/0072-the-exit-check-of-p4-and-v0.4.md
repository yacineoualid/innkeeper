# 0072. The exit check of P4, and v0.4

- **Status**: Proposed (accepted with its merge). The questions are decided as recommended, as the owner said for all of P4 on 2026-12-28
- **Date**: 2026-12-30

## Context

The fourteenth and last slice of the [P4 plan](../p4-plan.md#14-the-exit-check-and-v04-m). By now, everything is there that a host needs who comes from cPanel and WHMCS. Each part has its checks: a [made-up old server](0063-from-a-running-server.md) with two accounts, and the [database of a made-up WHMCS](0070-reading-whmcs.md) with 80 clients. But nobody has gone the whole way yet:

- **The two halves have never been of one host.** The accounts on that server are not those of the clients in that database.
- **Two accounts are not two hundred.** With two, nobody sees what takes too long, what runs out, and what a person has to click a hundred times.
- **What comes after was tried with one host only.** A test has the code that writes our bills do so for a year after the move, and compares it with what the try has said. That host has twenty clients, who all pay on time, and one way of reckoning.

P4 is done when this is true ([development plan](../02-development-plan.md)):

> 200 real cPanel accounts from volunteer hosts move with over 99% passing the automated comparison; one real WHMCS database (with permission) reconciles to the cent.

We cannot do that ourselves. We may not run either program, and the data of hosts never comes to us ([D2](../p4-plan.md#decisions)). What we can do is to go the way before them, as far as it goes with what we have made up, and to make it easy for them to tell us how it went.

## Decision

### One guide for the whole way

1. **A new guide, *Move your business here*, puts the others in order**, with a timetable: a month before, a week before, the nights in which the accounts move, the day on which WHMCS stops, and the weeks after. It says what has to be ready before each, how one goes back, and when that is no longer possible. All else stays in the guides that are there.

### One made-up host, with both halves

2. **The clients in the database have the accounts on the server**: the same user names, domains and packages. `test/whmcs` makes up the clients and what they have, with fourteen months of bills, and `test/cpmove` gives each service its account.
3. **200 accounts, of all kinds** (Q1): with further domains, parked ones and subdomains; mail with forwards and an address for all else; databases; jobs; FTP; versions of PHP that we do not have; accounts that are suspended. Five of them are resellers with customers of their own, whom WHMCS does not know.
4. **Some of it is wrong on purpose**, and the check knows what: a domain that is here already, a site that only works on the old server, a client who has an account that nobody finds. Innkeeper has to find these, and no others.

### The check

5. **It does what the guide says**, in a browser, on Ubuntu 24.04 and AlmaLinux 9, and says how long each part took (`make move-check`). It changes when the guide does, as with [P1](0030-the-exit-check-and-the-first-release.md), [P2](0043-the-exit-check-of-p2-and-v0.2.md) and [P3](0058-the-numbers-the-exit-check-of-p3-and-v0.3.md).
6. **In the end, this has to be true**:
   - each account is here, or the list says why not;
   - over 99 of 100 sites pass the comparison, but for those that are wrong on purpose;
   - each site answers here, and by way of the old server as well;
   - each mailbox has as many messages as there;
   - each client who can come is here, and owes and has what WHMCS says, to the cent;
   - on the old server, no file and no database is different.

### The year after

7. **The test of the year after the move gets many hosts** (Q2), each with rules of its own: when bills are written, how taxes are rounded, what is taxed. Their clients pay on time, late or never. Innkeeper bills them day by day for twelve months, by the same runs as on a server. Whoever pays has to get what WHMCS would have written, to the cent, but for the differences that the try has named. Nobody is billed twice for a day, and after each month the ledger has to add up.

### What hosts tell us

8. **A report without names of how it went** (Q3). On the page of an old server, and on that of a WHMCS, the host can save a short text: how many accounts there were, how many are the same, different or worse, what was said about them and how often, how long it took, and for WHMCS, which tests came out and by how much the sums differ. It has no name, no domain, no address, no amount of anybody and no text of theirs. The host reads it and sends it, or does not. Nothing goes out by itself.

### v0.4

9. **Until volunteer hosts have moved with it, it is `v0.4.0-alpha.N`** (Q4). What `v0.4.0` waits for stands in one list in [the status](../STATUS.md), as for `v0.3.0`: 200 accounts of real hosts, one real database, and the lawyer's question about the two licences.
10. **`v0.3.0` comes first.** Whoever moves customers here needs what the beta promises.

## Questions for the owner (decided as recommended, 2026-12-30)

| | Question | Options | Recommended |
|---|---|---|---|
| Q1 | **How many accounts does the check move each time?** | (a) 200. (b) 20, and 200 before a release. | **(a)**, as long as it stays below an hour and a half. What breaks with 200 and not with 20 is just what we want to know, and a check that runs before releases only is broken when it is needed. |
| Q2 | **How does a year go by?** | (a) In a Go test, with the code that writes the bills, and a time that the test sets. (b) On a server, with its clock changed. | **(a)**. We do not change clocks of servers: certificates, sessions and backups would all go wrong, and we would test that. |
| Q3 | **How do we hear how it went?** | (a) A report without names, which the host reads and sends. (b) Innkeeper sends it by itself, if the host agrees. (c) We ask. | **(a)**, as with [the form of their archives](0059-what-is-in-real-archives.md). With (c), we would hear "it went well", and learn nothing. |
| Q4 | **What is `v0.4`?** | (a) An alpha until hosts have moved with it, and then a beta. (b) A beta at once. | **(a)**. We have never seen a real cPanel or a real WHMCS. |

## How

- **`internal/migrate/hosttest`** makes up the host from a day and a number of accounts, always the same one. `test/whmcs mover` writes its database and prints what the check has to find, and `serve-mover` answers for its WHMCS. The domains end with `.iktest`, so nobody asks the real internet for them.
- **`test/cpmove host`** plants the server of the same host. `source.sh` gets the actions to start it, and to look at all accounts at once, as 200 calls over SSH would take longer than the move.
- **`web/e2e/tests/moving.spec.ts`** is the check, and a job of the server checks of its own, with 4 processors and 12 GB.
- **`internal/oldbilling`** gets the test of the year, with `internal/billing` as it runs on a server.
- **The report**: `OldServerService.SaveOldServerReport` and `OldBillingService.SaveOldBillingReport`. A test makes up a host in which each name is a word that nothing else has, and looks for all of them in the report, as for [the form](0059-what-is-in-real-archives.md).

## Pull requests

1. This design.
2. The year after the move.
3. *(added while building)* What two hundred accounts showed: accounts that the server has not made yet, and suspended ones.
4. A host with both halves, and the check on both systems.
5. The report without names.
6. The guide, and what `v0.4` is: alpha and beta, the status, the plans.

## Not in this slice

- **A real cPanel or WHMCS**, and accounts or databases of real hosts. Those stay with the hosts.
- **Several old servers at once.** One after the other works, as they do not know of each other.

## Consequences

- The checks on GitHub get two more machines, for about an hour each.
- What is slow with 200 accounts, we will know now, and have to mend it.
- P4 is built with this, and not done: what is left is for the volunteers, and for the owner who has to find them.

## Alternatives considered

- **Taking more accounts into the check of P2**, which has 200 projects already. It is about neighbours who behave badly, and its projects are made here. Both would get slower, and a failure harder to understand.
- **Recording a real host's archives with all names replaced.** What is a name, a secret or a habit, only the host knows. One mistake, and the data of people is in a public repository for ever.
