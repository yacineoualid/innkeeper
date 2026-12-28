# 0059. What is in real archives

- **Status**: Proposed (accepted with its merge). The owner took the recommendations of Q1 to Q4 on 2026-12-28
- **Date**: 2026-12-28

## Context

The first slice of the [P4 plan](../p4-plan.md#1-what-is-in-real-archives-m). To move accounts from cPanel and clients from WHMCS, we have to know in which form both write their data. cPanel [says which files are in an archive](https://docs.cpanel.net/knowledge-base/backup/backup-tarball-contents/), and not what is in them. Our reader ([ADR-0018](0018-cpanel-account-archives.md)) knows them from assumptions, eight of which are listed there. We [must not install either program](../p4-plan.md#we-must-not-use-cpanel-or-whmcs-to-build-this) to look, and do not want the data of strangers.

So the reader goes to the archives, and not the archives to us ([D2](../p4-plan.md#decisions)). A host runs it on their own server, and sends a report of the **form**. The difficulty is in one sentence: *what we do not know yet is what we want to hear of, and what we do not know could be somebody's name.*

### What is there already

- `ik cpmove inspect` describes one archive for the host themselves. It has names in it, and is not meant to be sent.
- `ik` is one file of 10 MB that needs nothing else on the server.
- WHM can list [accounts](https://api.docs.cpanel.net/specifications/whm.openapi/account-management/accounts-listaccts) and [domains](https://api.docs.cpanel.net/openapi/whm/operation/get_domain_info/) by itself, with limits, folders and PHP versions. Its documentation is public.
- WHMCS [names some forty of its tables](https://docs.whmcs.com/9-1/installation-guide/set-up-a-test-environment/) where it explains how to make a copy for testing.

### A trial

A throwaway program made 50 reports, each about 40 made-up accounts with random names. In each, one person had seven of the accounts, and had put their name into a file and a field. Six words were in the archives that our reader does not know.

| When is an unknown word spelled out? | Names given away, in 50 reports | Unknown words of cPanel's that we heard of |
|---|---|---|
| Always | 2,050 | 6 of 6 |
| If it is in the archives of 5 accounts or more | 50: the person with seven accounts, each time | 6 of 6 |
| The same, and no name that was seen is in it | **0** | 6 of 6 |

A report had 75 lines. It also showed a slip of ours: a domain with exactly 13 characters looked like an old hash of a password. An archive of 700 MB was read in 3 seconds, with 15 MB of memory.

The accounts were made up by us, so this says nothing about real archives. It says that the rule holds against what we thought of.

## Decision

### The report

1. **`ik cpmove form PATH...`** reads as many archives as one likes, or folders of them, such as the backups that are there already. It makes **one report about all of them together**, never one about an account.
2. **It says what is where, and which shape it has.** For example: *the field `DNS` of the account file is a domain, in all accounts*. Shapes are: empty, a number with so many digits, a domain, an address, an IP address, a path in the home or elsewhere, the kind of a hash, a version of PHP, a text of about so many letters.
3. **Words are spelled out only by a rule** (Q4). Names of fields and files that our list knows are. An unknown one is, if it is in the archives of at least five accounts, and no name that was seen in any archive is part of it: no user, domain, mailbox, package or reseller. Of all others the report says how many there are and how long.
4. **What stands in a field is never spelled out**, unless the word is on our list, such as `maildir` or `unlimited`. The list is part of the program, and `ik cpmove form -words` prints it. If a word is missing there, we ask once more.
5. **Numbers are rough.** *All*, *most*, *some* or *few* accounts, and sizes in steps. How many customers a host has is nobody's business, and not ours either.
6. **Whether we understood it, and not only read it.** If the host saves what WHM says about its accounts and domains, and gives the files along, the report compares: *the limit on space agrees in all accounts, the folder of a domain does not in few*. This is what ADR-0018 asks for before it can be accepted.
7. **It asks for everything that later slices need**, so that a host is asked once: how mail is stored (cPanel has [two ways](https://api.docs.cpanel.net/specifications/whm.openapi/account-management/accounts-listaccts), and our reader knows one), filters, automatic answers, FTP accounts, what database dumps begin with, their sort orders and engines, which kinds of lines are in `.htaccess`, jobs, packages, and what resellers have.
8. **The host reads it before they send it.** It is plain text of some pages, and begins with what it is. `-hide WORD` takes a word out.

### On somebody else's server

9. **It only reads.** It makes no connection, starts no program, and writes nothing but the report. The guide shows how to start it with the network cut off, so that nobody has to believe us.
10. **What customers wrote is hostile**, as in ADR-0018: the program runs as root, because the backups are root's. All limits of the reader hold. In a folder, it never follows a link.
11. **One file to download**, for both kinds of processors, with the signature and the checksums that our packages have.

### What it can read

12. **Split archives** are joined: whoever names the first part gets all, and a missing part is an error.
13. **Folders**, as WHM's incremental backups [keep the files as they are](https://docs.cpanel.net/whm/backup/backup-configuration/).
14. **From another program**, with `-` for the file. So an archive in another compression can be read by unpacking it on the way. cPanel's documentation knows only `.tar.gz`, so we add no other format until a report shows one.

### WHMCS

15. **`ik whmcs form FILE`** reads a dump of the database, as text or compressed. It runs none of it, and needs no database.
16. There is only one database for each host, so the rule of five accounts cannot help. **Names are spelled out only for WHMCS's own tables**, which begin with `tbl` or are named in its documentation, and for their columns. Of other tables, the report says how many there are. Values are as in decision 4.
17. **No sums of money, no numbers of clients**, but steps such as *1,000 to 10,000*. It never asks for `configuration.php`, which has the key to what is encrypted.

### What becomes of a report

18. What we learn goes into the reader, and into **archives that we make up**, from which all later checks are made. The report itself does not come into the repository, and nobody writes down whose it was.
19. The made-up archives come with this slice. The plan had a made-up WHM here, too. It comes with slice 5, where something first calls it.
20. ADR-0018 is accepted once reports from at least two hosts and two versions of cPanel agree with what WHM says there.

## Questions for the owner

| # | Question | Options | Decided as recommended |
|---|---|---|---|
| Q1 | **How does a report get to us?** | (a) The host sends it to whoever asked them, by email. (b) In an issue at GitHub. (c) The program sends it. | **(a)**. In an issue, everybody could see who thinks about leaving cPanel. And a program that sends something by itself would have to be believed. You would pass the text on to me. |
| Q2 | **When does it come out?** | (a) As a pull request to `main` by itself, right after `v0.1.0`, and out in `v0.1.1`. (b) On top of P2 and P3, and out with `v0.4`. | **(a)**. It needs nothing of P2 or P3. Hosts are slow to answer, so this should be the first thing of P4 that they get. |
| Q3 | **Do we wait for the lawyer?** | (a) Not for reports about cPanel, but for those about WHMCS. (b) For both. (c) For neither. | **(a)**. I am not a lawyer. cPanel gives its customers these archives to take along, and describes them in public. About WHMCS's database there is less, and we need it only in slice 12, so waiting costs nothing. |
| Q4 | **Do we want unknown words at all?** | (a) By the rule of decision 3. (b) Never: only how many there are. | **(a)**. With (b), a new field of cPanel's shows as *one unknown word of up to 16 letters*, and we would have to ask back each time. |

## Consequences

- A misreading takes a round with a host. The comparison with WHM (decision 6) should make most rounds unnecessary.
- A word can still be somebody's, if it is in five accounts and nowhere among the names. The most likely one is the host's own name. The host sees it, and can take it out.
- We never see a real archive. What the report does not ask for, we do not learn, until the volunteers move for real.
- The list of words has to be kept with care: a word on it is shown wherever it stands.

## In pull requests

1. This design.
2. Into `main`: parts, folders and `-`; made-up archives; `ik cpmove form` with its guide.
3. Into `main`: `ik whmcs form`, the file to download, and the threat note.
4. One for each round of reports, as long as something is wrong.

## Alternatives considered

- **Archives with names replaced.** Names are in files, databases, emails and pictures. Nobody can promise that all were found.
- **Only what cPanel documents.** That is what we have, and why eight formats are assumed.
- **Learning from other open-source importers.** They show what others assume, and are worth reading where a report leaves something open. They do not say what a server writes today.
- **Noise in the numbers**, as statistics offices do it. Rough steps do the same here, and everybody understands them.
