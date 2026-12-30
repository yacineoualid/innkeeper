# What "alpha" means, and what a beta will

Innkeeper `v0.3` is an alpha. It runs websites, apps, DNS and mail on one server, for you and for others. And it sells that: a shop, bills, payments, domains and a support desk. It has been tested for all of this, but with made-up customers, a made-up payment service and made-up registrars. **Nobody has sold with it yet.** It is not finished, and it is young.

## Use it for

- **your own sites and apps**, your team's, or those of [people whom you know](admin/first-customer.md), who sign in themselves and see only theirs. Each project is apart from the others, and [has its share of the server](admin/plans.md). But nobody outside has tried yet to break that ([known gaps](security/threat-note-strangers.md#known-gaps-accepted-for-now)). So think twice before you let strangers sign up, and read [what that takes](admin/shop.md#before-you-open-it-to-everybody);
- **getting ready to sell**: [your first sale](admin/first-sale.md), first with [Stripe's test mode](admin/cards.md#try-it-without-real-money), then with a card of yours. If you want to sell with it before the beta, [tell us](#tell-us). We would like to hear how it goes, and to help;
- **one server**, with Ubuntu 24.04 or AlmaLinux 9;
- **things that you can put back**: keep [backups](admin/backups.md) somewhere else than on the server, and [the recovery kit](admin/recovery.md) somewhere else again.

## What you can count on

- **Your data survives updates.** From `v0.1.0` on, every release can be installed over the one before it. Innkeeper's checks install the last release and update it before a new one comes out.
- **Your sites do not need the panel.** They keep running while the control plane is stopped or updated.
- **You can leave.** A project's files are ordinary files in its home, its databases are ordinary MariaDB and PostgreSQL databases, and [a backup can be downloaded](admin/backups.md) as ZIP and SQL files. A domain's records can be saved as a zone file, and mailboxes are read by every mail program. Or take [everything at once](admin/backups.md#everything-at-once), as one file.
- **What you remove comes back.** Files, databases and mail from a backup; a site, a domain or a project for 30 days ([how](admin/backups.md#putting-something-back)).
- **The books are right.** Every movement of money has two sides that are zero together, and the database refuses one that has not. Tests let a made-up host live through a year and a half, day by day, in which customers order, leave and dispute by chance, and compare the books, the bills and the payment service each day.
- **One project does not stop the others.** The checks fill a server with 200 projects, have 20 of them behave badly at once, and ask the others for their pages.

## What may change

Until 1.0, there is no promise that these stay as they are. The [release notes](https://github.com/yacineoualid/innkeeper/releases) say what changed:

- the API. What is in [`/api/v1`](admin/programs.md) changes only if it has to, and the release notes say so one release before;
- the commands `innkeeper-core`, `innkeeperd` and `ik`, and their options;
- the settings in `/etc/innkeeper` and the answers in a setup file.

**Only the newest release gets security fixes.** See the [security policy](../SECURITY.md).

## What is missing

| Not there yet | Until then |
|---|---|
| **Projects on more than one server** | Install Innkeeper on each |
| **Deploying with Git**: a push that builds and publishes | `git pull` in the project's terminal, then **Build and restart** |
| **Moving from cPanel and WHMCS, tried with a real business** | It is there: [the whole way](admin/moving-your-business.md), or only [one account](admin/moving-here.md), [a server](admin/moving-a-server.md) or [the clients](admin/leaving-whmcs.md). We have moved a host with two hundred accounts, whom we made up. Bring one account and one client whom you know, and look closely. Keep the old server and WHMCS. Until you trust it, WHMCS can [make the projects here](admin/whmcs.md) |
| **A second mail server** that takes over when the first is off | Others try again for days, so nothing is lost when a server is off for a night |
| **A try with real registrars** | Do not [sell domains](admin/selling-domains.md) to real customers yet. Hosting, with domains that they have already, is fine |
| **PayPal outside Europe, and other payment services than Stripe** | Transfers, and payments that you write down |
| **Paying by use**, such as traffic | A price for each month or year |
| **A role for one firm alone**, where [several sell](admin/several-firms.md), and domains from another one than the first | All of your staff see all firms of yours. The first one sells the domains, and no reseller sells any |

**Mail needs a server that may send it.** Its address needs a name that leads back to it, and a hoster who lets port 25 out. New addresses are distrusted for weeks, whatever one does. A [relay](admin/mail.md#through-a-relay) is the way round that.

**Memory**: Innkeeper with both databases, DNS, mail and its spam filter takes about 600 MB before the first visitor. The rest is for the sites. 4 GB is a good start.

The [development plan](02-development-plan.md) says in which order these come, and the [status](STATUS.md) what is being worked on.

## What the beta will promise

`v0.3.0` will be the first beta. Until then, there are pre-releases: `v0.3.0-alpha.1` and so on. The beta comes when hosts have sold with it for some weeks, and what they found is mended. Besides, [some things](STATUS.md#what-v030-waits-for) have to happen that no test of ours can replace: a payment with a real card, a domain at a real registrar, a lawyer and a tax adviser who have read what Innkeeper writes, and somebody from outside who has tried to break out of a project.

From then on:

- **You can sell with it.** What we know to be missing stands here, and nothing that is there is only for trying out.
- **What is in `/api/v1` stays**, or a release says beforehand what will change.
- **Your data survives updates**, as before.

Not before 1.0 come security fixes for older releases, and a promise that commands and settings stay as they are.

## And `v0.4`

It brings hosts here who have cPanel and WHMCS, and [resellers](admin/resellers.md). We may not run either of the two programs, and so nobody knows how it goes with a real one. Until hosts have moved with it, there are pre-releases only: `v0.4.0-alpha.1` and so on. `v0.4.0` comes when two hundred accounts of real hosts are here, over 99% of their sites are what they were, and the sums of one real WHMCS came out to the cent ([what it waits for](STATUS.md#what-v040-waits-for)). `v0.3.0` comes first: whoever brings customers here needs what the beta promises.

It also brings a [new interface](ui-plan.md), slice by slice with its pre-releases.

**You have cPanel or WHMCS, and think about it?** Then you can help before you move. [A small program](admin/cpanel-form.md) tells what is in your archives, and names nobody.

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
