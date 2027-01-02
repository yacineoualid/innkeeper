# Threat note: the support desk

**Date**: 2026-12-28. **Covers**: tickets in the panel and in the console, emails that become tickets, files, what is secret, and what stands beside a ticket ([ADR-0054](../adr/0054-the-support-desk.md); `internal/support`, `internal/viruses`, `internal/agent/loosefiles.go`, `web/app/src/components/support`). How a server looks for harmful files is in the [note about them](threat-note-web-files.md), and how the staff look at a customer's panel in the [note about customers](threat-note-customers.md).

## Assets

- **What people write to their host**: what does not work, names, bills, quarrels, and often a password, although nobody asked for one.
- **The staff's readiness to help.** They can let somebody back in, end a contract and hand over a domain. The easiest way into somebody's account is to ask the support for it.
- **The control plane.** Before, only people with an account and the shop's form could send it anything. Now everybody with a mail program can.
- **The staff's computers**, on which files of strangers are opened.
- **The host's mailbox** and its password.

Who attacks: somebody who writes with a customer's address, somebody who sends files to whoever opens them, senders of spam and machines that answer machines, a customer who wants to read what others wrote, whoever finds an old backup, and chance: two people who answer at once, an email that comes twice.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| Somebody writes as a customer, and asks for a new password | An email counts as a customer's only with a valid signature (DKIM) of the address's own domain, on an email that was written to us. All else says *We do not know whether this is from …*, is in nobody's panel, and the page says how to make sure first | `TestWhoWroteIt`, `TestSure`, `support.sh support-writes` |
| They write into a customer's ticket, with the number from a subject | The number counts only for the address of somebody who takes part. What leads to a ticket alone is a long random name that only those have who got our emails. If somebody else uses it, the staff see that, and the customer does not see the message | `TestWhereItBelongs` |
| They add a line *From*, *To* or *Reply-To* to an email that is signed | A line that may be there once and is there twice makes the email unsure. *Reply-To* is not looked at, and *Cc* adds nobody | `TestSure`, `TestReadHeader` |
| A customer reads the tickets of another one | Each is looked up with the person who asks: owners read all of their customer's, others only their own. Notes of the staff and messages that are not sure are left out by the query | `TestWhoReads`, `TestLook`, `TestAsksAboutTheirs`, the stranger test |
| Somebody reads along because two tickets were joined | Only tickets of one customer can be joined, or two from one address, and none in which a guest of a project asked. The page says that whoever takes part reads both | `TestJoin`, `TestJoinGuest` |
| One answer for many tells one customer of another | Each gets an email and a message of their own. If a word cannot be put in for one of them, nobody gets anything | `TestAnswerTogether` |
| A ticket is a page that runs something | Only words are kept, and the page shows them as text. In what customers write, no address can be clicked. Behind each link of an email stands where it really leads. Nothing is loaded from elsewhere | `TestReadHTML`, `Desk.test.tsx` |
| An email harms the one that reads it | It is read by a small program of our own in Go, with limits for its size, its parts, their depth and its lines, and was tried with hundreds of thousands of made-up ones. One that cannot be read stands aside, and does not stop the others | `TestReadHasLimits`, `FuzzRead`, `TestMailboxTrouble` |
| A file harms the staff or a customer | Programs, scripts, web pages, images of disks and Office files with macros are not taken, whatever they are called, also not inside of ZIP and TAR archives, and no archive that nobody can look into. Pictures are drawn anew. All else can only be saved. If a server has ClamAV, nobody has a file before it has looked | `TestRefuse`, `FuzzRefuse`, `TestFiles`, `TestFilesByEmail`, `TestScanner` |
| A picture or an archive is small, and huge once it is open | A picture has 40 million points at most, and an archive's list is read with limits, not its content | `TestPicture`, `TestRefuse` |
| ClamAV itself is broken by a file | It runs on a server and not in the control plane, in a unit of its own, as a user of its own, without a network, and sees nothing but these files | `TestLooseFiles` |
| A password stands in a ticket for years, and in all backups | There is a field for it. It is sealed, bound to its message, in no email and no download, and read with a click that the audit log has. The database itself erases it when the ticket is closed | `TestSecret`, `support.sh support-kept` and `support-forgotten` |
| Somebody fills the desk, the database or the disk | Limits for each person, each address and all strangers together. What is above them stands aside, with the spam. Ten files with a message, and files that nobody sent go after a day | `TestTooMuch`, `TestTooMany`, `TestFiles` |
| Two machines answer each other for ever | What was sent by a machine makes no ticket, and gets no confirmation. Whoever is new gets one a day at most, and only if it is sure who they are | `TestNoTicketOf`, `TestReadAutomatic`, `TestByEmail` |
| The mailbox's password is read | It is sealed, and never shown again. Without encryption and a valid certificate, Innkeeper does not send it | `TestConnectRefuses`, `TestOpenRefuses`, `TestNothingBeforeEncryption`, `support.sh support-kept` |
| Somebody of the staff looks where they should not | Reading and answering need permissions that auditors do not have. Reading a secret, joining and deleting are in the audit log. Looking at a panel has the ticket as its reason, and the customer can read that | `TestEveryMethodHasARule`, `TestSecret`, `TestJoin`, `support.sh support-attacks` |
| Somebody writes as a customer, and has the staff put an old version of a shop back, or a hurried one does it without asking | The button is there only in a ticket that is a customer's, and for those who may change projects. A window says first what is lost, and that one asks them first. How it was before is kept for a week, the ticket gets a note, and the customer reads that it happened | `Found.test.tsx` |
| An answer goes out twice, or past what somebody just wrote | An answer says what its writer has read. If there is something newer, it is kept as a draft, and does not leave | `TestMeanwhile`, `TestAnswerTogether`, `TestJoinMeanwhile` |

## What stays, and for how long

Tickets go two years after they were closed, files half a year, whole emails and what was set aside after 30 days, drafts with their ticket, and secrets at once. They stay in backups for as long as the [host keeps those](../admin/backups.md). If somebody deletes their account, their name goes from the tickets of a customer who stays, and what they wrote stays with that customer.

## Known gaps (accepted for now)

- **A provider vouches for a domain, and not for a person.** Whoever is in somebody's mailbox writes as them, signature and all. So a new passkey is never given for an email alone, and the guide says how to make sure.
- **Without the scanner, nobody looks at files.** It needs a server with 4 GB of memory. Each file says so then, and the settings do.
- **No scanner knows everything**, and PDF and Office files without macros can harm a program that reads them. They are what customers send, so they are taken.
- **The whole email has what was not taken**, for 30 days. The page warns whoever saves it.
- **The staff see all tickets.** There are no departments with rights of their own.
- **Whoever can read the mailbox elsewhere** reads what customers write there, before Innkeeper deletes it after 30 days. Use one that nobody uses for themselves.
