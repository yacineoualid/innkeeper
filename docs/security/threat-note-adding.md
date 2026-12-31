# Threat note: adding a site, with files of one's own

**Date**: 2026-12-31. **Covers**: ZIP files that a customer has unpacked into a new site, what the server says of a domain that somebody types, shops with WooCommerce, and what a new mailbox hands on ([ADR-0081](../adr/0081-adding-something.md); `internal/unpack`, `internal/agent/unpacks.go`, `internal/hosting/addingsite.go`, `internal/agent/wordpress-install.sh`). Uploads and the file manager are in the note on [SSH, the terminal and files](threat-note-ssh-terminal-files.md), what a project can do on a server in the one on [isolation](threat-note-isolation.md), and whose a domain is in the one on [strangers](threat-note-strangers.md). It is listed for the external security audit.

## Assets

- **The files of other projects**, and those of the server.
- **What belongs to a site and is nobody's business**, such as the `.env` of a Laravel with its passwords.
- **The site that is there already.**
- **The server's time, disk and memory.**
- **Which domains are here, and whose they are.**

Who attacks: a customer with a file that they made for it, somebody who gives a customer such a file as a "template", a customer who wants to know who else is here, and whoever can change what WordPress.org hands out.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| A file writes elsewhere: `../`, a path from the root, `\` instead of `/`, a drive letter, a NUL in the name | Each name is looked at before anything is written, and what could lead elsewhere is left out. Writing goes through an open folder of the system (`os.Root`), which does not leave it. And it all runs as the project, in its cage, where there is nothing of others | `TestHostile`, `FuzzUnpack` |
| A link in the file, and then a file "in" it | Links are never made, nor pipes and devices. A path that goes through the name of one is a folder like others | `TestHostile` |
| The project has put a link where something is to go, so that the agent writes through it | The agent writes nothing: the project does. The folders are opened so that no link leads out of them | `TestLinksThatAreThere` |
| Root unpacks a file that a customer made | It never does. The agent starts itself as the project, with the cage around it, and reads lines of how far that is. What they say is bounded, as the project's programs may write anything there | `TestUnpackFails` |
| A program with the bit that makes it run as its owner | Only the permission to run is taken from the file, and only for the owner | `TestHostile` |
| A small file that becomes a huge one, or millions of files | What it says of itself is looked at first: 50,000 files, 20 GB. While it unpacks, it stops as soon as there is more than it said. The project's limits for its disk hold. Three are unpacked at once on a server, one for each site, for half an hour at most, with the processors and the memory of the project | `TestLimits`, `TestNothingHalf` |
| A file that keeps the program busy for ever | Random files are run through it. One such was found, and is in the tests | `TestNothingHalf`, `FuzzUnpack` |
| Visitors get what lay beside the public folder: passwords, the source | Only the folder with the first page becomes the public one. What lies beside it goes outside, and the panel names it. What lies elsewhere is left out | `TestWhereItGoes`, `TestFolderOfTheirOwn` |
| Visitors open `.git`, with the source and each password that was ever in it | The browser leaves such folders out, and so does the server, also `.svn` and `.hg` | `TestWhereItGoes`, `zip.test.ts` |
| It writes over a site | It goes into a new one only, whose page is still the one from Innkeeper, by its checksum | `TestLinksThatAreThere` |
| Half a site is served, or stays behind | It moves into its place once all is written, the first page last. If that fails, what went before is taken back | `TestNothingHalf` |
| Somebody has a file unpacked into another's site | Who may write into the project's files may do this, and nobody else. The agent looks again whether the site is of that project and that user | `TestUnpackIntoSite`, `TestUnpackRefused` |
| A project that is suspended, or waits for its data, runs something by this | The agent refuses it, as everything that runs in such a project | `TestHeldRequests`, `TestSuspendedRequests` |
| Somebody types one domain after the other, to learn who is here | It says that a domain is taken, which adding it says as well, and never by whom. A person has 60 looks in a minute | `TestLookAtName` |
| The look at a domain leaves something behind, with which somebody holds a name that is not theirs | It is worked out in a transaction that is always undone. Nothing is entered, no claim is made | `TestLookAtName` |
| Somebody has the server ask for certificates again and again, until Let's Encrypt gives none for that name any more | It asks only for a site of the project, and only if its domain leads here. If the site cannot be reached, ever more time lies between two tries, up to ten minutes | `TestAskSite` |
| WordPress.org, or somebody in between, hands out a changed WooCommerce | It comes over TLS, and its files are compared with the checksums that WordPress.org has. It runs as the project | `wordpress-install.sh` |
| A new shop takes orders before its owner is ready | The installer has WooCommerce tell visitors that the shop is not open, until its owner opens it. By itself it would do so only once somebody had opened its administration | `wordpress.sh` in the server checks |
| Somebody reads the password of a new mailbox or database afterwards | It is shown once, in the window that made it, and kept nowhere: not in an address, not in what the browser stores, not in the code for the camera. The window stays when somebody clicks beside it, so that nobody writes it down in a hurry | `AddWindow.test.tsx`, `windows.spec.ts` |
| Somebody makes a link to the page with a domain's settings that shows something else on it | Only an address of that very domain is filled in, and nothing else of the link changes the page. It has no scripts, and is not kept by anybody in between | `TestServeMail` |
| Whoever types a name wants to register it, and somebody else is quicker | A name goes to the registrar only, in the body of a request, and is written down nowhere ([selling domains](threat-note-domains.md)) | `TestFree` |
| Somebody orders with one click what they only wanted to look at | The window only leads to the order. There stand the price, what it is and what one agrees to, above the button that orders | `windows.spec.ts` |

## Known gaps (accepted for now)

- **"Copy all of it" puts a password on the clipboard**, where other programs of that computer can read it, and the text is made to be sent on. The guide says to do that where nobody else reads it.

- **The checksums come from the same place as the files.** Whoever holds WordPress.org can change both. That is so for every WordPress there is.
- **What a customer brings runs**: a shell in PHP is a file like others. The nightly look for harmful files finds the known ones, and the cage and the outgoing limits keep it from others.
- **The agent believes the project how far it is.** A project can say that a file is unpacked which is not. It deceives itself only.
- **A name that somebody else has entered is said to be taken**, as before. There is no way to add a site under a domain without learning that.
