# Threat note: programs of others

**Date**: 2026-12-28. **Covers**: keys for programs, the paths below `/api/v1`, the list of what happened, and webhooks ([ADR-0057](../adr/0057-for-other-programs.md)).

A key is a password that people put into other programs. Sooner or later one of them lies in a repository, a log or a ticket. No passkey stands behind it. So the question is not whether a key gets lost, but **what somebody can do with it then**, and how soon the owners see it.

Webhooks turn it round: here the control plane calls addresses that somebody chose. It stands beside services that trust whoever reaches them.

## A key gets lost

| Threat | Mitigation | Test |
|---|---|---|
| Whoever finds it can do everything | It can do what is ticked, by area and level, and nothing is ticked at first. The page says what *All* means before one ticks it | `TestPrograms`: each method that programs can call, with a key that has nothing, too little, or another area; `programs.sh programs-host` |
| It destroys for good | With *All*, it can remove projects. But a last backup is made first, and all backups stay for 30 days: only people can have it otherwise | `TestBackupsStay` |
| It opens what nobody thought of | A method is closed to programs unless its contract says otherwise. Never open: the staff, roles, settings, passwords, files, terminals, backups' contents, AI, and programs themselves | `TestPrograms` calls all others with a key that has everything |
| It makes itself another key | No key can call the service for programs | `TestPrograms`; `programs.sh programs-host` |
| Nobody notices | All owners get an email when a key is made, with what it can do. The page shows when it was used last and from where. The audit log has the program's name | `TestCreate`, `TestList`; browser test |
| It is good for ever | A year, unless somebody chooses otherwise. Two emails before. Keys that nobody uses are marked | `TestToldOfEnds` |
| It is used from the thief's machine | If somebody has said from where it works, it does nothing elsewhere | `TestKeyAtTheDoor` |
| The host's database gets out | It has a key's SHA-256, and a key is 256 bits of chance. Answers that are kept for a day are sealed | `TestOnce`; `programs.sh programs-attacks` looks for the key in a dump and in the journal |
| It stands in logs along the way | It counts in the header only, and never in an address | `TestPaths`; `programs.sh programs-attacks` |
| It goes to a language model in a question | It begins with `ikp_`, and what begins so is taken out | `TestSecrets` |
| Whoever set it up leaves with it | The program goes on, but the page marks each key that somebody made who is gone | `TestList` |

## Somebody else's things

| Threat | Mitigation | Test |
|---|---|---|
| A customer's program reaches another customer | The same check as for people decides whose a project is. What is ticked only takes away from that | `TestPrograms`, as `TestStrangers` does it with people; `TestPaths` |
| One for a single project reaches the customer's others, or their bills | It has that project and nothing else | `TestPrograms`; `programs.sh programs-project` |
| A project is moved to somebody else, and the key goes along | A program for a project that is not its owner's any more can do nothing | `TestProgramsList`, `TestList` |
| Customers' programs are a way in that the host did not want | One switch turns all of them off. The host can stop each, and only the host lets it go on then | `TestKeysOfOne` |
| A path gets round what the method checks | A path is only another way to write a call of the method. What stands in the path and in the body has to be the same | `TestEveryPath`, `TestPaths` |
| The page of somebody else calls with the browser's cookie | No cookie counts below `/api/v1`. Calls from other sites' pages are refused | `TestPaths`; `programs.sh programs-attacks` |
| Too many calls | 200 at once, and then 20 a second for each program. Wrong keys count as strangers' calls. A request has 4 MB at most | `TestKeyAtTheDoor`; `programs.sh programs-attacks` |

## We call somebody

| Threat | Mitigation | Test |
|---|---|---|
| An address leads into the host's network, or to the server's own services | Only public addresses, unless an owner has allowed a private network for that webhook. This server itself only at port 443, where every visitor comes. It is looked at when we connect, so a name that changes does not help | `TestReach` with 39 addresses, `TestNotReached`; browser test |
| It leads to where a cloud tells the server its keys | Never, whatever is allowed | `TestReach` |
| An answer sends us there | We go nowhere an answer sends us | `TestAnswers` |
| A proxy in the environment connects for us, unseen | The sender uses none | by its construction |
| Customers' data goes to an address that somebody mistyped | There are IDs in it, and nothing of people | `TestSends`; `programs.sh programs-host` |
| Somebody says to the program that they are Innkeeper | Each call is signed, with its time. The guide and the example say to look at both | `TestSends`, `TestReceiverExample`; `programs.sh programs-attacks` |
| The secret gets out of the database | It is sealed | `TestSends`; `programs.sh programs-attacks` |
| An address with a secret in it stands in the audit log or in an email | Only the machine's name stands there | `TestHooksList`, `TestTriesAgain` |
| A dead or slow address holds up the others, or the control plane | Each has a sender of its own, 15 seconds for a try, and one try at a time while it fails. After five days we stop | `TestTriesAgain`, `TestAnswers` |
| An answer without an end fills the memory | We read 1 KB of it | `TestAnswers` |

## Known gaps (accepted for now)

- **A program with *All* for projects can remove all of them**, and nobody is asked. That is what somebody ticked. If there is no place for backups, nothing brings them back then.
- **What a program knows, it can pass on.** We do not see what it does with it. If it is a firm's, the host needs a contract with them, as with any other.
- **Who may see webhooks sees their addresses**, also where the address is the secret, as with some services. Only owners do.
- **An owner can have us call a machine in the private network.** That is what the tick is for. It is a `POST` with IDs, with a certificate that has to be good.
- **The list of what happened tells a program of all customers' IDs**, also if it may see no customers. They say nothing by themselves.
