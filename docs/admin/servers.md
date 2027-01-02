# Servers

An installation is one control plane and any number of servers. Each server runs the Innkeeper agent, `innkeeperd`. The agent connects out to the control plane and keeps the connection open. This guide says how to add a server, what the pages show, and how to take one out. The decisions behind it are in [ADR-0012](../adr/0012-node-enrollment-and-agent-stream.md).

The [installer](installation.md) adds the main server itself, with every role; setup then keeps the roles you choose. If you install by hand, add the control plane's own server the same way as the others.

What the roles do today:

- **web**: [hosting accounts](hosting-accounts.md) are placed there, with everything they have: sites, databases and apps;
- **edge**: it gets the settings of [the edge](edge.md), and shows its state;
- **dns**: it is a [name server](domains.md#a-second-name-server) for all domains here. This is what a second server is good for;
- **mail-mx**, **mail-store** and **mail-out**: the server of a project needs them for the project's [mail](mail.md).

The other roles are recorded for later versions.

## Before you start

- On the control plane, open **TCP port 8444** to the servers you will add. Agents connect to it; the control plane never connects to them.
- Servers dial the address that servers use to reach the control plane, the *agent address*. The installer sets it to the main server's public IPv4 address and port 8444. Without that, it is the host of the public URL (`INNKEEPER_PUBLIC_URL`) on port 8444. Set `INNKEEPER_AGENT_ADDRESS` in `/etc/innkeeper/core.env` if servers use another name or a private address, for example `10.0.0.2:8444`, then restart `innkeeper-core`. Join tokens made before the change still name the old address.
- On the new server: Ubuntu 24.04 or AlmaLinux 9, with its clock set by NTP. The installer's `--join` option installs the agent and joins in one step; by hand, install the `innkeeper-agent` package first.
- Without a public URL, the installer sets the agent address to the main server's public IPv4 address and port 8444, and opens port 8444 if firewalld or ufw is on. [Innkeeper's own firewall](firewall.md) opens it while a join token is open, and as long as there are other servers.

## Add a server

1. In the console, open **Servers**, and choose **Add a server**.
2. Say what it is for:
   - **Websites**: with their databases, apps and mail. New projects can go there.
   - **A second name server**: so that your domains are found while the first one is away.
   - **Choose each job…**: for whoever knows what each of them does.
3. **Show the command**. Confirm with your passkey if asked. The command works **once**, for **one hour**, and is shown only now.
4. Run it on the new server. It loads the installer of the version that you have, and runs it. If the agent is installed there already, take the shorter command under **If it has the agent already**.
5. The window says when the server is there. You can close it before that: until the server has called, the list says that it is awaited, and **Take it back** makes the command unusable at once.

To make a token on the control plane's own server instead, for example in a script:

```bash
sudo -u innkeeper innkeeper-core join-token --roles web,database
```

The roles are `control`, `edge`, `web`, `database`, `mail-mx`, `mail-store`, `mail-out`, `dns`, `backup`, `build` and `gateway`, or `all` for every one.

`innkeeperd join` can also read the token from standard input, which keeps it out of the shell history:

```bash
sudo innkeeperd join -
```

### What joining does

- The agent makes a private key on the server. The key never leaves the server.
- It connects to the agent address and checks that the control plane's certificate comes from the installation's own certificate authority. The token carries that authority's fingerprint, so a server cannot be tricked into joining another control plane.
- The control plane uses up the token and signs a certificate for the server. The certificate is valid for 30 days and is renewed automatically after 20 days.
- The agent keeps its key, its certificate and the authority's certificate in `/var/lib/innkeeper/agent`, readable by root only. It also keeps there what it was last asked to set up, in `desired.json`.

## The list

You need a role that can see servers:

| Role | See servers | Add, change and take out servers |
|---|---|---|
| Owner | yes | yes |
| System administrator | yes | yes |
| Support, Auditor | yes | |
| Billing | | |

Each server has one line: what it does, how many sites it has, how busy it was in the last ten minutes, how full its memory and its fullest disk are, and its system. What needs somebody is lit above the list, such as a disk that fills up. The page looks by itself every 15 seconds, or every 5 while a server is awaited.

