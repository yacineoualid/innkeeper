# Feature inventory: WHM, cPanel and WHMCS

> **Purpose.** This is the reference list of everything Innkeeper must match or deliberately replace.
> Every group has an ID (for example `CP-3` or `WHMCS-7`). The [feature parity matrix](03-feature-parity-matrix.md) uses these IDs to map each group to an Innkeeper module and roadmap phase.
>
> **Baseline.** cPanel & WHM 11.13x (the 134 LTS line and the 136/138 releases of 2026, Jupiter theme) and WHMCS 9.0.x.
> Features that need a third-party plugin (CloudLinux, Imunify360, JetBackup, Softaculous and others) are listed separately in [§4](#4-third-party-ecosystem-that-hosts-pay-for-on-top), because Innkeeper aims to make most of them unnecessary.
> Legacy or deprecated items are marked *(legacy)*.

---

## Contents

1. [cPanel: the end-user hosting panel](#1-cpanel-the-end-user-hosting-panel)
2. [WHM: the server and reseller administration panel](#2-whm-web-host-manager-the-server-and-reseller-administration-panel)
3. [WHMCS: billing, automation, client area and support](#3-whmcs-billing-automation-client-area-and-support)
4. [Third-party ecosystem that hosts pay for on top](#4-third-party-ecosystem-that-hosts-pay-for-on-top)
5. [Known pain points Innkeeper should fix](#5-known-pain-points-innkeeper-should-fix)

---

## 1. cPanel: the end-user hosting panel

### CP-1 Email
- **Email Accounts**: create and delete mailboxes, set per-mailbox quota, change password, suspend login, receiving or sending, plus addressing, "Connect Devices" (IMAP/POP/SMTP settings, autoconfig and autodiscover profiles), open Webmail, manage mailbox disk usage.
- **Forwarders**: per-address forwarders (to an address, pipe to program, discard with error) and domain-level forwarders.
- **Email Routing**: local, backup, remote or automatic MX detection.
- **Autoresponders**: subject, body (plain or HTML), charset, interval, start and stop time.
- **Default Address (catch-all)**: forward, fail with message, pipe to program or discard.
- **Mailing Lists**: GNU Mailman lists, with privacy, moderation and delegation settings *(legacy)*.
- **Track Delivery**: delivery reports per message (success, deferred, failed), with route details.
- **Global Email Filters** and **Email Filters** (per mailbox): rules on headers and body, with actions such as deliver to folder, redirect, discard, fail or pipe.
- **Email Deliverability**: validate and repair SPF, DKIM and reverse DNS (PTR) for each domain.
- **Address Importer**: bulk-create mailboxes or forwarders from CSV or Excel.
- **Spam Filters** (SpamAssassin): spam threshold score, auto-delete, a spam box folder, allow and block lists.
- **Encryption**: GnuPG key generation, import and management.
- **BoxTrapper**: challenge-response spam protection *(legacy)*.
- **Calendars and Contacts**: CalDAV and CardDAV configuration, calendar and address-book sharing, client setup.
- **Email Disk Usage**: per-folder usage, with bulk deletion by age or size.
- **Webmail**: Roundcube (Horde was removed).
- **Email limits** (set in WHM): hourly send limit per domain, maximum percentage of failed or deferred messages.

### CP-2 Files
- **File Manager**: browse, upload (drag and drop), download, create, edit (code editor and HTML editor), rename, copy, move, permissions (chmod), compress and extract (zip, tar, gzip, bzip2), search, show hidden files, trash and restore.
- **Images**: thumbnailer, scaler, format converter.
- **Directory Privacy**: password-protect directories (htpasswd users).
- **Disk Usage**: directory tree with sizes, plus database and mailbox usage.
- **Web Disk**: WebDAV accounts, with per-directory access and client setup scripts.
- **FTP Accounts**: per-account quota and home directory, plus client configuration files.
- **FTP Connections**: view and disconnect active sessions.
- **Anonymous FTP** *(legacy)*.
- **Backup**: download a full account backup, plus partial backups and restores (home directory, databases, email forwarders, email filters).
- **Backup Wizard**: a guided backup and restore flow.
- **File and Directory Restoration**: restore single files from the server's backup system.
- **Git Version Control**: create or clone repositories, browse history (Gitweb), push-to-deploy via `.cpanel.yml` tasks.

### CP-3 Databases
- **phpMyAdmin**: single sign-on into the account's databases.
- **Manage My Databases** (MySQL or MariaDB): create, rename, delete, check and repair databases; create users; assign granular privileges.
- **Database Wizard**: a guided database, user and privileges flow.
- **Remote Database Access**: allow remote hosts (IP or wildcard) to connect.
- **PostgreSQL Databases**, **PostgreSQL Database Wizard** and **phpPgAdmin**.
- Database name prefixing (`user_dbname`) and database usage counted toward disk quota.

### CP-4 Domains
- **Domains** (unified interface): create domains (addon, subdomain or alias/parked), set the document root, share a document root, force HTTPS redirect, manage per-domain settings.
- **Temporary domains**: a temporary URL to preview a site before DNS points to the server (extended in v132).
- **Addon Domains**, **Subdomains**, **Aliases** *(legacy screens, now inside Domains)*.
- **Redirects**: permanent (301) or temporary (302), with or without www, wildcard redirects.
- **Zone Editor**: A, AAAA, CNAME, MX, TXT, SRV, CAA and other records, in simple or advanced mode.
- **DNSSEC**: create, activate and deactivate keys, view DS records.
- **Dynamic DNS**: DDNS hostnames updated through a URL.
- **Sitejet Builder**: drag-and-drop website builder (replaced Site Publisher, which was template-based).

### CP-5 Metrics
- **Visitors**: the latest hits for each domain.
- **Errors**: the latest web server error log entries.
- **Bandwidth**: traffic by protocol (HTTP, IMAP, POP3, SMTP, FTP) over time.
- **Raw Access**: download raw access logs and set log archiving.
- **AWStats** (Analog and Webalizer *(legacy)*), and **Metrics Editor** to choose which statistics programs run per domain.
- **CPU and Concurrent Connection Usage**: notices when the account hit process or connection limits.
- **Resource Usage**: CPU, memory, IO and process faults per account (needs CloudLinux).
- **Site Quality Monitoring** (Koality): uptime, broken links, SEO and performance checks.

### CP-6 Security
- **SSH Access**: generate, import, authorize and revoke SSH keys.
- **IP Blocker**: deny IPs or ranges (written to `.htaccess`).
- **SSL/TLS**: private keys, CSRs, certificates, install and manage SSL sites.
- **SSL/TLS Status**: AutoSSL status per domain, run AutoSSL, exclude domains.
- **SSL/TLS Wizard**: buy certificates through the cPanel Store.
- **Hotlink Protection**: allowed referrers and protected extensions.
- **Leech Protection**: limit logins per period for protected directories.
- **ModSecurity**: turn the WAF on or off per domain.
- **Two-Factor Authentication** (TOTP).
- **Manage API Tokens**: scoped API tokens with expiry.

### CP-7 Software
- **MultiPHP Manager**: PHP version per domain, PHP-FPM toggle.
- **MultiPHP INI Editor**: basic mode (common directives) and editor mode (raw `php.ini`/`.user.ini`).
- **PHP PEAR Packages** and **Perl Modules**: install per account.
- **Optimize Website**: compression (mod_deflate) settings.
- **Application Manager**: register Node.js, Python and Ruby apps through Phusion Passenger (environment variables, dependency install).
- **WordPress Toolkit** (WP Toolkit, from WebPros): install, update (core, plugins, themes), clone, staging, sync, security hardening, maintenance mode, backups; Deluxe adds smart updates and vulnerability alerts.
- **Site Software** and **WordPress Manager** *(legacy)*.

### CP-8 Advanced
- **Terminal**: browser-based shell (jailed or normal, as WHM allows).
- **Cron Jobs**: presets, a cron editor, email for output.
- **Track DNS**: domain lookup and traceroute.
- **Indexes**: directory listing settings per folder.
- **Error Pages**: custom 400, 401, 403, 404 and 500 pages, with tags.
- **Apache Handlers** and **MIME Types**.
- **Virus Scanner**: ClamAV scan of home directory, mail, public web or public FTP, with quarantine or delete.

### CP-9 Preferences and account
- **Password & Security**, **Change Language**, **Change Style** (themes and dark mode), **Contact Information** (notification email and notification preferences).
- **User Manager**: sub-users that combine email, FTP and Web Disk access in one identity.
- **Manage Team**: team members with roles (admin, database, email, web) logging into the same cPanel account.
- **External authentication**: log in with an OpenID Connect provider (for example Google), if the server allows it.

### CP-10 Shell and cross-cutting
- Dashboard with a **statistics sidebar** (disk, bandwidth, counts compared with plan limits) and server information.
- **Search** across features, **favourites**, **notifications** (bell), a responsive layout.
- **cPanel Store / Market** for SSL and other add-ons, plus marketing integrations (for example SocialBee).
- **APIs**: UAPI (current), cPanel API 2 *(legacy)*, CLI `uapi`, used by WHMCS and other tools.
- Features shown or hidden per plan through WHM **Feature Lists**.

---

## 2. WHM (Web Host Manager): the server and reseller administration panel

### WHM-1 Server Configuration
- **Basic WebHost Manager Setup**: contact email, default nameservers, home directory settings, shared IP.
- **Change Root Password**, **Server Time** (timezone, NTP), **Initial Quota Setup**.
- **Server Profile**: Standard, Mail Node, DNS Node or Database Node; turns roles on or off.
- **Statistics Software Configuration**: which statistics programs run and when.
- **Terminal** (root shell in the browser).
- **Tweak Settings**: hundreds of global settings (domains, mail, notifications, PHP, redirection, SQL, statistics and logs, display, software, security, system).
- **Update Preferences**: release tier (LTS, Stable, Release, Current, Edge) and automatic update policies.
- **Configure cPanel Cron Jobs**, **Configure cPanel Analytics**, **Linkage** (cPanel Store account), **Feature Showcase**.
- **Configure Customer Contact**: support links and contact shown to cPanel users.

### WHM-2 Support
- **Create Support Ticket**, **Grant cPanel Support Access**, **Support Center**.

### WHM-3 Networking Setup
- **Change Hostname**, **Resolver Configuration**.

### WHM-4 Security Center
- **cPHulk Brute Force Protection**: per-user and per-IP thresholds, allow and block lists, country blocking, history.
- **Host Access Control** (TCP wrappers).
- **ModSecurity Configuration**, **ModSecurity Tools** (hits and rules), **ModSecurity Vendors** (OWASP CRS and others).
- **Security Advisor**: a list of recommended hardening fixes.
- **Password Strength Configuration**, **Security Questions**, **Configure Security Policies**.
- **Two-Factor Authentication** for WHM and cPanel, **Manage External Authentications** (OpenID Connect providers).
- **Shell Fork Bomb Protection**, **Compiler Access** (restrict gcc), **SMTP Restrictions** (only the MTA may send), **Traceroute Enable/Disable**.
- **Apache mod_userdir Tweak**, **PHP open_basedir Tweak**.
- **Manage root's SSH Keys**, **SSH Password Authorization Tweak**, **Manage Wheel Group Users**.
- **Greylisting** for incoming mail.
- **Imunify360 / ImunifyAV** entry points (bundled ImunifyAV, paid Imunify360).

### WHM-5 Server Contacts
- **Contact Manager**: notification types and importance, sent by email, Pushbullet or HTTP POST.
- **Edit System Mail Preferences**: where root and system mail is forwarded.

### WHM-6 Resellers
- **Reseller Center**, **Edit Reseller Nameservers and Privileges** (ACL lists), **Change Ownership** of accounts.
- **Manage Reseller's IP Delegation** and **Shared IP**, **Reset Resellers**.
- **Show Reseller Accounts**, **View Reseller Usage and Manage Account Status**, **Email All Resellers**.
- Resource limits and overselling for resellers (disk, bandwidth, account count).

### WHM-7 Service Configuration
- **Apache Configuration**: global settings, include editor, DirectoryIndex priority, reserved IPs, memory limits, log rotation, piped logging.
- **cPanel Web Services Configuration** (ports, timeouts, SSL), **cPanel Log Rotation**, **cPanel Web Disk Configuration**.
- **Exim Configuration Manager**: RBLs, SPF and DKIM, sender verification, ACLs, relay and smarthost, filters, domains and IPs mapping for outgoing mail, queue settings.
- **Mailserver Configuration** (Dovecot): protocols, limits, mailbox format (maildir or mdbox), compression, IMAP settings.
- **FTP Server Selection** (Pure-FTPd or ProFTPD) and **FTP Server Configuration**.
- **Nameserver Selection** (BIND, PowerDNS or disabled).
- **Manage Service SSL Certificates** (for the panel, mail, FTP).
- **Service Manager**: enable and monitor services (chkservd auto-restart).
- **Spamd Startup Configuration**, **Calendar and Contacts Configuration**, **PHP Configuration Editor** *(legacy)*.

### WHM-8 Locales
- **Configure Application Locales**, **View Available Locales**, **Edit**, **Copy**, **Upload/Download** locale XML.

### WHM-9 Backup
- **Backup Configuration**: compressed, uncompressed or incremental; schedules; retention; what to back up (accounts, system files, databases per account or whole server).
- Destinations: local, FTP, SFTP, Amazon S3, S3-compatible, Backblaze B2, Google Drive, WebDAV, rsync, custom scripts.
- **Backup Restoration** (whole account), **Backup User Selection**, **File and Directory Restoration**.
- **pkgacct / restorepkg**: the `cpmove` account archive format, also used for transfers.

### WHM-10 Clusters
- **DNS Cluster**: sync zones to other WHM or DNSOnly servers (synchronize, write-only, standalone).
- **Configuration Cluster**: push selected settings to other servers.
- **Link Server Nodes**: link a mail node so account email can live on another server (the start of distributed accounts).
- **Remote Access Key** (legacy API key used for clustering and WHMCS).

### WHM-11 System Reboot, Restart Services and Server Status
- **Graceful** and **forceful** reboot.
- **Restart Services**: DNS, HTTP, IMAP/POP, Mail, SSH, FTP, SQL, PostgreSQL and others.
- **Apache Status**, **Daily Process Log**, **Server Information**, **Service Status**, **Task Queue Monitor**.

### WHM-12 Account Information
- **List Accounts** (search, sort, actions, SSO into cPanel), **List Parked Domains**, **List Subdomains**, **List Suspended Accounts**, **Show Accounts Over Quota**, **View Bandwidth Usage**.

### WHM-13 Account Functions
- **Create a New Account** (from a package or manual resources), **Modify an Account** (including username and primary domain), **Upgrade/Downgrade an Account**, **Terminate Accounts** (optionally keep DNS).
- **Manage Account Suspension** (reason, locked suspension), **Unsuspend Bandwidth Exceeders**, **Limit Bandwidth Usage**, **Reset Account Bandwidth Limit**.
- **Password Modification**, **Force Password Change**, **Quota Modification**.
- **Change Site's IP Address**, **Rearrange an Account** (move it to another disk or partition).
- **Manage Shell Access** (none, jailed or normal), **Manage Demo Mode**.
- **Raw Apache Log Download**, **Skeleton Directory** (default files for new accounts), **Web Template Editor** (default pages), **Email All Users**.

### WHM-14 Multi Account Functions
- **Modify/Upgrade Multiple Accounts**: change owner, package, theme or locale in bulk.

### WHM-15 Transfers
- **Transfer Tool**: copy accounts, packages and some server settings from a remote cPanel server (or other panels through conversion scripts), with live transfers (express transfer: point DNS and proxy at the new server).
- **Transfer or Restore a cPanel Account** (from a `cpmove` file), **Review Transfers and Restores**, **Convert Addon Domain to Account**.

### WHM-16 Themes and branding
- **Theme Manager** (Jupiter), **Customization** (company name, logos, colours, help and documentation links, custom login page).

### WHM-17 Packages
- **Add, Edit and Delete Package**: disk quota, bandwidth, FTP accounts, email accounts, mailing lists, databases, subdomains, parked and addon domains, hourly email limit, maximum failed or deferred percentage, maximum mailbox quota, shell access, CGI, digest auth, theme, locale, feature list.
- **Feature Manager**: feature lists that hide or show cPanel features per package.

### WHM-18 DNS Functions
- **Add, Delete and Edit DNS Zone**, **Edit MX Entry**, **Email Routing**, **Park a Domain**.
- **Edit Zone Templates** (simple, standard and standard with virtual FTP).
- **Nameserver Record Report**, **Perform DNS Cleanup**, **Set Zone TTL**, **Synchronize DNS Records**, **DNSSEC** (with PowerDNS), ALIAS records.

### WHM-19 SQL Services
- **Additional MySQL Access Hosts**, **Change MySQL User Password**, **MySQL Root Password**, **Repair a MySQL Database**.
- **Edit SQL Configuration** (my.cnf), **Show MySQL Processes**, **Show or Delete Current Databases**, **phpMyAdmin** (root).
- **Manage MySQL Profiles** (use a remote MySQL server), **Database Map Tool** and prefixing.
- **MySQL/MariaDB Upgrade** (in-place version upgrades), **PostgreSQL Config**.

### WHM-20 IP Functions
- **Add a New IP Address**, **IP Migration Wizard**, **Rebuild the IP Address Pool**, **Show IP Address Usage**, **Show/Edit Reserved IPs**.
- **IPv6 Ranges**, **Assign IPv6 Address**, NAT mode (private IP mapped to public).

### WHM-21 Software
- **EasyApache 4**: profiles for Apache MPM and modules, PHP versions and extensions, and optional NGINX (reverse proxy with caching), Tomcat and Node.js packages.
- **MultiPHP Manager** (system default PHP, per-domain PHP, PHP-FPM pools and their settings), **MultiPHP INI Editor**.
- **Install a Perl Module**, **Install a PHP Pear Package**, **Module Installers**.
- **System Update**, **Update Server Software**, **Rebuild RPM Database**.

### WHM-22 Email (server-wide)
- **Email Deliverability** (all domains), **Mail Queue Manager** (search, deliver, delete), **Mail Troubleshooter**.
- **View Mail Statistics Summary**, **View Relayers**, **View Sent Summary**, **Mail Delivery Reports**.
- **Mailbox Conversion** (maildir and mdbox), **Repair Mailbox Permissions**.

### WHM-23 System Health
- **Background Process Killer**, **Process Manager**, **Show Current Disk Usage**, **Show Current Running Processes**.

### WHM-24 cPanel (product)
- **Change Log**, **Upgrade to Latest Version**, **Modify cPanel & WHM News**, **Manage Plugins** (for example ClamAV and Munin), **Reset a Mailman Password**.

### WHM-25 SSL/TLS
- **Generate an SSL Certificate and Signing Request**, **Install an SSL Certificate on a Domain**, **Manage SSL Hosts**, **SSL Storage Manager**.
- **Manage AutoSSL**: provider (Sectigo or Let's Encrypt), logs, per-user settings.
- **Purchase and Install an SSL Certificate** (cPanel Store), **Market Provider Manager**.

### WHM-26 Development and automation
- **Manage API Tokens** (ACL-scoped), **Manage Hooks** (standardized hooks before and after events).
- APIs: **WHM API 1**, UAPI, CLI `whmapi1`, the AppConfig registration system for plugins.

### WHM-27 Licensing and editions (context)
- Licences priced per account tier (Solo, Admin, Pro, Premier and Premier Metal, plus per-account overage).
- Each server is its own WHM instance; multi-server setups rely on DNS clusters, linked mail nodes and WHMCS.

---

## 3. WHMCS: billing, automation, client area and support

### WHMCS-1 Clients, users and contacts
- **Client profiles**: contact details, company, tax ID, currency, language, default payment method, status (active, inactive, closed), client group, custom fields, notes, "how did you find us".
- **Users** (since 8.0): one login can access several client accounts, with permissions per account.
- **Contacts** for billing, technical and notification emails *(legacy sub-accounts)*.
- **Client summary**: services, domains, invoices, tickets, emails, logs, credit; **Login as Client**; **merge clients**; **close account**.
- **Client groups** (with discounts and colour labels), **custom client fields**, **security questions**.
- **Credit balance**: add or remove credit, auto-apply, add funds (deposits).
- **Email history** and **activity log** per client.
- **Identity and access**: 2FA (TOTP, Duo, YubiKey), email verification, sign-in integrations (Google, Facebook, X), SSO tokens, password reset.
- **Privacy**: marketing consent tracking, data export, client data deletion, automatic data retention (delete inactive clients).

### WHMCS-2 Products, services and catalogue
- **Product types**: shared hosting, reseller hosting, server/VPS, other.
- **Product groups** with headline, tagline, features and an order form template.
- **Pricing**: free, one-time or recurring (monthly, quarterly, semi-annual, annual, biennial, triennial), setup fees, per-currency prices.
- **Configurable options** (dropdown, radio, yes/no, quantity) with per-cycle pricing; **product add-ons** (optionally provisioned by modules); **bundles**.
- **Custom fields** per product (admin-only, required, shown on order or invoice).
- **Stock control**, hidden and retired products, friendly product URLs, product **downloads**.
- **Free domain** with eligible products, **product recommendations** (cross-sell), **upsells**.
- **Upgrades and downgrades** of packages and configurable options, prorated.
- **Usage (metric) billing** and **disk or bandwidth overage billing**.
- **Service lifecycle**: Pending, Active, Suspended, Terminated, Cancelled, Fraud, Completed; **cancellation requests** (immediate or end of billing period).

### WHMCS-3 Ordering and cart
- **Order form templates** (Standard Cart, comparison and slider styles, Boxes) and the **Nexus Cart** (9.0).
- **Domain search in the cart**: spotlight TLDs, suggestions and **AI namespinning** (9.0).
- **Promotions and coupons**: percentage, fixed amount, price override, free setup; recurring or one-time; limits, expiry, new or existing clients, upgrade promotions.
- **Order management**: pending, accept, cancel, mark as fraud, delete; custom order statuses; order notes; automatic cleanup of pending orders.
- **Automatic setup**: on order, on payment, on manual acceptance, or never.
- **Fraud protection**: MaxMind and FraudLabs Pro modules, fraud checks per order, skip for existing clients.
- **Express checkout** with PayPal; terms of service acceptance; CAPTCHA (reCAPTCHA and others).

### WHMCS-4 Provisioning and servers
- **Servers** and **server groups**, with fill strategies (add to the least full server, or fill the active server until full).
- **Module commands**: Create, Suspend, Unsuspend, Terminate, Change Package, Change Password, Renew and custom buttons; **SSO** into the control panel.
- **Bundled provisioning modules**: cPanel/WHM, Plesk, DirectAdmin, SolusVM, CentovaCast, Virtualmin and others; many more from third parties (Virtualizor, Proxmox, ISPConfig).
- **Server Sync Tool**: import accounts from cPanel and Plesk into WHMCS.
- **Server status**: monitoring of ports, load and uptime, and **Network Issues** announcements.
- **Module log** for debugging API calls.

### WHMCS-5 MarketConnect (resale of partner services)
- SSL certificates (DigiCert brands), SiteLock, website builder (Sitejet), Marketgoo SEO, SpamExperts email filtering, OX App Suite email, NordVPN, XOVI, ThreatDown and others; provisioning and client-area management are built in.

### WHMCS-6 Domains
- **Register, transfer and renew**, **auto-renew**, **domain sync** (status and expiry from the registrar).
- **Registrar modules** (bundled and third-party): Enom, ResellerClub/LogicBoxes, OpenSRS, CentralNic Reseller (RRPproxy), Hexonet, Nominet, Internet.bs, Realtime Register, Namecheap, NameSilo, Openprovider, Dynadot and many more.
- **TLD pricing** per currency and client group, **pricing import** from the registrar with margin rules, **premium domains**, **IDN** support.
- **Grace and redemption periods** and their fees.
- **Domain add-ons**: DNS management, email forwarding, ID protection.
- **Management**: nameservers, child nameservers (glue), registrar lock, EPP codes, WHOIS contacts, TLD-specific additional fields; bulk actions in the client area.
- **Lookup providers** (WHOIS, registrar lookup, WHMCS namespinning) and **renewal reminders**.

### WHMCS-7 Billing and invoicing
- **Invoices**: generate N days before due, line items, taxes, partial payments, mass pay, merge, cancel, refund, PDF templates, **proforma or tax invoice** modes, **sequential paid invoice numbering**, custom number formats.
- **Credit notes and debit notes**, and the invoice **Ledger** (9.0).
- **Quotes**: create, PDF, client acceptance, convert to invoice.
- **Billable items**: one-off, recurring or time-based charges.
- **Transactions**, **gateway logs**, **refunds** (through the gateway or as credit), **chargeback/dispute** management (Stripe, PayPal).
- **Late fees** (fixed or percentage), **payment reminders** and overdue notices (first, second and third).
- **Credit card capture** with automatic retries, **stored pay methods** (several cards or bank accounts per client, tokenized remotely or encrypted locally), **offline card processing**.
- **Taxes**: two tax levels, compound tax, inclusive or exclusive pricing, EU VAT rate setup, VAT number validation (VIES), tax exemption, VAT MOSS report.
- **Currencies**: multiple currencies, automatic exchange-rate updates, per-currency pricing and formats.
- **Due-date handling**: prorata billing on a fixed day of month, next-due-date sync.
- **Payment gateways** (bundled): Stripe (cards, ACH, SEPA), PayPal (Checkout, Payments Standard, card), Authorize.net, Braintree, 2Checkout, GoCardless, Skrill, bank transfer and mail-in payment; hundreds more from third parties.

### WHMCS-8 Automation (cron)
- Exchange-rate updates, invoice generation, payment reminders, overdue notices, late fees.
- Card captures and retries, overdue **suspension** and automatic **unsuspension** on payment, **termination**, fixed-term termination, cancellation requests.
- Domain sync, domain renewal notices and auto-renew.
- Ticket escalations, auto-closing inactive tickets, POP3 import of support email.
- Usage statistics and overage billing, affiliate commissions, pending order cleanup, client status updates, data retention, database backups, update checks, the **Automation Status** page.

### WHMCS-9 Support
- **Tickets**: departments (including hidden ones), priorities, custom statuses, assignment, flags, watchers, tags, internal notes, merge and split, CC recipients, attachments with type and size rules, **predefined replies**, collision detection (another admin is replying), **escalation rules**, auto-responses, **ticket feedback** ratings, **spam control** (blocked senders, subjects, phrases).
- **Email piping or POP3 import** into tickets, **open ticket forms** with custom fields per department.
- **Knowledgebase** (categories, articles, tags, votes, translations), **Announcements** (translations, social sharing), **Downloads** (public, or restricted to product owners), **Network Issues** (server status and outages).

### WHMCS-10 Client area
- Dashboard (tiles and panels), **services** (details, SSO into the panel, change password, upgrade or downgrade, buy add-ons, request cancellation, usage), **domains** (manage, renew, DNS and email forwarding add-ons).
- **Invoices** (view, pay, PDF, mass pay), **quotes** (accept or decline), **add funds**, **payment methods**.
- **Support tickets**, **knowledgebase**, **announcements**, **downloads**, **network status**, **affiliates**.
- **Account**: details, contacts, users and permissions, email history, security (2FA, linked sign-in accounts), language and currency switchers.
- Themes: Twenty-One (and Six *(legacy)*), Smarty templates, language overrides, custom pages.

### WHMCS-11 Affiliates and marketing
- **Affiliate programme**: sign-up, referral links, commission types (percentage or fixed, one-time or recurring), payout threshold, delayed commissions, withdrawal requests, reports.
- **Email Marketer** (rule-based campaigns) and **mass mail**, **link tracking**.

### WHMCS-12 Reports
- Aging invoices, annual income, income forecast, income by product, monthly orders, monthly transactions, daily performance, new customers, client statements, clients by country, top clients by income, customer retention time.
- Sales tax liability, VAT MOSS, credits reviewer, direct debit processing, PDF batch.
- Domain renewal emails, product suspensions, promotions usage, server revenue forecasts, disk usage summary.
- Support ticket replies, ticket feedback scores and comments, ticket ratings and tags, affiliates overview.
- CSV export for every report, plus dashboard widgets.

### WHMCS-13 Utilities and logs
- **Calendar** (events and service renewals), **To-Do List**, **WHOIS Lookup**, **Domain Resolver Checker**.
- **Logs**: activity, admin, module, email message, ticket mail import, WHOIS, integration (gateway) logs.
- **System Cleanup** (prune logs and attachments), **Database Status**, **PHP info**, **System Health Status**, **automatic updater**, **ImportAssist** (import from other billing systems, CSV supported in 9.0).

### WHMCS-14 Setup and configuration
- **General Settings** (company, branding, localisation, ordering, domains, mail, support, invoices, credit, affiliates, security, social, other).
- **Staff**: administrator users, **admin roles** with granular permissions, support department assignment, 2FA, IP restrictions.
- **API**: credentials, **API roles**, IP allowlist; **OAuth/OpenID Connect provider** (WHMCS can act as an identity provider for SSO).
- **Notifications**: rule-based notifications to email, Slack and others.
- **Email**: SMTP or mail providers (including Google and Microsoft OAuth2), **email templates** (merge fields, per language, plain text and HTML), CSS styling.
- **Storage settings** (local or S3 for attachments and downloads), **database backups**.
- **Banned IPs**, **banned email domains**, **fraud protection**, **CAPTCHA**, **maintenance mode**, **friendly URLs**, **cookie consent**.
- **Applications & Integrations** directory, **addon modules** (Project Management, Licensing Manager, Mailchimp and others), **widgets**, **client area home panels**.

### WHMCS-15 Extensibility
- **Hooks**: hundreds of hook points (order, invoice, client, ticket, module and others).
- **Module types**: provisioning, registrar, payment gateway, addon, fraud, report, widget, notification provider, mail provider.
- **API**: around 200 API actions (local and external), and a large marketplace of third-party modules and themes.

---

## 4. Third-party ecosystem that hosts pay for on top

| Product | What it adds | Innkeeper's plan |
|---|---|---|
| **CloudLinux OS** (LVE, CageFS, PHP/Node/Python selectors, MySQL Governor) | Per-account limits on CPU, RAM, IO, IOPS and processes; a filesystem jail; per-account language versions | Built in: cgroups v2 isolation, a native filesystem cage, runtime selectors (§7.3 of the plan) |
| **Imunify360 / ImunifyAV** | WAF, malware scanning and cleanup, proactive defence, reputation-based IP blocking | Built in: edge WAF, malware scanner, Guard brute-force and reputation service (§7.12) |
| **JetBackup** | Incremental backups, customer self-restore, many destinations | Built in: restic-based backups with self-service restore (§7.11) |
| **Softaculous / Installatron** | One-click installers for hundreds of apps | Built in: App Catalog (PHP and container apps) and a WordPress manager (§7.5) |
| **CSF/LFD** (ConfigServer closed in August 2025; cPanel now ships it as `cpanel-csf`) | Firewall manager and login-failure daemon | Built in: nftables firewall and Guard (§7.12) |
| **LiteSpeed Web Server** | Faster web server with .htaccess compatibility and page cache | Edge cache, and a pluggable origin web server (§7.4) |
| **KernelCare** | Kernel live patching | Optional integration with the OS vendor's live patching |
| **WHMCS add-ons** (Lagom theme, ModulesGarden modules) | Better UI, extra provisioning modules | Modern UI by default; plugin SDK (§7.23) |

---

## 5. Known pain points Innkeeper should fix

1. **Two panels per customer**: customers log in to WHMCS for billing and to cPanel for hosting, each with its own password, 2FA and look.
2. **Per-account licence costs** for cPanel, plus CloudLinux, Imunify360, JetBackup and Softaculous on every server.
3. **Single-server design**: each WHM is an island. Scaling means more islands stitched together by WHMCS, DNS clusters and transfer jobs.
4. **No real isolation without CloudLinux**: one busy account can slow down the whole server.
5. **PHP-first**: Node.js, Python and Docker are second-class or unavailable. There are no build pipelines or preview environments.
6. **Moving accounts between servers** is a transfer job with DNS and IP changes, not a migration.
7. **Dated checkout and order forms**: no wallets by default, password-based accounts, few local payment methods, basic dunning.
8. **Interface density**: around 80 icons on the cPanel home screen and hundreds of WHM pages with inconsistent patterns.
9. **No intelligence**: support, troubleshooting and server health are manual.
