# Install Innkeeper

The installer sets up a server in one command. On the **main server** it installs the control plane, its database and the agent, then prints the link that creates the first administrator. On each **secondary server** it installs only the agent and joins it to the main server. The decisions behind it are in [ADR-0014](../adr/0014-installer-setup-wizard-and-profiles.md).

**Innkeeper is an alpha**: [what that means](../alpha.md). If this is your first server, [the guide for it](first-server.md) goes from here to your first apps.

## What you need

- A fresh server with **Ubuntu 24.04** or **AlmaLinux 9**, on x86_64 or arm64, with root access.
- At least **2 GB of memory** (4 GB recommended) and **10 GB free** on `/` and `/var` (a 40 GB disk recommended).
- No other control panel, such as cPanel, Plesk, DirectAdmin, Webmin, HestiaCP, CyberPanel or ISPConfig.
- A **host name** for the server, such as `host1.example.com`, and its clock set by NTP.
- Best, a **domain name for the panel**, such as `panel.example.com`, with a DNS record that leads to the server. Without one, the panel gets a name by itself, see [the panel's address](#the-panels-address).
- **Ports 80 and 443** open to the internet, in your provider's firewall too.

**To rebuild a server that was lost**, see [When the server is lost](recovery.md#when-the-server-is-lost): the installer does that too.

## Get the installer

Each [release](https://github.com/yacineoualid/innkeeper/releases) has the packages, the installer `install.sh` and `SHA256SUMS`. [Releases](../releases.md) explains how they are made.

**Once the repository is public**, download the installer on the server:

```bash
curl -fsSLO https://github.com/yacineoualid/innkeeper/releases/latest/download/install.sh
```

The installer then downloads the packages from the latest release. `--version v0.1.0` picks another release, pre-releases included.

**While the repository is private**, only its members can download releases, so the installer cannot. Download the release with the [GitHub CLI](https://cli.github.com/) on a computer where you are signed in, and copy it to the server:

```bash
gh release download v0.1.0 --repo yacineoualid/innkeeper --dir innkeeper-v0.1.0
```

```bash
scp -r innkeeper-v0.1.0 root@your-server:/root/
```

On the server, run the commands below in `/root/innkeeper-v0.1.0`, and add `--from /root/innkeeper-v0.1.0` to them.

**To try changes before a release**, build the packages yourself (see [CONTRIBUTING.md](../../CONTRIBUTING.md)) and copy them with the script:

```bash
make package
```

```bash
scp dist/*.deb dist/*.rpm packaging/install/install.sh root@your-server:/root/innkeeper/
```

Then add `--from /root/innkeeper` to the commands below. Read the script before you run it as root.

### How the download is checked

- The installer checks every package it downloads against the release's `SHA256SUMS`. With `--from`, it does the same when the folder has a `SHA256SUMS`, as a downloaded release does.
- **An update also checks the signature of `SHA256SUMS`**, with the Innkeeper that is installed already. A first installation does so when [cosign](https://docs.sigstore.dev/) 3 or later is on the server. The signature must come from this repository's release workflow: at the tag given with `--version`, or at any release tag. If the signature is missing or wrong, nothing is installed.
- Without either, the checksums show that the packages are complete, but not who built them. Ubuntu and AlmaLinux do not package cosign.

The installer cannot check itself: a changed script would skip its own check. To check `install.sh` before you run it, download the release's `SHA256SUMS` and `SHA256SUMS.sigstore.json` next to it, then run:

```bash
cosign verify-blob SHA256SUMS --bundle SHA256SUMS.sigstore.json \
  --certificate-identity https://github.com/yacineoualid/innkeeper/.github/workflows/release.yml@refs/tags/v0.1.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

```bash
sha256sum --ignore-missing -c SHA256SUMS
```

Use the release's tag instead of `v0.1.0`. Releases published while the repository was private are not signed: check them with `sha256sum` alone.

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
| Disk | Under 10 GB free on `/` or `/var`; for an upgrade, under 1 GB | For an upgrade, under 10 GB free; the disk holding `/home` is under 40 GB, or `/home` is not on ext4 or XFS |
| Other control panels | One is installed | |
| Ports | 8443, 8444, 80 or 443 is taken on the main server, unless by Innkeeper | 80 or 443 is taken on a secondary server |
| Host name | | It is not a fully qualified domain name |
| Clock | | It is not synchronised |
| Network | | No public IPv4 address (the server is behind NAT), or outbound port 25 is blocked |

With `--domain`, it also checks where that name leads. If it leads nowhere yet, the installer says which DNS record to add, and installs nothing.

The memory and disk limits leave room for what the kernel and the file system keep, so a server sold with 2 GB of memory passes.

## Install the main server

```bash
sudo bash install.sh --domain panel.example.com
```

At the end, the installer prints a link. Open it to create the first administrator.

### The panel's address

People sign in with passkeys, and browsers allow these only under a name with a trusted certificate. **A passkey belongs to the name that it was made under.** So choose the panel's name before you open the setup link.

| You have | Run | The panel is at |
|---|---|---|
| A domain | `install.sh --domain panel.example.com` | `https://panel.example.com` |
| No domain | `install.sh` | A name that the free service [sslip.io](https://nip.io/) leads to your server, such as `https://panel.203-0-113-5.sslip.io` |
| A certificate of your own | `install.sh --public-url https://panel.example.com:8443 --tls-cert panel.crt --tls-key panel.key` | That address. The panel listens on its port itself, which must be above 1024 and not 8444 |
| A server that is not to have an address | `install.sh --local` | `http://localhost:8443`, [through an SSH tunnel](#through-an-ssh-tunnel) |

With a domain, add a DNS record first: type `A`, name `panel.example.com`, the server's public IPv4 address. The certificate comes from Let's Encrypt and renews itself. The name must be the panel's alone: no site can have it, or a name below it such as `blog.panel.example.com`.

**About the name without a domain**: Innkeeper does not run sslip.io. Whoever does could lead the name to another server. All its users also share one limit on certificates; if that is reached, the installer says so, and leaves the SSH tunnel. Use a domain of your own for anything that matters.

**A server without a public IPv4 address of its own**, behind NAT, gets no name by itself. Forward ports 80 and 443 to it and use `--domain`.

### Another address later

Run the installer again with the new name:

```bash
sudo bash install.sh --domain panel.example.com
```

Nobody has a passkey there yet. The installer prints a link with which the owner makes one. For everybody else, make a link on the server, and send it to them:

```bash
sudo -u innkeeper innkeeper-core recovery-url --email ada@example.com
```

Each link works once, within an hour. The old address stops working. If the server's own address changed and the panel has a name of sslip.io, run the installer without options: the panel gets the new name.

### Through an SSH tunnel

Without an address, the panel listens on `127.0.0.1:8443` only. From your computer, open a tunnel, then open the setup link in your browser:

```bash
ssh -L 8443:localhost:8443 root@your-server
```

Passkeys made on `localhost` do not work under a name later.

### What the installer does

1. Installs PostgreSQL from the operating system (version 16 on both systems) and creates the `innkeeper` role and database. The control plane connects over the local socket as the `innkeeper` system user, so no password is stored. If `INNKEEPER_DATABASE_URL` in `/etc/innkeeper/core.env` points elsewhere, this step is skipped.
2. Installs the `innkeeper-agent`, `innkeeper-edge` and `innkeeper` packages.
3. Sets the address other servers join through (`INNKEEPER_AGENT_ADDRESS` in `/etc/innkeeper/core.env`) to this server's public IPv4 address and port 8444.
4. Opens TCP port 8444, and the panel's port when it has a certificate, if firewalld or ufw is on.
5. Enables and starts `innkeeper-core`, then the edge, `innkeeper-edge`, on ports 80 and 443 ([The edge](edge.md)), and opens those ports if firewalld or ufw is on. If neither is, Innkeeper turns [its own firewall](firewall.md) on once the server has joined, unless other programs on it can be reached from outside.
6. Gives the panel [its address](#the-panels-address): the edge gets the certificate first, and only then is the address set.
7. Joins this server's agent with every role, over `127.0.0.1`, so it works before DNS points at the server. Setup then keeps the roles you choose.
8. Stores the answers of `--config`, if given (see below).
9. Prints the setup link, with a QR code if `qrencode` is installed.

The link works **once**, within **24 hours**. To get a new one:

```bash
sudo -u innkeeper innkeeper-core setup-url
```

Open it to create the first administrator with a passkey, then answer the setup questions. See [Setup and Settings](setup-and-settings.md).

## Answer the setup questions in a file

To install without answering in the browser, put the answers in a YAML file and pass it with `--config`:

```bash
sudo bash install.sh --config setup.yaml --s3-secret-file s3.key --ai-key-file ai.key --smtp-password-file smtp.key
```

- [`packaging/install/setup.example.yaml`](../../packaging/install/setup.example.yaml) lists every field, with comments. The names are those of the setup's answers; choices can be short, such as `purpose: own` or `roles: [web, mail-mx]`.
- The file is read strictly: an unknown or repeated field is an error, with its line number.
- Secrets never go in the file. The S3 secret key, the AI provider's key and the email relay's password come from their own files. Leave out the options that you do not need.
- Each question whose answers are complete is done. You still create your passkey in the browser. The setup then opens at the first question that is left. If none is, look through the answers, and choose **Turn on the lights**.

The same works later, on the main server:

```bash
sudo -u innkeeper innkeeper-core setup-answers --file setup.yaml
```

The `innkeeper` user must be able to read the files. It prints a summary of what is still missing.

## Add a secondary server

1. In the main installation's console, open **Servers**, choose **Add a server**, and say what it is for. You get the command for it, which loads the installer and runs it.
2. Run that command on the new server. It ends with the installer and the token:

   ```bash
   sudo bash install.sh --join ikjoin_…
   ```

   With `--join -`, it reads the token from standard input, which keeps it out of the shell history.

The installer checks the server, installs only the agent and joins. If a control plane is running on this server, for example because the installer ran without `--join` first, it is stopped and disabled. Its data stays: remove the `innkeeper` package and its database if you do not need them.

A server that already joined another installation is refused. Remove it there first, then add `--force`. See [Servers](servers.md) for what joining does.

## Upgrade

The console tells of new releases, see [Updates](updates.md). Get the new release's installer, then run it again with the same options: first on the main server, then on the other servers. It upgrades the packages and keeps the data, the settings and the join. On a secondary server, it upgrades only the agent.

Without `--version` or `--from`, it installs the latest release.

## Files

| Path | What |
|---|---|
| `/var/log/innkeeper-install.log` | What the package managers printed, for every run (mode 0600) |
| `/etc/innkeeper/core.env` | The control plane's settings (root and the `innkeeper` group) |
| `/etc/innkeeper/edge.env` | The edge's settings, with the panel's name (`INNKEEPER_EDGE_PANEL`) |
| `/etc/innkeeper/tls/` | The panel's certificate and key, when you gave your own |
| `/var/lib/innkeeper/core/kek` | The key-encryption key: back it up apart from the database. See [Servers](servers.md#back-up-the-key-file) |
| `/var/lib/innkeeper/agent/` | The agent's key, certificate and cached state |

## If something goes wrong

| Message | What to do |
|---|---|
| "FAIL … is not supported" | Use Ubuntu 24.04 or AlmaLinux 9, or add `--unsupported-os` to try anyway. |
| "Port 8443 is in use by …" | Stop that program, or choose another port in `--public-url`. |
| "Port 80 is in use by …" or "Port 443 is in use by …" | Another web server runs on the main server. Innkeeper's edge serves the sites on these ports: stop the other server, or install on a server without one. |
| "… leads nowhere yet" | Add the DNS record that the installer names, wait until `getent hosts panel.example.com` on the server shows its address, and run the installer again. |
| "There is no certificate for …" | The reason follows. Most often, port 80 or 443 is closed in the provider's firewall, or the name leads elsewhere, over IPv6 too. Once that is mended, run the installer again with `--domain`. Let's Encrypt allows five failures an hour for a name. |
| "Innkeeper does not answer", a page at the panel's address | The edge runs and the control plane does not: see `systemctl status innkeeper-core` and `journalctl -u innkeeper-core`. Your sites are not affected. |
| "innkeeper-edge did not start" | The installer prints the edge's last log lines. Look for a port in use, then run the installer again. |
| "Failed: …" followed by log lines | A command failed; the end of `/var/log/innkeeper-install.log` says why. Fix it and run the installer again. |
| "the packages do not match SHA256SUMS" | Nothing was installed. Download again; if it repeats, report it, since the files may have been tampered with. |
| "the signature of SHA256SUMS is not from Innkeeper's release workflow" | Nothing was installed. Check that `--version` names the release you meant. If it repeats, report it: the files may have been tampered with. The log has the reason. |
| "the release has no signature" | The release was published while the repository was private, or the download failed. Install a signed release, or download the release and use `--from`, which checks `SHA256SUMS` only. |
| "SHA256SUMS lists no …" | The `--from` folder mixes files of different releases. Keep one release per folder. |
| "innkeeper-core did not start" | The installer shows the service's last log lines. Check `/etc/innkeeper/core.env`, then `journalctl -u innkeeper-core`. |
| "This server has already joined the installation at …" | Remove the server on that installation's **Servers** page, then run the installer with `--join TOKEN --force`. |
| "this is not a join token" | Copy the whole token again from **Servers**; it starts with `ikjoin_`. |
| "Setup is done. Sign in at …" | An administrator exists already. Sign in, or use a recovery link: see [Staff and roles](staff-and-roles.md). |
