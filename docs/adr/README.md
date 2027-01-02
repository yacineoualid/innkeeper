# Architecture decision records

Each significant technical choice is recorded here as a short ADR, so the reasons survive after the conversation that produced them.

| ADR | Title | Status |
|---|---|---|
| [0001](0001-go-and-monorepo-layout.md) | Go for all server-side code, one monorepo | Accepted |
| [0002](0002-api-contract.md) | API contract: Protobuf and Connect | Accepted |
| [0003](0003-desired-state-and-reconciliation.md) | Desired state and reconciliation | Accepted |
| [0004](0004-agent-transport-and-enrollment.md) | Agent transport and enrollment | Accepted |
| [0005](0005-account-isolation.md) | Account isolation with cgroups v2 and a namespace cage | Proposed (spike ready; run on the test servers pending) |
| [0006](0006-edge.md) | Edge built on Caddy | Proposed (local spike passed; run on the test servers pending) |
| [0007](0007-data-stores.md) | Data stores | Accepted |
| [0008](0008-frontend.md) | Frontend stack and one web app | Accepted |
| [0009](0009-identity-passkeys-and-sessions.md) | Identity: passkeys, sessions and first-admin setup | Accepted |
| [0010](0010-roles-invitations-and-account-security.md) | Roles, staff invitations and account security | Accepted |
| [0011](0011-jobs-and-events.md) | Durable jobs and transactional events | Accepted |
| [0012](0012-node-enrollment-and-agent-stream.md) | Node enrollment, the internal CA and the agent stream | Accepted |
| [0013](0013-desired-state-sync-and-hosting-accounts.md) | Desired-state sync and hosting accounts | Accepted |
| [0014](0014-installer-setup-wizard-and-profiles.md) | Installer, setup wizard and setup profiles | Accepted |
| [0015](0015-releases-and-supply-chain.md) | Releases, signatures and the supply chain | Accepted |
| [0016](0016-design-system-and-component-library.md) | Design system and component library | Accepted |
| [0017](0017-web-server-file-access.md) | How web servers read account files | Proposed (pending spike on the test servers) |
| [0018](0018-cpanel-account-archives.md) | Reading cPanel account archives | Proposed (pending real archives from cPanel servers) |
| [0019](0019-server-checks-on-ci-runners.md) | Server checks on GitHub's runners | Accepted |
| [0020](0020-sites-and-the-edge-routing-table.md) | Sites, their domains and the edge's routing table | Accepted |
| [0021](0021-php-sites.md) | PHP sites: Apache, and PHP-FPM per account | Accepted |
| [0022](0022-agent-requests.md) | Agent requests: the control plane asks, the agent answers | Accepted |
| [0023](0023-databases.md) | Databases: MariaDB and PostgreSQL for projects | Accepted |
| [0024](0024-ssh-files-and-terminal.md) | SSH, files and the terminal for projects | Accepted |
| [0025](0025-process-apps-workers-and-cron-jobs.md) | Process apps, workers and cron jobs | Accepted |
| [0026](0026-compose-apps.md) | Compose apps with rootless Podman | Accepted |
| [0027](0027-app-catalogue-and-wordpress.md) | The app catalogue and WordPress | Accepted |
| [0028](0028-backups.md) | Backups | Accepted |
| [0029](0029-monitoring-firewall-and-guard.md) | Monitoring, alerts, the firewall and Guard | Accepted |
| [0030](0030-the-exit-check-and-the-first-release.md) | The panel's own address, the exit check and the first release | Accepted |
| [0031](0031-disk-quotas.md) | Disk quotas | Proposed |
| [0032](0032-fast-sites.md) | Fast sites: compression and a page cache in the edge | Proposed (decided by the owner, accepted with its merge) |
| [0033](0033-updates-from-the-console.md) | Updates from the console | Proposed (decided by the owner, accepted with its merge) |
| [0034](0034-customers.md) | Customers | Proposed (decided by the owner, accepted with its merge) |
| [0035](0035-plans-and-a-fair-share.md) | Plans, and a fair share for everybody | Proposed (decided by the owner, accepted with its merge) |
| [0036](0036-dns.md) | DNS for the projects' domains | Proposed (decided by the owner, accepted with its merge) |
| [0037](0037-mailboxes.md) | Mailboxes | Proposed (decided by the owner, accepted with its merge) |
| [0038](0038-spam-and-trust.md) | Spam and trust | Proposed (decided by the owner, accepted with its merge) |
| [0039](0039-webmail.md) | Webmail | Proposed (decided by the owner, accepted with its merge) |
| [0040](0040-rules-for-sites-and-a-filter-for-attacks.md) | Rules for sites, and a filter for attacks | Proposed (decided by the owner, accepted with its merge) |
| [0041](0041-harmful-files-and-advice.md) | Harmful files, and advice | Proposed (decided by the owner, accepted with its merge) |
| [0042](0042-ai-for-the-one-who-runs-the-server.md) | AI for the one who runs the server | Proposed (decided by the owner, accepted with its merge) |
| [0043](0043-the-exit-check-of-p2-and-v0.2.md) | The exit check of P2, and v0.2 | Proposed (decided by the owner, accepted with its merge) |
| [0044](0044-suspending-a-project.md) | Suspending a project | Proposed (accepted with its merge) |
| [0045](0045-products-prices-and-the-seller.md) | Products, prices, and who sells them | Proposed (accepted with its merge) |
| [0046](0046-taxes.md) | Taxes | Proposed (accepted with its merge) |
| [0047](0047-invoices-and-the-ledger.md) | Invoices, payments and the ledger | Proposed (accepted with its merge) |
| [0048](0048-subscriptions-that-renew.md) | Subscriptions that renew | Proposed (accepted with its merge) |
| [0049](0049-cards-and-other-ways-to-pay.md) | Cards and other ways to pay | Proposed (accepted with its merge) |
| [0050](0050-when-somebody-does-not-pay.md) | When somebody does not pay | Proposed (accepted with its merge) |
| [0051](0051-the-shop.md) | The shop | Proposed (accepted with its merge) |
| [0052](0052-strangers.md) | Strangers | Proposed (accepted with its merge) |
| [0053](0053-domains.md) | Domains | Proposed (accepted with its merge) |
| [0054](0054-the-support-desk.md) | The support desk | Proposed (accepted with its merge) |
| [0055](0055-answers-before-the-question.md) | Answers before the question | Proposed (accepted with its merge) |
| [0056](0056-ai-for-the-support.md) | AI for the support | Proposed (accepted with its merge) |
| [0057](0057-for-other-programs.md) | For other programs | Proposed (accepted with its merge) |
| [0058](0058-the-numbers-the-exit-check-of-p3-and-v0.3.md) | The numbers, the exit check of P3, and v0.3 | Proposed (accepted with its merge) |
| [0059](0059-what-is-in-real-archives.md) | What is in real archives: reports of the form, without names | Proposed |
| [0060](0060-an-account-becomes-a-project.md) | An account becomes a project: the list, files in their places, databases, certificates, going live | Proposed |
| [0061](0061-its-mail.md) | Its mail: mailboxes with their passwords, from archives and from any server | Proposed |
| [0062](0062-ftp.md) | FTP with encryption | Proposed |
| [0063](0063-from-a-running-server.md) | From a running server: a key, a queue, and what changes meanwhile | Proposed |
| [0064](0064-the-switch.md) | The switch: comparing, the pause, leading on, the records, back again | Proposed |
| [0065](0065-behind-whmcs.md) | Behind WHMCS: a small door for a program that sells what runs here | Proposed |
| [0066](0066-bringing-ones-own-site.md) | Bringing one's own site: a customer's own backup, into an empty project | Proposed |
| [0067](0067-several-names.md) | Several names: brands with an address, people and a look of their own | Proposed |
| [0068](0068-resellers.md) | Resellers: customers who have customers, with a plan, a name and tickets of their own | Proposed |
| [0069](0069-several-sellers.md) | Several sellers: each firm with its own products, bills, books and account with Stripe, also resellers | Proposed |
| [0070](0070-reading-whmcs.md) | Reading WHMCS: a try that changes nothing, with sums that are proven on the last year | Proposed |
| [0071](0071-leaving-whmcs.md) | Leaving WHMCS: each client in one step that looks at its own sums, what is open as an opening entry, cards by their names at Stripe, and a way back | Proposed |
| [0072](0072-the-exit-check-of-p4-and-v0.4.md) | The exit check of P4: a made-up host with 200 accounts and a WHMCS moves as a whole, and the year of bills after it; a report without names; `v0.4` is an alpha until hosts have moved with it | Proposed |
| [0073](0073-moving-without-a-break.md) | Moving without a break, and backups every hour: what was measured | Accepted |
| [0074](0074-a-new-interface.md) | A new interface: a show house, one lamp, and the pieces | Accepted |
| [0075](0075-the-menu.md) | The menu: groups, tabs, and the project of a customer | Accepted |
| [0076](0076-what-needs-you.md) | What needs you: one list for each person | Accepted |
| [0077](0077-page-views.md) | Page views: how often somebody opened a page, and nothing about who | Accepted |
| [0078](0078-what-happened-lately.md) | What happened lately: the audit log, in the customer's words | Accepted |
| [0079](0079-pictures-of-sites.md) | Pictures of sites, drawn by the browser, and what a broken site says | Accepted |
| [0080](0080-find-or-do.md) | Find or do: one field for everything, and whose things it looks at | Accepted |
| [0081](0081-adding-something.md) | Adding something: two questions, a small window, and what the server works out | Accepted |
| [0082](0082-the-rest-of-the-customers-pages.md) | The rest of the customer's pages: one place for each thing, and what comes next | Accepted |
| [0083](0083-the-hosts-day.md) | The host's day: all customers at a glance, and putting it right from the ticket | Accepted |
| [0084](0084-the-hosts-money.md) | The host's money: what is owed, where a late bill stands, and what was set up once out of the way | Accepted |
| [0085](0085-the-hosts-servers.md) | The host's servers: one line each, advice that also says what is in order, settings that can be found, and six questions to begin with | Accepted |
| [0086](0086-before-the-panel.md) | Before the panel: the host's own look on everything that strangers see, one door to come in by, and emails with one button | Accepted |
| [0087](0087-a-copy-of-a-wordpress-site.md) | A copy of a WordPress site: it sends no mail, runs no jobs and charges nobody, and only what was changed in it goes to the live site | Accepted |
| [0088](0088-updates-that-are-tried-first.md) | An update is tried on a copy first: the pages that matter are looked at before and after, and only what makes nothing worse goes to the live site | Accepted |
| [0089](0089-known-holes-in-wordpress.md) | Known holes in WordPress sites: a small signed list from the public CVE list, which each installation compares by itself, and who can use a hole decides how urgent it is | Accepted |

## Process

- Copy [the template](template.md) to `NNNN-short-title.md` with the next number.
- Status values: **Proposed** (under discussion or waiting for a spike), **Accepted**, **Superseded by NNNN**, **Rejected**.
- Claude drafts; the project owner accepts. An accepted ADR is not edited later except for its status; a change of mind is a new ADR that supersedes it.
