# Feature parity matrix

Maps every group in the [feature inventory](01-feature-inventory-whm-cpanel-whmcs.md) to the Innkeeper module (section of the [development plan](02-development-plan.md)) and the roadmap phase in which it ships.

**Phases**: P0 Foundations · P1 Single-server hosting · P2 Commerce, support and AI support · P3 Cluster and decoupled roles · P4 Modern stacks and DevOps · P5 Migration suite · P6 Hardening and 1.0 · Post = after 1.0.

**Status words**: *Match* (same capability), *Better* (same capability, redesigned or extended), *Replaced* (a different mechanism covers the need), *Dropped* (deliberately not rebuilt), *Plugin* (through the plugin SDK).

## cPanel

| ID | Group | Innkeeper module | Phase | Status and notes |
|---|---|---|---|---|
| CP-1 | Email | §7.8 Email | P1 | *Better*: Rspamd, Sieve visual editor, DMARC/MTA-STS/TLS-RPT/BIMI, compromised-account detection. Mailing lists: *Plugin* (Post). BoxTrapper: *Replaced* by quarantine and greylisting. GnuPG: Roundcube encryption plugin (P6) |
| CP-2 | Files | §7.10 Files, §7.11 Backups, §7.6 Git | P1 (Git pipelines P4) | *Better*: resumable uploads, restore from backup on any file, treemap. Basic Git clone and deploy in P1. Anonymous FTP: *Dropped* |
| CP-3 | Databases | §7.7 Databases | P1 | *Better*: SSO to phpMyAdmin and Adminer, slow-query viewer, copy to staging or preview |
| CP-4 | Domains | §7.4 Web, §7.9 DNS | P1 | *Better*: change history and undo in the zone editor, provider templates. Sitejet-style builder: *Plugin* (Post) |
| CP-5 | Metrics | §7.4 logs and analytics, §7.3 resource usage, §7.13 uptime | P1 | *Replaced*: AWStats and Webalizer replaced by built-in analytics. Resource usage needs no CloudLinux |
| CP-6 | Security | §7.4, §7.12, §7.1 | P1 | *Better*: passkeys, edge WAF with rule exclusions. Leech protection: covered by Guard (P6). Certificate purchase: *Plugin* (P6) |
| CP-7 | Software | §7.4 PHP, §7.5 apps and App Catalog | P1 (multi-tenant containers P4) | *Better*: process apps, Docker Compose, App Catalog, WordPress manager. PEAR and Perl module installers: *Replaced* by Composer, pip and npm inside the account cage. Optimize Website: *Replaced* by automatic compression at the edge |
| CP-8 | Advanced | §7.10 terminal, §7.5 cron, §7.9 DNS checker, §7.4 advanced settings, §7.12 scanner | P1 | *Better*: cron run history, output capture and timeouts |
| CP-9 | Preferences and account | §7.1 Identity, §7.25 Localisation | P0–P1 | *Better*: one identity for billing and hosting, roles and resource scoping |
| CP-10 | Shell and cross-cutting | §8 UX, §7.23 API | P1 | *Better*: command palette, global search, task-based navigation. cPanel Store: *Replaced* by the storefront (§7.16, P2) |

## WHM

