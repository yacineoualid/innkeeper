# P1 · Personal server: the plan in slices

**Status**: the owner took the six decisions below as recommended on 2026-12-18. The slices are the plan of record, to be adjusted as P1 goes.

P1 turns Innkeeper into something a developer can run their own sites and apps on. The plan sets its scope and exit in [§11.3](02-development-plan.md#113-milestone-contents-and-exit-criteria):

> **Exit**: from a fresh VPS, a developer runs WordPress, a Laravel app, a Node.js app and a Compose app with HTTPS and nightly backups in under 15 minutes.

This document breaks P1 into **vertical slices**, in order. Each slice:

- ends in one pull request, or a few small ones, that leave `main` working and installable;
- runs end to end: the API contract, the agent's reconciler, the screens, the user docs and a threat note where the area is sensitive;
- adds to the server checks, so that each slice is checked on Ubuntu 24.04 and AlmaLinux 9 from the day it lands, and the exit check is the last slice's test.

The decisions that are the owner's are listed first. Slices that depend on one say so.

## Before P1 starts

P1 starts when P0 is closed:

- the P0 pull requests are merged: the server checks, the cage, the firewall step and the AlmaLinux spike runs;
- `v0.1.0-rc.1` is tagged;
- the design review of the components and prototypes is done, as the first P1 screens use them;
- the P0 exit check has been confirmed once on fresh test servers.

ADR-0005 (isolation) and ADR-0017 (web server file access) can be accepted with what is left listed in them. ADR-0006 (the edge) waits for its run between two servers, but slice 1 can start on its local results.

## Decisions

Taken by the owner on 2026-12-18, as recommended.

| # | Question | Decision | Needed by |
|---|---|---|---|
| D1 | **Where a personal server's sites are managed.** The plan organises a personal server by *projects*, with team members as the only logins. | The **Customer panel** (`/panel`), in every profile. On a personal server, a project is a hosting account, so isolation and limits come for free: the limits default to the whole server. The Admin console keeps infrastructure, staff and settings. | Slice 1 |
| D2 | **The project domain** (plan §13.2). Sites need a domain for temporary preview URLs (`<site>.<preview-domain>`), and the installer and package repositories need one before the v0.1 alpha. | The owner registers it before slice 2. Until then, previews use sslip.io names, which the edge spike already tried. | Slice 2 |
| D3 | **Where PHP comes from.** P1 offers PHP 8.1 to 8.5, and 7.4 for legacy sites; the distributions ship one version each. | The usual third-party repositories, with their signing keys pinned: Ondřej Surý's packages on Ubuntu and Remi's on AlmaLinux. Building our own packages can come later, if needed. | Slice 3 |
| D4 | **Which web servers ship first.** The plan has two PHP profiles: Apache with `.htaccess`, and NGINX. | **Apache first** (Classic PHP, with the `nosymfollow` view of ADR-0017), as WordPress and migrated sites expect `.htaccess`. NGINX + PHP follows within P1, after the catalogue (since 2026-12-22 as slice 13, after the exit check). *(Changed on 2026-12-24: a cache in the edge instead, ADR-0032.)* | Slice 3 |
| D5 | **How a personal server sends email** (alerts, invitations) while it hosts no email. | An outgoing SMTP relay in Settings: host, port, user and a sealed password, with a test button. Direct delivery waits for the mail stack in P2. | Slice 9 |
| D6 | **The edge as its own package.** | `innkeeper-edge`, its own binary and systemd service in its own package, installed on servers with the edge role (ADR-0006). Its Caddy modules join the main `go.mod`. | Slice 1 |

## The slices

Sizes are rough: **S** is about one pull request, **M** two or three, **L** four or more.

### 1. The edge in the product (L)

- `innkeeper-edge` from the spike, packaged and run under systemd on servers with the edge role (D6). The agent gives it its routing table through the desired state, and it reports routes and certificates back.
- Certificates: on-demand issuance only for hosts in the table, and a paced job that fetches them ahead of time once a domain points at the server (ADR-0006). The ACME account uses the email from setup.
- The panel's frame for a personal server (D1): its projects, and an empty *Sites & apps* section.
- Admin console: the edge on each server, its routes and certificates.
- Server checks: the edge with Pebble, Let's Encrypt's test server, serving a test host over HTTPS.

### 2. Static sites and domains (M)

- `Site` in the contract and the store: domains (primary, aliases, www handling), a document root in the account's home, a stack profile (*static* first).
- The agent's site reconciler writes the document root and the edge's routes. The edge serves static files through `internal/webfs`, so it never follows a link out of the site (ADR-0017).
- Force HTTPS, simple redirects, temporary preview URLs (D2).
- Panel: create a site, add domains, see the records to add at the DNS provider (DNS is not hosted in P1), see the certificate's state.
- Server checks: a static site created in the browser test, fetched through the edge, with a symlink-attack row from the static-file spike against the edge.
- Design: [ADR-0020](adr/0020-sites-and-the-edge-routing-table.md), its three questions decided by the owner on 2026-12-18 as recommended. Its pull requests: the model and API with the panel's site form; the site reconciler with the edge's static and redirect routes; DNS checks, certificate state and previews; the server checks.

### 3. PHP sites (L)

- The *Classic PHP* profile: Apache behind the edge, with its `nosymfollow` view of `/home` (ADR-0017).
- **One PHP-FPM master per account, started on demand** and stopped when idle (ADR-0005, decision 2), in the account's slice and sandbox, with the `mknod` filter and the explicit SELinux context `unconfined_service_t` (decision 4).
  - The spike (PR #12) showed that `NoNewPrivileges=yes` is no problem, but systemd may start a program in `unconfined_service_t` only if its type is an entry point of that domain. Programs in `/usr/lib` (`lib_t`), PHP-FPM (`httpd_exec_t`) and podman (`container_runtime_exec_t`) are not. So `ik-cage` moves to `/usr/libexec/innkeeper/` (`bin_t`), the agent's rpm ships a policy module with two entry-point rules, for PHP-FPM and podman, and app units start an app in a home through a shell or `ik-cage`. With that, the results on AlmaLinux matched Ubuntu's.
- On AlmaLinux, each site's files labelled for the web server (decision 5), **with the `httpd_enable_homedirs` boolean**. The spike showed that labels alone leave Apache unable to read the site. With both, Apache can read only the labelled files, and SELinux by itself refused every static-file attack, FIFOs included, even with `FollowSymLinks`.
- PHP versions from D3, chosen per site; basic `php.ini` settings.
- Access and error logs per site, readable in the panel.
- Server checks: a PHP site on both systems, with SELinux enforcing; ADR-0017 accepted.
- Design: [ADR-0021](adr/0021-php-sites.md), its four questions decided by the owner on 2026-12-18 as recommended: Apache and PHP installed by the agent on first use; the default PHP version the newest WordPress fully supports, and 7.4 for old sites only; a short list of PHP settings per site; `AllowOverride All`. It starts each account's PHP-FPM master through a systemd socket, so the first request waits in the socket's queue rather than at the edge. Its pull requests: the contract and the panel; packages and Apache; pools and virtual hosts; logs, the threat note and the attacks against Apache.

### 4. Databases (M)

- MariaDB (the default) and PostgreSQL on the server, installed when first used.
- Databases and users per account, with generated passwords, privilege presets and connection strings to copy.
- phpMyAdmin and Adminer behind the edge, with single sign-on through short-lived signed tokens.
- The cage already hides database sockets an account cannot reach.
- Server checks: a database created from the panel, reached from a PHP site and through Adminer.
- Design: [ADR-0023](adr/0023-databases.md), its four questions decided by the owner on 2026-12-19 as recommended: MariaDB 11.4 LTS from MariaDB's repository and PostgreSQL 16 from the distributions (the plan's 17 comes later); sites' PostgreSQL in a cluster of its own; passwords shown once, with only the engines' verifiers kept; phpMyAdmin and Adminer on a host name of their own, with sign-on through temporary database users. Its pull requests: the contract, store and panel; MariaDB; PostgreSQL; the tools and the threat note.

### 5. Files, SFTP and the terminal (M)

- SSH keys per account. `sshd` runs `ik-cage` for shells and the SFTP server, so every login is in the cage that P0 shipped.
- A web terminal in the panel, in the same cage.
- A file manager: list, upload, edit, move and delete, through the agent with the same no-following rules as `internal/webfs`.
- Threat note: logins and the file API.
- The file manager and the terminal reach the server through agent requests and their tunnels ([ADR-0022](adr/0022-agent-requests.md)), whose first use is reading a PHP site's logs in slice 3.
- Server checks: SFTP and a shell over SSH as an account, run through the cage.
- Design: [ADR-0024](adr/0024-ssh-files-and-terminal.md), its six questions decided by the owner on 2026-12-19 as recommended: the server's own OpenSSH, with a drop-in for accounts only; the cage as every account's login shell; no systemd user manager for accounts; keys per project; the terminal over Connect; the file manager as the account, through OpenSSH's `sftp-server` in its cage. Its pull requests: SSH; tunnels and the terminal; the file manager; the threat note.

### 6. Process apps, workers and cron jobs (M)

- Node.js and Python apps as systemd services in the account's slice and sandbox: start command, environment and secrets, health check, restart policy, logs. The edge routes a domain or a path to them, WebSockets included.
- Workers with no HTTP port; cron jobs as systemd timers, with their output and history.
- Server checks: a Node.js app and a cron job.
- Design: [ADR-0025](adr/0025-process-apps-workers-and-cron-jobs.md), its six questions decided by the owner on 2026-12-20 as recommended: web apps on a loopback port from Innkeeper, guarded for who connects, binds and listens; Node.js from its official builds checked against its release keys, Python and PHP from the distribution; a project environment and each process's own, with secrets sealed and write-only; processes in `ik-cage`; cron's five fields, turned into timer lines; and path routes in this slice. Its pull requests: processes and environment in the contract, store and panel; the agent's units, runtimes, ports and their guards, and the edge's App sites and path routes; scheduled jobs, logs and builds; the threat note and the attacks in the server checks.

### 7. Docker Compose with rootless Podman (M)

- Containers only through Innkeeper (ADR-0005, decision 1): the agent writes the container units, which always give containers Innkeeper's seccomp profile. Accounts get no podman socket.
- Subordinate ID ranges given out by Innkeeper, from far above the account range, only to accounts that use containers.
- Import a `compose.yaml`, expose its services on domains through the edge, see their logs.
- Container storage on the homes' file system, laid out so that the quotas of slice 12 count it (the spike showed they can). The quotas themselves were part of this slice until 2026-12-22.
- Server checks: a Compose app with two services.
- Design: [ADR-0026](adr/0026-compose-apps.md), its six questions decided by the owner on 2026-12-22 as recommended: the part of a Compose file that Innkeeper understands runs, and the rest is refused or marked as without effect; ready-made images only, as building comes with deploys from Git; Podman from the distributions; any image, with a project's own registry logins; images updated by hand; and the disk quotas in a slice of their own (slice 12). Its pull requests: container apps, the Compose reader, variables and registry logins in the contract, the store and the panel; the agent's Podman, ID ranges, units, networks, folders, health and logs; the edge's sites and routes to services, and image updates; the threat note and the attacks in the server checks.

### 8. App Catalog and WordPress (L)

- Versioned manifests that come with Innkeeper and are updated with its releases. A public Git repository can follow, once it has signatures and reviews (ADR-0027, Q1).
- WordPress: install (site, database, WP-CLI), update with a copy first that can be put back, magic login. A few container apps through slice 7: Uptime Kuma, Umami and Ghost.
- Laravel: a new app with its database, queue worker and scheduler, on Apache.
- A new app stays closed to visitors until its owner opens it.
- NGINX + PHP was part of this slice until 2026-12-22. It was then slice 13, which is now about a cache instead.
- Server checks: WordPress installed from the catalogue, and a Laravel app.
- Design: [ADR-0027](adr/0027-app-catalogue-and-wordpress.md), its five questions decided by the owner on 2026-12-22 as recommended: the catalogue in Innkeeper itself; WordPress, Laravel, Uptime Kuma, Umami and Ghost first; WordPress updates with a copy and an undo of their own until backups exist; new apps closed until opened; and NGINX with PHP in a slice of its own (slice 13). Its pull requests: three faults that its lab found, the catalogue and the container apps; the lock on new apps; installing WordPress; WordPress's card, sign-in, updates and undo; Laravel, the threat note and the attacks in the server checks.

### 9. Backups (L)

- Per-account restic repositories, on local disk or S3-compatible storage (from setup): files, database dumps, the volumes of container apps and the account's configuration in one snapshot. A project's own programs are paused for a second or two, so that the copy is of one instant.
- Nightly by default, keeping 7 daily, 4 weekly and 6 monthly backups; restore a site, a database or a file, to the same place or a new one.
- A removed project's last backup is kept for 30 days, unless its backups are deleted with it.
- Email when a backup fails (D5).
- The control plane's own backup, a recovery kit, and the rebuilding of a lost server.
- Backups to another server over SSH, which the setup wizard offers, come later.
- Server checks: a backup and a restore of a site and its database, and a lost server brought back.
- Design: [ADR-0028](adr/0028-backups.md), its five questions decided by the owner on 2026-12-23 as recommended. The control plane's own backup and the rebuilding of a lost server joined this slice: without them, backups of a lost server could not be opened. Its pull requests: the MariaDB fault that the lab found, the place for backups, and backups of files; databases, volumes and the pause; restoring; e-mail; the control plane and a lost server; the threat note, the guide and the attacks.

### 10. Monitoring, firewall and Guard basics (M)

- Server metrics, and per-site request rates and errors from the edge, in the panel and the console.
- Email alerts on a few fixed rules: a disk filling up, a failed backup, a site down (D5).
- Firewall: the ports of each role, in nftables, shown in the console.
- Guard: bans by address after failed panel and SSH logins.
- Design: [ADR-0029](adr/0029-monitoring-firewall-and-guard.md), its five questions decided by the owner on 2026-12-24 as recommended. VictoriaMetrics waits until there are many servers (ADR-0007, decision 6). Its pull requests: numbers of servers and projects; of sites; alerts, the check of sites and a watchdog; the firewall; Guard; the threat note, the guides and the attacks.

### 11. The exit check and v0.1 alpha (M)

- The exit check, timed from install. On a fresh server it installs WordPress, a Laravel app, a Node.js app and a Compose app, each with HTTPS and a nightly backup policy, and the whole run must take under 15 minutes. It is a test of its own beside the long browser test, and runs against a real server too.
- The panel at an address of its own, through the edge, with a certificate from the installer. The development plan promised it (§3.1), and no slice had it.
- What the way of a newcomer shows to be wrong.
- User docs for the personal server, release notes, `v0.1.0`.
- Design: [ADR-0030](adr/0030-the-exit-check-and-the-first-release.md), its five questions decided by the owner on 2026-12-24 as recommended. Its pull requests: what the first journey found; the panel's address; the wizard and what is out of date; the project's page in sections; the exit check; the guides; everything into `main`.

### 12. Disk quotas (S)

Moved out of slice 7 by the owner on 2026-12-22 (ADR-0026, Q6). The exit check does not need it; it must be there before P2 brings customers.

- Project quotas on the homes' file system, ext4 or XFS, with a disk limit for each project that counts its container storage too (ADR-0005).
- Turning them on needs the file system offline, which is a restart on most servers: the console says whether a server has them, and guides through it.
- Usage in the panel, and what a project sees when it is full.
- Server checks: a project stopped at its limit on both systems, containers included.
- Design: [ADR-0031](adr/0031-disk-quotas.md), its four questions decided by the owner on 2026-12-24 as recommended: quotas are turned on in the console, with a restart; a new project has no limit of its own; a reserve of the disk that no project can use; and databases shown, not limited. Its pull requests: turning quotas on and off; limits, the reserve and the space used; the alert, the size of databases, the threat note and the server checks. A [trial](../spikes/quotas/README.md) on new virtual machines showed that one restart is enough on both systems.

### 13. Fast sites (M)

Planned as "NGINX with PHP", moved out of slice 8 by the owner on 2026-12-22 (ADR-0027, Q5). A [measurement](../spikes/fast-sites/README.md) on 2026-12-24 showed that NGINX makes no page of PHP faster, and that a page cache makes them 50 to 1,000 times faster. So the slice is another one now ([ADR-0032](adr/0032-fast-sites.md), its three questions decided by the owner on 2026-12-24 as recommended), and NGINX waits for a need:

- Compression in the edge, for every kind of site.
- A page cache in the edge, off until it is turned on for a site, which keeps only what is the same for everybody. When a site fails, visitors get the last page that worked, for up to an hour.
- WordPress empties it when something changes.

Its pull requests: compression; the cache, its settings and its button; and WordPress emptying it, the numbers, the threat note, the guide and the server checks.

## How the work runs

- **One slice at a time**, in this order; a later slice may start while an earlier one waits for review, if it does not depend on it.
- **Every slice adds to the server checks** on both systems, so a regression on AlmaLinux or under SELinux shows the day it happens.
- **Sensitive slices** (1, 3, 5, 7 and 9) each come with a threat note and are listed for the external audit.
- The server checks' runners have 2 CPUs; timings and races wait for the test servers.

## Risks

- **The edge is the largest new part.** Slice 1 builds on the spike's local results; the run between two servers may still change ADR-0006.
- **Third-party PHP repositories** (D3) can lag behind or change their keys. The server checks install from them on every run, so a broken repository shows quickly.
- **SELinux** on AlmaLinux needs care in every slice that adds a service. The AlmaLinux spike runs give the starting point: account units need a small policy module (decision 4), and sites need their labels and one boolean (decision 5).
- **Review time** is the pace-setter, as the plan says. Slices are kept small so that each can be reviewed in one sitting.
