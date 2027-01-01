# Guard

Strangers try passwords on every server on the Internet, all day. Guard counts the sign-ins that fail, and keeps the addresses out that fail again and again. The decisions behind it are in [ADR-0029](../adr/0029-monitoring-firewall-and-guard.md).

**Console → Security → Guard.** Those who may see [servers](staff-and-roles.md) see it, and those who manage them can change it. It is on from the start, and there is nothing to set up.

## Who is banned

| Sign-in to | A failure is | Banned after |
|---|---|---|
| SSH and SFTP | A connection that ended without signing in, once each, however many keys or passwords it tried | 5 within 10 minutes |
| The panel | A passkey that was refused; a wrong link for setup, an invitation or recovery | 10 within 10 minutes |
| The port for servers, 8444 | A wrong join token | 10 within 10 minutes |
| [Mailboxes](mail.md): IMAP, POP3 and sending | A wrong password | 30 within 10 minutes, as a phone with an old password tries again and again by itself |
| [FTP](ftp.md), where it is on | A wrong password | 30 within 10 minutes, as programs do the same |

- The first ban lasts **15 minutes**. If the address comes back within 30 days, the next ones last an hour, 6 hours, a day, and a week.
- **All your servers keep a banned address out**, whichever it tried.
- An IPv6 address counts with its network of 64 bits, as one machine usually has all of it.
- A connection that ends before it names a user is no failure: monitoring services and port scanners make those.

**A banned address cannot reach SSH, the panel, the port for servers and those where mail and FTP programs sign in. Your sites stay open to it**, as behind one address there may be many people. Connections that are open already stay open.

The panel shares port 443 with the sites, so there it is Innkeeper that turns a banned address away, with a page that says so. The firewall does it for SSH and the other ports. Port 25 stays open: other servers go on bringing mail.

## Who is never banned

- Your own servers.
- Addresses from which **an owner or a system administrator signed in to the panel** in the last 30 days.
- Addresses from which **somebody signed in over SSH** in the last 30 days, unless as a project. So your own mistakes do not lock you out.
- The addresses and networks that you put on the list with **Add one…**, such as your office's.
- **An old server**, for as long as it leads visitors and mail on to a project here. Behind its address are all of them. The limit for tries to sign in to a WordPress counts each by their own address.

If such an address fails as often as others that are banned, it is listed under **Failed often, and not shut out**. Look into it: a program may use an old key, or somebody may be inside one of your servers.

Projects' own sign-ins do not count for this, as otherwise a customer could try the passwords of others without end. A customer who is banned by mistake can be let in with **Let in again**.

## Better still: no passwords over SSH

Guard counts by address. Many addresses that try one password each stay below its limit. Its page says which of your servers take passwords. If your server takes keys alone, guessing is hopeless, and Guard only keeps the noise away. [Projects](ssh-and-files.md) never have passwords. For your own users on the server:

1. Make sure that you can sign in with a key.
2. As root, write this into `/etc/ssh/sshd_config.d/10-keys-only.conf`:

   ```
   PasswordAuthentication no
   KbdInteractiveAuthentication no
   ```

3. `sudo sshd -t && sudo systemctl reload ssh`, or `reload sshd` on AlmaLinux.
4. Open a new connection before you close this one.

## If you are locked out

Sign in from another address, such as with your phone's connection, and let your address in again. Or on the main server, through your provider's console:

```bash
sudo -u innkeeper innkeeper-core guard unban 192.0.2.7
```

The servers let the address in within a minute. If Innkeeper itself does not run, this ends all bans on a server at once. Its agent loads them again half a minute later, but a connection that is open by then stays open:

```bash
sudo nft delete table inet innkeeper-guard
```

## Sign-ins to WordPress

The edge slows down whoever guesses passwords of a WordPress. After **10 wrong ones within 5 minutes** from an address, it answers "Too many attempts to sign in" until the oldest of them is 5 minutes old. `xmlrpc.php`, which takes many passwords in one call, may be called 60 times in 5 minutes.

- Only signing in is refused. The site itself stays open to everyone, and nobody is banned for it.
- Whoever signs in with the right password may do so as often as they like.
- It works for every WordPress, whether it came from the [catalogue](wordpress.md), was uploaded, or runs in a container.
- **Behind a proxy such as Cloudflare, all visitors have the proxy's addresses.** If that slows down people who did nothing wrong, turn it off for the site: on the project's page **Security**, at **What keeps others out**, **Slow down failed sign-ins to WordPress**.

## What Guard keeps

- The bans of the last 90 days, with the address, what it tried, and how often. How many sign-ins failed in each hour. **Not the user names that were tried**: people type passwords there by mistake.
- Bans are not in the audit log, which strangers could fill that way. Lifting one is, and so is each change to the list.

## On the server

| What | Where |
|---|---|
| The bans | The nftables table `inet innkeeper-guard`: `sudo nft list table inet innkeeper-guard`. Each ends by itself |
| Where failures come from | The lines of sshd in the journal: `journalctl -u ssh` on Ubuntu, `journalctl -u sshd` on AlmaLinux |

- **It works beside `ufw` and `firewalld`**, and with [Innkeeper's firewall](firewall.md) on or off: what one of them drops stays dropped.
- fail2ban may run as well. It keeps bans of its own, which Guard does not know.
- While the main server is away, the bans that exist go on, and new ones wait.
- Behind a router or a load balancer that hides where connections come from, all of them seem to come from one address. Put that on the list, or turn Guard off.

## When something is wrong

| What you see | What to do |
|---|---|
| "Bans do not work on …: nftables is not installed" | `sudo apt install nftables`, or `sudo dnf install nftables` |
| Failed sign-ins over SSH stay at none | On that server, `journalctl -u innkeeperd -g sshd`. A server whose sshd logs to a file alone cannot be followed |
| Somebody cannot connect over SSH, but is not in the list | OpenSSH 9.8 and newer keep out addresses that fail, too, for some seconds or minutes: `journalctl -u sshd -g penalty` |
