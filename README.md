<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="brand/svg/innkeeper-horizontal-on-dark.svg">
    <img src="brand/svg/innkeeper-horizontal-color.svg" alt="Innkeeper" width="360">
  </picture>
</p>

<p align="center"><strong>Open-source hosting, from server to invoice.</strong></p>

Innkeeper turns a server into a place for websites and apps, with one panel for all of it. It is meant to replace WHM, cPanel and WHMCS together: hosting first, then customers, invoices and support.

> **Status: alpha.** Innkeeper runs websites, apps, DNS and mail on one server, for you and for your customers, and sells them. It is young. Nobody has sold with it yet, and nobody from outside has tested how well it keeps strangers apart. [What that means](docs/alpha.md), what is missing, and what comes before the beta.

## What it does today

- **Installs in a minute or two** on a new server with Ubuntu 24.04 or AlmaLinux 9, and gives the panel an address with HTTPS.
- **Runs your sites and apps side by side**: static files, PHP, WordPress, Laravel, Node.js, Python, and apps from a Compose file. An app catalogue sets some of them up for you.
- **Keeps projects apart**: each has a user of its own, with limits on processor and memory, and sees nothing of the others.
- **HTTPS everywhere**, with certificates that renew themselves.
- **MariaDB and PostgreSQL**, with phpMyAdmin and Adminer, signed in from the panel.
- **Files, a terminal, SSH and SFTP** for each project.
- **Domains with their DNS**, on name servers of your own, with DNSSEC and a second one elsewhere.
- **Mail**: mailboxes and webmail, a spam filter, signatures, and a look at whether others believe that your mail is yours.
- **Backups every night**, encrypted, to a bucket or a directory. Put back a file, a database, a mailbox, a site, a domain, a project, or the whole server.
- **Tells you when something is wrong**: a site that is down, a disk that fills up, a failed backup.
- **A firewall, a guard** that bans addresses which try to break in, a filter for attacks on sites, and a nightly look for what intruders leave behind.
- **No passwords**: people sign in with passkeys.
- **Customers and guests** sign in too, and see their own projects and nothing else. Plans say what each may have.
- **Advice**, and an assistant if you want one: a language model that looks at your servers, and can change nothing.

And for those who live from it:

- **A shop** in which strangers order hosting on one page, pay by card or in another way, and have a website with HTTPS some seconds later.
- **Bills** that come by themselves, with the taxes of Europe and the USA, as a PDF with the data of an e-invoice in it, and books that always add up.
- **What happens when somebody does not pay**: reminders, a project that stands still until they do, and an end.
- **Domains** through Openprovider or OpenSRS, not tried with real ones yet.
- **A support desk** in the panel and by email, with help pages, news and a status page. A model can draft answers, if you want that.
- **Numbers**: what comes in each month, who leaves and why, and what is to come.
- **Resellers**, with customers, plans and a name of their own, who may sell under it as well.
- **An interface for other programs**, with keys that can do only what you say, and webhooks. A module lets WHMCS sell what runs here.
- **Moves here from cPanel and WHMCS**: all accounts of a server, with a minute of *One moment* for each, and all clients with what they owe and have. That was tried with a host whom we made up, and with no real one yet.

## Start here

**[Your first server](docs/admin/first-server.md)** goes from an empty server to four apps with HTTPS and backups in about 15 minutes. **[Your first customer](docs/admin/first-customer.md)** goes on from there, to somebody else's website and mail on their own domain. **[Your first sale](docs/admin/first-sale.md)** goes to a shop in which strangers order hosting, pay, and have a website a minute later. **[Move your business here](docs/admin/moving-your-business.md)** is for those who have all that already, with cPanel and WHMCS.

## What comes next

Hosts who sell with it, and what they find. That makes it a beta. Then hosts who come from cPanel and WHMCS, more than one server for projects, and Git deployments. The [development plan](docs/02-development-plan.md) has the order, and the [status](docs/STATUS.md) says where it stands.

## Guides

