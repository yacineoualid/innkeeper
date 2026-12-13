# Install Innkeeper

The installer sets up a server in one command. On the **main server** it installs the control plane, its database and the agent, then prints the link that creates the first administrator. On each **secondary server** it installs only the agent and joins it to the main server. The decisions behind it are in [ADR-0014](../adr/0014-installer-setup-wizard-and-profiles.md).

Innkeeper is in milestone P0: install it on test servers, not for real use yet.

## What you need

- A fresh server with **Ubuntu 24.04** or **AlmaLinux 9**, on x86_64 or arm64, with root access.
- At least **2 GB of memory** (4 GB recommended) and **10 GB free** on `/` and `/var` (a 40 GB disk recommended).
- No other control panel, such as cPanel, Plesk, DirectAdmin, Webmin, HestiaCP, CyberPanel or ISPConfig.
- A **host name** for the server, such as `host1.example.com`, and its clock set by NTP.
- For passkeys, either a host name for the panel with a trusted certificate, or an SSH tunnel from your computer (see [Without a certificate](#without-a-certificate)).

## Get the installer

The installer is `packaging/install/install.sh` in the source code. It will be published with each release. Read it before you run it as root.

Until the first release, build the packages yourself (see [CONTRIBUTING.md](../../CONTRIBUTING.md)) and copy them to the server with the script:

```bash
make package
```

```bash
scp dist/*.deb dist/*.rpm packaging/install/install.sh root@your-server:/root/innkeeper/
```

Then add `--from /root/innkeeper` to the commands below. Without `--from`, the installer downloads the packages from the latest GitHub release and checks them against the release's `SHA256SUMS`; `--version v0.1.0` picks a release.

## Check the server first

```bash
bash install.sh --check
```

This only runs the checks and changes nothing. Each check reports **pass**, **warn** or **FAIL**. A failure stops the install; a warning does not.

| Check | Fails when | Warns when |
|---|---|---|
| Root | Not run as root | |
| Operating system | Not Ubuntu 24.04 or AlmaLinux 9 (add `--unsupported-os` to try another with apt or dnf) | |
| Processor | Not x86_64 or arm64 | |
| systemd and cgroup v2 | Either is missing | |
| Memory | Under 2 GB | Under 4 GB |
| Disk | Under 10 GB free on `/` or `/var` | The disk holding `/home` is under 40 GB, or `/home` is not on ext4 or XFS |
| Other control panels | One is installed | |
| Ports | 8443 or 8444 is taken (main server only) | 80 or 443 is taken |
| Host name | | It is not a fully qualified domain name |
| Clock | | It is not synchronised |
| Network | | No public IPv4 address (the server is behind NAT), or outbound port 25 is blocked |

The memory and disk limits leave room for what the kernel and the file system keep, so a server sold with 2 GB of memory passes.

## Install the main server

### With a host name and certificate

```bash
sudo bash install.sh --public-url https://panel.example.com:8443 \
  --tls-cert /root/panel.crt --tls-key /root/panel.key
```

Until the edge arrives in milestone P1, the panel itself serves HTTPS, on the port in the URL. That port must be above 1024 and is not 8444, which agents use. The certificate must name the URL's host; the installer copies it to `/etc/innkeeper/tls/`.

### Without a certificate

```bash
sudo bash install.sh
```

The panel then listens on `127.0.0.1:8443` only. From your computer, open a tunnel, then open the setup link in your browser:

```bash
ssh -L 8443:localhost:8443 root@your-server
```

Passkeys made on `localhost` do not work under a domain later. To use a domain from the start, run the installer again with `--public-url`, `--tls-cert` and `--tls-key` before you open the link.

### What the installer does

1. Installs PostgreSQL from the operating system (version 16 on both systems) and creates the `innkeeper` role and database. The control plane connects over the local socket as the `innkeeper` system user, so no password is stored. If `INNKEEPER_DATABASE_URL` in `/etc/innkeeper/core.env` points elsewhere, this step is skipped.
2. Installs the `innkeeper-agent` and `innkeeper` packages.
3. Writes the public URL and certificate to `/etc/innkeeper/core.env`. Without a public URL, it sets the address other servers join through (`INNKEEPER_AGENT_ADDRESS`) to this server's public IPv4 address and port 8444.
4. Opens TCP port 8444, and the panel's port when it has a certificate, if firewalld or ufw is on.
5. Enables and starts `innkeeper-core`.
6. Joins this server's agent with every role, over `127.0.0.1`, so it works before DNS points at the server. Setup then keeps the roles you choose.
7. Stores the answers of `--config`, if given (see below).
8. Prints the setup link, with a QR code if `qrencode` is installed.

The link works **once**, within **24 hours**. To get a new one:

```bash
sudo -u innkeeper innkeeper-core setup-url
```

Open it to create the first administrator with a passkey, then answer the setup questions. See [Setup and Settings](setup-and-settings.md).

## Answer the setup questions in a file

To install without clicking through the wizard, put the answers in a YAML file and pass it with `--config`:

```bash
sudo bash install.sh --config setup.yaml --s3-secret-file s3.key --ai-key-file ai.key
```

- [`packaging/install/setup.example.yaml`](../../packaging/install/setup.example.yaml) lists every field, with comments. The names are those of the wizard's answers; choices can be short, such as `purpose: own` or `roles: [web, mail-mx]`.
- The file is read strictly: an unknown or repeated field is an error, with its line number.
- Secrets never go in the file. The S3 secret key and the AI provider's key come from their own files.
- Every step whose answers are complete is marked done. You still create your passkey in the browser; the wizard then opens at the first step left, or at the review.

The same works later, on the main server:

```bash
sudo -u innkeeper innkeeper-core setup-answers --file setup.yaml
```

The `innkeeper` user must be able to read the files. It prints a summary of what is still missing.

## Add a secondary server

1. In the main installation's console, open **Servers** and create a join token with the server's roles.
2. On the new server, run the installer with the token:

   ```bash
   sudo bash install.sh --join ikjoin_…
   ```

   With `--join -`, it reads the token from standard input, which keeps it out of the shell history.

The installer checks the server, installs only the agent and joins. If a control plane is running on this server, for example because the installer ran without `--join` first, it is stopped and disabled. Its data stays: remove the `innkeeper` package and its database if you do not need them.

A server that already joined another installation is refused. Remove it there first, then add `--force`. See [Servers](servers.md) for what joining does.

## Upgrade

Run the installer again with the same options. It upgrades the packages and keeps the data, the settings and the join. On a secondary server, it upgrades only the agent.

## Files

| Path | What |
|---|---|
| `/var/log/innkeeper-install.log` | What the package managers printed, for every run (mode 0600) |
| `/etc/innkeeper/core.env` | The control plane's settings (root and the `innkeeper` group) |
| `/etc/innkeeper/tls/` | The panel's certificate and key, when given |
| `/var/lib/innkeeper/core/kek` | The key-encryption key: back it up apart from the database. See [Servers](servers.md#back-up-the-key-file) |
| `/var/lib/innkeeper/agent/` | The agent's key, certificate and cached state |

## If something goes wrong

| Message | What to do |
|---|---|
| "FAIL … is not supported" | Use Ubuntu 24.04 or AlmaLinux 9, or add `--unsupported-os` to try anyway. |
| "Port 8443 is in use by …" | Stop that program, or choose another port in `--public-url`. |
| "Failed: …" followed by log lines | A command failed; the end of `/var/log/innkeeper-install.log` says why. Fix it and run the installer again. |
| "the downloaded packages do not match the release's SHA256SUMS" | Nothing was installed. Run it again; if it repeats, report it, since the download may have been tampered with. |
| "innkeeper-core did not start" | The installer shows the service's last log lines. Check `/etc/innkeeper/core.env`, then `journalctl -u innkeeper-core`. |
| "This server has already joined the installation at …" | Remove the server on that installation's **Servers** page, then run the installer with `--join TOKEN --force`. |
| "this is not a join token" | Copy the whole token again from **Servers**; it starts with `ikjoin_`. |
| "Setup is done. Sign in at …" | An administrator exists already. Sign in, or use a recovery link: see [Staff and roles](staff-and-roles.md). |
