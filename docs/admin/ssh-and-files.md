# SSH, files and the terminal

A project's user on its server can be reached over SSH and SFTP with keys that the panel manages ([ADR-0024](../adr/0024-ssh-files-and-terminal.md)). Shells and SFTP run in the project's sandbox, `ik-cage`, which sees the project's own files only ([ADR-0005](../adr/0005-account-isolation.md)). The panel also has a terminal and a file manager in the same sandbox. What could go wrong, and how Innkeeper meets it, is in the [threat note on SSH, the terminal and the file manager](../security/threat-note-ssh-terminal-files.md).

## SSH keys

Each project has its own keys, in its section **Files**, under **Other ways in → With a key**. Anyone who manages the project adds or removes them, and each key shows its type, its SHA-256 fingerprint, who added it and when.

| Role | See the keys | Add and remove keys |
|---|---|---|
| Owner | yes | yes |
| System administrator | yes | yes |
| Billing, Support, Auditor | yes | |

- **Adding a key asks for your passkey**, if you have not used it in the last 10 minutes: a key gives lasting access outside the panel.
- Paste one **public** key, as a `.pub` file has it, such as the contents of `~/.ssh/id_ed25519.pub`. The panel refuses a private key before it leaves your browser.
- **Accepted types:** Ed25519, ECDSA (P-256, P-384, P-521), FIDO security keys (`sk-ssh-ed25519@openssh.com`, `sk-ecdsa-sha2-nistp256@openssh.com`), and RSA of at least 2048 bits. Not DSA, nor certificates.
- Options written before the key, such as `command="…"`, and its comment are dropped. Innkeeper writes the key with its own options and the name you give it.
- A project can have **20 keys**, and the same key once. Another project may have the same key.
- **Removing a key** stops it signing in once the server applies the change. Sessions already open continue.
- Adding and removing keys is recorded in the audit log (`hosting.ssh_key_added`, `hosting.ssh_key_removed`), with the key's fingerprint.

Keys belong to the project, not to the person who added them, so keys for machines, such as a deployment job, work the same way. A person who leaves the team keeps access through keys they added until someone removes them. When you remove a staff member, the console lists the keys they added, with their projects, so that you can remove the ones that should go.

## Connecting

**Other ways in** shows the command to connect, such as `ssh alice@203.0.113.10`, with `-p` when the server's SSH port is not 22. The project's name is its user on the server, and the host is the server's public IPv4 address from the settings. SFTP clients, such as FileZilla, use the same host, port, user and key. There are no passwords. For programs that only know FTP, there is [FTP with encryption](ftp.md).

**The first time you connect** has the server's host key fingerprints, such as `ED25519 SHA256:…`. Your client shows one of them then: check that it matches before you accept it.

A key works once the server has applied the change, usually within seconds.

## The terminal

**Files → Other ways in** has the **Command line**, for people who manage the project (Owner, System administrator). **Open the command line** starts a shell as the project's user on its server, in its sandbox: bash, in the project's home, seeing its own files only, as over SSH.

- It needs no SSH key and no open port: the panel reaches the server through the agent's own connection.
- A person may have **4 terminals** open at once, and a server runs at most **16**.
- A terminal closes after **30 minutes without input**, after **12 hours** in any case, when you close it or leave the page, and when the server's agent restarts. Closing it ends the shell and anything it started.
- **Opening and closing are recorded** in the audit log (`hosting.terminal_opened`, `hosting.terminal_closed`, with how long it was open and why it closed). What you type and what it shows are not recorded.
- The shell runs in the project's slice, so the project's CPU, memory and process limits apply.

How it works: the panel asks the control plane, which asks the server's agent. The agent starts the shell on a pseudo-terminal that it holds, with `systemd-run --scope` in the account's slice, and opens a second stream to the control plane for it, a tunnel ([ADR-0022](../adr/0022-agent-requests.md), decision 6). What the terminal shows reaches the browser as a stream; what you type goes up in small calls, in order.

## The file manager

