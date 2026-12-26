# Threat note: harmful files, and advice

**Date**: 2026-12-26. **Covers**: the nightly look through the projects' files, what is set aside, originals that come back, ClamAV, and the page Advice ([ADR-0041](../adr/0041-harmful-files-and-advice.md)).

The program that looks for back doors reads what intruders wrote, on purpose. They may know it, and write for it.

## The program that reads

| Threat | Mitigation | Test |
|---|---|---|
| A file is made to take over whoever reads it | `innkeeper-scan@` runs as a user of its own, in Go, and never runs what it reads. It sees one project's files read-only, the makers' lists and one folder to write to. It has no network. Its one privilege is to read files whoever owns them, and no others are there | `harmful-files.sh files-mended` |
| Links lead it to other projects, or to the server's secrets | The view of the homes follows no links (ADR-0028), and each file is opened without following one. Another project's home is not in its view | `TestLookTricks`; `files-mended` |
| A pipe, a file that never ends, or folders without end keep it busy for ever | Pipes are opened without waiting. It reads as many bytes as the file had, goes 60 folders deep, and stops after 2 million files or 30 minutes, which the page says | `TestLookTricks`; `files-break` |
| A file is made to be slow to read, or to take much memory | PHP is taken apart only up to 4 MB and 2 million pieces, in one go. The service has one processor, 512 MB, and less right to the disk than anything else | `TestReadOddFiles` |
| What it writes leads the agent, which is root, astray | The agent reads it as strangers' text: only regular files, 16 MB at most, kinds and sums that it knows, short texts. Paths are used only in the project's own view | `TestLook` (`filecheck`), `TestFileCheckReport` |
| An intruder hides a file from it by setting its time back | It goes by the time that the kernel keeps, which no program of a project can set | `TestLookTimeSetBack` |
| They write a back door that has none of the signs | It is not found. The comparison still finds it in WordPress, a plugin or a theme, and any program among the uploads | – (accepted) |
| They bury it under thousands of odd files | A report has 200, those with a sign first, and says how many there are besides | `TestLookTricks` |

## The makers' lists

| Threat | Mitigation | Test |
|---|---|---|
| A project makes up names of plugins, so that the server asks for them, or writes elsewhere | Names and versions have letters, digits, dots and dashes alone. 300 are asked for at most in one look, and what is not known is not asked for again for a week | `TestItems`, `TestLook` (`filecheck`) |
| Somebody between here and WordPress.org sends another list, or another original | Both come over HTTPS with its certificate checked. An original must have the sum that is in the list | `TestOriginal` |
| WordPress.org itself is broken into | An intruder's file would be the original. It would be on all WordPresses in the world | – (accepted) |
| An archive is made to fill the memory | It is 300 MB at most, unpacks to 1 GB at most, and one file of it to 32 MB | `TestLists` |

## Setting aside, and putting back

| Threat | Mitigation | Test |
|---|---|---|
| The agent, which is root, is led to delete or to write another file | It works in the home as the project, in its cage, through the same door as the file manager. The kernel checks its rights | `TestFileCheckAside` |
| Between the look and the click, the file is swapped | Only what is on the list goes, and only if it has the same sum still. A link is not followed | `TestFileCheckAside` |
| An intruder takes the rights away, so that nobody deletes the file | The project owns it, so the agent gives itself the rights first, and puts those of the folder back | `TestFileCheckAside`; `files-mended` |
| What was set aside is run, or read by others | It belongs to root, in a folder that no project sees, without the right to run it | `TestAside`; `files-mended` |
| Somebody fills the disk with it | 1,000 files of a project, 256 MB each at most, for 90 days. Only what was found can be set aside | `TestAside` |
| Somebody puts a back door back | Whoever may manage a project may write any file in it anyway. It is in the audit log, and found again the next night | `files-back` |

## ClamAV

| Threat | Mitigation | Test |
|---|---|---|
| A hole in ClamAV, which is written in C and takes files of all kinds apart | It is off unless somebody wants it. It runs as `innkeeper-scan` does, with the system's libraries and its signatures besides, without a network | Tried by hand |
| It takes the memory of the sites | 1.8 GB at most, only on servers with 4 GB and more, and it is the first that the kernel ends. What else was found stands | `TestVirusScanner` |
| Somebody sends other signatures | They are signed by their makers, which `freshclam` checks. It is not the program that sees the projects' files | – |

## Advice

| Threat | Mitigation | Test |
|---|---|---|
| Customers read about the server, or about others | A project's list has what is about that project. The staff's list needs the right to see servers | `TestProjects`, `TestStrangers` |
| A name that a project made up runs in the console | It is written as text, and was made short and plain by the server | `AdviceList.test.tsx` |
| Somebody hides that something is wrong by putting it away | It says who did, and why, below the list. It is in the audit log, and comes back after a year or when it gets worse | `TestPutAway` |
| The list of holes is of use to an intruder | Whoever reads it has the rights to see all of that anyway | – (accepted) |
