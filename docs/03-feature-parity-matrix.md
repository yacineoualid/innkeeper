# Feature parity matrix

Maps every group in the [feature inventory](01-feature-inventory-whm-cpanel-whmcs.md) to the Innkeeper module (section of the [development plan](02-development-plan.md)) and the milestone in which it ships.

**Milestones** (plan §11): P0 Foundations · P1 Personal server (v0.1) · P2 Shared hosting on one server (v0.2) · P3 Commerce and support (v0.3) · P4 Migration and resellers (v0.4) · UI A new interface (with v0.4) · P6 DevOps (v0.5) · P5 Cluster and live migration (v0.6) · P7 Hardening and 1.0 · Post = after 1.0.

**Status words**: *Match* (same capability), *Better* (same capability, redesigned or extended), *Replaced* (a different mechanism covers the need), *Dropped* (deliberately not rebuilt), *Plugin* (through the plugin SDK).

## cPanel

| ID | Group | Innkeeper module | Milestone | Status and notes |
|---|---|---|---|---|
| CP-1 | Email | §7.8 Email | P2 (import of mailboxes P4; MTA-STS and BIMI P7) | *Better*: Rspamd, filters in webmail, reports about DMARC and encryption, senders stopped by themselves. BoxTrapper: *Replaced* by the spam filter; nobody is made to wait ([ADR-0038](adr/0038-spam-and-trust.md)). Mailing lists: *Plugin* (Post). Calendars, contacts for phones and shared folders: once somebody asks ([ADR-0037](adr/0037-mailboxes.md)). GnuPG: Roundcube encryption plugin (P7) |
| CP-2 | Files | §7.10 Files, §7.11 Backups, §7.6 Git | P1, and FTP with encryption in P4 (WebDAV once somebody asks, Git pipelines P6) | *Better*: resumable uploads, restore from backup on any file, treemap. Basic Git clone and deploy in P1. Anonymous FTP: *Dropped* |
| CP-3 | Databases | §7.7 Databases | P1 | *Better*: SSO to phpMyAdmin and Adminer, slow-query viewer, copy to staging or preview |
| CP-4 | Domains | §7.4 Web, §7.9 DNS | P1 (zone editor P2) | *Better*: change history and undo in the zone editor, provider templates. Dynamic DNS: P7. Website builder: *Plugin* (Post) |
| CP-5 | Metrics | §7.4 logs and analytics, §7.3 resource usage, §7.13 uptime | P1 (per-account resource usage P2) | *Replaced*: AWStats and Webalizer replaced by built-in analytics. Resource usage needs no CloudLinux |
| CP-6 | Security | §7.4, §7.12, §7.1 | P1–P2 | *Better*: passkeys, edge WAF with rule exclusions. Leech protection: covered by Guard (P7). Certificate purchase: *Plugin* (P7) |
| CP-7 | Software | §7.4 PHP, §7.5 apps and App Catalog | P1 (multi-tenant containers P6) | *Better*: process apps, Docker Compose, App Catalog, WordPress manager. PEAR and Perl module installers: *Replaced* by Composer, pip and npm inside the account cage. Optimize Website: *Replaced* by automatic compression at the edge |
| CP-8 | Advanced | §7.10 terminal, §7.5 cron, §7.9 DNS checker, §7.4 advanced settings, §7.12 scanner | P1 (virus scanner P2) | *Better*: cron run history, output capture and timeouts |
| CP-9 | Preferences and account | §7.1 Identity, §7.25 Localisation | P0–P2 (languages P7) | *Better*: one identity for billing and hosting, roles and resource scoping |
| CP-10 | Shell and cross-cutting | §8 UX, §7.23 API | P1 (menus by task, search and command palette with the [new interface](ui-plan.md)) | *Better*: command palette, global search, task-based navigation. cPanel Store: *Replaced* by the storefront (§7.16, P3) |

## WHM

