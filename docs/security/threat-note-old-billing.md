# Threat note: the database of a WHMCS

**Date**: 2026-12-30. **Covers**: a dump of a WHMCS database that a host uploads, what Innkeeper reads and keeps of it, what it says about the money, and WHMCS's own word ([ADR-0070](../adr/0070-reading-whmcs.md)). It is a try: nothing is moved yet.

No other file that comes to Innkeeper has so much in it: the names, addresses and bills of all of a host's clients, hashes of their passwords, and keys to the host's payment service. And every one of those clients could write into it, with an order, a ticket or a company's name. So three things can go wrong:

- **The dump does something to the server** on which it is read.
- **What is in it gets to somebody** whom it is not for.
- **The sums are wrong, and somebody believes them.** On the day of the move, clients would then pay too much, or nothing.

**We take each client in that database for an attacker** who knows that it will be read here, and the host's staff for honest people who are in a hurry.

## A dump that wants to do harm

| Threat | Mitigation | Test |
|---|---|---|
| It has commands for the database, or for the program that loads it | Nothing of it is run. Our own reader takes it apart, and knows two statements: how a table is made, and which rows are in it | `TestReadDumpOddities`, `TestReadDump` |
| It is damaged on purpose, so that the reader falls over | Tests cut and damage dumps by chance: there is an error, or a book, and never a crash. Another process does the reading, and the panel goes on whatever becomes of it | `TestDamaged`, `TestDamagedBook`, `TestReadApart` |
| A small file unpacks to more than anybody can keep, or takes for ever | There are limits for a value, a row, the number of rows, what all of it takes, and 64 GB unpacked. The process has 2 GB of memory and 20 minutes of processor time, and cannot write a file | `TestTooMuch`; browser test, with 10 MB that unpack to 1.2 GB |
| It fills the disk while it comes | 4 GB at most, one for each firm, and only from owners and *Billing*. An upload with which nobody goes on is deleted after a day | `TestUpload` |
| A client's name is a script, or a formula for a spreadsheet | The page writes it as a text. In the table for a spreadsheet, whatever could be a formula has a mark before it | `TestTry` |
| A client calls themselves like another one, or takes their email address, to get what is theirs here | It is a proposal, and nothing is moved. The page says why it takes them for somebody. Two clients with one address, or two customers, are a question for a person | `TestWhatBecomes` |

## What is in it gets out

| Threat | Mitigation | Test |
|---|---|---|
| Passwords, cards, keys and tickets are kept | The command in the guide takes only the tables that are needed. If somebody uploads all of them, a list of tables and columns in the code says what is read, and all else is skipped while reading. No text of a ticket, no custom field and no note is on that list | `TestNothingSecret`; `oldbilling.sh old-forgotten` looks into the database and the journal of an installed server |
| The dump stays somewhere | It is only for the control plane to read, and is deleted as soon as it was read, whether that went well or not. One that belongs to nothing is deleted within the hour | `TestUpload`; `old-forgotten` |
| What was read stays for years | It goes 90 days after somebody used it last, or at once | `TestUpload` |
| Somebody else reads it | It is about money, so the rules for the sales hold: owners and *Billing* of the host, and auditors may look. *Support* cannot, and no reseller, no customer and no program. The upload and the table for a spreadsheet take a passkey, and are in the audit log | `TestStrangers`, `TestResellerSells`, `TestProgramsThatSell` know each method |
| One firm of the host reads what another one uploaded | Each has its own | `internal/sellers/forgotten_test.go` |

## The key for WHMCS

| Threat | Mitigation | Test |
|---|---|---|
| The key can do more than is needed, and is stolen | The guide has a role made that may do nothing but `GetClientsDetails`. Innkeeper cannot see whether that was done | |
| It lies here for ever | It is sealed, with the firm's ID. It is deleted as soon as all clients were asked for, or something goes wrong, or somebody stops it. No method returns it | `TestOwnWord`, `TestOwnWordStops`; `old-forgotten` |
| Somebody changes the address, and gets the key | It is not kept for another time: whoever writes an address writes the key as well. Where an answer leads somewhere else, Innkeeper does not follow | `TestOwnWordStops` |
| Somebody has Innkeeper knock at machines in the host's own network, or at the server itself | Only with the passkey of an owner or *Billing*. Each address is looked at when the connection is made, as for webhooks. A private one has to be ticked, and this server is never asked, but for the sites on it | `TestOwnWordStops`; `internal/inside` |
| Whoever answers sends a lot, or something strange | At most 1 MB is read, and of that a few fields. What it says as an error is shortened, and shown as a text | `TestAsk` |
| The address of WHMCS, which names the host, and its clients' numbers get to us | Nothing is sent to anybody but the host's own WHMCS, which hears the name Innkeeper and no version | `TestAsk` |

## Sums that are wrong

| Threat | Mitigation | Test |
|---|---|---|
| Innkeeper has misunderstood how WHMCS reckons | It works out the bills of the last twelve months anew. If less than 95 of 100 come out to the cent, it says nothing about the coming year. What does not agree is listed | `TestSums`, with 21 made-up hosts (and once with 168); `TestWhatWeDoNotUnderstand` |
| A table, a column or a word is unknown, and is taken for the most likely | It is named, and there is no sum that would need it | `TestWhatWeDoNotUnderstand` |
| Both sums come from the same mistake | WHMCS can be asked itself. And our own side of the coming year is worked out by the code that writes our bills, which has nothing to do with the reader | `TestOwnWord`, `TestForesee` |
| A difference is there, and nobody sees it, as others make up for it | Each client has their own difference, and each reason has its own sum. They add up to the cent | `TestBothSums`, `TestWhyTheyDiffer` |

## Known gaps (accepted for now)

- **We have never seen a real database of WHMCS.** All of the above was tried with hosts that we made up from the public documentation. [The host](../admin/leaving-whmcs.md) sees on the page how far it can be believed, and the first real one needs a careful look.
- **The process that reads is no cage.** It has limits, and no address of the database, but it belongs to the same user as the control plane. A mistake in the reader that lets somebody run a program would be as bad as one in the panel. It is written in Go, which rules out most of those.
- **What stands on bills is kept as text**: of open ones always, and of all since the [last database](../adr/0071-leaving-whmcs.md) was sent. Whoever wrote something there that is nobody's business has it here as well. A customer reads only what stands on their own bills, and only once they are here.
- **What was read is in the backups of the control plane** as well, as long as these are kept. Its names and addresses are not sealed there, as those of all other customers are not.
- **Whoever uploads a dump may do more than look.** Owners and *Billing* get to see all clients of the old system, also if WHMCS did not let them.
- **The guide's role cannot be enforced.** A host who enters a key with all rights gets the same answers, and Innkeeper does not notice.
