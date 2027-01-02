# The firewall

Innkeeper closes a server to the outside, but for the ports that it needs and those that you open. The decisions behind it are in [ADR-0029](../adr/0029-monitoring-firewall-and-guard.md).

**Console → Servers → the server → Who gets in.** The page lists what is open, for what, and for whom. Those who may [manage servers](staff-and-roles.md) can change it, with their passkey.

## What is open

| Port | For | When |
|---|---|---|
| SSH: 22, or the one that you gave sshd | You | Always. The server looks the port up, and the rule cannot be removed |
| 80 and 443, TCP, and 443, UDP | Your sites, over HTTP, HTTPS and HTTP/3 | On servers with the edge |
| The panel's own port, such as 8443 | This panel | On the main server, if the panel has [a certificate that you gave it](installation.md#the-panels-address). Otherwise it is on port 443, with the sites |
| 8444, TCP | The other servers' agents | On the main server, while there are other servers or an open [join token](servers.md) |
| 53, UDP and TCP | The [name server](domains.md) of your projects' domains | On servers with the role *DNS*, from the first domain on |
| 25, 465, 587, 993 and 995, TCP | [Mail](mail.md) of your projects' domains: from other servers, and for mail programs | From the first domain with mail on |
| 21, 990 and 30000 to 30099, TCP | [FTP](ftp.md) with encryption, and the files that go through it | While FTP is on for the server |
| What you add | | |

Everything else from outside gets no answer. Answers to what the server itself began come in, so updates, downloads and emails work as before. The server also answers `ping`.

It is for programs that listen by accident, or that somebody started without a thought: a database on every address, a test server in a project, an old service of the provider's image.

## On a new server

**The firewall is on from the start**, unless

- **`ufw` or `firewalld` runs.** Innkeeper then leaves the firewall to it and changes nothing. The page says so, names the ports that are closed there, and has the command that opens them. If you turn the other firewall off, Innkeeper's comes on within ten minutes.
- **other programs can be reached from outside.** Innkeeper does not close what may be in use. The page asks you to decide.

On a server that had Innkeeper before it had a firewall, it stays off until you turn it on.

## Turning it on, and changing it

**Turn the firewall on…** shows which programs can be reached now, with their ports and users. Tick the ones that should stay open.

**Whatever closes a port is tried first**, so that you do not lock yourself out:

1. The server uses the new settings at once.
2. Open **a new connection** to it: the panel in a private window, and SSH. The connections that you have go on in any case, so they show nothing.
3. Press **Keep these settings**.

If you do not, **the server goes back by itself after two minutes**, even if the panel cannot reach it. **Go back now** does it at once. Opening a port cannot lock anybody out, and is kept without this.

**Open another port…** takes a port or a range, TCP or UDP, and what it is for. With **Only from**, it is open to those addresses or networks alone, such as a database for your office.

## What customers' projects reach inside

A server is often in a private network of its provider, with other machines of yours. Those often trust whoever can reach them: a database without a password, a printer, the page of a router. So **projects of customers reach no private network**. Nor do they reach the addresses at which a cloud provider tells a server about itself, often with keys for your account there. Your own projects still do.

If your customers need something there, such as a database server, open its address: **Private networks → Open an address…**, on the same page. All projects of customers on this server reach it then, on every port. This is there once you have customers.

- It has nothing to do with whether the firewall is on, or with `ufw` and `firewalld`.
- Servers that resolve names there stay open for that alone.
- The addresses at which a provider tells a server about itself cannot be opened.

What projects do not reach of each other is in [another guide](customers.md#what-projects-reach-of-each-other).

## If you are locked out

Use the console of your provider, and as root:

```bash
innkeeperd firewall off
```

The firewall stays off until somebody chooses its settings anew in Innkeeper's console.

## On the server

| What | Where |
|---|---|
| The rules | The nftables table `inet innkeeper-firewall`: `sudo nft list table inet innkeeper-firewall` |
| Their file, written by Innkeeper | `/etc/innkeeper/firewall.nft` |
| What loads them at boot, before the network is up | `innkeeper-firewall.service` |
| The way back from settings that are tried | `systemctl list-timers innkeeper-firewall-undo.timer` |

- The rules are for what comes in to the server itself. Programs behind a bridge, such as Docker's, have their own rules, which Innkeeper does not touch: **Docker opens ports past this firewall**, as it does past others.
- If the rules disappear, as when `nftables.service` is restarted, the agent loads them again within half a minute.
- The [ports of web apps](processes.md) have a rule of their own, which stays with the firewall off, too.
- A firewall of your provider, in front of the server, is apart from this. A port must be open in both.
- **It stays as it is if you remove the server from Innkeeper**, or the agent's package. Run `sudo innkeeperd firewall off` first. Without the package: `sudo systemctl disable --now innkeeper-firewall && sudo nft delete table inet innkeeper-firewall`.

## When something is wrong

| What you see | What to do |
|---|---|
| A program cannot be reached from outside | Open its port here, and in the provider's firewall |
| A Docker container of your own cannot reach a program on the server itself | It comes from outside, too, as far as the server is concerned. Open the program's port **Only from** Docker's networks, such as `172.16.0.0/12` |
| "Another one runs", but you want Innkeeper's | `sudo ufw disable`, or `sudo systemctl disable --now firewalld` |
| "The port that sshd listens on could not be found" | `sudo sshd -T` says what is wrong with sshd's settings |
| "nftables is not installed" | `sudo apt install nftables`, or `sudo dnf install nftables` |
| "The server's agent is older than the control plane" | Update `innkeeper-agent` on that server |
| "Nothing is being tried" when you press **Keep** | The two minutes were over, and the server went back. Try again |
