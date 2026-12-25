# 0024. SSH, files and the terminal for projects

- **Status**: Accepted (2026-12-24)
- **Date**: 2026-12-19

## Context

Slice 5 of the [P1 plan](../p1-plan.md) lets people work in a project's files:

- SSH keys per account, with shells and SFTP run through `ik-cage`, so every login is in the cage that P0 shipped;
- a web terminal in the panel, in the same cage;
- a file manager in the panel: list, upload, edit, move and delete;
- a threat note on logins and the file API;
- server checks: SFTP and a shell over SSH as an account, through the cage.

What exists:

- **Accounts** are Linux users with UIDs from 100000 (ADR-0005), homes in `/home/<account>` owned by the account, and `/usr/sbin/nologin` as their login shell "until SSH arrives with ik-cage" (`internal/hosting/account`).
- **The cage**, `ik-cage` (`internal/cage`), builds a bubblewrap sandbox for shells and SFTP:
  - the account's own home only;
  - a written `/etc/passwd` and part of `/etc`;
  - private `/tmp` and `/proc`;
  - a filter that refuses `mknod`, so no FIFO can block the web server (ADR-0017).

  The agent's package installs it in `/usr/lib/innkeeper`, with an AppArmor profile on Ubuntu (ADR-0005, decision 6), but nothing runs it yet. It shows the account's runtime directory, `/run/user/<uid>`.
- **Agent requests** (ADR-0022): the control plane asks a server and waits for its typed answer, on the agent's stream. Terminals and transfers are to use **tunnels**, a stream of their own per session that the agent opens (decision 6), not built yet.
- **The panel** calls Connect services under `/rpc/` (ADR-0002) from its own origin, with a CSP (`connect-src 'self'`), cross-origin protection for every request that is not a `GET`, and a fresh passkey for risky actions.
- **SSH on the servers**: OpenSSH 9.6p1 on Ubuntu 24.04 and 8.7p1 on AlmaLinux 9. Both read drop-ins from `/etc/ssh/sshd_config.d/` near the top of their main file. The administrator logs in through it.

## Decision

1. **SSH and SFTP go through the server's own OpenSSH** (Q1).
   - The agent writes one drop-in, `/etc/ssh/sshd_config.d/00-innkeeper.conf`, holding a single `Match Group innkeeper-accounts` block. Every account is in that group (a new system group).
   - For accounts only, the block sets:
     - keys from `/etc/innkeeper/ssh/authorized_keys/<account>`, a root-owned file, never from the home;
     - no passwords or keyboard-interactive logins;
     - `DisableForwarding yes`, `PermitTunnel no`, `PermitUserRC no` and `MaxSessions 4`;
     - a `ForceCommand` that hands every session to the cage (decision 2).
   - Outside the block nothing changes, so the administrator's own logins keep their settings. A `Match` block in an included file ends with that file, on both versions (lab). The file's `00-` prefix puts its block before any other `Match` that may also take accounts, as OpenSSH keeps the first value it reads.
   - The agent checks the drop-in with `sshd -t` before it reloads `sshd`, and removes it if the check fails. It then reads the effective settings for an account with `sshd -T -C user=<account>`. If another setting wins, the account's SSH state says so in the panel: an earlier `Match`, say, or `AllowUsers`.
   - An account cannot add keys itself: its `~/.ssh/authorized_keys` is not read.