| Guide | What it covers |
|---|---|
| [Your first server](docs/admin/first-server.md) | From an empty server to WordPress, Laravel, a Node.js app and a Compose app |
| [Your first customer](docs/admin/first-customer.md) | From there to a customer with a website and mail on their own domain |
| [Your first sale](docs/admin/first-sale.md) | From an empty server to a stranger who has ordered and paid: what to do before you sell, and each step up to the open shop |
| [What "alpha" means](docs/alpha.md), and what a beta will | What you can count on, what may change, what is missing, and how to update |
| [Installation](docs/admin/installation.md) | The installer: getting and checking it, the panel's address, other servers, answers in a file and upgrades |
| [Setup and Settings](docs/admin/setup-and-settings.md) | The setup questions, profiles, the Settings page and emails |
| [The menu](docs/admin/the-menu.md) | What is where, for you and for your customers |
| [The overview](docs/admin/overview.md) | What you see first: who waits, four numbers, your servers, and what is left to set up |
| [What needs you](docs/admin/what-needs-you.md) | One list of what waits for you, and what is to come |
| [Find or do](docs/admin/find-or-do.md) | One field for everything: a site, a customer, a bill, or what you want to do |
| [What a customer sees first](docs/admin/first-pages.md) | Their sites with pictures and page views, a page for each, the way back to an earlier day, and what happened lately |
| [First administrator](docs/admin/first-administrator.md) | Creating the first administrator and signing in with a passkey |
| [Customers](docs/admin/customers.md) | The list and the page of each, your note about them, their people and guests: who sees and changes what, invitations and emails |
| [Brands](docs/admin/brands.md) | Your colour and logo, and several names on one server, each with an address, emails, name servers and a shop of its own |
| [Several firms](docs/admin/several-firms.md) | Another firm that sells on the same server, with its own prices, taxes, bills, books and account with Stripe |
| [Resellers](docs/admin/resellers.md) | Customers who have customers: how much they may have, their own name, their tickets, and what happens if they do not pay |
| [Resellers who sell](docs/admin/resellers-who-sell.md) | A reseller's own shop, bills and books: what the host sees of it, taking customers over, and how a reseller begins |
| [Plans](docs/admin/plans.md) | What a project may have and use: three plans to begin with, exceptions, and what happens when a limit is reached |
| [Products and prices](docs/admin/products-and-prices.md) | What you sell and as whom: products, prices in each currency, what a customer has, and your terms with who agreed to them |
| [The shop](docs/admin/shop.md) | Pages on which people order hosting for themselves: what it needs, opening it, links from your own site, and the orders |
| [Selling domains](docs/admin/selling-domains.md) | Domains in the shop and in the panel: your account with a registrar, endings and their prices, renewing, moving in and out |
| [Taxes](docs/admin/taxes.md) | How you stand with the tax office, who pays which tax, what a price with tax means abroad, and your own rates |
| [Bills and payments](docs/admin/bills.md) | Whether your country allows these bills, numbers, writing and taking back bills, the paper, payments and the bank's file, and what the tax office wants |
| [Renewals and endings](docs/admin/renewals.md) | Bills that come by themselves before each new period, what happens when somebody ends something, and what to do after a restore |
| [Numbers](docs/admin/numbers.md) | What comes in each month, who left and why, what customers owe, what is to come, and how soon the support answers |
| [When somebody does not pay](docs/admin/late-bills.md) | Letters about late bills, when a card is tried again, and more time for somebody |
| [Suspend a project](docs/admin/suspending.md) | What stops and what goes on, what the customer reads, and how to look at a suspended project |
| [Cards and other ways to pay](docs/admin/cards.md) | An account at Stripe, the key that Innkeeper gets, and how to try it without real money |
| [Support](docs/admin/support.md) | Tickets in the panel and by email, a mailbox for them, what stands beside each, saved answers, and drafts of a model |
| [Help pages](docs/admin/help-pages.md), [news](docs/admin/news.md) and the [status page](docs/admin/status-page.md) | Answers before anybody asks: your own pages, word to all customers, and a page that says what works, also while the server is away |
| [Reports of others](docs/admin/reports.md) | What others say is wrong with a site here: where they write, how you decide, and what the law in the EU wants |
| [Programs](docs/admin/programs.md) | Keys for other programs, such as one for the books: what they can do, and how to change a key |
| [Webhooks](docs/admin/webhooks.md) | Tell other programs when something happens, such as a bill that is paid |
| [Staff and roles](docs/admin/staff-and-roles.md) | Inviting staff, roles, passkeys and sessions, account recovery and the audit log |
| [Projects and hosting accounts](docs/admin/hosting-accounts.md) | Projects, their limits and their sites, and what each state means |
| [App catalogue](docs/admin/app-catalogue.md) and [WordPress](docs/admin/wordpress.md) | Apps that Innkeeper sets up for you; signing in to WordPress, updating and moving it |
| [Apps, workers and scheduled jobs](docs/admin/processes.md) | Your own Node.js, Python and PHP programs |
| [Container apps](docs/admin/container-apps.md) | Apps from a Compose file |
| [Databases](docs/admin/databases.md) | MariaDB and PostgreSQL databases and users, and how sites connect |
| [Domains and DNS](docs/admin/domains.md) | Your own name servers, a domain's records, `*.` certificates and DNSSEC |
| [Email](docs/admin/mail.md) | Mailboxes, addresses that lead to others, what sites send, and how to move a domain's mail here |
| [SSH, files and the terminal](docs/admin/ssh-and-files.md) | A project's SSH keys, SFTP, the file manager and the terminal |
| [FTP](docs/admin/ftp.md) | FTP with encryption, for programs and devices that know nothing else |
| [Backups](docs/admin/backups.md) | Where they go, what is in them, putting things back, removing a project |
| [Recovery](docs/admin/recovery.md) | Innkeeper's own backup, the recovery kit, and a server that is lost |
| [Monitoring](docs/admin/monitoring.md) | Charts, alerts, and how sites are checked |
| [Firewall](docs/admin/firewall.md) and [Guard](docs/admin/guard.md) | What is open to the internet, and who gets banned |
| [The edge](docs/admin/edge.md) and [Apache and PHP](docs/admin/apache-and-php.md) | The web servers behind the sites, and how to look at them |
| [Disk limits](docs/admin/disk-limits.md) | How a server holds each project to its disk space |
| [The page cache](docs/admin/page-cache.md) | How a server keeps the pages of busy sites for the next visitors |
| [Rules for a site](docs/admin/site-rules.md) | Where old paths lead, a password before a site, the filter for attacks, headers and pages for errors |
| [Harmful files](docs/admin/harmful-files.md) | What intruders leave in a site, how the server finds it, and what to do then |
| [Advice](docs/admin/advice.md) | What is not right on the servers and in the projects, before it breaks |
| [Ask an AI](docs/admin/assistant.md) | A language model that looks at your servers and says what it finds: setting it up, what it costs, and what leaves the server |
| [Updates](docs/admin/updates.md) | Hearing of a new version of Innkeeper, and installing it |
| [Servers](docs/admin/servers.md) | Adding servers with join tokens, their status, and removing them |
| [Background jobs](docs/admin/background-jobs.md) | Seeing, retrying and cancelling the control plane's work |
| [Move your business here](docs/admin/moving-your-business.md) | From cPanel and WHMCS, with everything: what to do a month before, a week before, in the night and on the morning after |
| [Bring a whole cPanel server here](docs/admin/moving-a-server.md) | Connect it once; its accounts come in a queue, with what changes there. Then switch them over, at night if you like, without losing an order or an email |
| [Moving here from cPanel](docs/admin/moving-here.md) | An account becomes a project: look, move, go live |
| [cPanel archives](docs/admin/cpanel-archives.md) | What `ik` can tell of an account that is to move |
| [Sell in WHMCS what runs here](docs/admin/whmcs.md) | A module for WHMCS: orders become projects, and a click there opens the panel |
| [Leaving WHMCS](docs/admin/leaving-whmcs.md) | See what would become of each client, what they owe, and a year of bills, from a dump of its database. Then bring them over on one day |
| [Helping Innkeeper to read them](docs/admin/cpanel-form.md) | For hosts with cPanel: a report about their archives that names nobody |
| [The same for WHMCS](docs/admin/whmcs-form.md) | For hosts with WHMCS, once they are asked |

