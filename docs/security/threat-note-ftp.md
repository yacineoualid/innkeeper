# Threat note: FTP

This note covers FTP with encryption, as P4's slice 4 ships it ([ADR-0062](../adr/0062-ftp.md), [guide](../admin/ftp.md)): the program `ik-ftp`, which strangers can reach where a host turned it on, the accounts of projects with their passwords, and how files get from the one to the other. It builds on the isolation of accounts ([threat note](threat-note-isolation.md)) and on the cage that SFTP runs in ([threat note](threat-note-ssh-terminal-files.md)). It is listed for the external security audit.

## Assets

- **Each project's files**, with the settings and passwords in them. Whoever can write into a site's folder can run code as the project.
- **The passwords of FTP accounts.** People use them elsewhere, too, whatever we tell them.
- **The server**, which gets one more program that talks to anybody.

## Threats and mitigations

### Passwords

| Threat | Mitigation | Test |
|---|---|---|
| Somebody reads a password on its way | Nobody is asked for one before the connection is encrypted: `USER` gets `421 TLS is required`. Data connections are encrypted, too. TLS 1.2 with modern ciphers | `TestRefused`; `ftp.sh ftp-attacks` |
| Somebody slips commands in before the encryption begins | What came before is thrown away with the handshake | `ftp.sh ftp-attacks` |
| Somebody guesses | Passwords that Innkeeper makes have 20 random letters and digits, and those that people type at least 12 characters. An address that fails 30 times in ten minutes is banned on all servers. A login that is not there takes as long as a wrong password. SHA-crypt and bcrypt are checked by four at a time | `TestFTPSignIns`; `ftp.sh ftp-guess` |
| Somebody steals the hashes | `ik-ftp` does not have them: the agent checks each password. In the control plane's database, there are only hashes, as for mailboxes | `ftp.sh ftp-attacks`, `ftp-secrets` |
| A hash from an old server keeps ours busy | Only bcrypt, SHA-512 and SHA-256, with limits for how long one try takes. Others come without a password | `TestTakesHash`, `FuzzFits` |
| An old password goes on working | Another password, another folder or a removed account ends the connections that are open. The panel says on which day an account was last used | `TestFTPSessionsEnd`; `ftp.sh ftp-refused` |

### Files

| Threat | Mitigation | Test |
|---|---|---|
| A login leaves its folder, through a link or `..` | The kernel keeps the border, not a comparison of paths: the cage that `sftp-server` runs in has only this folder. The handle through which it was opened is closed before the program starts | `TestOnlyForReal`; `ftp.sh ftp-attacks` with 9 links and 8 paths |
| A project changes a folder of its path into a link while it is opened | The folder is opened step by step below the home, and no link may lead out | `TestOpenFolder` |
| A login reaches another project, or root's files | `sftp-server` runs as the project's user, in its cage and its slice | `ftp.sh ftp-attacks` |
| A read-only login writes | The folder is there without the right to write, so the kernel refuses, whatever `ik-ftp` thinks | `TestReadOnly`; `ftp.sh ftp-reads` |
| A login for one site takes over the project | **Not prevented**: whoever can change the files of a site can run PHP there, as the project. The panel says so where one chooses a folder | – |
| Uploads fill the disk | They count towards the project's space, as all that its user writes | as for SFTP |

### The program

| Threat | Mitigation | Test |
|---|---|---|
| Somebody breaks into `ik-ftp` | It has no rights, a user of its own and a sandbox that shows it nothing but itself, its settings, its certificate's key and one socket. No other program is there to start. They would get the files of those who sign in while they are there, and the passwords that these send | `ftp.sh ftp-attacks` looks from inside |
| They have the agent open any files | The agent only takes a login with its password, and answers with two pipes. It takes tasks from the user `innkeeper-ftp` alone | `TestFTPSignIn` |
| Somebody uses the server to reach others (*FTP bounce*) | Only passive mode: the server never connects to anybody. `PORT` and `EPRT` are refused | `TestRefused`; `ftp.sh ftp-attacks` |
| Somebody takes a transfer over | A data connection has to come from the address of the sign-in. Somebody behind the same address who guesses the port in time could get a listing or a file. We accept that, as programs of old habits do not resume TLS sessions ([Q2](../adr/0062-ftp.md#questions)) | `ftp.sh ftp-attacks` from another address |
| Somebody keeps all places taken | 200 connections for a server, 20 for a project, 10 for an address that has not signed in, a minute to do so, and 15 minutes without a command. A line has an end. Memory and tasks are limited | `TestStrangers`, `TestFTPSessionsAreLimited`; `ftp.sh ftp-attacks` with 30 connections and a line of 4 MB |
| A file's name forges a line in a list, or an entry in the log | Names with control characters are not listed, and not taken. The log is JSON | `TestLists`; `ftp.sh ftp-attacks` |
| Uploads arrive cut short, and nobody hears of it | TLS 1.2, as programs lose the ends of files with 1.3. What did not end cleanly is in the log as not whole | `TestUploadsAreWhole`, `TestSessionsResume`; `ftp.sh ftp-programs` |
| It stays when it is not wanted | Off by default. Turned off, the ports close, and nothing of it runs or lies around | `ftp.sh ftp-off` |

## Known limitations

- **FTP stays the weaker way in.** A password can be passed on, and many programs keep it on the disk as it is. SFTP with a key is better, and the panel says so first.
- FTP is there over IPv4 only.
- What goes out over FTP is not in a project's count of traffic, as `ik-ftp` sends it.
- One key and one certificate for all names. With `ftp.example.com`, programs ask once whether to trust the server.
- FileZilla and WinSCP were not tried, as our machines have no screen. curl, lftp and Python were.