2. **The cage is every account's login shell.**
   - `ik-cage` moves to `/usr/libexec/innkeeper/` on both systems, with its AppArmor profile. ADR-0005 planned this for SELinux: a program in `/usr/lib` is `lib_t`, which cannot start a service's domain, and likely not a login's either. The server checks on AlmaLinux will tell. It is listed in `/etc/shells`, and replaces `nologin` as each account's shell in `/etc/passwd`.
   - `sshd` runs the login shell with `-c` and the forced command. The cage then takes the client's request from `SSH_ORIGINAL_COMMAND`:
     - none: bash as a login shell, on the session's terminal;
     - SFTP (`internal-sftp`, or the distribution's `sftp-server`, trimmed of spaces): OpenSSH's `sftp-server`;
     - anything else: `bash -c` with the command.

     All of it runs in the cage. Inside, the shell is always bash, never the login shell itself, and `SHELL` says so.
   - The login shell must be the cage itself. In the lab, an account whose login shell was bash ran its own `~/.bashrc` **outside** the cage before the forced command: bash reads it when `sshd` starts it. And without the forced command, `internal-sftp` ran inside `sshd`, outside the cage, and listed every home on the server.
   - `su - <account>`, as root, also lands in the cage.
3. **No systemd user manager for accounts.**
   - SSH logins go through PAM, so `pam_systemd` puts each session in the account's slice, where its limits hold (ADR-0005).
   - logind would also start `user@<uid>.service`: a systemd manager that runs as the account, **outside the cage**, with its socket in the runtime directory that the cage shows. Through it, `systemd-run --user` would start programs outside the cage and its `mknod` filter. (The accounts' PHP pools cannot reach it: `ProtectHome=tmpfs` hides `/run/user` too.)
   - So the agent masks `user@<uid>.service` for every account, and the cage hides `systemd/` and `bus` in the runtime directory.
   - The first pull request's server checks must show, on both systems, that logins still work with the manager masked, and that none runs after a login. That could not be tried in Claude's container, which has no systemd.
4. **SSH keys belong to the project** (Q2).
   - The project's page gets an *SSH and SFTP* section with:
     - the keys: name, type, SHA-256 fingerprint, who added each and when;
     - the connection details: `ssh <account>@<server>`, the port that `sshd -T` reports, and the server's host key fingerprints (from the agent), to check on first connection.
   - Adding a key needs `hosting.manage` and a recent passkey: a key grants lasting access outside the panel. Removing one needs `hosting.manage`. Both are audited.
   - Accepted key types:
     - Ed25519;
     - ECDSA (P-256, P-384, P-521);
     - FIDO security keys (`sk-ssh-ed25519@openssh.com`, `sk-ecdsa-sha2-nistp256@openssh.com`);
     - RSA of at least 2048 bits.
   - Options pasted with a key are dropped: Innkeeper writes each key with `restrict,pty` and its own comment. At most 20 keys per project.
   - Keys travel in the account's desired state; they are public. The agent writes the account's keys file (root's, mode 0644, by a rename), and removes it with the account.
   - When a staff member is removed, the console lists the keys they added, to remove or keep.
5. **The web terminal.**
   - Opening one needs `hosting.manage`. It needs no fresh passkey: the panel session already reaches as far, through the file manager. It is audited when it opens and when it closes, with its length (Q5).
   - The agent:
     - opens a pseudo-terminal;
     - starts `ik-cage` on it as the account, with bash as a login shell, in a transient scope in the account's slice;
     - opens a tunnel (ADR-0022, decision 6) that carries the terminal's bytes and its size.

     The lab ran a caged shell on a pseudo-terminal held by root this way: a resize reached it, and `mkfifo` was refused.
   - Between the browser and the control plane (Q3):
     - what the terminal shows comes as a Connect server stream;
     - keystrokes and resizes go up as small Connect calls, a few milliseconds' worth at a time.

     Everything stays under `/rpc/`, with the same sign-in, cross-origin protection and audit as the rest of the API.
   - The panel shows it with xterm.js (Q6), in a *Terminal* section of the project's page.
   - **Limits:**
     - 4 terminals per person, 16 per server;
     - one closes after 30 minutes without input, and after 12 hours in any case;
     - it ends when its tab closes or the agent restarts.
6. **The file manager works as the account, in its cage** (Q4).
   - **The agent never touches an account's files as root.** For each person and project it starts OpenSSH's `sftp-server` as the account, in its cage and its slice, and is only an SFTP client to it (`github.com/pkg/sftp`, Q6). It closes the session after 5 idle minutes.
   - So the file manager can do exactly what SFTP can. The account's permissions and disk quota apply, and links resolve only in the account's own view, where other homes and the server's secrets are not. In the lab, links to `/etc/shadow` and to another account's file led nowhere this way.
   - Each operation is a typed agent request (ADR-0022, decision 2): list, stat, read, write, create a folder, rename, delete, change permissions. The agent accepts them only for accounts in its desired state, and serves them only through that account's session.
   - **What it does:**
     - list a folder, with sizes, modes, times and link targets;
     - open a text file of up to 2 MiB in an editor, and save it: to a new file in the same folder, renamed over the old one, keeping its mode;
     - create a file or a folder;
     - rename or move;
     - delete, folders with their contents after a confirmation;
     - change a file's mode (not its owner);
     - upload and download.

     It starts in the home, with shortcuts to the project's sites.
   - **Uploads** go in 1 MiB chunks, through Connect calls, into a tunnel. A file can be up to 4 GiB, within the account's quota.
   - **Downloads** use one plain `GET` path outside `/rpc/`, `/files/download/<ticket>`, as a browser saves a file only from a navigation.
     - The ticket comes from a Connect call. It works once, for a minute, and only with the panel session that asked for it.
     - The answer is `application/octet-stream` with `Content-Disposition: attachment`, `X-Content-Type-Options: nosniff` and a `sandbox` CSP. An account's HTML or SVG file must never run as a page on the panel's origin.
   - The editor shows text as text, with CodeMirror (Q6), never as HTML. There are no previews in P1.
   - **Audit:** every change is audited with its path: upload, save, create, rename, delete, permissions. Reads and downloads are not, like logs (ADR-0022, Q2).
   - **Later:** extracting and making archives, copying between projects, previews.
7. **Server checks**, on both systems:
   - **SSH:** the browser test adds a key to the project, and the server checks log in with it.
     - A command, and a login with a terminal, both run in the cage: the home alone, another account's file absent, `mkfifo` refused, a three-line `/etc/passwd`.
     - SFTP uploads and downloads.
     - Refused: a password, a key placed in `~/.ssh/authorized_keys`, port forwarding, and the key used for another account.
     - With `sshd` set to `internal-sftp`, SFTP still runs in the cage.
     - After a login, no user manager runs for the account, and the session is in the account's slice.
   - **Terminal:** the browser test opens it, types a command, and reads its output.
   - **File manager:** the browser test uploads a file into the static site's folder, edits it, fetches it through the edge, and deletes it. Links made over SFTP to another home and to `/etc/shadow` lead nowhere. A downloaded `.html` file comes as an attachment.
8. **Pull requests:**
   1. **SSH:** the keys in the contract, store, panel and desired state; the agent's keys files, drop-in, group, login shells and masked user managers; `ik-cage` as a login shell; the connection details; the server checks over SSH and SFTP.
   2. **Tunnels and the web terminal.**
   3. **The file manager.**
   4. **The threat note** (logins, the terminal and the file API), the user guide, and the attacks in the server checks.

## Questions for the owner

The owner took all six recommendations on 2026-12-19.

| | Question | Recommended and decided |
|---|---|---|
| Q1 | **Which SSH server.** (a) The server's own OpenSSH, with Innkeeper's drop-in for accounts only (decision 1). (b) An SSH server of Innkeeper's own, in Go, on another port. | **(a)**. OpenSSH is what people's tools expect, on the usual port, and it separates privileges itself. (b) would add a second network daemon running as root, written and audited by Innkeeper, on a port people must remember. The lab showed that the drop-in changes nothing for the administrator's own logins. |
| Q2 | **Whose SSH keys.** (a) The project's keys: anyone who manages the project adds or removes them, and each shows who added it. (b) Each person's own keys, which work on every project they may manage. (c) Both. | **(a)** for P1. It covers keys for machines too, such as a CI job that deploys, and it is how cPanel works. Under (a), a person who leaves keeps access through keys they added until someone removes them, so the console lists those keys when a staff member is removed. (b) would end that access with their role, and can join with customers' own logins in P2. |
| Q3 | **How the terminal reaches the browser.** (a) Connect: a server stream for what the terminal shows, small calls for keystrokes. (b) A WebSocket. | **(a)**. Everything stays under `/rpc/` with the same sign-in, cross-origin protection and audit, and no library is added. A WebSocket's opening request is a `GET`, which the control plane's cross-origin protection lets through, so it would need checks of its own. If typing feels slow in the browser test, (b) remains. |
| Q4 | **How the file manager reaches files.** (a) As the account: OpenSSH's `sftp-server` in the account's cage, with the agent as its client (decision 6). (b) As root: the agent opens paths without following links, as the edge does (`internal/webfs`, the plan's wording). | **(a)**. The kernel checks the account's own permissions and quota, and links resolve only in its cage, so there is no new file code running as root. Root's writes would bypass quotas and permission bits, and every operation would have to repeat checks that the kernel makes for the account. The lab ran it as the agent would. |
| Q5 | **What the audit keeps of terminal sessions.** (a) Who opened one, on which project, when, and for how long. (b) That, and a recording of what was shown, kept 30 days. | **(a)**. A recording holds whatever passes through the terminal, such as passwords and customers' data, and takes space. ADR-0022 promised that terminal sessions are audited; (a) keeps that promise. Recordings can come with the support tools of later phases, if needed. |
| Q6 | **New dependencies.** (a) xterm.js and its fit add-on (MIT), CodeMirror 6 (MIT, loaded only with the editor) and `github.com/pkg/sftp` (BSD-2-Clause, an SFTP client). (b) The same without CodeMirror: a plain text box as the editor. | **(a)**. A terminal needs a terminal emulator, and SFTP's protocol is too large to write again. An editor without line numbers or syntax colours is hard to use for PHP and configuration files. Both inject styles, which the panel's CSP allows (`style-src 'unsafe-inline'`). |

## Lab (2026-12-19)

On Ubuntu 24.04 in Claude's container: OpenSSH 9.6p1 and bubblewrap 0.9.0, with two accounts, today's `ik-cage`, and a short script as their login shell that maps `sshd`'s calls onto it. The container has no systemd and no SELinux, and does not restrict user namespaces as Ubuntu's AppArmor does. Those, logind and AlmaLinux are for the server checks.

| What was tried | Result |
|---|---|
| A `Match Group` block in a drop-in, read with `sshd -T` for root and for an account | Only the account got the block's settings; root kept its own. The main file's lines after its `Include` still applied to everyone, its `Subsystem` line included, which `sshd` refuses inside a `Match`. OpenSSH 8.7's source (AlmaLinux 9) also restores the including file's `Match` state after each `Include` |
| A command over SSH as an account, through the cage | Ran in the cage: its own home only, the other account's file not found, a three-line `/etc/passwd`, no `/etc/shadow`, `mkfifo` refused, PID 1 bubblewrap |
| A login with a terminal | Bash in the cage, on the terminal. At first the cage ran the login shell from `/etc/passwd` inside itself, which is now the cage: it must run bash |
| A key the account placed in `~/.ssh/authorized_keys` | Refused |
| An account with no keys file | Refused |
| Port forwarding (`ssh -W`) | Refused |
| SFTP through the cage: list `/home`, fetch the other account's file, make links to `/etc/shadow` and to that file, then fetch them | Only its own home listed; nothing fetched; the links led nowhere |
| `sshd` set to `internal-sftp`, with the forced command | SFTP still went through the cage (the command came as `internal-sftp ` with a trailing space) |
| The same without the forced command | `internal-sftp` ran in `sshd`, **outside the cage**: `ls /home` listed every home on the server |
| bash as the login shell, with the cage as the forced command | bash ran the account's `~/.bashrc` **outside the cage** first |
| Root driving `sftp-server` in the account's cage with an SFTP client, as the agent would | Listing, upload, rename, permissions and a new folder worked, as the account; links resolved inside the cage; `/etc/hostname` could not be deleted |
| Root holding a pseudo-terminal with the account's shell in the cage on it, as the agent would | The shell ran as the account in the cage; a resize reached it (40 by 132); `mkfifo` refused |

## Consequences

- **Innkeeper changes the server's `sshd` for accounts only**, through one drop-in it checks before every reload.
  - A setting the administrator adds can still block accounts' logins. The agent reports it rather than overriding it.
  - A server without OpenSSH's server cannot offer SSH, and says so. The agent does not install it, as the administrator already has a way in.
- **Every account's login shell is the cage**, so on Ubuntu its AppArmor profile is on the path of every account's SSH login, and on AlmaLinux its file context is. The server checks cover both.
- **The agent keeps processes per session**, pseudo-terminals and `sftp-server`s, apart from its reconcile worker. They end when the agent restarts.
- **The control plane holds streams open** for terminals, and serves one path outside `/rpc/` for downloads.
- **Three new dependencies** (Q6), pinned like the others.
- **Known gaps for the threat note:**
  - the cage is the only isolation for shells, terminals and files, and the kernel is shared (ADR-0005);
  - under Q2's (a), keys outlive the person who added them until someone removes them;
  - terminal content is not recorded (Q5);
  - with a fast connection, a terminal or a download can use the server's bandwidth up to the account's limits, which do not cover the network yet (ADR-0005, point 5).

## Alternatives considered

- **OpenSSH's own jail** (`ChrootDirectory` with `internal-sftp`): the chroot must be owned by root, so an account's own home cannot be it, and it covers SFTP only, not shells.
- **bash as the login shell, with the cage as the forced command**: bash runs the account's `~/.bashrc` before the forced command, outside the cage (lab).
- **An SSH server of Innkeeper's own** (Q1, b).
- **Each person's own keys** (Q2, b).
- **A WebSocket for the terminal** (Q3, b).
- **The file manager as root, with no-follow rules** (Q4, b).
- **An Innkeeper helper for files, run as the account**: the same isolation as `sftp-server`, but a new protocol and new code to review, where OpenSSH's server already exists.
- **Short-lived SSH certificates signed by Innkeeper**: no keys to remove, but a certificate authority to keep safe and clients to set up. It may suit people's own logins later.