| ID | Group | Innkeeper module | Milestone | Status and notes |
|---|---|---|---|---|
| WHM-1 | Server Configuration | §3 Setup, Settings, §7.26 Updates | P0–P1 | *Better*: guided setup profiles. Server Profile becomes node roles (§4.4, P5) |
| WHM-2 | Support (vendor support) | Community support, temporary support access | P7 | *Replaced*: audited, time-limited maintainer access |
| WHM-3 | Networking Setup | §3 Setup, node settings | P1 | *Match* |
| WHM-4 | Security Center | §7.12 Security, §7.1 Identity, §7.3 Isolation | P1 (firewall, Guard), P2 (WAF, malware, advisor), P7 (full advisor) | *Better*: Guard bans across all nodes, cgroups replace fork-bomb protection, passkeys |
| WHM-5 | Server Contacts | §7.22 Notifications, §7.13 Alerts | P1 (email alerts), P3 (webhooks, through which other programs bring them to chats and telephones), P7 (rules, and more channels of our own) | *Better*: a watchdog outside the server; later rules and on-call rotations |
| WHM-6 | Resellers | §7.21 Resellers | P4 | *Better*: white-label panel domain, own catalogue and billing |
| WHM-7 | Service Configuration | Infrastructure → role settings | P1–P2 | *Better*: managed per role and per node. FTP server choice: *Dropped* |
| WHM-8 | Locales | §7.25 Localisation | P0 (framework), P7 (first 8 languages) | *Better*: community translations in Weblate, RTL support |
| WHM-9 | Backup | §7.11 Backups | P1 (hourly, and backup nodes, P5) | *Better*: per-account encrypted repositories, self-service granular restore, verification, `cpmove` export |
| WHM-10 | Clusters | §4 Architecture, §7.2 Cluster | P5 | *Better*: one control plane for all roles instead of separate WHM instances |
| WHM-11 | Reboot, Restart Services, Server Status | §7.13 Monitoring, node actions | P1 | *Match*, plus automatic service recovery |
| WHM-12 | Account Information | Admin console → Services | P2 | *Match*: search, those that are suspended, at their limits or not in order. Saved views: P7 |
| WHM-13 | Account Functions | Admin console → Services, §7.3, §7.14 | P2 (suspension by itself P3; writing to all customers P3; Rearrange → live migration P5; demo mode P7) | *Better*: a suspended project keeps its mail and can be repaired ([ADR-0044](adr/0044-suspending-a-project.md)); plan changes apply live |
| WHM-14 | Multi Account Functions | Actions on several projects | P2 (owner in bulk P4) | *Match* ([ADR-0044](adr/0044-suspending-a-project.md), decision 9) |
| WHM-15 | Transfers | §7.15 Migration suite | P4 | *Better*: live delta sync, package mapping, before-and-after site checks |
| WHM-16 | Themes and branding | §7.25 Theming, §7.21 White-label | P3 (the host's name in the shop, the bills and the emails), P4 (colours and a logo, for the host and for each reseller) | *Better*: per brand and per reseller |
| WHM-17 | Packages and Feature Manager | Plans and plan features (§7.16, §7.3) | P2 | *Better*: plans include isolation limits and app, container and preview quotas |
| WHM-18 | DNS Functions | §7.9 DNS | P2 (vanity nameservers P4, DNS nodes P5, other providers' DNS P7) | *Better*: DNSSEC, history with undo, templates, vanity nameservers per reseller |
| WHM-19 | SQL Services | §7.7 Databases | P1 (guided upgrades P7; database nodes once a host needs them) | *Better*: a project's databases are beside it, and move with it ([D3 of P5](p5-plan.md#decisions)) |
| WHM-20 | IP Functions | §4.5 Networking, IP pools | P1 (front servers P5) | *Better*: every edge passes on to where the project is, so nothing has to change when it moves |
| WHM-21 | Software | §5 runtime providers, §7.4 stack profiles, §7.26 | P1 | *Replaced*: EasyApache becomes stack profiles and runtime selectors. Perl and PEAR installers: *Dropped* |
| WHM-22 | Email (server-wide) | §7.8 Email | P2 | *Better*: searchable delivery log, abuse detection |
| WHM-23 | System Health | §7.13 Monitoring, §7.3 Isolation | P1–P2 | *Replaced*: cgroups make the Background Process Killer unnecessary |
| WHM-24 | cPanel product menu | §7.26 Updates, §7.23 Extensibility, §7.19 Announcements | P1–P7 | *Match* |
| WHM-25 | SSL/TLS | §7.4 Web | P1 (certificate sales: *Plugin*, P7) | *Better*: three ACME providers, DNS-01 wildcards, inventory with alerts |
| WHM-26 | Development and automation | §7.23 Extensibility | P0 (API), P3 (REST with keys, webhooks, compiled-in payment services and registrars), P7 (OAuth 2.1, SDKs), Post (plugin runtimes) | *Better*: one API for everything, keys that can do only what is ticked, signed webhooks |
| WHM-27 | Licensing and editions | – | – | *Dropped*: Innkeeper is open source with no per-account licence |

## WHMCS

| ID | Group | Innkeeper module | Milestone | Status and notes |
|---|---|---|---|---|
| WHMCS-1 | Clients, users and contacts | §7.1 Identity, §7.16 wallet | P0–P3 | *Better*: passkeys, one identity, resource-scoped roles |
| WHMCS-2 | Products, services and catalogue | §7.16 Commerce | P3 (metered usage once a host asks, reseller plans P4) | *Better*: one renewal date for all, plans changed at once with days counted. Free trials: once the shop has shown what they attract. VPS and dedicated server products: provisioning *Plugin* (Post) |
| WHMCS-3 | Ordering and cart | §7.16 Storefront and checkout | P3 (checkout in other pages, abandoned carts P7) | *Better*: one-page checkout, wallets, passkey sign-up, links to a product |
| WHMCS-4 | Provisioning and servers | §7.2 Cluster (own nodes), provisioning plugins | P3 (one server), P5 (server groups → placement) | *Replaced*: Innkeeper provisions its own nodes natively. For hosts who move slowly, [a module](admin/whmcs.md) lets WHMCS make, suspend and end projects here (P4, [D4](p4-plan.md#decisions)) |
| WHMCS-5 | MarketConnect | Partner service plugins | P7 (certificates), Post | *Plugin* |
| WHMCS-6 | Domains | §7.18 Domains and registrars | P3 (Openprovider, OpenSRS), P7 (CentralNic Reseller and five more) | *Better*: AI suggestions, automatic DS records, domain portfolio view |
| WHMCS-7 | Billing and invoicing | §7.17 Invoicing, payments, tax | P3 (Stripe with PayPal, bank transfer), P4 (several legal entities), P7 (more gateways, payment routing) | *Better*: double-entry ledger, EU e-invoicing formats (sent over Peppol after `v0.3`), Stripe Tax for the USA |
| WHMCS-8 | Automation (cron) | §4.2 jobs and sagas, §7.17 dunning | P3 | *Better*: event-driven jobs instead of one daily cron; smart retries; instant unsuspension |
| WHMCS-9 | Support | §7.19 Support desk | P3 (SLAs, live chat P7) | *Better*: context sidebar, macros, AI drafts and triage |
| WHMCS-10 | Client area | §8.3 Customer panel | P2 (hosting), P3 (billing) | *Better*: merged with the hosting panel |
| WHMCS-11 | Affiliates and marketing | §7.16 promotions and affiliates, §7.22 campaigns | P3 (vouchers), P7 (affiliates, gift cards and campaigns) | *Match* |
| WHMCS-12 | Reports | §7.24 Reports | P3 (what comes in, who leaves and why, what is owed and to come, the support desk), P7 (more of them) | *Better*: MRR and churn from the contracts; later cohorts and the margin of each server |
| WHMCS-13 | Utilities and logs | §7.13 logs, §7.1 audit, §7.15 import | P1–P7 (ImportAssist → WHMCS importer, P4) | *Better*: hash-chained audit log, log explorer |
| WHMCS-14 | Setup and configuration | Settings, §7.1, §7.22 | P0–P3 | *Match* |
| WHMCS-15 | Extensibility | §7.23 Extensibility | P3 (webhooks, compiled-in plugins), Post (plugin runtimes and marketplace) | *Better*: one API, remote apps, UI extension points |

## Third-party add-ons

| Product | Innkeeper module | Milestone | Status |
|---|---|---|---|
| CloudLinux (LVE, CageFS, selectors, MySQL Governor) | §7.3 Isolation, §7.5 runtimes, §7.7 governor | P2 (runtimes P1) | *Replaced*, built in |
| Imunify360 / ImunifyAV | §7.12 Security | P2 (known holes in plugins P6, real-time scanning Post) | *Replaced*, built in |
| JetBackup | §7.11 Backups | P1 | *Replaced*, built in |
| Softaculous / Installatron | §7.5 App Catalog | P1 (WordPress and first apps), P6 (more container apps) | *Replaced*, built in |
| WP Toolkit | §7.5 WordPress manager | P1 (basic), P6 (smart updates and staging) | *Replaced*, built in |
| CSF/LFD | §7.12 Guard and firewall | P1 | *Replaced*, built in |
| LiteSpeed Web Server | §7.4 edge cache and stack profiles | P1 (other origin servers Post) | *Replaced* |
| KernelCare | §7.12 live patching integration | P7 | *Plugin* |

## Innkeeper features beyond WHM, cPanel and WHMCS

| Feature (from the brief) | Plan section | Milestone |
|---|---|---|
| Setup questions: own apps or commercial; shared hosting or one server | §3.2, §3.3 | P0 (questions); profiles arrive in P1 (Personal server), P2 (Personal shared), P3 (Commercial single server), P5 (Commercial shared) |
| Install as main or secondary server; accounts balanced across servers | §3.2, §7.2 | P5 (enrollment skeleton in P0) |
| One panel per customer for hosting and billing | §8.3 | P2–P3 |
| AI providers for ticket answers, fix suggestions, troubleshooting and health recommendations | §7.20 | P2 (copilot and health advisor), P3 (tickets and domain suggestions) |
| Domain registrar APIs | §7.18 | P3 |
| Decoupled roles and multi-server clustering from one control plane | §4, §7.2 | P5 |
| Per-account kernel and container isolation without an extra licence | §7.3 | P2 (basic limits in P1) |
| Modern stacks and Docker Compose next to PHP | §7.5 | P1 (single server), P6 (multi-tenant) |
| Modern checkout, wallets, local payment methods, passkeys, dunning | §7.1, §7.16, §7.17 | P0 (passkeys), P3 |
| Zero-downtime live migration with billing updates | §7.14 | P5 |
| Transfer tool from WHM servers, and customers who bring their own site | §7.15 | P4 |
| Git push deployments and preview environments | §7.6 | P6 |
| WHMCS importer (added to make switching possible) | §7.15 | P4 |
