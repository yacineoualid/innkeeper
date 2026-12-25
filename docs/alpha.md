# What "alpha" means

Innkeeper `v0.1` is an alpha. It runs your own sites and apps on one server, and it has been tested for that. It is not finished, and it is young: few people have used it yet.

## Use it for

- **your own sites and apps**, your team's, or those of [people whom you trust](admin/customers.md), who sign in themselves and see only theirs. Not for customers who pay you, nor for strangers: there is no billing and no support desk yet, and nobody has tried [the limits](security/threat-note-customers.md#known-gaps-accepted-for-now) between neighbours on a busy server;
- **one server**, with Ubuntu 24.04 or AlmaLinux 9;
- **things that you can put back**: keep [backups](admin/backups.md) somewhere else than on the server, and [the recovery kit](admin/recovery.md) somewhere else again.

## What you can count on

- **Your data survives updates.** From `v0.1.0` on, every release can be installed over the one before it. Innkeeper's checks install the last release and update it before a new one comes out.
- **Your sites do not need the panel.** They keep running while the control plane is stopped or updated.
- **You can leave.** A project's files are ordinary files in its home, its databases are ordinary MariaDB and PostgreSQL databases, and [a backup can be downloaded](admin/backups.md) as ZIP and SQL files.

## What may change

Until 1.0, there is no promise that these stay as they are. The [release notes](https://github.com/yacineoualid/innkeeper/releases) say what changed:

- the API;
- the commands `innkeeper-core`, `innkeeperd` and `ik`, and their options;
- the settings in `/etc/innkeeper` and the answers in a setup file.

**Only the newest release gets security fixes.** See the [security policy](../SECURITY.md).

## What is missing

| Not there yet | Until then |
|---|---|
| **Email hosting**: mailboxes, forwarders | Use an email provider. Your apps can send through its relay |
| **A second name server, and DNSSEC**, for [domains whose DNS is here](admin/domains.md) | Leave the DNS of important domains at their provider. The panel shows which records to add there, and checks them |
| **Projects on more than one server** | Install Innkeeper on each |
| **Deploying with Git**: a push that builds and publishes | `git pull` in the project's terminal, then **Build and restart** |
| **Moving from cPanel** | Copy files and databases by hand |
| **Orders, invoices and support** for customers | They come after the hosting. You give [customers](admin/customers.md) places for projects by hand, with your [plans](admin/plans.md) |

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
