# SSH, files and the terminal

A project's user on its server can be reached over SSH and SFTP with keys that the panel manages ([ADR-0024](../adr/0024-ssh-files-and-terminal.md)). Shells and SFTP run in the project's sandbox, `ik-cage`, which sees the project's own files only ([ADR-0005](../adr/0005-account-isolation.md)). A web terminal and a file manager in the panel follow in later versions.

## SSH keys

Each project has its own keys, under **SSH and SFTP** on the project's page. Anyone who manages the project adds or removes them, and each key shows its type, its SHA-256 fingerprint, who added it and when.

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

The section shows the command to connect, such as `ssh alice@203.0.113.10`: the project's name is its user on the server, and the host is the server's public IPv4 address from the settings. SFTP clients, such as FileZilla, use the same host, user and key. There are no passwords.

This version keeps the keys and sends them to the project's server in its desired state. The agent of the next version writes them, sets up OpenSSH for projects, and makes logins work.