| ID | Group | Innkeeper module | Phase | Status and notes |
|---|---|---|---|---|
| WHM-1 | Server Configuration | §3 Setup, Settings, §7.26 Updates | P0–P1 | *Better*: guided setup profiles. Server Profile becomes node roles (§4.4, P3) |
| WHM-2 | Support (vendor support) | Community support, temporary support access | P6 | *Replaced*: audited, time-limited maintainer access |
| WHM-3 | Networking Setup | §3 Setup, node settings | P1 | *Match* |
| WHM-4 | Security Center | §7.12 Security, §7.1 Identity, §7.3 Isolation | P1 (advisor fully in P6) | *Better*: Guard bans across all nodes, cgroups replace fork-bomb protection, passkeys |
| WHM-5 | Server Contacts | §7.22 Notifications, §7.13 Alerts | P1 (full rules P2) | *Better*: more channels, rules, on-call rotations |
| WHM-6 | Resellers | §7.21 Resellers | P2 (v1), P6 | *Better*: white-label panel domain, own catalogue and billing |
| WHM-7 | Service Configuration | Infrastructure → role settings | P1 | *Better*: managed per role and per node. FTP server choice: *Dropped* (SFTPGo) |
| WHM-8 | Locales | §7.25 Localisation | P2–P6 | *Better*: community translations in Weblate, RTL |
| WHM-9 | Backup | §7.11 Backups | P1 (backup nodes P3) | *Better*: per-account encrypted repositories, self-service granular restore, verification, `cpmove` export |
| WHM-10 | Clusters | §4 Architecture, §7.2 Cluster | P3 | *Better*: one control plane for all roles instead of separate WHM instances |
| WHM-11 | Reboot, Restart Services, Server Status | §7.13 Monitoring, node actions | P1 | *Match*, plus automatic service recovery |
| WHM-12 | Account Information | Admin console → Services | P1 | *Better*: filters, saved views, bulk actions |
| WHM-13 | Account Functions | Admin console → Services, §7.3, §7.14 | P1 (Rearrange → live migration P3; demo mode P6) | *Better*: suspension policies tied to billing, plan changes apply live |
| WHM-14 | Multi Account Functions | Bulk actions | P1 | *Match* |
| WHM-15 | Transfers | §7.15 Migration suite | P5 | *Better*: live delta sync, package mapping, before-and-after site checks |
| WHM-16 | Themes and branding | §7.25 Theming, §7.21 White-label | P2 | *Better*: per brand and per reseller |
| WHM-17 | Packages and Feature Manager | Plans and plan features (§7.16, §7.3) | P1 | *Better*: plans include isolation limits and app, container and preview quotas |
| WHM-18 | DNS Functions | §7.9 DNS | P1 (DNS nodes P3) | *Better*: external DNS providers, vanity nameservers per reseller |
| WHM-19 | SQL Services | §7.7 Databases | P1 (database nodes P3, guided upgrades P6) | *Better*: databases placed on database nodes by the scheduler |
| WHM-20 | IP Functions | §4.5 Networking, IP pools | P1 (floating edge IPs P3) | *Better*: IPs live on edges, so accounts keep them when they move |
| WHM-21 | Software | §5 runtime providers, §7.4 stack profiles, §7.26 | P1 | *Replaced*: EasyApache becomes stack profiles and runtime selectors. Perl and PEAR installers: *Dropped* |
| WHM-22 | Email (server-wide) | §7.8 Email | P1 | *Better*: searchable delivery log, abuse detection |
| WHM-23 | System Health | §7.13 Monitoring, §7.3 Isolation | P1 | *Replaced*: cgroups make the Background Process Killer unnecessary |
| WHM-24 | cPanel product menu | §7.26 Updates, §7.23 Marketplace, §7.19 Announcements | P1–P6 | *Match* |
| WHM-25 | SSL/TLS | §7.4 Web | P1 (certificate sales: Plugin, P6) | *Better*: three ACME providers, DNS-01 wildcards, inventory with alerts |
| WHM-26 | Development and automation | §7.23 Extensibility | P0 (API), P2 (webhooks, internal plugin SDK), P6 (public plugin SDK) | *Better*: one API for everything, OAuth 2.1, signed webhooks, CLI, SDKs |
| WHM-27 | Licensing and editions | – | – | *Dropped*: Innkeeper is open source with no per-account licence |

## WHMCS

