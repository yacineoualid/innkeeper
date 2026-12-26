# Servers

An installation is one control plane and any number of servers. Each server runs the Innkeeper agent, `innkeeperd`. The agent connects out to the control plane and keeps the connection open. This guide covers adding a server, what the **Servers** page shows, and removing a server. The decisions behind it are in [ADR-0012](../adr/0012-node-enrollment-and-agent-stream.md).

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

1. In the Admin console, open **Servers**.
2. Under **Add a server**, choose the server's roles, then **Create join token**. Confirm with your passkey if asked.
3. Copy the command shown. It looks like `sudo innkeeperd join ikjoin_…`. The token works **once**, for **one hour**, and is shown only now.
4. Run the command on the new server. It joins the installation, then enables and starts the agent. On a fresh server, run the installer with the token instead: `sudo bash install.sh --join ikjoin_…`. See [Installation](installation.md#add-a-secondary-server).
5. The server appears on the **Servers** page within a few seconds and turns **Online**.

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

## The Servers page

You need a role that can see servers:

| Role | See servers and tokens | Add and remove servers |
|---|---|---|
| Owner | yes | yes |
| System administrator | yes | yes |
| Support, Auditor | yes | |
| Billing | | |

Each server shows its status, its roles, its system (operating system, kernel, processors and memory), when it joined and was last heard from, its agent version and address, and when its certificate expires. The page refreshes every 15 seconds, or every 5 while a join token is open.

| Status | Meaning |
|---|---|
| **Online** | The agent was heard from in the last 90 seconds. Agents send a heartbeat every 30 seconds. |
| **Offline** | The agent has not been heard from for 90 seconds or more. |
| **Not connected yet** | The server joined, but its agent has never connected. |
| **Removed** | The server was removed. Tick **Show removed servers** to list it. |

A warning lists the checks a server fails, such as cgroup v2 not being mounted. Such a server can join, but it cannot host accounts until the problem is fixed. The checks are:

- a supported operating system (Ubuntu 24.04 or AlmaLinux 9);
- cgroup v2, with the `cpu`, `io`, `memory` and `pids` controllers;
- `fs.protected_hardlinks` set to 1, the default on both systems;
- no `user_allow_other` line in `/etc/fuse.conf`.

The last two keep one hosting account from reading another's files through the web server ([ADR-0017](../adr/0017-web-server-file-access.md)).

Open join tokens are listed under the form, with who made them and when they expire. **Cancel token** makes one unusable at once.

## Remove a server

Choose **Remove** next to the server, then confirm, with your passkey if asked. The control plane refuses the server's certificate from then on and closes its connection. Nothing on the server is changed: hosting accounts on it keep their Linux users and files there, and show as **Server removed** in the console.

To use the server again, make a new token and run `sudo innkeeperd join --force <token>` on it. It joins as a new server.

Making a token, cancelling one, a server joining and removing a server are all recorded in the audit log.

## Back up the key file

At its first start, `innkeeper-core` makes the installation's certificate authority. The authority's private key is stored in the database, encrypted with a *key-encryption key* kept in a file: `/var/lib/innkeeper/core/kek` (setting `INNKEEPER_KEY_FILE`).

**Once there is a place for backups, both are in [Innkeeper's own backup](recovery.md), which is encrypted.** Without one, back up this file with the database, but keep the copies apart. A database backup alone cannot sign certificates for servers. If you restore the database without the key file, `innkeeper-core` refuses to start and asks for the file.

## If something goes wrong

| Message or sign | What to do |
|---|---|
| `innkeeperd join` says "this join token is invalid, expired, cancelled or already used" | Make a new token in **Servers**. |
| `innkeeperd join` cannot connect (connection refused or timed out) | Check that port 8444 on the control plane is open to this server, and that the agent address (in the token) is right. |
| "the control plane's certificate does not come from the CA named in the join token" | The server reached another machine than your control plane. Check the agent address and DNS. |
| "this server has already joined" | It is already part of an installation. Remove it in the console first, then join with `--force`. |
| A server stays **Not connected yet** | On the server: `systemctl status innkeeperd` and `journalctl -u innkeeperd`. |
| A server is **Offline** | Same as above. The agent reconnects by itself, waiting up to a minute between attempts. |
| The agent log says "the control plane refused this server" | The server was removed, or its certificate replaced. Join it again with a new token and `--force`. |
| The agent log says "the node certificate has expired" | The server was offline for over 30 days. Remove it in the console, then join it again. |
| The agent's version is refused | The agent must not be newer than the control plane, nor more than one minor version older. Upgrade the older one. |
| `innkeeper-core` says the CA "was sealed with another key-encryption key" | Restore `/var/lib/innkeeper/core/kek` from your backup. A new key cannot open the old authority. With the recovery kit, [Innkeeper puts back both](recovery.md#putting-innkeepers-database-back). |
