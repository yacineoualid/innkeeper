# Threat note: SSH, the terminal and the file manager

This note covers how people reach a project's files and shell, as P1's slice 5 ships them ([ADR-0024](../adr/0024-ssh-files-and-terminal.md), [guide](../admin/ssh-and-files.md)): signing in over SSH and SFTP with a project's keys, the panel's terminal, and the file API behind the panel's file manager, with its uploads and downloads. It builds on the isolation of accounts ([threat note](threat-note-isolation.md)), on the agent's requests and tunnels ([ADR-0022](../adr/0022-agent-requests.md), [nodes threat note](threat-note-nodes.md)) and on staff sessions and passkeys ([identity threat note](threat-note-identity.md)). It is listed for the external security audit.

## Assets

- **Each project's files**: its sites' code, their settings with database passwords (`wp-config.php`), and what their visitors uploaded.
- **Each project's processes**: a shell or an SFTP session runs code as the project's user.
- **The server**: root, the sshd configuration that root's own logins use, the other projects, and the host keys.
- **Who may sign in**: the projects' SSH keys, and the staff sessions that reach the terminal and the file manager.
- **The panel's origin**, where a staff session's cookie lives.

## Threats and mitigations

### Signing in over SSH and SFTP

| Threat | Mitigation | Test |
|---|---|---|
| Someone guesses a project's password | Projects have no passwords. For the `innkeeper-accounts` group, sshd allows keys only: `PasswordAuthentication no`, `KbdInteractiveAuthentication no` | `TestAccountsSSH`; `ssh.sh ssh` (a password refused) |
| A compromised site plants a key in its own `~/.ssh/authorized_keys` | sshd reads the group's keys from `/etc/innkeeper/ssh/authorized_keys/<project>`, a file only root writes, never from the home | `TestAccountsSSH`; `ssh.sh ssh` (a key the account placed in its home refused) |
| One project's key signs in as another project | Each project has its own keys file; a key is written for its project only | `TestSSHKeys`; `ssh.sh ssh` (the key refused for the second project) |
| A stolen panel session adds a key, for lasting access outside the panel | Adding a key needs a passkey used in the last 10 minutes (step-up). Adding and removing are audited with the key's fingerprint | `TestSSHKeys` |
| A private key is pasted, or a weak or tampered key is accepted | The panel refuses a private key before it leaves the browser. The control plane parses the key with `golang.org/x/crypto/ssh` and accepts Ed25519, ECDSA, FIDO keys and RSA of at least 2048 bits; not DSA, nor certificates. Options and comments are dropped; Innkeeper writes each key with `restrict,pty` | `TestParse`, `TestParseRefuses`; `SshKeys.test.tsx` |
| A session reaches past the project: port forwarding to services on loopback, tunnels, `~/.ssh/rc` | `DisableForwarding yes`, `PermitTunnel no`, `PermitUserRC no`, and `restrict` on each key; at most 4 sessions per connection | `TestAccountsSSH`; `ssh.sh ssh` (forwarding refused) |
| A shell, a command or SFTP runs outside the cage: `internal-sftp` in sshd's settings, the login shell, `su -`, `~/.bashrc` | Every project's login shell is `ik-cage`; sshd's `ForceCommand` runs `ik-cage -ssh`, which runs `sftp-server` in the cage for SFTP whatever sshd's `Subsystem` says; bash runs inside the cage only (the lab found that bash as the login shell ran `~/.bashrc` outside it) | `TestAsLoginShell`, `TestIsSFTP`, `TestAccountShellIsTheCage`; `ssh.sh ssh` (commands, a terminal and SFTP in the cage, also through `internal-sftp`; another project's file and `/etc/shadow` absent; links to them lead nowhere; `mkfifo` refused) |
| systemd's user manager, which logind starts on a first login, runs outside the cage | The agent masks `user@<uid>.service` for each project | `TestAccountsSSH`; `ssh.sh ssh` (masked and not running; the session in the project's slice) |
| A setting of the server's own wins over Innkeeper's for projects (an earlier `Match`, `AllowUsers`) | The agent reads each project's effective settings with `sshd -T` and shows `SshOverridden` on every project, keys or not, as a planted key could then sign in. Innkeeper's file is checked with `sshd -t` before a reload, and taken out if it fails (`SshNotConfigured`) | `TestAccountsSSHProblems`, `TestParseSSHDSettings`, `TestMatchesUser` |
| Innkeeper changes root's own logins | Innkeeper's sshd file holds one `Match Group innkeeper-accounts` block | `ssh.sh ssh` (root's settings unchanged) |
| Someone in the middle answers the first connection | The panel shows the server's host key fingerprints, which the agent reads from the server | `TestSSHHostKeys` |

### The terminal

| Threat | Mitigation | Test |
|---|---|---|
| Someone opens a shell in a project they may not manage, or one not on that server | `OpenTerminal` needs `hosting.manage`; the agent starts a shell only for an account in its desired state. Opening and closing are audited | `TestTerminalService`, `TestTerminalRefuses` |
| Someone types into, resizes or reads another person's terminal | A terminal's session ID is 128 random bits, and input and sizes are taken from the person who opened it only; what it shows streams only to the call that opened it | `TestTerminalService` |
| The shell runs as root, or with root's groups | The agent starts `ik-cage` as the project's user with `systemd-run --scope` in its slice, after clearing its own supplementary groups (the scope keeps the caller's: checked in systemd's source) and with a short environment | `TestTerminal`; rehearsed with the installed `ik-cage` (the shell had the project's group only) |
| Terminals take the server's resources | 4 per person, 16 per server, closed after 30 minutes without input or 12 hours; the shell runs in the project's slice, with its limits | `TestTerminalService`, `TestTerminalRefuses` |
| Another agent, or a late or repeated stream, takes over a terminal's tunnel | Tunnels are agent streams over the node's mutual TLS. The control plane hands a tunnel only to a request of that server that still waits, once | `TestTunnel` |
| What the shell prints acts in the panel | xterm.js shows output as text; the panel loads only its fit add-on, so output opens no links and writes no clipboard | `Terminal.test.tsx` |

### The file API

| Threat | Mitigation | Test |
|---|---|---|
| A path reaches outside the project's home (`..`, an absolute path, NUL) | The control plane takes paths from the home and refuses absolute ones, `..`, NUL, invalid UTF-8 and over 4,096 bytes; the agent checks again that the server's path is clean and in the home | `TestListFiles`, `TestFileChanges`, `TestFilesRefuses`; the browser test (refused through the API) |
| A project's link leads the file manager to another project's files or the server's secrets | The agent never opens a project's files as root: it is only an SFTP client of `sftp-server`, which runs as the project's user in its cage, so the kernel checks the user's own rights and links resolve in the cage, where other homes and `/etc/shadow` are not | `files.sh` with the browser test: through links to another home, to its secret, to `/etc` and `/etc/shadow`, every list, read, write, rename, permission change and download fails, while a control shows the user reads the secret outside the cage. Rehearsed in Claude's container |
| An operation follows a link it was given: a read, a save, a permission change, a delete with what is in it | The agent looks at the path itself (`lstat`) and refuses links for reads, saves and permission changes; a delete removes a link, never what it points to | `TestFilesChanges`, `TestFilesReadWrite`; `files.sh files-check` (deleting the link to another home deleted only the link) |
| A site reads a half-written file, or a broken transfer leaves one | A save or an upload is written to a new file beside it (`O_EXCL`) and renamed over the old one, keeping its mode, only once all its bytes came; one that stops, has too many or too few bytes, is cancelled or idles removes the new file | `TestFilesReadWrite`, `TestWriteFile`, `TestUploads`; `site.sh file` (no temporary file left) |
| setuid or setgid bits are set on a project's file | Permission changes take the bits up to `0777` only, checked by the control plane and the agent | `TestFileChanges`, `TestFilesChanges` |
| Someone sends bytes into another person's upload | An upload ID is 128 random bits, its chunks are taken from the person who started it only, in order, up to its size | `TestUploads` |
| Transfers take the control plane's or the server's resources | Chunks of 1 MiB, files of 4 GiB, the editor's 2 MiB; 4 uploads per person, given up after 2 idle minutes; at most 32 SFTP sessions per server, closed after 5 idle minutes; a listing is cut at 900 KiB; a request waits 60 seconds at most | `TestUploads`, `TestFileSessions`, `TestFilesList` |
| A project's HTML or SVG file runs as a page on the panel's origin, with a staff session | Downloads are attachments, `application/octet-stream`, `X-Content-Type-Options: nosniff`, with `Content-Security-Policy: default-src 'none'; sandbox`. The editor shows text as text. A picture is read like a file, up to 8 MiB and only by the name of one, and the browser shows it from its memory as a picture, in which no script runs | `TestReadFile`, `TestDownloads`; the browser test (the headers; an HTML file comes as a download) |
| A download link is reused, guessed, or used by someone who saw it | A ticket is 128 random bits and works once, for a minute, only in the panel session that asked for it; a request from another session does not spend it | `TestDownloads`; the browser test (without the session, 404; a second use, 404) |
| Another site makes a staff browser change files | The file API is Connect over `POST`, behind the control plane's cross-origin protection; a download needs a ticket that only the API hands out | `TestCrossSiteRPCRejected`, `TestRoutesGetThePrincipal` |
| A download that breaks looks whole | The answer has the file's `Content-Length` and stops short of it on a broken transfer. Its headers go first, so a broken transfer fails in the browser rather than being asked again with a spent ticket (Go's client did, in the test) | `TestDownloads`, `TestRouteFlushesThroughTheMiddleware` |
| Somebody finds or packs what the project itself cannot read, such as through a link to another home (ADR-0082) | The agent does neither. It starts itself anew as the project's user, in the project's cage (`innkeeperd own-files`), which follows no link and opens no pipe. Links are left out of a ZIP file | `TestFind`, `TestPack`, `TestFindFiles`, `TestPackFolder` |
| What the helper says leads the panel elsewhere, as the project's programs may say anything in its place | Its answer is bounded. A path that is not below the folder in which it looked is dropped, and so is a site or a database that nobody asked about | `TestFindFiles`, `TestDatabaseUses` |
| Searches and folders that are packed take the server's resources | They run in the project's slice, with its limits. A search ends after 20 seconds. A folder with more than 4 GiB or 100,000 files is refused before its first byte. Six at once on a server, of all projects; whoever comes then is told to try again. If nobody takes the download any longer, it ends | `TestFind`, `TestFindMany`, `TestPackTooMuch`, `TestPackFolder` |
| A folder that breaks off while it is packed looks whole | Its size is not known before, so the answer has none. The stream is broken off, and not ended, and a ZIP file has its list at its end | `TestPackFolder`, `TestDownloads` |
| A change to a project's files leaves no trace | Saves, uploads, new folders, renames, deletes and permission changes are audited with their paths once the server confirms them; a recursive delete that ran out of time is audited as unfinished | `TestFileChanges`, `TestUploads`, `TestWriteFile` |

## Known gaps (accepted for now)

- **Names of files can say much.** Whoever may read the project's files can look through all of their names at once now. They could do so over SSH before.
- **Reads leave no trace.** Listing, opening and downloading files, and what passes through a terminal, are not audited (ADR-0024, Q5 and decision 6). Anyone who manages projects can read every project's files, its secrets included, with only a terminal's opening and closing recorded.
- **Keys outlive the people who added them.** They belong to the project; when a staff member leaves, the console lists their keys, but someone must remove them.
- **A save replaces the whole file.** If the file changed on the server after it was opened, the save overwrites that change.
- **Disk space is limited only where quotas are on**, which takes a restart of the server. Elsewhere an upload, like anything a project writes, can fill the server's disk ([threat note](threat-note-disk-space.md)).
- **Transfers pass through the control plane.** Uploads and downloads use its bandwidth, and its restart ends them; there is no limit on concurrent downloads per server, beyond 16 unused tickets per person.
- **`sftp-server` and xterm.js are other people's code.** A flaw in `sftp-server` gives no more than the project's own rights in its cage; xterm.js runs in the panel's origin, as any of the panel's libraries.
- **Host keys are checked by people.** The first connection is safe only if someone compares the fingerprint the panel shows.