A project's section **Files** opens with its files, for people who manage the project (Owner, System administrator). It works on them as the project's user, in its sandbox, through OpenSSH's `sftp-server`: it can do what SFTP can do as that user, and nothing more.

- **It begins in the folder of the first site**, the one that visitors see. The other sites and **All files**, which is the project's home, are beside the list, or above it on a phone. Click on a folder to open it, and on the path above the list to go back. The browser's own button goes back, too.
- **Click on a file, and it shows at the side**, on a phone as a page of its own: its beginning, or the picture that it is, and what you can do with it. Of files that are known for passwords, such as `wp-config.php` and `.env`, nothing is shown there. Nor is anything of a text of more than 64 KiB, or a picture of more than 8 MiB. As long as no file is chosen, the open folder is at the side.
- **Find a file** looks for a name in the open folder and all that is in it. Parts of a name are enough. The project does that itself, in its sandbox: it stops after 20 seconds, and names 200 files at most.
- **Edit** opens a file in the editor, with line numbers and colours for PHP, HTML, CSS, JavaScript, JSON, Markdown, YAML and XML. **Save**, or Ctrl-S (⌘-S on a Mac), writes it back. The editor keeps the file's line endings (Windows' or Unix's) and its byte order mark. It opens UTF-8 text of up to 2 MiB; for other files, use the terminal or SFTP. Whoever leaves changes that are not saved is asked first.
- A save replaces the whole file. If the file changed on the server after you opened it, the save overwrites that change.
- **New file** and **New folder** make them in the folder you are in; a new file opens in the editor.
- **Upload** sends files of up to **4 GiB** each into the folder you are in. You can also drop files on the page, and whole folders: these are made first, with what is in them. They go one at a time, with their progress, and can be cancelled. A file of the same name is replaced only if you say so. For more than 1,000 files, use SFTP. Keep the page open until they are done.
- **Download** saves a file of up to 4 GiB. A folder comes as one ZIP file, of up to 4 GiB and 100,000 files. Links in it are left out, as they can lead anywhere.
- **As it was before** has the file, or the folder, as it was in one of the [backups](backups.md): how large it was then, to download, and to put it in the place of what is there. How it is now is backed up first, and kept for 7 days.
- **Rename, or move** takes its new path from the home, and **Who may read and change it** its permissions, in octal, such as `644`.
- **Delete** deletes: there is no bin. It says before whether the last backup has the file as it is. Deleting a folder deletes everything in it, after a confirmation.

What it can reach, and how it changes files:

- **Paths are relative to the project's home**, such as `sites/blog/public`. Nothing outside the home is reached: the control plane refuses absolute paths and `..`, the agent checks the server's path again, and `sftp-server` runs in the cage, which sees the project's home only.
- **Links are never followed** to delete, to change permissions, to open or to save. A listing shows where each link points.
- **A save** writes a new file beside the old one, then puts it in the old one's place with the old one's permissions, so a site never reads half a file. A transfer that stops leaves the old file as it was. Saving a new file refuses one that is there; a rename refuses a name that is taken.
- **Permissions** are the bits up to `0777`: no setuid, setgid or sticky bit.
- A folder that is not empty is deleted only when you ask for what is in it too. That must finish within a minute: if it does not, it stops, part of the folder may be gone, and the panel says so. Delete large folders, such as `node_modules`, from the terminal.
- A listing shows folders first, then the rest, by name. A folder with very many entries is cut short at about 900 KiB of entries, and says so.
- **An upload** is written beside its place and put there only once whole, like a save: an upload that stops, is cancelled, or has no new bytes for 2 minutes leaves nothing behind. A person can have 4 uploads under way.
- **A download** goes through a link that works once, for a minute, and only in the panel session that asked for it. The file comes as an attachment (`application/octet-stream`, `X-Content-Type-Options: nosniff`, and a `sandbox` Content-Security-Policy), so an HTML or SVG file in a project never runs as a page on the panel's address.
- **Changes are recorded** in the audit log, with their paths from the home: `hosting.file_written` (with the size and whether the file is new), `hosting.file_uploaded` (with the size and whether it replaced a file), `hosting.directory_made`, `hosting.file_renamed`, `hosting.file_deleted` (with `finished: false` when a delete ran out of time) and `hosting.file_mode_changed`. Listing, finding, opening and downloading files are not recorded.

