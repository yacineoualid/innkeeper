# 0027. The app catalogue and WordPress

- **Status**: Accepted (2026-12-24)
- **Date**: 2026-12-22

## Context

Slice 8 of the [P1 plan](../p1-plan.md) lets people install an app without knowing how it is put together. P1's exit needs it: "from a fresh VPS, a developer runs WordPress, a Laravel app, a Node.js app and a Compose app with HTTPS and nightly backups in under 15 minutes". The plan (§7.5) asks for:

- an app catalogue of versioned manifests in a public Git repository;
- WordPress: install, update with a backup first, and sign in from the panel;
- a few container apps, through slice 7;
- NGINX with PHP as a second PHP profile (decision D4 of the P1 plan).

What exists: PHP sites behind Apache, with a PHP-FPM per project (ADR-0021); databases whose passwords the control plane does not keep (ADR-0023); processes and builds in the project's cage, with sealed secrets (ADR-0025); and container apps from a Compose file (ADR-0026). Backups come after this slice, in slice 9.

Facts that shape the design, checked on 2026-12-22 (the lab is below):

- **WordPress is at 7.2 and offers no signature** for its downloads: a checksum from the same project is all there is. [WP-CLI](https://make.wordpress.org/cli/) 3.0.1, its command-line tool, is [signed with a release key](https://make.wordpress.org/cli/handbook/guides/verifying-downloads/), as is Composer.
- **New sites are found within the hour.** Certificates are published in public logs, and attackers read them to [take over apps whose setup is not finished](https://portswigger.net/daily-swig/wordpress-sites-getting-hacked-within-seconds-of-tls-certificates-being-issued). Many apps make their first visitor the administrator.
- **Published Compose files mostly run as they are.** What people must fill in is passwords, keys and the domain.

## Decision

1. **The catalogue is part of Innkeeper** (Q1): a folder for each app in `catalog/`, under Apache-2.0, built into the control plane.
   - A **manifest** says what the app is (name, summary, website, licence), what it needs (memory, disk space), which questions to ask, and what is generated: passwords, keys, the site's address. A container app has its `compose.yaml` beside it.
   - **A manifest is data, not a program.** It cannot name a command for the server to run. The two PHP apps, WordPress and Laravel, are installed by code in the agent, which the manifest selects.
   - Every manifest has a revision. A test reads each one with the Compose reader of ADR-0026, so one that a server would refuse cannot be released.
   - Images are named by their major version, such as `ghost:6-alpine`. New versions of an app within it come with **Update images**, without a release of Innkeeper.
2. **What is in it** (Q2): WordPress, Laravel, Uptime Kuma, Umami and Ghost.
3. **Installing makes ordinary things.** One dialog asks for the app, a name, a domain and the app's few questions. Innkeeper then makes a site, a database with its user, or a container app, as a person would in the panel, and they work as before: they can be changed, and removed.
   - The control plane keeps the installation's progress and goes on after a restart (a River job, ADR-0011). Each step can be repeated.
   - A step that fails shows why, with **Try again** and **Remove**, which removes what this installation made and nothing else.
   - The dialog says what the app needs, and warns if the project's memory limit or the server's free disk space is below it. The three container apps here take 1.3 to 1.8 GB of disk each.
   - A container app made from the catalogue knows its revision. When a newer one comes, the panel shows what changes in the file and offers it, unless the file was changed by hand.
4. **A new app stays closed until its owner opens it** (Q4).
   - For an app whose first visitor becomes the administrator, or that starts with a known password, the site starts **locked**: the edge answers everyone with a short page, *This site is being set up*.
   - **Open and set up**, in the panel, opens the site in a new tab with a key after the address's `#`, which browsers do not send. A page of the edge's own takes it, and sets a cookie that lets this browser in. The edge's routing table holds the key's hash only, and the app never sees the cookie.
   - **Open to everyone** ends it. The panel says so on the site until then. Any site can be locked in the same way, for instance while it is worked on.
   - Requests for certificates still pass.
5. **WordPress is installed in the project's cage**, by a service that runs once, as builds do.
   - WP-CLI comes with the agent, as a version and SHA-256 that the agent pins, in a folder that only root writes.
   - It downloads WordPress in the site's language and checks it against WordPress's checksums. It prepares it in a folder outside the site, sets up the database, and only then moves the files into the site. So nobody ever meets WordPress's own installer.
   - Innkeeper writes `wp-config.php` itself, readable by the project alone. WP-CLI prints the passwords that it is given (lab).
   - The database password is generated and sealed, and the control plane forgets it once WordPress is installed. It is then in `wp-config.php` only.
   - **No password for the administrator.** WordPress gives the account a random one that nobody sees. Its owner signs in from the panel, and may set a password in WordPress.
   - It installs into a new or empty site only.
6. **A WordPress card on the site** shows its version, and which updates there are for it, its plugins and its themes.
   - It asks the site itself, with WP-CLI, when the page opens. So a WordPress that was uploaded or moved from elsewhere gets the card too.
   - The site's own code runs for it, in the cage and with a time limit. What it answers is shown as text and never trusted.
   - A site that does not start shows the error, and can still be put back (decision 8).
7. **Signing in from the panel, without a plugin.** Plugins for this must be kept up to date in every site, and stay behind when a site moves away. Instead:
   1. The panel asks the server for a **ticket**: a random value that works once, for 60 seconds, for one site and one of its administrators.
   2. It opens `https://<site>/.innkeeper/login` with the ticket after the `#`.
   3. The web server's settings for the site lead that one address to a script of Innkeeper's, outside the site and writable by root only. It runs as the project, takes the ticket, has WordPress itself make its sign-in cookie, and goes to the dashboard.

   It needs the right to manage the project, which already gives its files and database. Each sign-in is in the audit log.
8. **Updates can be undone** (Q3).
   - Before an update, the agent copies the site's files, without the uploads, which updates do not touch, and its database, to a folder of the project's outside the site. It checks first that there is room.
   - It then updates WordPress, its plugins, its themes and its translations, all or those chosen.
   - It asks for the home page before and after. **If the page worked before and fails after, the copy is put back at once**, and the panel shows the error.
   - **Undo update** puts it back later. The panel says that what was written to the site since then is lost, such as comments and orders. The copy goes with the next update, or after 7 days.
   - Slice 9's snapshots were meant to take the copy's place. The copy stays: an update should not depend on where backups go (ADR-0028, decision 13).
   - WordPress's own automatic updates stay as WordPress sets them.
9. **Laravel** is made with Composer, which the agent pins as it does WP-CLI.
   - A new app from Laravel's skeleton, set up for production, with a database and its key. Its `public` folder is the site's, and the rest is beside it, out of the web's reach. That is the layout that sites have already.
   - Its queue worker and its scheduler are offered with it, as ordinary processes (ADR-0025).
   - `public/storage`, where uploads are served from, is a link in Laravel, and Apache follows none (ADR-0017). The site's settings lead `/storage` to that one folder instead. Links in it are refused, and so is PHP: an uploaded script must not run.
10. **NGINX as a second PHP profile moves to a slice of its own** (Q5). WordPress and Laravel both run on Apache (lab), so the exit check does not need it.
11. **Audit**: installing, opening and locking a site, signing in to WordPress, updates and their undoing.
12. **Server checks**, on both systems:
    - WordPress from the catalogue, opened through the edge, with no moment at which its installer answers; signing in from the panel; a used, late or made-up ticket refused, and another project's too;
    - an update from an older version; an update that breaks the site, which must come back by itself; and an undo;
    - a locked site, seen without the key;
    - Laravel, with an upload served, and a link and a script there refused;
    - Umami from the catalogue, with a value of its own for each secret.
13. **Pull requests:**
    1. three faults that the lab found (below), and the catalogue: manifests, the installation's steps, the panel, and the container apps;
    2. the lock, in the edge and the panel;
    3. WordPress: the installation;
    4. WordPress: the card, signing in, updates and undo;
    5. Laravel, the threat note, the guide, and the attacks in the server checks.

**Not in this slice**: apps from other catalogues; WooCommerce, Joomla, Drupal and the plan's other PHP apps; staging copies, cloning and hardening of WordPress, which the plan has later; updates by themselves.

## Questions for the owner

The owner took all five recommendations on 2026-12-22.

| | Question | Recommended and decided |
|---|---|---|
| Q1 | **Where the catalogue lives.** (a) In Innkeeper, updated with its releases. (b) In a public Git repository that every server reads, as the plan says. | **(a)** for now. Whoever can change a public catalogue can change what thousands of servers install, so (b) needs signatures and a review process first, and this repository is still private. The format is made so that (b) can follow, with the community's apps. |
| Q2 | **Which apps come first.** (a) WordPress, Laravel, Uptime Kuma (monitoring), Umami (web statistics) and Ghost (a blog). (b) More, or others. | **(a)**. They cover the exit check and each kind of app: one container, a container with PostgreSQL, and one with MySQL. Each app added must be tested with every release. n8n is left out: its licence does not allow [charging others for access to it](https://docs.n8n.io/n8n-community-license/sustainable-use-license), which matters once hosting companies use Innkeeper. |
| Q3 | **WordPress updates before there are backups** (slice 9). (a) With a copy and an undo of their own. (b) Only show that there are updates, until slice 9. (c) Update without a copy. | **(a)**. Old plugins are how most WordPress sites are broken into, so updating should be easy from the start, and safe. It costs one part of a pull request, and most of it stays useful with snapshots. |
| Q4 | **New apps closed until opened** (decision 4). (a) Yes. (b) Open at once, with a warning to finish the setup quickly. | **(a)**. One more click for the owner. Without it, Ghost and Uptime Kuma belong to whoever comes first, and Umami's first password is public. |
| Q5 | **NGINX with PHP**, which D4 put in P1, after the catalogue. (a) In a slice of its own after the exit check. (b) Here. | **(a)**. It is a second web server on each machine, with its own settings, logs, attacks and checks: about two pull requests. It is faster under load, but nothing in P1's exit needs it. |

## Lab (2026-12-22)

On a fresh installation of Innkeeper on Ubuntu 24.04 in Claude's container, with the real packages, through the edge, Apache and the project's PHP-FPM, and in the project's cage. The disks were in memory, so times on a real server will be longer.

| Tried | Result |
|---|---|
| WordPress 7.2 in French, with WP-CLI | 1.7 s to download, 1 s to set up; 137 MB. The site and its pages answered over HTTPS |
| Signing in without a plugin (decision 7) | One request, 31 ms, then the dashboard. The same ticket again, and a made-up one: refused. A site without WordPress does not have the address |
| Update from 7.1 to 7.2, with a plugin | Copy 0.2 s (114 MB), update 4.7 s, undo 1 s: the same version, plugin and checksums as before |
| A site whose code does not start | Its version can still be read; the list of plugins fails, with the error |
| Laravel 13, with Composer | 10 s; 73 MB. Its pages answered once the faults below were fixed |
| Laravel's `/storage` without the link (decision 9) | An upload is served. A PHP file, a link to `/etc/passwd` and one to `.env` are refused, and so is the folder itself when it becomes a link |
| Uptime Kuma, Umami and Ghost from files like the catalogue's | All run. Uptime Kuma: 160 MB of memory, 1.8 GB of disk. Umami with PostgreSQL: 220 MB and 1.3 GB. Ghost with MySQL: 690 MB and 1.6 GB |
| Who may take over a new app | Ghost and Uptime Kuma show their setup to the first visitor. Umami lets in `admin` with the password `umami` |

**Three faults in what is built already**, which the first pull request fixes:

- **Laravel's `.htaccess` made every page fail** with an error 500. Innkeeper's rules for Apache allowed `Options` but not two of its values, `MultiViews` and `SymLinksIfOwnerMatch`. Sites that come from cPanel often have the second.
- **PHP on the command line could not reach MariaDB** as `localhost`. Ubuntu's PHP looks for its socket under `/var/run`, which the cage does not have. Workers and scheduled jobs in PHP have the same problem today.
- **PHP came without SQLite**, which Laravel uses unless it is told otherwise.

Two things for the catalogue's files: Ghost listens on IPv6 alone unless it is told otherwise, and a server may have none; and an image that does not fit on the disk fails halfway, so the size must be known before.

**Not tried**: AlmaLinux, memory limits, SELinux and AppArmor.

## Consequences

- **Innkeeper starts to know apps**, not only sites and containers. Each app in the catalogue is something to test with every release, which is why there are few.
- **Two more tools are pinned in the agent**, WP-CLI and Composer. Their updates come with Innkeeper's releases.
- **A path is reserved on every site**: `/.innkeeper/`. The edge answers it for the lock, and Apache for signing in to WordPress.
- **The control plane sees nothing of a WordPress site's content.** It asks the server for versions and updates only.
- **An update needs room** for a second copy of the site's code and database.
- **The threat note** covers the lock, the tickets, and what a hostile site can answer to the panel.

## Alternatives considered

- **Softaculous or Installatron**: hundreds of apps, but proprietary, with a licence for each server, and scripts that run as root.
- **A plugin in each site** for signing in, as other panels do: one more thing in each site to keep safe and up to date, and it stays there when the site leaves.
- **A password for WordPress's administrator, shown once**, as for databases: people keep it in unsafe places, or lose it. Signing in from the panel, with a passkey, needs none.
- **WordPress as a container app**: the official image works with ADR-0026, but the site's files would be in a volume that the file manager does not show, and its PHP outside the panel's settings.
- **Commands in the manifests**, as most catalogues have: any app could then be installed without a change to the agent, but a manifest would be a program that runs on other people's servers.
