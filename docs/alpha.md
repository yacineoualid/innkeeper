# What "alpha" means

Innkeeper `v0.2` is an alpha. It runs websites, apps, DNS and mail on one server, for you and for others whom you let in, and it has been tested for that. It is not finished, and it is young: few people have used it yet.

## Use it for

- **your own sites and apps**, your team's, or those of [people whom you know](admin/first-customer.md), who sign in themselves and see only theirs. Each project is apart from the others, and [has its share of the server](admin/plans.md). But nobody outside has tried yet to break that ([known gaps](security/threat-note-strangers.md#known-gaps-accepted-for-now)). So think twice before you let strangers sign up, and read [what that takes](admin/shop.md#before-you-open-it-to-everybody);
- **one server**, with Ubuntu 24.04 or AlmaLinux 9;
- **things that you can put back**: keep [backups](admin/backups.md) somewhere else than on the server, and [the recovery kit](admin/recovery.md) somewhere else again.

## What you can count on

- **Your data survives updates.** From `v0.1.0` on, every release can be installed over the one before it. Innkeeper's checks install the last release and update it before a new one comes out.
- **Your sites do not need the panel.** They keep running while the control plane is stopped or updated.
- **You can leave.** A project's files are ordinary files in its home, its databases are ordinary MariaDB and PostgreSQL databases, and [a backup can be downloaded](admin/backups.md) as ZIP and SQL files. A domain's records can be saved as a zone file, and mailboxes are read by every mail program. Or take [everything at once](admin/backups.md#everything-at-once), as one file.
- **What you remove comes back.** Files, databases and mail from a backup; a site, a domain or a project for 30 days ([how](admin/backups.md#putting-something-back)).
- **One project does not stop the others.** The checks fill a server with 200 projects, have 20 of them behave badly at once, and ask the others for their pages.

## What may change

Until 1.0, there is no promise that these stay as they are. The [release notes](https://github.com/yacineoualid/innkeeper/releases) say what changed:

- the API;
- the commands `innkeeper-core`, `innkeeperd` and `ik`, and their options;
- the settings in `/etc/innkeeper` and the answers in a setup file.

**Only the newest release gets security fixes.** See the [security policy](../SECURITY.md).

## What is missing

| Not there yet | Until then |
|---|---|
| **Projects on more than one server** | Install Innkeeper on each |
| **Deploying with Git**: a push that builds and publishes | `git pull` in the project's terminal, then **Build and restart** |
| **Moving from cPanel** | Copy files and databases by hand |
| **A second mail server** that takes over when the first is off | Others try again for days, so nothing is lost when a server is off for a night |
| **Orders, invoices and support** for customers | They come after the hosting. You write down [products and prices](admin/products-and-prices.md), and give them to [customers](admin/customers.md) by hand. [Bills](admin/bills.md) can come [by themselves](admin/renewals.md), and are paid by transfer or [by card](admin/cards.md), also by themselves. Those who do not pay get [letters](admin/late-bills.md), then what they did not pay for is suspended until they do, and in the end it ends. People can order for themselves in [a shop](admin/shop.md), and have their site within seconds. Orders that look wrong wait for you, new customers begin small, and anybody can [report](admin/reports.md) what is wrong. Read [what it takes](admin/shop.md#before-you-open-it-to-everybody) before you open it to everybody. [Domains](admin/selling-domains.md) can be sold there, too, but nobody has tried that with a real registrar yet. They ask you for help [in their panel and by email](admin/support.md) |

**Mail needs a server that may send it.** Its address needs a name that leads back to it, and a hoster who lets port 25 out. New addresses are distrusted for weeks, whatever one does. A [relay](admin/mail.md#through-a-relay) is the way round that.

**Memory**: Innkeeper with both databases, DNS, mail and its spam filter takes about 600 MB before the first visitor. The rest is for the sites. 4 GB is a good start.

The [development plan](02-development-plan.md) says in which order these come, and the [status](STATUS.md) what is being worked on.

## Updates

The console tells you of a new version, and writes to administrators when it fixes a security problem: see [Updates](admin/updates.md).

A button there installs it, and goes back if it does not work. Or get the new installer and run it on the server:

```bash
curl -fsSLO https://github.com/yacineoualid/innkeeper/releases/latest/download/install.sh
```

```bash
sudo bash install.sh
```

It keeps the panel's address, the settings and the data. Before it changes its database, Innkeeper makes a copy of it, see [When an update goes wrong](admin/recovery.md).

## Tell us

Something does not work, or was hard to find? [Open an issue](https://github.com/yacineoualid/innkeeper/issues). For security problems, [report them privately](../SECURITY.md) instead.