Who sees what: people who manage projects can read every project's files, its secrets such as `wp-config.php` included. Changes are recorded; reads, downloads and what passes through a terminal are not. Give the Owner and System administrator roles only to people you trust with that.

How it works: for each person and project, the agent starts `sftp-server` as the account in its cage, as it starts the terminal's shell, and speaks SFTP to it. That session stays for 5 minutes after its last use, and a server keeps at most 32. The bytes of a file that is opened, saved, uploaded or downloaded go through a tunnel, not in the request: an upload comes to the control plane in calls of 1 MiB, and a download is a plain `GET` of `/files/download/<ticket>`, as browsers save files only from a link. A download that is paused for ten minutes ends.

## On the server

Innkeeper uses the server's own OpenSSH, and changes it for hosting accounts only ([ADR-0024](../adr/0024-ssh-files-and-terminal.md)). Your own logins, as root or as your administrator user, keep their settings.

- **Every account's login shell is the cage**, `/usr/libexec/innkeeper/ik-cage`, listed in `/etc/shells`. A shell, a command and SFTP all run in it: the project's home and nothing else under `/home`, part of `/etc`, its own `/tmp` and processes, and no named pipes. Inside, the shell is bash. `su - <project>`, as root, lands in the cage too.
- **Every account is in the `innkeeper-accounts` group**, which the agent's package makes.
- **The agent writes one file for sshd**, `/etc/ssh/sshd_config.d/00-innkeeper.conf`, with a single `Match Group innkeeper-accounts` block. For accounts only, it sets:
  - keys from `/etc/innkeeper/ssh/authorized_keys/<project>`, a file only root writes, never from the home's `~/.ssh/authorized_keys`;
  - no passwords or keyboard-interactive logins;
  - no forwarding of any kind (`DisableForwarding`), no tunnels, no `~/.ssh/rc`, at most 4 sessions per connection;
  - `ForceCommand /usr/libexec/innkeeper/ik-cage -ssh`, so that SFTP runs in the cage even where sshd is set to `internal-sftp`.
- The agent checks the file with `sshd -t` before it reloads sshd, and takes it out again if the check fails. It then reads the settings that apply to each account with `sshd -T`.
- **Each key** is written with the options `restrict,pty` and its name as the comment.
- **No systemd user manager runs for an account.** logind starts one for a user's first login. It would run outside the cage, so the agent masks `user@<uid>.service` for each account. SSH sessions still go in the account's slice, with its limits.
- The server's SSH port and host keys are among the facts the agent reports.

Removing a project removes its keys file and the mask. Removing the `innkeeper-agent` package removes the sshd file and the `/etc/shells` entry.

To look at it, on the server:

```bash
sudo cat /etc/ssh/sshd_config.d/00-innkeeper.conf
sudo sshd -T -C user=alice,host=localhost,addr=127.0.0.1 | grep -E '^(forcecommand|authorizedkeysfile|passwordauthentication) '
sudo cat /etc/innkeeper/ssh/authorized_keys/alice
systemctl is-enabled user@100000.service   # masked
```

### When a project's SSH is not ready

The project's state in the panel says why:

| Reason | What it means | What to do |
|---|---|---|
| `SshNotAvailable` | The project has keys, but the server has no OpenSSH server. | Install `openssh-server`. |
| `SshNotConfigured` | The server's sshd settings do not pass `sshd -t`, so Innkeeper's file was taken out again. The message quotes sshd. | Fix the setting that sshd names; the agent tries again. |
| `SshOverridden` | A setting of the server's own wins over Innkeeper's for the project's user: an earlier `Match` block, or `AllowUsers`, `AllowGroups`, `DenyUsers` or `DenyGroups`. The message names it. Every project shows it, keys or not, as a key planted in a home could then sign in. | Change that setting so that it leaves the `innkeeper-accounts` group to Innkeeper's file. |