| | Meaning |
|---|---|
| A green dot | The agent was heard from in the last 90 seconds. Agents call every 30 seconds. |
| A yellow dot | It is there, and something about it needs somebody. |
| **Does not answer** | The agent has not been heard from for 90 seconds or more. |
| **Has not called yet** | The server joined, but its agent has never connected. |
| **Removed** | Somebody took it out. The line below the list shows these. |
| **Lacks something** | It does not meet every requirement. Its page says what is missing. |

A server that lacks something can join, but it cannot host accounts until that is mended. Looked at are:

- a supported operating system (Ubuntu 24.04 or AlmaLinux 9);
- cgroup v2, with the `cpu`, `io`, `memory` and `pids` controllers;
- `fs.protected_hardlinks` set to 1, the default on both systems;
- no `user_allow_other` line in `/etc/fuse.conf`.

The last two keep one hosting account from reading another's files through the web server ([ADR-0017](../adr/0017-web-server-file-access.md)).

## One server

Its page has three parts:

- **How it does**: how busy and how full it is, now and [over time](monitoring.md#a-server), what was promised to its projects, what runs, and what it is.
- **What it does**: its [websites and their certificates](edge.md), [mail](mail.md#for-whoever-looks-after-the-server) and spam, [FTP](ftp.md), [disk limits](disk-limits.md), [viruses](harmful-files.md#clamav), and the way to take it out. Each is a sentence that says what holds now.
- **Who gets in**: [which ports are open](firewall.md), for what, and for whom.

**More → Restart it…** restarts it. Its sites and apps are away until it is back, usually for about a minute, and so is the panel if it runs there. The page says when it is back.

## Take a server out

On its page, at **What it does**, choose **Take it out…**. The window says how many projects are on it. Confirm, with your passkey if asked. The control plane refuses the server's certificate from then on and closes its connection. Nothing on the server is changed: hosting accounts on it keep their Linux users and files there, and show as **Server removed** in the console.

The main server, with the panel on it, cannot be taken out while it is there: nobody would be left to ask.

To use the server again, add it once more, and run `sudo innkeeperd join --force <token>` on it. It joins as a new server.

Making a command, taking one back, a server that joins and one that is taken out are all in the audit log.

## Back up the key file

At its first start, `innkeeper-core` makes the installation's certificate authority. The authority's private key is stored in the database, encrypted with a *key-encryption key* kept in a file: `/var/lib/innkeeper/core/kek` (setting `INNKEEPER_KEY_FILE`).

**Once there is a place for backups, both are in [Innkeeper's own backup](recovery.md), which is encrypted.** Without one, back up this file with the database, but keep the copies apart. A database backup alone cannot sign certificates for servers. If you restore the database without the key file, `innkeeper-core` refuses to start and asks for the file.

## If something goes wrong

| Message or sign | What to do |
|---|---|
| `innkeeperd join` says "this join token is invalid, expired, cancelled or already used" | Make a new command in **Servers**. |
| `innkeeperd join` cannot connect (connection refused or timed out) | Check that port 8444 on the control plane is open to this server, and that the agent address (in the token) is right. |
| "the control plane's certificate does not come from the CA named in the join token" | The server reached another machine than your control plane. Check the agent address and DNS. |
| "this server has already joined" | It is already part of an installation. Take it out in the console first, then join with `--force`. |
| A server stays at **Has not called yet** | On the server: `systemctl status innkeeperd` and `journalctl -u innkeeperd`. |
| A server **does not answer** | Same as above. The agent reconnects by itself, waiting up to a minute between attempts. |
| The agent log says "the control plane refused this server" | The server was removed, or its certificate replaced. Join it again with a new token and `--force`. |
| The agent log says "the node certificate has expired" | The server was away for over 30 days. Take it out in the console, then add it again. |
| The agent's version is refused | The agent must not be newer than the control plane, nor more than one minor version older. Upgrade the older one. |
| `innkeeper-core` says the CA "was sealed with another key-encryption key" | Restore `/var/lib/innkeeper/core/kek` from your backup. A new key cannot open the old authority. With the recovery kit, [Innkeeper puts back both](recovery.md#putting-innkeepers-database-back). |