| ID | Group | Innkeeper module | Phase | Status and notes |
|---|---|---|---|---|
| WHMCS-1 | Clients, users and contacts | §7.1 Identity, §7.16 wallet | P0–P2 | *Better*: passkeys, one identity, resource-scoped roles |
| WHMCS-2 | Products, services and catalogue | §7.16 Commerce | P2 | *Better*: trials, metered usage, co-terming. VPS and dedicated server products: provisioning *Plugin* (Post) |
| WHMCS-3 | Ordering and cart | §7.16 Storefront and checkout | P2 | *Better*: one-page checkout, wallets, passkey sign-up, embeddable checkout, abandoned-cart recovery |
| WHMCS-4 | Provisioning and servers | §7.2 Cluster (own nodes), provisioning plugins | P2–P3 | *Replaced*: Innkeeper provisions its own nodes natively. A cPanel/WHM provisioning plugin helps hosts during a gradual move (P5) |
| WHMCS-5 | MarketConnect | Partner service plugins | P6 (certificates), Post | *Plugin* |
| WHMCS-6 | Domains | §7.18 Domains and registrars | P2 (first six registrars), P6 (more) | *Better*: AI suggestions, automatic DS records, domain portfolio view |
| WHMCS-7 | Billing and invoicing | §7.17 Invoicing, payments, tax | P2 | *Better*: double-entry ledger, legal entities, payment routing and failover, e-invoicing plugins |
| WHMCS-8 | Automation (cron) | §4.2 jobs and sagas, §7.17 dunning | P2 | *Better*: event-driven jobs instead of one daily cron; smart retries; instant unsuspension |
| WHMCS-9 | Support | §7.19 Support desk | P2 | *Better*: SLAs, context sidebar, macros, AI drafts and triage |
| WHMCS-10 | Client area | §8.3 Customer panel | P1–P2 | *Better*: merged with the hosting panel |
| WHMCS-11 | Affiliates and marketing | §7.16 promotions and affiliates, §7.22 campaigns | P2 (promotions), P6 (affiliates and campaigns) | *Match* |
| WHMCS-12 | Reports | §7.24 Reports | P2 (v1), P6 | *Better*: MRR, churn, cohorts, margin per node |
| WHMCS-13 | Utilities and logs | §7.13 logs, §7.1 audit, §7.15 import | P1–P6 | *Better*: hash-chained audit log, log explorer |
| WHMCS-14 | Setup and configuration | Settings, §7.1, §7.22 | P0–P2 | *Match* |
| WHMCS-15 | Extensibility | §7.23 Extensibility | P2 (internal SDK), P6 (public SDK and marketplace) | *Better*: WebAssembly and out-of-process plugins in any language, UI extension points |

## Third-party add-ons

| Product | Innkeeper module | Phase | Status |
|---|---|---|---|
| CloudLinux (LVE, CageFS, selectors, MySQL Governor) | §7.3 Isolation, §7.5 runtimes, §7.7 governor | P1 | *Replaced*, built in |
| Imunify360 / ImunifyAV | §7.12 Security | P1 (real-time scanning Post) | *Replaced*, built in |
| JetBackup | §7.11 Backups | P1 | *Replaced*, built in |
| Softaculous / Installatron | §7.5 App Catalog | P1 (PHP apps), P4 (container apps) | *Replaced*, built in |
| WP Toolkit | §7.5 WordPress manager | P1 (basic), P4 (smart updates and staging) | *Replaced*, built in |
| CSF/LFD | §7.12 Guard and firewall | P1 | *Replaced*, built in |
| LiteSpeed Web Server | §7.4 edge cache and stack profiles | P1 (other origin servers Post) | *Replaced* |
| KernelCare | §7.12 live patching integration | P6 | *Plugin* |

## Innkeeper features beyond WHM, cPanel and WHMCS

| Feature (from the brief) | Plan section | Phase |
|---|---|---|
| Setup questions: own apps or commercial; shared hosting or one server | §3.2, §3.3 | P0–P1 |
| Install as main or secondary server; accounts balanced across servers | §3.2, §7.2 | P3 (enrollment skeleton in P0) |
| One panel per customer for hosting and billing | §8.3 | P1–P2 |
| AI providers for ticket answers, fix suggestions, troubleshooting and health recommendations | §7.20 | P2 (support), P3 (operations) |
| Domain registrar APIs | §7.18 | P2 |
| Decoupled roles and multi-server clustering from one control plane | §4, §7.2 | P3 |
| Per-account kernel and container isolation without an extra licence | §7.3 | P1 |
| Modern stacks and Docker Compose next to PHP | §7.5 | P1 (single server), P4 (multi-tenant) |
| Modern checkout, wallets, local payment methods, passkeys, dunning | §7.1, §7.16, §7.17 | P0 (passkeys), P2 |
| Zero-downtime live migration with billing updates | §7.14 | P3 |
| Transfer tool from WHM servers | §7.15 | P5 |
| Git push deployments and preview environments | §7.6 | P4 |
| WHMCS importer (added to make switching possible) | §7.15 | P5 |