## For contributors

| Document | What it covers |
|---|---|
| [Contributing](CONTRIBUTING.md) | Building from source, reporting issues, conventions |
| [Status](docs/STATUS.md) | What is done and what comes next |
| [Development plan](docs/02-development-plan.md) | Vision, architecture, technology choices, modules, security, roadmap |
| [Architecture decisions](docs/adr/README.md) | The technical choices and why they were made |
| [Feature inventory](docs/01-feature-inventory-whm-cpanel-whmcs.md) and [parity matrix](docs/03-feature-parity-matrix.md) | What WHM, cPanel and WHMCS do, and where Innkeeper stands |
| [Testing](docs/testing.md) | The layers of tests, the server checks and the exit check |
| [Design system](docs/design-system.md) | The component library, Storybook and the rules every screen follows |
| [Threat notes](docs/security/) | Threats and mitigations for each sensitive area |
| [Releases](docs/releases.md) | How a release is made, what it contains, and how to check or rebuild it |
| [Brand kit](brand/README.md) | Logo files, colours, typography and usage rules |

## Building from source

```bash
make tools web-deps
make lint test
make build-webui
```

Requirements and details are in [CONTRIBUTING.md](CONTRIBUTING.md#building-from-source).

## Licence

Server components are licensed under the [GNU AGPL v3.0](LICENSE). The API contracts, the generated client code, the design system packages and, later, the SDKs and plugin API are licensed under Apache 2.0. See [LICENSING.md](LICENSING.md) for details, including the contributor licence agreement planned before outside contributions are accepted.

## Supporting the project

Innkeeper is funded by donations. Sponsorship links will be added here soon.
