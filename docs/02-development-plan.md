# Innkeeper development plan

> **Innkeeper**: open-source hosting, from server to invoice.
> One product that does what WHM, cPanel and WHMCS do together, rebuilt for clusters, containers and modern payments, with one panel per customer.

| | |
|---|---|
| **Status** | Draft 2: owner decisions recorded (§13); roadmap reworked for a two-person team (§11) |
| **Inputs** | [Feature inventory](01-feature-inventory-whm-cpanel-whmcs.md) · [Feature parity matrix](03-feature-parity-matrix.md) · [Brand kit](../brand/README.md) |
| **Scope** | Full parity with WHM, cPanel and WHMCS, plus the Innkeeper features below: setup profiles, decoupled roles and clustering, per-account isolation, modern stacks and Docker, modern checkout with passkeys, live migration, the cPanel transfer tool, Git deployments with preview environments, registrar APIs and AI assistance |

## Contents

1. [Vision and principles](#1-vision-and-principles)
2. [Who uses Innkeeper](#2-who-uses-innkeeper)
3. [Installation and setup](#3-installation-and-setup)
4. [Architecture](#4-architecture)
5. [Technology choices](#5-technology-choices)
6. [Domain model](#6-domain-model)
7. [Modules](#7-modules)
8. [User experience and design system](#8-user-experience-and-design-system)
9. [Security, privacy and compliance](#9-security-privacy-and-compliance)
10. [Repository and engineering practices](#10-repository-and-engineering-practices)
11. [Roadmap](#11-roadmap)
12. [Risks and mitigations](#12-risks-and-mitigations)
13. [Decisions for the project owner](#13-decisions-for-the-project-owner)
14. [Next steps](#14-next-steps)

---

## 1. Vision and principles

**Vision.** A hosting company, an agency or a developer installs one open-source product on one server or a hundred. It runs websites, apps, email, DNS and databases in isolated accounts, and, when needed, sells them: storefront, checkout, invoices, support. Customers get **one login and one panel** for everything they buy and run.

**Principles**

1. **One panel per person.** Billing, hosting, domains and support share one identity, one navigation and one design system. There is no "client area plus control panel".
2. **Control plane, not islands.** Servers are nodes with roles (web, database, mail, DNS, backup, edge, build). A central control plane holds the desired state, and nodes converge to it. A single server is just a cluster of one.
3. **Isolation is built in.** Every account gets CPU, memory, IO and process limits and a filesystem cage, with no extra licence.
4. **Modern and classic workloads side by side.** WordPress with `.htaccess`, Laravel queues, Node.js and Python services, Go binaries and Docker Compose apps all run under one account.
5. **Safe by default.** Passkeys, least privilege, encrypted secrets, signed updates, audit logs and reversible operations.
6. **Progressive disclosure.** Simple screens for common tasks and advanced settings one click away. The product adapts to the setup profile: no billing menus on a personal server.
7. **Runs on modest hardware.** Target: the control plane and agent idle under **512 MB RAM** on a single-server install (not counting MariaDB, mail and other hosted services).
8. **Open and extensible.** Public API first (the UI uses the same API), webhooks, a CLI and a plugin SDK for gateways, registrars, provisioning, DNS providers and AI providers.
9. **AI assists, humans decide.** AI features turn on only when an admin adds a provider key. AI never takes a write action on a server or a customer account without approval.

---

## 2. Who uses Innkeeper

| Persona | Typical setup | Uses |
|---|---|---|
| **Developer or small team** | One VPS, own apps | Admin console in *Personal* mode: sites, apps, Docker, Git deploys, backups |
| **Agency** | 1–10 servers, client sites, no billing or billing for some clients | Shared hosting, previews for clients, WordPress manager, white-label panel |
| **Hosting company** | 2–200 nodes, thousands of customers | Everything: storefront, billing, resellers, clustering, live migration, support desk |
| **Reseller** (of a hosting company) | A reseller plan | White-label sub-panel with own customers, plans, prices and optionally own payment account |
| **End customer** | One or more services | The **Customer panel**: sites, email, domains, invoices, tickets |
| **Staff** | Support agents, billing staff, sysadmins | Admin console with role-based access |

**Three web surfaces, one design system, one API**

- **Admin console** (replaces WHM and the WHMCS admin area).
- **Customer panel** (replaces cPanel and the WHMCS client area).
- **Storefront and checkout** (replaces WHMCS order forms; themeable, can also be embedded into an existing website).

Plus the **`ik` CLI**, the **public API**, and an installable **PWA** for phones.

---

## 3. Installation and setup

### 3.1 Installer

```bash
curl -fsSL https://get.<project-domain>/install.sh | sudo bash
```

- `<project-domain>` is a placeholder: no domain is registered yet. Until one is, the installer, packages and docs are served from GitHub Releases and GitHub Pages.
- The script verifies its own signature and the package signatures, then installs from signed apt or dnf repositories.
- **Preflight checks**: supported OS and architecture (x86_64, arm64), clean server (no existing panel), RAM, disk and filesystem (XFS or ext4 with project quotas), hostname and FQDN, IPv4 and IPv6, NAT detection, open ports, outbound port 25, reverse DNS, time sync.
- It starts the control plane and prints a **one-time setup URL** (with a QR code) protected by a setup token. If the hostname resolves to the server, the URL already has a Let's Encrypt certificate.
- **Unattended mode**: `install.sh --config setup.yaml` answers every wizard question for automated provisioning (cloud images, Ansible, Terraform).

### 3.2 Setup wizard

```mermaid
flowchart TD
  I[Installer finishes] --> Q0{Is this the main server, or are you adding it to an existing Innkeeper?}
  Q0 -->|Add to existing| J[Paste the join token from the main server and pick roles] --> J2[Node appears in the main console]
  Q0 -->|Main server| Q1{What are you installing Innkeeper for?}
  Q1 -->|My own apps and sites| Q2{How will you host?}
  Q1 -->|A commercial hosting service| Q3{How will you host?}
  Q2 -->|Manage only this server or VPS| P1[Profile: Personal server]
  Q2 -->|Shared hosting, can grow to many servers| P2[Profile: Personal shared]
  Q3 -->|Manage only this server or VPS| P3[Profile: Commercial single server]
  Q3 -->|Shared hosting, can grow to many servers| P4[Profile: Commercial shared]
  P1 --> S[Server identity, admin passkey, backups, email checks]
  P2 --> S
  P3 --> S
  P4 --> S
  S --> B{Commercial?}
  B -->|Yes| BZ[Business details, currency, tax, invoice numbering, payment gateway, starter plans, storefront domain]
  B -->|No| AI[Optional: add an AI provider key]
  BZ --> AI
  AI --> F[Apply with live progress, then the dashboard with an onboarding checklist]
```

**Wizard steps**

1. **Language** and welcome.
2. **Main or secondary server.** A secondary server joins with `ik join <token> --roles web,mail` or by pasting the token in the wizard. Tokens are created in the main console (*Infrastructure → Add server*) and expire after one use. The main server can also install the agent over SSH for you (one-time root credentials or key, never stored).
3. **Purpose**: *my own apps and sites* or *a commercial hosting service*.
4. **Hosting model**: *shared hosting* (many isolated accounts, can grow to many servers) or *manage only this server or VPS* (a single-server panel).
5. **Roles on this server**: all roles by default. In shared hosting the admin can move roles to other nodes later.
6. **Server identity**: hostname, detected IPs (with NAT mapping), panel domain, nameservers (own `ns1`/`ns2`, or an external DNS provider), ACME contact email.
7. **First admin**: name, email, **passkey** (TOTP as fallback), recovery codes, and a downloadable **recovery kit** that holds the master key backup.
8. **Email health**: outbound port 25, reverse DNS, blocklist status, with fix instructions.
9. **Backups**: local disk, an S3-compatible bucket or a remote server (can be skipped, with a warning).
10. **Commercial only**: legal entity and address, logo and colours, base currency, tax regime (for example EU VAT with OSS), invoice numbering series, payment gateway (Stripe connects with a restricted key that the host makes there, see [ADR-0049](adr/0049-cards-and-other-ways-to-pay.md)), starter plans to edit, storefront domain.
11. **AI** (optional): paste a provider key. AI features stay hidden until a key is added.
12. **Apply**: a live progress view of each step, then the dashboard with an onboarding checklist.

### 3.3 Setup profiles

The answers select a **profile**, which turns feature flags on or off. The profile can be changed later in *Settings → Profile* with a guided migration (for example, turning on commerce creates customer records from existing accounts).

| Capability | Personal server | Personal shared | Commercial single server | Commercial shared |
|---|:-:|:-:|:-:|:-:|
| Sites, apps, Docker, databases, email, DNS, backups | ✓ | ✓ | ✓ | ✓ |
| Organised by | Projects | Accounts and plans | Accounts and plans | Accounts and plans |
| Per-account isolation and quotas | Optional | ✓ | ✓ | ✓ |
| Customer logins (Customer panel) | Team members only | ✓ | ✓ | ✓ |
| Multiple nodes, decoupled roles, balancing | Hidden | ✓ | Hidden (can be turned on) | ✓ |
| Live migration between nodes | – | ✓ | – | ✓ |
| Storefront, checkout, invoicing, dunning, auto-suspension | – | Optional internal chargeback reports | ✓ | ✓ |
| Domain registration through registrars | Own domains | Own domains | ✓ (resale) | ✓ (resale) |
| Support desk | – | ✓ (internal) | ✓ | ✓ |
| Resellers and white-label | – | – | ✓ | ✓ |
| AI features | when a key is added | when a key is added | when a key is added | when a key is added |

---

## 4. Architecture

### 4.1 Overview

```mermaid
flowchart TB
  subgraph Clients
    A[Admin console]
    C[Customer panel]
    S[Storefront and checkout]
    X[API, CLI, webhooks]
  end
  subgraph CP[Control plane - innkeeper-core]
    API[API gateway: Connect and REST]
    ID[Identity and access]
    COM[Commerce and billing]
    SUP[Support desk and AI concierge]
    ORC[Orchestrator: desired state, scheduler, jobs]
    PG[(PostgreSQL)]
    OBS[(Metrics and logs)]
  end
  subgraph Nodes[Nodes - each runs innkeeperd]
    EDGE[Edge: TLS, WAF, routing, cache]
    WEB[Web and app runtime]
    DB[Database]
    MAIL[Mail: MX, submission, mailbox store]
    DNS[Authoritative DNS]
    BK[Backup storage]
    BLD[Build runners]
  end
  Clients --> API
  API --> ID
  API --> COM
  API --> SUP
  API --> ORC
  ID --> PG
  COM --> PG
  ORC --> PG
  ORC <-->|mTLS gRPC stream, agent dials out| Nodes
  Nodes -->|metrics, logs, events| OBS
  EDGE --> WEB
  WEB --> DB
```

- **Control plane (`innkeeper-core`)**: a Go service (stateless replicas for HA) with PostgreSQL. It holds all business data and the **desired state** of every hosting object.
- **Node agent (`innkeeperd`)**: runs on every node, including the main server. It reconciles the node toward the desired state, reports actual state and metrics, streams logs, and runs commands such as file operations, terminal sessions and backups.
- **Roles**: sets of managed services that the agent installs and configures on a node. Any node can hold any combination of roles.

### 4.2 Desired state and reconciliation

Every hosting object (account, site, app, database, mailbox, DNS zone, certificate, cron job, backup policy) is stored as a **spec** with a revision number. The flow is the same for all of them:

1. The API validates a change and writes the new spec in a transaction, together with an outbox event.
2. The orchestrator assigns it to nodes (placement) and pushes the revision to the relevant agents.
3. Each agent runs an **idempotent reconciler** for that object type, applies the change, and reports a status (`ready`, `progressing`, `failed` with a reason).
4. The UI shows live progress through a server stream.

Why this model:

- Operations are **retryable and self-healing**. Drift (a hand-edited config, a crashed service) is detected and fixed or reported.
- The **data plane keeps running if the control plane is down**. Agents cache their last desired state, and edges cache the routing table.
- It makes live migration, rebalancing and role moves ordinary operations: change the placement, and the reconcilers do the rest.

Multi-step business processes (order → payment → provision → welcome email; migration; account termination) run as **durable jobs and sagas** with compensation steps, stored in PostgreSQL.

### 4.3 Node agent

- One static Go binary running as a systemd service, as root (it manages users, cgroups and services) but with a minimal attack surface: no inbound ports, outbound mTLS only.
- **Enrollment**: a one-time join token, then a node certificate from the cluster's internal CA, rotated automatically.
- **Transport**: one long-lived bidirectional gRPC stream to the control plane. This works behind NAT and needs only one outbound port.
- **Capabilities**: per-role reconcilers, facts and inventory, metrics (host, services, per-account cgroups), log shipping, file operations API (for the file manager), PTY sessions (web terminal, inside the account cage), backups and restores, sync and migration primitives, health checks, and a self-update with automatic rollback.
- **Version skew policy**: agents may run version N-1 of the control plane during rolling upgrades.

### 4.4 Service roles

| Role | Runs | Scales by |
|---|---|---|
| **control** | innkeeper-core, PostgreSQL, metrics and logs stores | One instance in 1.0; after 1.0, 3 replicas with PostgreSQL HA (Patroni) or an external managed PostgreSQL |
| **edge** | Innkeeper Edge (Caddy-based): TLS, HTTP/3, WAF, cache, routing, suspension pages, request holding | Add edge nodes; the DNS names all of them ([P5](p5-plan.md#11-front-servers-m)) |
| **web** | Apache httpd or NGINX origin, PHP-FPM pools, app processes, rootless containers, cron, SSH and SFTP | Add web nodes; accounts are placed and balanced |
| **database** | MariaDB or MySQL, PostgreSQL, optional Valkey | Add database nodes; databases are placed per account; replicas for HA |
| **mail-mx** | Postfix inbound, Rspamd, ClamAV | Add MX nodes behind DNS MX priorities |
| **mail-store** | Dovecot mailbox storage, Sieve, CalDAV/CardDAV | Shard mailboxes across store nodes behind a Dovecot proxy |
| **mail-out** | Postfix submission and relay with outbound IP pools | Add relays; per-account and per-IP reputation |
| **dns** | PowerDNS Authoritative | Two or more nodes (ns1, ns2…), optional external secondaries |
| **backup** | Backup repository server (restic REST server) or a gateway to object storage | Add nodes or use S3-compatible storage |
| **build** | Builds alone, once a host has some that slow the sites down. Until then they run on the project's own server ([D3 of P6](p6-plan.md#decisions)) | Add runners; jobs are queued |
| **gateway** | Access gateway: SSH/SFTP proxy that routes by username, FTP proxy, webmail | Add gateways behind the same hostnames |

On a single server, every role runs on one node.

**With several servers, each one is whole at first** ([D3 of P5](p5-plan.md#decisions), decided on 2026-12-30): a project is on one of them, with its files, databases, mail and apps. The roles `edge`, `dns` and `backup` can be on servers of their own. Those for databases and mailboxes alone come once a host needs them.

### 4.5 Networking

- **Between servers**: encrypted connections of our own, with the certificate that each server got when it joined ([D4 of P5](p5-plan.md#decisions)). They carry requests of visitors, sign-ins, and the copy of a move, and what may be asked is a short list. A network of all servers with WireGuard was planned here. It would put whoever breaks into one of them before every door of the others.
- **Addresses stay**: every edge knows where each project is, and passes on what is not its own ([D5 of P5](p5-plan.md#decisions)). So an account moves between nodes **without its domains having to change at once**. Whoever wants it can have **edge** nodes in front that all domains lead to.
- **Real client IP** reaches the origin through the PROXY protocol and trusted forwarding headers.
- **Sign-ins survive a move**: the old server knows where a project has gone, and leads SSH, SFTP, FTP and mail programs on to it, so that nobody has to change a setting ([slice 9 of P5](p5-plan.md#9-sign-ins-and-mail-follow-l)). Dovecot can do that for mailboxes; for SSH and SFTP it is a small program of our own.
- **Outbound IPs**: per-node by default; dedicated outbound IPs for mail per account on mail-out nodes.
- **IPv6** everywhere, with per-account IPv6 addresses optional.

### 4.6 Data stores

| Data | Store |
|---|---|
| Business data, specs, jobs, audit log, AI retrieval index (pgvector) | PostgreSQL |
| Metrics (hosts, services, per-account resources, business KPIs) | PostgreSQL ([ADR-0029](adr/0029-monitoring-firewall-and-guard.md)); VictoriaMetrics when that is not enough |
| Logs (access, error, mail, audit export) | On each server; the panel asks for them. VictoriaLogs when that is not enough |
| Secrets (database passwords, API keys, gateway tokens) | PostgreSQL, encrypted with envelope encryption; the key-encryption key is in a file or TPM, or in an external KMS (OpenBao or HashiCorp Vault transit) |
| Uploaded files (ticket attachments, invoices PDF, downloads) | Local storage or S3-compatible object storage |
| Account files | Local XFS or ext4 with project quotas on the web node |

### 4.7 Long-term scale and performance targets

The 1.0 release aims lower on cluster size (50 nodes and 10,000 accounts, see §11.4); the other targets apply from 1.0.

| Target | Value |
|---|---|
| Nodes per control plane | 200 |
| Hosting accounts per control plane | 50,000 |
| Low-traffic accounts per 16-core/64 GB web node | 1,000+ |
| New account provisioned (all roles) | under 15 s |
| Checkout to a working site with HTTPS | under 60 s |
| Live migration of a 10 GB account | no failed requests; requests held at most 5 s at cutover |
| API latency, interactive calls | p95 under 200 ms |
| Control plane and agent idle RAM, single server | under 512 MB |

---

## 5. Technology choices

| Area | Choice | Why |
|---|---|---|
| Control plane and agent | **Go** | Static binaries, strong systems libraries (cgroups, netlink, nftables, SSH), good concurrency, one language for core, agent, edge and CLI |
| API contract | **Protobuf** with **Connect RPC**; REST/JSON transcoding; generated **OpenAPI 3.1** | One contract gives gRPC for agents, JSON for browsers and integrators, and generated SDKs |
| Database | **PostgreSQL** 17+ | Transactions for money, JSONB, pgvector, logical replication, mature HA |
| Jobs | **River** (PostgreSQL-backed queue) and a saga layer | Jobs enqueued in the same transaction as the data; no extra service on small installs |
| Edge | **Caddy** embedded as a Go library, **Coraza** WAF with the **OWASP Core Rule Set** | Automatic HTTPS (including on-demand TLS), HTTP/3, dynamic configuration, extensible in Go |
| Origin web server | **Apache httpd 2.4** (event MPM) for `.htaccess` compatibility; **NGINX** profile per site; PHP through **PHP-FPM** per account | Migrated cPanel sites keep working; PHP runs inside the account's limits |
| PHP | 7.4 *(legacy)* and 8.1–8.5 from the Remi (RHEL family) and Ondřej Surý (Debian and Ubuntu) repositories, behind a runtime-provider interface | Proven builds now; own builds later if needed |
| App runtimes | Node.js (official builds), Python (managed by `uv`), Go, Ruby, Bun, Deno | Version selectors per app |
| Containers | **Podman, rootless, one per account** (Docker API and Compose compatible); Docker Engine as an option in Personal server mode | No root daemon shared between tenants; containers inherit the account's cgroup limits |
| Builds | Rootless **BuildKit**, buildpack-style auto-detection, Dockerfile | Isolated builds that work for PHP, Node.js, Python, Go and static sites |
| Databases offered | **MariaDB 11.4 LTS** (default), MySQL 8.4 LTS (option), **PostgreSQL 17**, **Valkey** (Redis-compatible, per account) | Covers WordPress, Laravel and modern apps |
| Mail | **Postfix**, **Dovecot**, **Rspamd** (spam, DKIM, ARC, rate limits), **ClamAV**, **Roundcube** webmail, **Radicale** (CalDAV and CardDAV) | Proven parts; Rspamd replaces SpamAssassin and OpenDKIM; the Dovecot proxy allows sharding |
| DNS | **PowerDNS Authoritative** (LMDB backend), zones pushed through its API | DNSSEC online signing, ALIAS records, fast and scriptable |
| FTP, SFTP | **OpenSSH** for SFTP ([ADR-0024](adr/0024-ssh-files-and-terminal.md)), and a small program of our own for FTP with encryption ([ADR-0062](adr/0062-ftp.md)) | Each file goes through the project's cage, so the kernel decides what may be reached. WebDAV waits until somebody asks |
| Backups | **restic**, one repository per account; **mariabackup** and **pgBackRest** for database nodes | Encrypted, deduplicated, incremental; works with S3-compatible storage, SFTP and REST server |
| Firewall | **nftables** through its native API | Per-account egress rules, cluster-wide bans |
| Filesystem cage | **bubblewrap** plus systemd sandboxing | Mature namespace tooling (used by Flatpak) instead of a kernel module |
| Observability | PostgreSQL and the servers' own logs; **VictoriaMetrics**, **VictoriaLogs**, **OpenTelemetry** when these are not enough | One program less on a small server; small footprint, PromQL-compatible |
| Frontend | **TypeScript**, **React**, **Vite**, **TanStack Router and Query**, **Tailwind CSS**, **Radix UI** primitives, generated Connect client | Fast, typed, accessible components |
| Storefront | Until 1.0: a section of the main web app with pre-rendered product pages, a headless Storefront API and an embeddable checkout. After 1.0: server-rendered React (React Router framework mode) with theme packages | SEO, themes, and embedding into WordPress or any site |
| Packaging | deb and rpm built with **nFPM**, signed apt and dnf repositories, **cosign** signatures, SBOMs | Native updates through the OS package manager |
| Supported OS | MVP: **Ubuntu 24.04 LTS** and **AlmaLinux 9** (with SELinux enforcing, so Innkeeper ships its own SELinux policy module). After 1.0: Debian 13, Ubuntu 26.04 LTS, AlmaLinux and Rocky Linux 10. x86_64 and arm64 | One distribution per family first, so the test matrix stays small |
| Documentation site | **Astro Starlight** | Static, searchable, versioned docs |

---

## 6. Domain model

```text
Identity        User ── Membership(role) ── Organization ── Brand (white-label)
                                              │  (type: customer | reseller | internal)
Commerce        Product ── Price(currency, cycle) ── Plan(resources, features)
                Order ── Cart ── Subscription/Service ── Addon, ConfigOption
                Invoice ── InvoiceLine ── CreditNote/DebitNote ── Payment ── Refund
                PaymentMethod (tokens only) · LedgerEntry · TaxRule · Coupon · Quote · Affiliate
Hosting         HostingAccount (Linux user, limits) ── Site (domains, stack profile, docroot)
                App (process | container | compose) ── Deployment ── Environment (production | preview)
                Database ── DatabaseUser · Mailbox ── MailDomain ── Forwarder ── Filter
                DnsZone ── DnsRecord · Certificate · CronJob · FtpAccount · SshKey
                BackupPolicy ── Snapshot ── RestoreJob
Domains         Domain (registered | external) ── RegistrarAccount ── Contact ── TldPrice
Infrastructure  Cluster ── Node ── RoleAssignment · IpAddress ── IpPool · Placement · Migration
Support         Ticket ── Message ── Department ── Sla · KbArticle · Announcement · Incident
Platform        AuditEvent · DomainEvent(outbox) · Webhook · ApiToken · Plugin · AiProvider · AiInteraction
```

Key rules:

- A **User** is a person with one identity across storefront, Customer panel and Admin console. Users belong to **Organizations** (customers, resellers or the host itself) through **Memberships** with roles.
- A **Subscription/Service** is what was bought. A **HostingAccount** is what runs. A service can provision a hosting account, a domain, an add-on, a VPS through a provisioning plugin, or nothing (a manual product).
- Money only moves through **ledger entries** (double entry): invoices, payments, credits, refunds and credit notes always balance.

---

## 7. Modules

Each module lists what it must match from the [inventory](01-feature-inventory-whm-cpanel-whmcs.md) (**Parity**), what goes further (**Beyond**) and key **design notes**.

### 7.1 Identity, access and tenancy

**Parity**: WHMCS users, contacts and permissions (WHMCS-1), staff and admin roles (WHMCS-14), cPanel User Manager and Manage Team (CP-9), WHM 2FA and external authentication (WHM-4), API tokens (CP-6, WHM-26), Login as Client and WHM SSO into cPanel.

**Beyond**

- **Passkeys first** (WebAuthn) for admins, staff and customers: sign-up at checkout with a passkey, autofill sign-in, cross-device passkeys. One identity covers storefront, Customer panel and Admin console, so there is no second login anywhere.
- Fallbacks: TOTP, email magic links with step-up for sensitive actions, recovery codes. Admins can be required to use phishing-resistant sign-in.
- "Sign in with" Google, Microsoft, Apple and GitHub; enterprise **OIDC and SAML** SSO for staff.
- **App passwords** for protocols that cannot use passkeys (IMAP, SMTP, FTP, WebDAV), scoped per mailbox or account. SSH uses keys.
- **Innkeeper as an OIDC provider**, so hosts can give customers single sign-on into their own tools (as WHMCS can).
- **RBAC with custom roles** at platform, reseller and organization level, plus resource scoping (a freelancer can manage only site X). Built-in staff roles: owner, sysadmin, billing, support (L1 and L2), read-only auditor.
- **Impersonation** ("view as customer") requires a reason, can notify the customer, and is audit-logged.
- Sessions and devices list with remote sign-out; login anomaly alerts (new country, new device).
- **Audit log**: append-only and hash-chained; exportable through syslog or OTLP to a SIEM.

### 7.2 Cluster, nodes and placement

**Parity**: WHM Server Profile, DNS Cluster, Configuration Cluster, Link Server Nodes (WHM-1, WHM-10); WHMCS servers, server groups and fill strategies (WHMCS-4); server status and Network Issues.

**Beyond**

- **Add a server**: a join token or an automatic SSH bootstrap; choose roles; the node appears with an inventory (CPU, RAM, disks, kernel, IPs).
- **Roles can move**: for example, move the mail-store role from the main server to a new node; the orchestrator migrates mailboxes and switches the proxy.
- **Placement scheduler** for new accounts and databases:
  - *Filters*: role, free capacity, labels (region, tier, "NVMe"), OS and runtime availability, plan constraints, anti-affinity (for example, keep a reseller's accounts spread out).
  - *Scores*: weighted headroom of CPU, RAM, disk and IO based on p95 usage (not configured limits), account count, node health, admin-set weights.
  - *Strategies per plan*: **spread** (least loaded), **pack** (fill until a threshold, like WHMCS "fill until full"), **pinned** (a fixed node or node group).
- **Rebalancer**: detects imbalance and hot spots, and proposes migrations that a person starts ([D8 of P5](p5-plan.md#decisions)). An automatic mode, within maintenance windows and limits, comes once many moves have gone well at real hosts.
- **Maintenance mode / drain**: move every account off a node with one action before hardware work.
- Node health checks, capacity forecasting ("web-03 runs out of disk in about 23 days"), cost per node, and **margin per node** (revenue of the accounts on it minus its cost) in commercial mode.

### 7.3 Isolation and resource limits

**Parity**: CloudLinux LVE limits, CageFS, Resource Usage screens, MySQL Governor; WHM Shell Fork Bomb Protection, Compiler Access, Background Process Killer, CPU and Concurrent Connection Usage (CP-5, WHM-4, WHM-23).

**Design**

- **Account = Linux user + cgroup v2 slice.** Each hosting account gets a UID from a reserved range. Everything the account runs (PHP-FPM pool, app processes, workers, cron jobs, SSH sessions, rootless containers, builds) runs in `user-<uid>.slice` with limits set by the plan:
  - `cpu.max` (for example 200% = 2 cores) and `cpu.weight` (fair share under contention);
  - `memory.high` (throttle) and `memory.max` (hard limit), `memory.swap.max`;
  - `io.max` (read and write bytes per second and IOPS per block device);
  - `pids.max` (processes and threads);
  - **entry processes**: concurrent PHP requests, limited by FPM `pm.max_children` and a per-account concurrency limit at the edge.
- **Filesystem cage** (CageFS replacement): every account process sees a virtual root: a read-only curated `/usr`, a synthesized `/etc/passwd` that lists only itself and system users, its own home, a private `/tmp` and `/dev/shm`, and `/proc` restricted to its own processes. Services use systemd sandboxing (`ProtectSystem=strict`, `PrivateTmp`, `ProtectProc=invisible`, `TemporaryFileSystem` plus `BindPaths`); shells and SFTP use a `bubblewrap`-based launcher (`ik-cage`).
- **Disk quotas**: XFS or ext4 project quotas per account (blocks and inodes), including container storage. Mailbox quotas in Dovecot. Database sizes measured on database nodes, with soft enforcement (notify, then block writes if the admin chooses).
- **Network**: nftables rules matched by cgroup or UID: no direct outbound SMTP (mail must go through the local MTA, like WHM SMTP Restrictions), optional egress rate limits and port allowlists.
- **Database fairness**: per-database-user connection and query limits on database nodes, plus an optional governor that samples running queries per account and throttles or stops long-running ones.
- **Web server file access**: home directories are readable only by the owner and the web server group; PHP runs as the account user inside its cage; the origin web server is built with race-free symlink protection (as cPanel's EasyApache does). This is validated in a P0 spike, with a per-account static file server as the fallback design. *The spike chose kernel protections instead of a patched web server, and stops accounts creating FIFOs ([ADR-0017](adr/0017-web-server-file-access.md)).*
- **Visibility**: per-account charts of CPU, memory, IO, processes and **faults** (OOM kills from `memory.events`, CPU throttling from `cpu.stat`, `pids.events`); "Top accounts" for admins; customer notices when limits are hit, with an **upgrade suggestion** (an upsell in commercial mode).
- **Noisy-neighbour policy**: automatic temporary weight reduction, notifications, then an optional live migration to a quieter node.
- Kernel and sysctl hardening baseline (`fs.protected_*`, `kernel.yama.ptrace_scope`, `hidepid` where applicable).

### 7.4 Web hosting: edge, origin, domains and TLS

**Parity**: Domains, temporary domains, redirects (CP-4); SSL/TLS, AutoSSL, hotlink protection, IP Blocker, ModSecurity, Directory Privacy (CP-6, CP-2, WHM-25); MultiPHP Manager and INI Editor, Optimize Website (CP-7, WHM-21); Indexes, Error Pages, Apache Handlers, MIME types (CP-8); Apache configuration, EasyApache (WHM-7, WHM-21); Visitors, Errors, Raw Access (CP-5).

**Design**

- **Stack profiles** per site:
  - *Classic PHP*: Apache with `.htaccess` and PHP-FPM (default for WordPress and migrated sites).
  - *NGINX + PHP*: faster, no `.htaccess`, with rewrite presets for WordPress, Laravel, Symfony and Drupal.
  - *Static*: served directly by the edge.
  - *App*: reverse proxy to a process or container (§7.5).
- **Domains**: primary, addon, subdomain, alias and wildcard domains; free **temporary preview URLs** (`<site>.<preview-domain>`); document root sharing; "force HTTPS"; www canonicalisation.
- **TLS**: automatic certificates from Let's Encrypt, ZeroSSL or Google Trust Services (HTTP-01, TLS-ALPN-01 and DNS-01 for wildcards); custom certificates and CSRs; certificate inventory with expiry alerts; HSTS presets; sale of commercial certificates through a plugin.
- **Edge features**: HTTP/2 and HTTP/3, Brotli and Zstandard compression, a page cache (micro-caching, WordPress-aware purge plugin), redirects and rewrites managed in the UI, custom headers, IP allow and deny lists, password protection, hotlink protection, custom error pages, maintenance and suspension pages, per-site rate limits, WAF with per-site rule exclusions, bot verification, geo-blocking, WebSocket and gRPC pass-through, **request holding** during migrations and deploys.
- **PHP**: version per site, PHP-FPM pool settings, `php.ini` editor (basic and advanced), extension selection, OPcache status, PHP error log viewer, and a one-click version upgrade check (compatibility scan for deprecated functions).
- **Logs and statistics**: live access and error logs (streamed), log download and retention settings, and **built-in privacy-friendly analytics** computed from access logs (visitors, pages, referrers, status codes, bots) instead of AWStats and Webalizer.

### 7.5 Modern apps, containers and the App Catalog

**Parity**: Application Manager (CP-7), Node.js, Python and Ruby selectors (CloudLinux), Softaculous and Installatron, WordPress Toolkit (CP-7), Cron Jobs (CP-8).

**Design**

- **Process apps**: Node.js, Python, Go, Ruby, PHP workers (for example Laravel queues), Bun and Deno, as supervised systemd services inside the account slice: start command, environment variables and secrets, health check, restart policy, number of instances, unix-socket or private-port binding, logs, metrics. The edge routes domains or paths to them; WebSockets work.
- **Background workers and schedulers**: workers with no HTTP port; cron jobs run as systemd timers in the cage, with run history, output capture, email on failure and a timeout.
- **Docker Compose**: import a `compose.yaml` (paste, upload or from Git), run it with **rootless Podman** under the account (inside its limits and quota), expose services on domains through the edge, manage volumes, see logs, open a shell, update images. Policies: no privileged containers or host networking, image allow and deny lists, an optional registry mirror, an optional image vulnerability scan.
- **Managed add-ons per account**: Valkey (Redis-compatible) with a memory cap, a PostgreSQL or MariaDB database, a queue.
- **App Catalog** (replaces Softaculous): versioned manifests in a public Git repository that the community can contribute to.
  - *PHP apps*: WordPress, WooCommerce, Joomla, Drupal, PrestaShop, Laravel and Symfony skeletons, Nextcloud, Matomo, MediaWiki, Moodle and more.
  - *Container apps*: Ghost, n8n, Uptime Kuma, Plausible, Umami, Gitea, Metabase, Directus, Strapi and more.
  - Install, update (with a backup first), clone, delete, auto-update policies.
- **WordPress manager** (replaces WP Toolkit), built on WP-CLI: inventory of all WordPress sites, core, plugin and theme updates with **smart updates** (update a copy, compare the pages, then apply), staging and sync back, cloning, security hardening, maintenance mode, search and replace, debug toggles, vulnerability alerts from the public CVE list ([D8 of P6](p6-plan.md#decisions)), magic login.

### 7.6 Git deployments and preview environments

**Parity**: cPanel Git Version Control with `.cpanel.yml` deployments (CP-2).

**Design**

- **Sources**: push to a built-in Git remote (`git push innkeeper main`), or connect **GitHub** (an app that each installation makes for itself), **GitLab, Gitea or Forgejo** (webhooks and a key that can only read). Others, such as Bitbucket, by the first way ([D5 of P6](p6-plan.md#decisions)).
- **Build**: on the project's own server, in its cage and within its limits, with the programs for each kind of app; auto-detection (PHP with Composer, Node.js, Python, Go, static site generators) or a Dockerfile, with Podman; optional `innkeeper.yaml` for build, release and post-deploy commands, health checks and workers; build cache; live build logs.
- **Deploy** without downtime:
  - PHP and static sites: atomic release directories and a symlink switch, shared persistent folders (for example `uploads/`), release hooks.
  - Apps and containers: start the new version, pass its health check, switch traffic at the edge, drain the old one.
  - One-click **rollback** to any earlier release.
- **Preview environments**: every branch or pull request gets an isolated environment at `<branch>--<app>.<preview-domain>` with a wildcard certificate:
  - its own database, created empty, from seed scripts, or from an anonymised snapshot of production;
  - comments on the pull request with the URL and status (commit statuses and deployments API);
  - optional password protection; resource caps; a maximum number of previews per plan;
  - automatic teardown when the pull request is merged or closed, or after N days idle.
- **Environments**: production, staging and previews, each with its own variables and secrets (encrypted at rest).
- **Deploy hooks and API** for CI systems; **promote** a preview or staging build to production.

### 7.7 Databases

**Parity**: MySQL and PostgreSQL databases, wizards, Remote Database Access, phpMyAdmin and phpPgAdmin (CP-3); WHM SQL Services, MySQL profiles for remote servers, upgrades (WHM-19).

**Design**

- Engines: MariaDB (default), MySQL, PostgreSQL; several versions per database node; databases placed on database nodes by the scheduler (local on a single server).
- Create databases and users with generated passwords, privilege presets (read-only, read-write, full), remote access allow lists, connection strings to copy.
- **phpMyAdmin and Adminer** with single sign-on (short-lived signed tokens; no password typing).
- Per-account database size accounting, slow-query log viewer per account, basic tuning advisor (also fed into AI recommendations).
- Backups: logical dumps per database for customer restores; physical backups (`mariabackup`, `pgBackRest`) and point-in-time recovery for database nodes.
- Database node operations: in-place minor upgrades, guided major upgrades with a test copy first, replication for read replicas and failover (after 1.0: Galera or Patroni options).
- Copy a database to a preview environment or staging, with optional anonymisation rules.

### 7.8 Email

**Parity**: all of CP-1 (accounts, forwarders, routing, autoresponders, catch-all, filters, deliverability, address importer, spam filters, encryption, calendars and contacts, disk usage, webmail, track delivery) and server-wide mail tools (WHM-7, WHM-22).

**Design**

- **Mailboxes** with quotas, plus addressing, aliases, forwarders (including pipe to app), catch-all, autoresponders with schedules, **Sieve** filters (with a visual editor) per mailbox and per domain, shared mailboxes and folders.
- **Deliverability**: automatic SPF, DKIM (with key rotation), DMARC (with a report viewer), ARC, **MTA-STS**, **TLS-RPT** and **BIMI** records; PTR and blocklist monitoring; per-domain DNS health with one-click fixes.
- **Spam and malware**: Rspamd (per-mailbox threshold, allow and block lists, learn from "move to Spam" in webmail and IMAP), greylisting, ClamAV scanning; quarantine with a digest email.
- **Outbound protection**: per-account and per-mailbox send rate limits, **compromised-account detection** (sudden volume, many recipients, geographic anomalies) with automatic hold and notification; optional per-account smart host (SES, Postmark, Mailgun, any SMTP).
- **Delivery tracking**: searchable message log (accepted, deferred, bounced, with reasons), queue manager for admins (search, retry, delete, hold).
- **Clients**: autoconfig and autodiscover, mobile configuration profiles, QR codes for setup; **Roundcube** webmail with single sign-on from the panel; CalDAV and CardDAV with sharing.
- **Bulk tools**: CSV import of mailboxes and forwarders; migration from other mail servers over IMAP (`imapsync`-style, built into the migration suite).
- Optional (after 1.0): mailing lists (Mailman 3 plugin).

### 7.9 DNS

**Parity**: Zone Editor, DNSSEC, Dynamic DNS, Track DNS (CP-4, CP-8); WHM DNS Functions, zone templates, DNS cluster (WHM-18, WHM-10).

**Design**

- Authoritative DNS on DNS role nodes (PowerDNS), zones pushed through its API; **ALIAS** records at the zone apex; **online DNSSEC signing** with DS records shown (and sent to the registrar automatically when the domain is registered through Innkeeper).
- Zone editor with record validation and templates (for example "Google Workspace", "Microsoft 365", "Fastmail", "Zoho Mail", plus Innkeeper defaults), bulk import of zone files and BIND format export, change history with diff and undo.
- **External DNS providers** through plugins (Cloudflare, Amazon Route 53, DigitalOcean, Hetzner and others) for accounts that keep their DNS elsewhere; secondary DNS with AXFR/NOTIFY.
- **Vanity nameservers** per reseller and brand.
- Dynamic DNS endpoints with tokens; DNS lookup and propagation checker; "Is my domain pointing here?" checks with exact fix instructions.

### 7.10 Files, FTP and SFTP, WebDAV, SSH and terminal

**Parity**: File Manager, Images, Directory Privacy, Disk Usage, Web Disk, FTP accounts and connections (CP-2); SSH Access and Terminal (CP-6, CP-8); Manage Shell Access (WHM-13).

**Design**

- **File manager**: fast virtualised listing for large folders, drag-and-drop upload (resumable, chunked), code editor with syntax highlighting and a diff view, permissions, archive and extract, search (name and content), trash with restore, image preview and resizing, **restore from backup** on any file or folder.
- **Disk usage explorer** (treemap) including mail, databases and containers.
- **SFTP, and FTP with encryption**: accounts with directory limits and quotas, active sessions with a disconnect action, ready-made client configurations. WebDAV once somebody asks ([D7 of P4](p4-plan.md#decisions)).
- **SSH**: key management, jailed shell inside the cage by default, optional full shell for trusted plans; **web terminal** in the panel (in the account cage; for admins, a root terminal per node with audit recording).

### 7.11 Backups and disaster recovery

**Parity**: cPanel Backup, Backup Wizard, File and Directory Restoration (CP-2); WHM Backup Configuration, destinations, restoration (WHM-9); JetBackup features.

**Design**

- **Per-account restic repositories** (encrypted, deduplicated, incremental): files, database dumps, mailboxes, DNS zones and account configuration in one consistent snapshot.
- **Policies** per plan: frequency (hourly to weekly), retention (daily, weekly, monthly), destinations (backup nodes, S3-compatible storage, SFTP, and other remotes); customers can add their own destination.
- **Self-service restore** of a whole account, a site, a database, one mailbox or folder, a DNS zone, or a single file, with a preview and "restore to a new location".
- Download a backup as an archive, or **export in cPanel `cpmove` format** (no lock-in in either direction).
- **Backup verification**: scheduled integrity checks and test restores, with a report.
- **Control plane backup**: PostgreSQL continuous archiving and the encrypted key escrow from the recovery kit; a documented and tested **disaster recovery** runbook (rebuild a control plane from backup, re-attach nodes).
- Snapshot before risky operations (updates, migrations, PHP upgrades, app updates), with automatic cleanup.

### 7.12 Security

**Parity**: cPHulk, Host Access Control, ModSecurity, Security Advisor, password policies, SMTP restrictions (WHM-4); Virus Scanner (CP-8); Imunify360 and CSF features.

**Design**

- **WAF at the edge** (Coraza with the OWASP Core Rule Set), per-site toggles and rule exclusions, CMS-aware rule sets, and a virtual-patching rules feed (after 1.0).
- **Guard** (brute-force and abuse protection, replaces cPHulk and LFD): watches panel, SSH, SFTP, IMAP, SMTP and WordPress logins; bans by IP or range through nftables on all nodes at once; allow lists; country rules; optional sharing of anonymised attack data between Innkeeper installs (opt-in).
- **Firewall manager**: ports per role, allow and deny lists, rate limits, GeoIP (with a free database), presets.
- **Malware scanner**: ClamAV and YARA rules, scheduled and on-upload scans, real-time monitoring with fanotify (after 1.0), quarantine and restore, WordPress core integrity checks, plugin and theme vulnerability alerts.
- **Security advisor**: a scored list of findings (SSH settings, outdated PHP, open ports, missing DNSSEC, weak TLS) with one-click fixes.
- Panel security: passkeys, admin IP restrictions, CAPTCHA alternatives (proof-of-work or privacy-friendly providers) on public forms, CSRF and CSP protection, rate limits on all APIs.
- Optional integration with the OS vendor's **kernel live patching**.

### 7.13 Monitoring, logs and alerts

**Parity**: WHM Server Status, Service Manager auto-restart, Process Manager, Show Current Disk Usage (WHM-7, WHM-11, WHM-23); cPanel Metrics (CP-5); Site Quality Monitoring; WHMCS server status and Network Issues (WHMCS-4).

**Design**

- **Node metrics** (CPU, memory, disk, IO, network, inodes), **service health** with automatic restart and escalation, **per-account resources**, **per-site** request rates, latency and errors.
- **Uptime and synthetic checks** for customer sites (HTTP, keyword, TLS expiry, DNS), with external probes.
- **Log explorer**: access, error, PHP, mail, cron, deploy and audit logs, searchable, with retention per plan.
- **Alerting**: rules on any metric or event; notifications by email, SMS, Slack, Discord, Microsoft Teams, Telegram, PagerDuty and webhooks; on-call schedules for staff (simple rotations).
- **Status page** (public, branded, replaces Network Issues): components (nodes, regions, services), incidents created automatically from monitoring or manually, scheduled maintenance, email and RSS subscriptions; affected customers are notified in their panel.

### 7.14 Live migration and rebalancing

**Goal**: move a busy account from an overloaded shared node to a dedicated or higher-tier node with one click, or automatically, without changing its IP or DNS and without failed requests.

```mermaid
sequenceDiagram
  participant O as Orchestrator
  participant S as Source node
  participant T as Target node
  participant E as Edge
  participant B as Billing
  O->>T: Prepare account: user, slice, runtimes, config, inactive
  O->>S: Start file sync
  S-->>T: Initial copy, then incremental passes
  Note over S,T: Repeat until the delta is small
  O->>E: Hold new requests for the account, at most 5 s
  O->>S: Pause writes, run the final delta sync
  O->>T: Start runtimes and run health checks
  O->>E: Route the account to the target and release held requests
  O->>B: Update the service record: node, plan, prorated charge if upgraded
  O->>S: Keep a read-only standby for the rollback window, then clean up
```

- **Files**: incremental sync (rsync-style, or snapshots with `zfs send` or `btrfs send` where the node uses those filesystems).
- **Databases** move with their project ([D3 of P5](p5-plan.md#decisions)): copied while the site goes on, and cut over inside the hold window. How they follow is measured first ([slice 1](p5-plan.md#1-what-has-to-be-proven-first-m)).
- **Mail**: mailboxes are copied with `doveadm sync`, and the old server leads mail and sign-ins on.
- **Containers and apps**: volumes synced like files, images pulled on the target before cutover.
- **Safety**: preflight checks (capacity, versions, runtimes), automatic rollback if health checks fail, and a configurable maximum hold time; if the delta does not converge (a very write-heavy site), the admin can schedule the move or accept a short maintenance page.
- **Triggers**: manual, plan upgrade ("upgrade to Business" can move the account to a premium node pool), node drain, rebalancer policy, sustained resource saturation.
- **Billing**: the service's node and plan are updated in the same saga; upgrades create prorated invoices or credit.

### 7.15 Migration suite (moving to Innkeeper)

**Transfer tool from WHM/cPanel** (replaces WHM-15, works in the other direction):

- **Connect a source server** with a WHM API token plus SSH, or **upload `cpmove` archives**.
- **Discovery**: list accounts, packages, resellers, domains, disk usage, PHP versions and mail volume; mark conflicts (existing domains, usernames).
- **Package mapping**: WHM packages to Innkeeper plans (automatic suggestions); feature lists to plan features.
- **What moves**: home directories, document roots and domains (addon, sub, parked and alias), databases with users and grants (password hashes kept), mailboxes (maildir), forwarders, filters, autoresponders, catch-all, DNS zones, SSL certificates and keys, cron jobs, FTP accounts, SSH keys, PHP version and `php.ini` overrides, password hashes for panel login where possible, and reseller ownership. *The archive reader decides item by item what is imported, shown for review or left out; panel sign-in uses passkeys, so the cPanel password does not move ([ADR-0018](adr/0018-cpanel-account-archives.md)).*
- **Live transfer**: initial copy while the source keeps serving, then delta syncs; at cutover, optional DNS switch at the source (lowered TTLs in advance) or a temporary proxy from the source to Innkeeper so no visitor sees an error.
- **Batching and scheduling**: queues, parallelism limits, per-account reports, retries, and a post-transfer check (HTTP comparison of the old and new site, mail login test).
- Later: **Plesk**, **DirectAdmin** and **CyberPanel** importers through the same framework.

**WHMCS importer** (so a host can switch completely):

- Clients, users and contacts, products and pricing, configurable options and add-ons, services with their next due dates and linked server accounts, domains with registrar data, invoices, transactions and credit balances, promotions, affiliates, tickets and knowledgebase, email templates (converted where possible).
- **Payment tokens**: gateway customer and payment method IDs (for example Stripe) are carried over, so cards keep working without asking customers again. Card data stored locally in WHMCS is not imported; affected customers are asked to add a payment method.
- **Dry run** with a report, then a cutover plan: freeze WHMCS automation, run the final import, switch DNS for the client area, keep WHMCS read-only for reference.

### 7.16 Commerce: catalogue, storefront, checkout and subscriptions

**Parity**: WHMCS-2 (products and services), WHMCS-3 (ordering and cart), WHMCS-5 (resale of partner services through plugins), WHMCS-11 (affiliates and promotions).

**Catalogue**

- Product types: hosting plan, reseller plan, domain, add-on, SSL or partner service (plugin), VPS or dedicated server (provisioning plugin, for example Proxmox), software licence, usage-based app hosting, generic or manual product.
- Prices per currency and billing cycle, setup fees, **free trials**, configurable options and add-ons, bundles, stock, visibility rules (hidden, invite-only, retired), upgrade and downgrade paths.
- **Usage-based billing**, once a host asks for it ([D9 of P6](p6-plan.md#decisions)): agents emit meter events (bandwidth, storage, build minutes, CPU hours for apps, preview environments); they are aggregated, rated against price tiers and included in invoices; caps and alerts prevent bill shock.

**Storefront and checkout**

- **One-page checkout**, mobile first: plan, domain search (with AI suggestions), add-ons, account and payment on one screen, with a live price summary including tax.
- **Express payments**: Apple Pay and Google Pay buttons (Apple Pay domain verification is handled automatically for each storefront domain), Link, PayPal, and local methods (SEPA Direct Debit, iDEAL, Bancontact, BLIK, Pix, UPI and others, depending on the gateway).
- **Account creation with a passkey** during checkout: no password to invent; returning customers buy with **1-click** using a saved payment method.
- **Instant provisioning screen**: "Your site is being prepared", with live steps (account, DNS, certificate, app install) and a link straight into the panel when ready.
- VAT number validation inline, address autocomplete, coupon field, order bumps and upsells, trust badges.
- **Abandoned cart recovery** emails; A/B testing of plans and prices after 1.0.
- **Embeddable checkout and buy buttons** (JavaScript snippet or iframe) and **payment links**, so hosts can sell from an existing WordPress or marketing site; a headless Storefront API for fully custom fronts.
- **Fraud screening**: gateway risk scores, optional MaxMind minFraud plugin, velocity rules, disposable-email checks, phone or email verification, a manual review queue.

**Subscriptions**

- Lifecycle: pending, active, suspended, cancelled, terminated, fraud; trials; scheduled changes; pause (optional).
- **Proration** (daily) on upgrades and downgrades; **co-terming** so a customer's services renew on one date and share one invoice.
- **Upgrades apply immediately**: new limits on the account, and a live migration when the new plan lives on a different node pool.
- Cancellations: immediate or at the end of the term, with a retention offer step (discount, downgrade or pause) and a reason survey.
- **Affiliates and referrals**: links, commissions (one-time or recurring), payout thresholds, payouts as credit or manual; **promotions**: coupons with every WHMCS rule type; **gift cards and credits**.
- **Quotes** for custom deals, accepted online and converted into orders.

### 7.17 Invoicing, payments, tax and dunning

**Parity**: WHMCS-7 (billing and invoicing), WHMCS-8 (automation), WHMCS-12 (financial reports).

**Invoicing and ledger**

- Invoices with lines, taxes, discounts and credit applied; states: draft, open, paid, void, uncollectible; **credit notes and debit notes** for corrections; proforma documents.
- **Sequential numbering per legal entity and series** (legal requirement in many countries); multiple **legal entities and brands** in one install.
- **Double-entry ledger** behind every money movement: payments, refunds, credits, write-offs and chargebacks always balance; reconciliation reports per gateway; exports to accounting tools (Xero, QuickBooks, Odoo and others through plugins).
- PDF templates per brand and language.
- **E-invoicing for Europe** (a priority market, where B2B e-invoicing is becoming mandatory country by country: Belgium since January 2026, Poland's KSeF during 2026, France from September 2026, Germany's issuing obligations phasing in from 2027):
  - invoices are stored in the **EN 16931** semantic model from the start, so every legal field is captured;
  - built-in output as **Factur-X/ZUGFeRD** (PDF with embedded XML) and **UBL** (Peppol BIS Billing 3.0);
  - sending through a **Peppol access point** provider plugin, and country clearance platforms (Poland's KSeF, France's approved platforms) as plugins;
  - receiving supplier e-invoices is out of scope (Innkeeper issues invoices, it is not an accounts-payable tool).

**Payments ("embedded fintech")**

- Gateway plugin SDK. Gateways chosen for the priority markets (USA and Europe):
  - **First (v0.3)**: **Stripe** (Payment Element: cards, Apple Pay, Google Pay, Link, ACH Direct Debit in the US, SEPA Direct Debit, iDEAL, Bancontact, BLIK, EPS and other European methods), **PayPal** (with vaulting for renewals), bank transfer with reference matching (IBAN and US wire), manual and offline payments.
  - **By 1.0**: **GoCardless** (bank debit in the EU and UK), **Mollie** (popular in the Benelux and Germany), **Authorize.net** and **Braintree** (common with US hosts).
  - **Community plugins**: other regions and providers (Adyen, Checkout.com, BTCPay Server for crypto and more).
- **Merchant-of-record option** (for example Paddle) for hosts that do not want to handle global sales tax themselves.
- **Stored payment methods as gateway tokens only**: Innkeeper never sees card numbers, which keeps PCI DSS scope at the lightest level (SAQ A). Default and backup methods per customer; card updates through the gateway's account updater where available.
- **SCA and 3-D Secure** handled by the gateway, with off-session (merchant-initiated) renewals.
- **Payment routing**: choose the gateway by currency, country or amount, with failover to a second gateway when one is down.
- **Customer wallet**: prepaid credit, auto top-up, credit applied automatically.
- **Payment platform for resellers** (after 1.0): resellers connect their own Stripe account (Stripe Connect), and the host can take a platform fee.

**Tax**

- **Europe (built in)**: EU VAT rates per country (kept up to date in a versioned rate table), B2B reverse charge with **VAT number validation** (VIES), **OSS** reporting for B2C sales across EU countries, UK VAT with HMRC number validation, Swiss and Norwegian VAT, inclusive or exclusive prices, rounding rules per country.
- **USA**: sales tax rules differ by state and by product (hosting and software are taxed in some states and not others), and obligations depend on economic nexus. Innkeeper does not maintain its own US rate tables: it uses **Stripe Tax** first (also usable in Europe), with TaxJar and Avalara plugins later. Exemption certificates are stored per customer.
- **Merchant of record** (Paddle, see above) remains the simplest option for small hosts selling across many US states and countries.

**Dunning and automatic suspension**

- **Smart retries**: retry schedules that depend on the decline reason (soft or hard decline), timing optimisation, and an automatic switch to the backup payment method.
- **Pre-dunning**: card-expiry reminders and "renewing soon" emails.
- **Reminders** by email (and SMS or WhatsApp through plugins), plus a payment banner in the Customer panel with a 1-click pay button.
- **Policies per product**: grace period, then **suspension** (soft: panel read-only with a banner; hard: suspension page at the edge, mail and FTP logins disabled), then **termination** after N days with a final backup kept for M days; automatic **unsuspension** within seconds of payment.
- Late fees (optional), write-offs, collections export.
- **Dunning analytics**: recovered revenue, failure reasons, retry success by day.

### 7.18 Domains and registrars

**Parity**: WHMCS-6 (registration, transfer, renewal, sync, pricing, add-ons, management) and WHMCS-3 domain search.

**Design**

- **Registrar plugin SDK** covering: availability and pricing (including premium), register, transfer (with EPP code), renew, restore from redemption, nameservers, child nameservers (glue), contacts (with ICANN verification status), registrar lock, EPP code retrieval, ID protection, DNSSEC DS records, TLD-specific fields, sync (status and expiry), transfer-out handling.
- **First registrars (v0.3)**, chosen for the USA and Europe: **OpenSRS** (Tucows, strong in North America), **Openprovider** (Netherlands, strong with European hosts), **CentralNic Reseller** (RRPproxy, Germany, wide ccTLD coverage).
- **By 1.0**: Enom, Namecheap, Name.com, InterNetX, Realtime Register.
- **Community plugins**: Dynadot, Gandi, OVHcloud, Porkbun, NameSilo, Internet.bs, ResellerClub/LogicBoxes, GoDaddy (subject to its API access rules), and a generic **EPP** client for direct registry connections.
- **TLD pricing**: import cost prices from registrars, margin rules (percentage, fixed, rounding to .99), per-currency and per-client-group prices, promotions, premium domain handling, grace and redemption fees.
- **Domain search**: fast availability across chosen TLDs, **AI name suggestions** (when an AI provider is configured), bulk search, IDN support.
- **Automation**: auto-renew from the wallet or saved payment method, renewal reminders, expiry sync, transfer status tracking, automatic DNS and DS record setup when the domain uses Innkeeper DNS.
- Customer self-service: nameservers, contacts, lock, EPP code, DNS, email forwarding, ID protection, bulk actions; **domain portfolio** view for customers with many domains.

### 7.19 Support desk, knowledge base and status page

**Parity**: WHMCS-9 (tickets, departments, predefined replies, escalations, piping, knowledgebase, announcements, downloads, network issues) and WHMCS-10 support screens.

**Design**

- **Unified inbox**: tickets from the panel, email (IMAP fetch, piping or inbound webhooks), contact forms and (after 1.0) a live-chat widget.
- Departments, priorities, statuses, **SLA policies** (first response and resolution targets with breach alerts), assignment rules (round robin, skills, load), tags, custom fields, internal notes and @mentions, collision detection, merge and split, CC, attachments scanned for malware, satisfaction ratings, escalation rules, auto-close, spam control.
- **Context sidebar**: the customer's services, nodes, recent errors, resource faults, invoices, payment status and recent tickets, so agents rarely need to search. One click opens the customer's site, logs or a "view as customer" session.
- **Macros** (canned replies with actions, for example "reply, add tag and close").
- **Knowledge base**: categories, articles with versions, translations, search, feedback; **suggested articles** while a customer writes a ticket (deflection).
- **Announcements** and **downloads** (public, or restricted to product owners).
- **Status page** from §7.13, linked to tickets ("12 tickets mention web-04").

### 7.20 AI concierge

AI features stay **off and hidden until an admin adds at least one provider key** in *Settings → AI*. Each feature can then be turned on, assigned a model and given a budget.

**Providers**

- Adapters built on the official SDKs: **Anthropic (Claude)**, **OpenAI (ChatGPT models)**, **Google (Gemini)**, **Mistral**, plus any **OpenAI-compatible endpoint** (Ollama, vLLM, LM Studio) for self-hosted models and data that must stay on premises. Cloud-hosted variants (Amazon Bedrock, Google Vertex AI, Azure) through the same adapters.
- **Model discovery**: model lists and capabilities are fetched from each provider's models API, so new models appear without an Innkeeper update. Per-feature routing: a fast, low-cost model for triage and classification, a stronger model for troubleshooting; fallback to a second provider on errors or refusals.

**Features**

| Feature | What it does | Who sees it |
|---|---|---|
| Ticket reply drafts | Drafts an answer using the ticket, the customer's context (services, recent errors) and the knowledge base; the agent edits and sends | Support staff |
| Auto-replies | Sends replies automatically for chosen categories when confidence is high (off by default), always signed as automated | Customers |
| Triage | Category, priority, sentiment, language detection and translation in both directions | Support staff |
| Summaries | Thread summaries, handover notes, daily support digest | Support staff |
| Fix suggestions | Proposes a fix with one-click actions (restart a service, raise a limit, renew a certificate) that a human approves | Support staff, sysadmins |
| Troubleshooting copilot | Chat with a node or an account: it reads metrics, logs, configs and service status through read-only tools and explains what is wrong | Sysadmins |
| Health advisor | Daily report that prioritises findings from deterministic checks and anomaly detection, explains them and suggests fixes | Sysadmins |
| Customer assistant | In the Customer panel: explains errors, guides DNS and email setup, answers billing questions, with tools limited to that customer's own resources | Customers (optional) |
| Domain suggestions | Name ideas in domain search at checkout | Customers |
| Knowledge base drafts | Turns resolved tickets into draft articles | Support staff |

**Design notes**

- **Tools, not free text**: the copilot uses a registry of typed tools with strict JSON schemas (for example `get_service_status`, `tail_logs` with redaction, `query_metrics`, `test_config`, `dns_lookup`, `check_tls`, `list_recent_deploys`, `mail_queue_stats`). Read-only tools run directly. **Write tools only create a proposal** that a human approves; then the orchestrator runs it as a normal, audited job.
- **Deterministic first**: the health advisor is a rules engine (disk, inodes, swap, certificate expiry, outdated PHP, mail queue growth, blocklists, kernel updates, database tuning) plus statistical anomaly detection; the model explains and prioritises, it does not invent findings.
- **Retrieval**: the knowledge base, documentation and resolved tickets are indexed in PostgreSQL (pgvector) with a configurable embedding model (a local model by default, or a provider that offers embeddings).
- **Prompt-injection defence**: ticket and customer content is treated as untrusted data; in those contexts only read-only tools are available, and every action still needs approval.
- **Privacy**: redaction of secrets, passwords, card numbers and (optionally) personal data before sending; a per-feature setting for which data may leave the server; customers can opt out; a clear notice of which provider processes data.
- **Cost control**: token accounting per feature, monthly budgets with hard stops, prompt caching for stable prefixes (system prompt, tool definitions, knowledge base context), and batch APIs for non-urgent bulk work (nightly reports, backlog classification) where the provider offers them.
- **Quality**: an evaluation set of real (anonymised) tickets and incidents that runs before changing a model or prompt; feedback buttons on every AI output; full log of prompts, tool calls and outputs, with retention settings.

### 7.21 Resellers and white-label

**Parity**: WHM Resellers, ACLs, IP delegation, nameservers, usage views (WHM-6); WHM branding (WHM-16); WHMCS reseller products.

**Design**

- A **reseller** is an organization with child organizations. Reseller plans set resource pools (disk, bandwidth, accounts, nodes or node pools) with optional overselling rules, and a feature set (which modules and plan features the reseller may offer).
- **White-label**: logo, colours (with contrast checks), panel domain (`panel.reseller.com` with automatic TLS), vanity nameservers, email sender domain and templates, knowledge base, status page.
- **Reseller commerce**: own catalogue and prices (within the parent's limits), own storefront, own invoices and tax settings; payments through the host's gateway or the reseller's own account (Stripe Connect after 1.0).
- Reseller staff and roles, support tickets that can escalate to the host, usage and margin reports.

### 7.22 Notifications and communications

**Parity**: WHMCS email templates, notifications and mass mail (WHMCS-14, WHMCS-11); WHM Contact Manager (WHM-5).

**Design**

- An **event bus** (every domain event, about 300 types at 1.0) feeds **notification rules**: who is told, through which channel, with which template.
- **Channels**: email (system MTA, SMTP, OAuth for Google and Microsoft, or SES, Postmark and Mailgun), SMS (Twilio, Vonage and others), Slack, Discord, Teams, Telegram, web push (PWA), webhooks.
- **Templates**: responsive email templates per brand and language, edited in a block editor with live preview and test sends, merge fields with autocomplete, version history.
- **Customer preferences**: which notifications they receive and where; legal and security notices cannot be turned off.
- **Campaigns**: segment-based mass email (all customers on plan X on node Y), with marketing-consent rules and unsubscribe handling.

### 7.23 Extensibility: API, CLI, webhooks and plugins

**Parity**: WHM API 1, UAPI and hooks (WHM-26, CP-10); WHMCS API, hooks and module types (WHMCS-15).

**Design**

- **Public API** ([ADR-0057](adr/0057-for-other-programs.md)): what programs of others need, as REST/JSON with OpenAPI 3.1, with keys that can do what is ticked, idempotency keys, rate limits, and a promise of what stays. Built in P3. Later: **OAuth 2.1** for apps that many hosts use, and MCP for AI agents.
- **Webhooks**: signed by Standard Webhooks, retried with backoff, with a delivery log and replay. Built in P3, for the host. Later: for customers.
- **CLI `ik`**: admin and customer commands, JSON output for scripts, `ik deploy`, `ik logs -f`, `ik ssh`, `ik db shell`.
- **SDKs**: tools make them from the OpenAPI document. Later, ours: TypeScript, Go, PHP and Python; a **Terraform provider** after 1.0.
- **Plugins**:
  - *Types*: payment gateway, registrar, provisioning (VPS, licences, other panels), DNS provider, backup destination, tax, fraud, notification channel, AI provider, App Catalog source, report, UI extension, event hook.
  - *Runtimes*: in 1.0, plugins compiled into Innkeeper behind the public interfaces, and **remote apps** over webhooks and OAuth. After 1.0: **WebAssembly** plugins (run in-process with wazero, with explicit capabilities) for hooks and small modules, and **out-of-process plugins** over gRPC in any language, including PHP, so the WHMCS module community can port its work.
  - *UI extensions*: sandboxed iframes with a message bridge and the Innkeeper design system as web components, mounted in defined extension points (service page tabs, dashboard widgets, settings pages).
  - **Marketplace**: a registry of signed plugins with compatibility metadata and reviews.

### 7.24 Reports and business analytics

**Parity**: all WHMCS-12 reports and WHM usage views.

**Design**

- Financial: MRR and ARR, net revenue retention, churn (logo and revenue), LTV, cohorts, revenue by product, brand and reseller, AR aging, tax liability (including OSS), gateway reconciliation, refunds and disputes, dunning recovery.
- Operational: accounts per node, utilisation and forecast, **margin per node**, top resource users, provisioning times and failures, migration history.
- Support: volumes, first response and resolution times, SLA breaches, CSAT, agent performance, AI deflection and draft acceptance rates.
- Every report: filters, saved views, CSV and XLSX export, scheduled email delivery; a read-only SQL-free **metrics API** for BI tools.

### 7.25 Localisation, accessibility and theming

- **i18n**: ICU message format, locale-aware dates, numbers and currencies, translations managed in Weblate by the community; multilingual content for products, knowledge base and emails; right-to-left layouts supported by the design system from the start.
- **Priority languages** (USA and Europe): English first; then German, French, Spanish, Italian, Dutch, Portuguese and Polish.
- **Priority currencies**: USD, EUR and GBP first; then CHF, SEK, DKK, NOK, PLN and CZK.
- **Accessibility**: WCAG 2.2 AA, full keyboard navigation, screen-reader labels, reduced-motion support, automated axe checks in CI and manual audits before 1.0.
- **Theming**: the Innkeeper brand by default; hosts and resellers set logo, colours, fonts and custom CSS for the Customer panel, storefront, emails and PDFs; dark mode everywhere.

### 7.26 Updating Innkeeper itself

**Parity**: WHM Update Preferences, Upgrade to Latest Version, System Update (WHM-1, WHM-21, WHM-24).

- Release channels: **stable**, **LTS** (12-month support), **beta**, **nightly**.
- Signed packages from apt and dnf repositories; update orchestration from the console: control plane first, then agents node by node with health gates, automatic rollback, maintenance windows.
- Database migrations are forward-only and tested on a snapshot first; automatic backup before every upgrade.
- Managed component updates (PHP, MariaDB, PostgreSQL, Postfix, Dovecot and others): security updates automatic by default, minor versions scheduled, major versions guided.

---

## 8. User experience and design system

### 8.1 Brand foundations ("The Door")

From the [brand kit](../brand/README.md) and the [logo usage guide](../brand/innkeeper-logo-usage-guide.pdf):

| Token | Value | Use |
|---|---|---|
| `color.claret` | `#76232F` | Primary: buttons, active navigation, focus accents, the logo door |
| `color.lamplight` | `#F1BE48` | The lamp: what needs somebody, and the keyhole. Nothing else ([ADR-0074](adr/0074-a-new-interface.md)). **Never for text on white** |
| `color.ink` | `#2D2926` | Words on the lamp. Text and grounds have quieter shades of it |
| `color.linen` | `#FAF6EF` | Print and brochures. The interface has a quiet grey instead, so that the lamp shows |
| Typography | **DM Sans** (Regular, Medium, Bold), monospace for code and logs | Interface and documentation |

Rules for the UI:

- Use the logo files, never retype the wordmark. Horizontal logo in headers (min 120 px wide), the symbol for the app icon, favicons and collapsed navigation (the small-size cut between 16 and 48 px). On dark backgrounds use the `on-dark` files.
- **Danger is not Claret.** Because the primary colour is a deep red, destructive actions use a separate, brighter red with an icon and explicit wording, so "Save" and "Delete" never look alike. Status colours (success, warning, danger, info) are defined as separate tokens and checked for AA contrast on white, Linen and Ink.
- Lamplight works as a fill behind Ink text, never as text colour on light backgrounds.
- A full token set (colour scales, spacing, radius, shadows, motion) is generated from these bases and published as `@innkeeper/tokens` for CSS, Tailwind and email templates.

### 8.2 Interaction principles

Since 2026-12-30 there is a [plan of the new interface](ui-plan.md), with rules of its own. The first is that yellow marks only what needs a person.

- **Task-based navigation** instead of a wall of icons: users pick *what* they want to do ("Add a site", "Create a mailbox"), not which tool to open.
- **Command palette** (Ctrl/⌘ K) and global search across customers, services, domains, invoices, tickets, nodes and settings.
- **Live feedback**: every long operation shows real-time progress and can be followed from a jobs tray; nothing is a page reload with a spinner.
- **Safe actions**: previews before destructive changes, typed confirmation for irreversible ones, undo where possible (DNS changes, file deletes, settings).
- **Empty states and onboarding checklists** that explain the next step; inline help linked to docs.
- **Explain, then act**: errors say what happened, why, and what to do, with a button to do it.
- **Responsive and installable**: everything works on a phone; the PWA supports push notifications for alerts and tickets.

### 8.3 Information architecture

**Customer panel** (one panel for hosting and billing)

| Section | Contains |
|---|---|
| Home | Health of sites, usage against plan, invoices due, open tickets, suggested next steps |
| Sites & apps | Sites, apps, deployments and previews, WordPress, App Catalog, PHP and runtimes |
| Email | Mailboxes, forwarders, filters, spam, deliverability, webmail |
| Domains & DNS | Registered domains, DNS zones, certificates |
| Databases | Databases, users, admin tools |
| Files | File manager, FTP/SFTP, WebDAV, disk usage |
| Backups | Snapshots, restores, policies |
| Monitoring | Resources, logs, analytics, uptime checks |
| Security | WAF, IP rules, malware scans, SSH keys |
| Billing | Services, upgrades, invoices, payment methods, wallet, quotes, affiliates |
| Support | Tickets, knowledge base, status, AI assistant |
| Account | Profile, team and roles, passkeys and sessions, API tokens, notifications |

A **service switcher** at the top covers customers with several hosting accounts; the panel shows only sections their products include.

**Admin console**

| Section | Contains |
|---|---|
| Dashboard | Business KPIs, infrastructure health, queue of things needing attention |
| Customers | Organizations, users, resellers, impersonation |
| Services | Hosting accounts, subscriptions, domains, bulk actions |
| Orders & billing | Orders, invoices, payments, credit notes, dunning, taxes, gateways |
| Catalogue | Products, plans, add-ons, TLD pricing, promotions, storefront |
| Support | Inbox, knowledge base, announcements, status page, macros |
| Infrastructure | Nodes, roles, placement, IP pools, migrations, edge, DNS, mail, databases |
| Security | Guard, firewall, WAF, malware, advisor, audit log |
| Monitoring | Metrics, logs, alerts, uptime |
| Automation | Jobs, schedules, workflows, webhooks |
| Reports | Financial, operational, support |
| Marketplace | Plugins, App Catalog sources |
| Settings | Profile, brands, AI, notifications, localisation, staff and roles, updates |

### 8.4 Design process

1. P0: design tokens, core components and page templates in Storybook; a clickable prototype of the setup wizard, Customer panel home and checkout.
2. People who try it: five who have never run a website and two who run servers, twice in the [phase of the new interface](ui-plan.md#decisions) (D8), and the pilot hosts.
3. A UI "definition of done": keyboard path, empty, loading and error states, mobile layout, dark mode, translations, accessibility check.

---

## 9. Security, privacy and compliance

- **Threat model** (documented in P0 and reviewed at each milestone): malicious tenants (escape, lateral movement, resource abuse), compromised customer sites (malware, spam), stolen credentials, a compromised node, supply-chain attacks, insider misuse, AI prompt injection.
- **Tenant isolation**: cgroups, namespaces and cage (§7.3); no shared writable paths; per-account PHP-FPM; rootless containers; egress controls.
- **Node trust**: mTLS with per-node certificates; a compromised node can only read the desired state of objects placed on it; secrets are delivered per object, not globally.
- **Secrets**: envelope encryption, key rotation, recovery kit at installation, optional external KMS.
- **Payments**: tokens only (PCI DSS SAQ A scope); no card data in logs; webhook signature verification; idempotent payment processing.
- **Privacy (GDPR and similar laws)**: data export and deletion for customers, retention policies, a processing record, data processing agreement templates for hosts, consent tracking for marketing, configurable data residency for AI features.
- **Rules in the priority markets** that Innkeeper helps hosts meet:

  | Rule | Where | What Innkeeper provides |
  |---|---|---|
  | GDPR | EU, UK | Export and deletion, retention policies, DPA templates, sub-processor list for AI providers, EU-only AI routing option |
  | European Accessibility Act (applies since June 2025 to e-commerce, including hosting checkout) | EU | Storefront, checkout and Customer panel built to WCAG 2.2 AA, accessibility statement template |
  | EU Data Act cloud switching rules | EU | Full export of every account (files, databases, mail, DNS, configuration), including `cpmove` format |
  | NIS2 (applies to many hosting and data-centre providers) | EU | Audit logs, incident timeline and report export, security advisor, access reviews |
  | EU VAT, OSS and e-invoicing mandates | EU | §7.17 tax engine and e-invoicing |
  | US state sales tax | USA | Stripe Tax integration, exemption certificates, merchant-of-record option |
  | CCPA/CPRA and other state privacy laws | USA | The same export, deletion and opt-out tools as for GDPR |
  | CAN-SPAM, TCPA | USA | Unsubscribe handling for marketing email, consent records for SMS |
  | PCI DSS v4.0.1 (SAQ A) | Everywhere | Gateway-hosted payment fields, strict Content Security Policy and script inventory on checkout pages |
- **Supply chain**: signed commits for releases, reproducible builds where possible, SBOMs, cosign signatures, dependency review and vulnerability scanning in CI, a target of SLSA build level 3.
- **Process**: `SECURITY.md` with a disclosure policy, security advisories, an external security audit before 1.0 and annually after, a bug bounty once funding allows.

---

## 10. Repository and engineering practices

### 10.1 Monorepo layout

```text
innkeeper/
├─ api/                 Protobuf contracts (Apache-2.0); generated OpenAPI later
├─ gen/                 generated Go code, committed (Apache-2.0)
├─ cmd/
│  ├─ innkeeper-core/   control plane
│  ├─ innkeeperd/       node agent
│  ├─ ik/               CLI
│  ├─ innkeeper-edge/   edge (Caddy-based), with its spike
│  ├─ innkeeper-gateway/ SSH/SFTP/FTP access gateway, later
│  └─ ik-cage/          account cage launcher, with its spike
├─ internal/            Go packages by domain (core, agent, cli, identity, commerce, billing, hosting, orchestrator, ai, …)
├─ roles/               reconcilers and config templates per role (web, mail, dns, db, …)
├─ plugins/             first-party plugins (gateways, registrars, DNS providers, AI providers)
├─ web/                 pnpm workspace (ADR-0008)
│  ├─ app/              the web app: /console, /panel and /store areas; embedded in innkeeper-core
│  └─ packages/         tokens and api now; ui, icons and i18n with the design system (Apache-2.0)
├─ catalog/             App Catalog manifests
├─ packaging/           nFPM definitions, systemd units, installer, repo tooling
├─ deploy/dev/          development environments (single node and 3-node cluster in VMs)
├─ test/                integration and end-to-end suites
├─ scripts/             repository checks (licence headers, …)
├─ docs/                plans, ADRs, RFCs, status, documentation site
└─ brand/               logo kit
```

Folders and binaries are added when work on them starts (ADR-0001); the storefront stays a route area of the one web app until a server-rendered storefront is built after 1.0.

### 10.2 Practices

- **Architecture Decision Records** (`docs/adr/`) for every significant choice; **RFCs** for large features, open to community comment.
- **Testing pyramid**:
  - unit tests (Go and TypeScript);
  - contract tests on the API;
  - **reconciler integration tests in real VMs or system containers** (Incus) for every supported OS, because cgroups, systemd and quotas cannot be mocked well;
  - end-to-end tests with Playwright against a 1-node and a 3-node test cluster (setup wizard, checkout to live site, migration, restore);
  - billing tests with property-based checks (the ledger always balances) and gateway sandboxes;
  - load tests (k6) and chaos tests (kill nodes during migrations).
- **CI**: lint, tests, `govulncheck`, CodeQL, Trivy, dependency review, accessibility checks, visual regression for core screens; nightly full matrix.
- **Releases**: semantic versioning, conventional commits, generated changelogs, signed artefacts.
- **Docs as part of done**: every feature ships with user docs, admin docs and API reference.
- **Project memory in the repository**: Claude does not remember earlier sessions, so the context lives in the repo: a `CLAUDE.md` with conventions and commands, the ADRs, this plan, and a `docs/STATUS.md` that records what is done, in progress and next.
- **Community**: `CONTRIBUTING.md`, code of conduct, good-first-issue labels, public roadmap board, GitHub Discussions and a chat community, monthly release notes.

---

## 11. Roadmap

The team is two: **the project owner and Claude**. That changes three things compared with Draft 1: the **order** (what brings users and donations comes first), the **scope before 1.0** (§11.4 lists what is cut) and the **way of working** (§11.1).

### 11.1 How we work together

| Area | Project owner | Claude |
|---|---|---|
| Product | Sets priorities, approves designs and scope changes | Proposes options with a recommendation, writes specs and ADRs |
| Code | Reviews and merges every pull request, tests releases on real servers | Writes code, tests and docs in small pull requests, fixes CI failures |
| Infrastructure | Pays for and manages test servers, the domain and external accounts (GitHub Sponsors, Stripe test mode, registrar sandboxes) | Writes CI, packaging, test automation and setup scripts |
| Community | Public voice: announcements, issues, donations, pilot hosts | Drafts release notes, documentation and replies for review |

**Working rules**

- **Small vertical slices**: every pull request leaves the main branch working and installable.
- **One milestone at a time**: ideas beyond the current milestone go to the backlog, not into code.
- **Extra care for sensitive code** (isolation, authentication, payments, migration): each such pull request includes a short threat note and dedicated tests, and is listed for the external audit.
- **Context lives in the repository** (`CLAUDE.md`, ADRs, this plan, `docs/STATUS.md`), because Claude starts each session without memory of earlier ones.
- **Test infrastructure**:
  - GitHub Actions, free for public repositories. Its Ubuntu runners are full virtual machines with root and systemd, enough for most integration tests.
  - Two small cloud servers (Ubuntu 24.04 and AlmaLinux 9, about €10–30 per month together) registered as self-hosted runners, for tests that need a real OS install. A third and fourth server only during cluster work (P5).
- **Costs stay near zero** until donations arrive: GitHub hosts code, CI, releases and documentation.

### 11.2 Milestones

The order is chosen for two people:

1. a **personal server** release first, because developers are the widest audience and give fast feedback;
2. then **shared hosting**, **commerce**, and **migration from cPanel and WHMCS** (the main reason hosts would switch);
3. then a **new interface**, before more pages are built in the old one ([D1 of its plan](ui-plan.md#decisions));
4. then **DevOps** features and **clusters**. P6 comes before P5 since 2026-12-30, as everybody begins with one server ([D1 of P6](p6-plan.md#decisions)).

| Milestone | Estimate | Release | Goal |
|---|---|---|---|
| **P0 · Foundations** | 2 months | – | Skeleton, CI, packaging, risky spikes |
| **P1 · Personal server** | 4 months | v0.1 alpha | One server running your own sites and apps |
| **P2 · Shared hosting on one server** | 4 months | v0.2 | Isolated accounts, Customer panel, email, DNS, AI copilot |
| **P3 · Commerce and support** | 5 months | v0.3 beta | Sell and support hosting from one server |
| **P4 · Migration and resellers** | 3 months | v0.4 | Move from cPanel/WHM and WHMCS |
| **UI · A new interface** | 2 months | with v0.4 | Every page calm, in light and dark; what needs somebody comes first |
| **P6 · DevOps** | 3 months | v0.5 | Copies and tried updates for WordPress, Git deploys, previews |
| **P5 · Cluster and live migration** | 5 months | v0.6 | Many servers, balancing, live moves |
| **P7 · Hardening and 1.0** | 3 months | **v1.0** | Security audit, scale tests, documentation |

**Total: about 31 months (more than 2.5 years) to 1.0.** Writing code is not the bottleneck; the owner's review time and testing on real servers are. The estimates assume a steady amount of review time every week. If contributors join or donations allow hiring, P5 to P7 can partly run in parallel.

### 11.3 Milestone contents and exit criteria

**P0 · Foundations**

- Monorepo, CI, deb and rpm packaging, `CLAUDE.md`, `docs/STATUS.md`, ADR-001 to ADR-008, licence files and headers.
- Control plane skeleton: passkey sign-in, organizations, roles, audit log, jobs, event outbox.
- Agent: enrollment, mTLS stream, desired-state sync, the first reconciler (Linux user and cgroup slice).
- Installer and setup wizard skeleton: all questions asked, profile stored.
- Design tokens and core components; prototypes of the wizard, Customer panel home and checkout.
- Spikes, each ending in an ADR: isolation on both OSs (including SELinux on AlmaLinux), race-free static file serving, edge routing with request holding, `cpmove` parser.
- **Exit**: on fresh Ubuntu 24.04 and AlmaLinux 9 servers, install, finish the wizard, sign in with a passkey and create a resource-limited Linux user from the UI.

**P1 · Personal server (v0.1 alpha)**

- Sites: edge with automatic HTTPS, Apache and NGINX profiles, PHP 8.1–8.5 (and 7.4 for legacy sites), static sites, domains, redirects, logs.
- Apps: Node.js and Python process apps, workers, cron jobs, Docker Compose with rootless Podman.
- Databases: MariaDB and PostgreSQL with phpMyAdmin and Adminer single sign-on.
- App Catalog with WordPress and a few container apps; basic WordPress manager (install, update, magic login).
- File manager, SFTP, SSH keys, web terminal.
- Backups with restore (local disk and S3-compatible storage).
- Monitoring basics (server and site metrics, email alerts), firewall and Guard basics.
- DNS and email are not hosted yet: the panel shows the exact records to add at an external DNS or email provider.
- Profile available: **Personal server**.
- **Exit**: from a fresh VPS, a developer runs WordPress, a Laravel app, a Node.js app and a Compose app with HTTPS and nightly backups in under 15 minutes.

**P2 · Shared hosting on one server (v0.2)**

In slices: [P2 plan](p2-plan.md).

- Accounts, plans, quotas and full isolation (§7.3), with resource charts and limit notices; staff can suspend a project ([ADR-0044](adr/0044-suspending-a-project.md)).
- Customer panel (hosting part), team members and roles.
- Email: Postfix, Dovecot, Rspamd, Roundcube, deliverability tools.
- Authoritative DNS (PowerDNS) with DNSSEC. FTP comes with P4 ([D3](p2-plan.md#decisions)).
- WAF, malware scanning, first version of the security advisor.
- **AI foundation**: provider adapters, settings, budgets, redaction, audit log; the admin **troubleshooting copilot** and **health advisor**, with read-only tools.
- Profile available: **Personal shared**.
- **Exit**: 200 test accounts on one 8-core server pass the noisy-neighbour tests; restoring any object works; email passes SPF, DKIM, DMARC and reverse DNS checks.

**P3 · Commerce and support (v0.3 beta)**

In slices, with what comes later: [P3 plan](p3-plan.md).

- Catalogue, one-page checkout with Apple Pay, Google Pay and passkey sign-up, subscriptions, proration.
- Invoices with the ledger, credit notes, numbering series, the EN 16931 model with Factur-X. UBL comes with Peppol, after `v0.3` ([D6 of P3](p3-plan.md#decisions)).
- Tax: EU VAT with VIES and OSS, UK VAT, Stripe Tax for the USA.
- Gateways: Stripe, which brings PayPal in most of Europe, bank transfer, manual payments.
- Dunning, automatic suspension and unsuspension, termination.
- Domains: registrar SDK with Openprovider and OpenSRS; TLD pricing; domain search with AI suggestions.
- Support desk with saved answers, help pages, news, status page; AI ticket drafts and triage.
- Keys for other programs, an API as REST with its description, and signed webhooks ([ADR-0057](adr/0057-for-other-programs.md)).
- Profile available: **Commercial single server**.
- **Exit**: pilot hosts (ideally one in the USA and two in Europe) sell, bill, collect, suspend and support customers on one server; order to live site in under 60 s; ledger property tests pass.

**P4 · Migration and resellers (v0.4)**

In slices, with what comes later: [P4 plan](p4-plan.md). They are built. What is left is the exit, for which hosts are needed ([what `v0.4.0` waits for](STATUS.md#what-v040-waits-for)).

- `cpmove` import and the live WHM transfer tool with delta sync, package mapping and before-and-after site checks.
- WHMCS importer with a dry run and payment-token carry-over.
- Resellers v1: own customers, plans, branding, vanity nameservers; several brands and legal entities in one installation.
- FTP with encryption, for the habits and programs that people bring from cPanel ([D7](p4-plan.md#decisions)); mailboxes from other servers and from a list.
- A module that lets WHMCS make and end projects here, for hosts who move slowly ([D4](p4-plan.md#decisions)), and customers who bring their own site ([D9](p4-plan.md#decisions)).
- **Exit**: 200 real cPanel accounts from volunteer hosts move with over 99% passing the automated comparison; one real WHMCS database (with permission) reconciles to the cent.

**UI · A new interface (with v0.4)**

In slices, with what comes later: [plan of the new interface](ui-plan.md).

- New colours, sizes and pieces in light and dark; menus in groups, and a bar at the bottom on a phone.
- One list of what needs somebody, for the staff and for customers, each with the button that settles it.
- The customer's home and the page of a site with their pictures and page views; a site with two questions.
- A search that finds and does things.
- Every other page in the same order, from the setup to the shop.
- **Exit**: at least four of five people who have never run a website put one online, add a mailbox and bring back an older version of a page, without help, one of them on a phone; and a host settles all that waits for them from their first page.

**P6 · DevOps (v0.5)**

In slices, with what comes later: [P6 plan](p6-plan.md).

- A copy of a WordPress site and the way back to the live one, updates that are tried on a copy first, and known holes in its plugins.
- Releases that go live once they answer, without a gap, and can be taken back; from `git push`, GitHub, GitLab and Gitea/Forgejo; built on the project's own server.
- Previews for proposed changes, as small projects of their own, with a word where the change was proposed; databases that are empty, or copies without names.
- Containers from source, one copy of an image for all projects, and which registries may be used; Valkey per account; more languages and more apps in the catalogue.
- Deploying by command, and with a key that can do only that.
- **Exit**: a push to a branch produces a preview URL in under 2 minutes for reference Next.js, Laravel and Django apps, and merging removes it; an update that breaks a WordPress site is found on its copy, and never reaches the site.

**P5 · Cluster and live migration (v0.6)**

In slices, with what comes later: [P5 plan](p5-plan.md). It comes after P6 ([D1 of P6](p6-plan.md#decisions)), unless the first hosts come with several servers.

- Servers that reach each other over connections of our own, groups of servers, and places that customers can choose.
- A lost server: its projects come back on the others, from backups of every hour, which can be on a server of one's own.
- Every edge knows where each project is; sign-ins and mail follow a move; front servers for whoever wants them.
- Placement by the room that there is, proposals for evening out, emptying a server.
- Live migration with automatic rollback; plan upgrades that move accounts.
- Profile available: **Commercial shared**.
- **Exit**: a 5-node test cluster with 2,000 accounts; 100 live migrations in a row with no failed requests under load; if any non-control node is lost, its projects are back on the others, and no more than the last hour is missing ([D6 of P5](p5-plan.md#decisions)).

**P7 · Hardening and 1.0**

- External security audit (paid by donations or a grant) and fixes.
- Scale and performance tests against the 1.0 targets in §11.4.
- More gateways (our own PayPal, GoCardless, Mollie, Authorize.net, Braintree, a merchant of record) and registrars (CentralNic Reseller, Enom, Namecheap, Name.com, InterNetX, Realtime Register); affiliates, quotes and gift cards.
- What [P3 put off](p3-plan.md#what-comes-later) of the shop and the support desk. Sending e-invoices over Peppol comes before that, after `v0.3`.
- What P2 left of mail and DNS: MTA-STS and BIMI, dynamic DNS, records at other providers.
- Documentation, upgrade paths from every pre-release, LTS process, accessibility audit, the first 8 languages.
- **Exit**: v1.0 with LTS support; 10 hosts in production.

### 11.4 Cut or deferred until after 1.0

- **Control plane high availability**: 1.0 ships a single control plane with continuous backups and a tested restore runbook. Hosting keeps running while it is down (§4.2).
- **Plugin runtimes**: 1.0 supports plugins compiled into Innkeeper behind the public interfaces, plus remote apps over the API and webhooks. WebAssembly and out-of-process plugins, and the marketplace, come later.
- **Separate server-rendered storefront**: until then, the storefront is a section of the main web app with pre-rendered product pages. The embeddable checkout stays in scope.
- **Lower 1.0 scale targets**: 50 nodes and 10,000 accounts per control plane (instead of 200 and 50,000 in §4.7), raised after 1.0.
- **Later**: Terraform provider, mobile apps, live chat, mailing lists, Plesk and DirectAdmin importers, VPS provisioning, Stripe Connect for resellers, multi-region clusters, real-time malware protection, price A/B tests.

### 11.5 Funding

- **Donations**: GitHub Sponsors and Open Collective (public spending), a small dismissible "support the project" link in the Admin console, sponsor tiers for hosting companies (logo in the README and on the website).
- **Grants for open-source infrastructure**: NLnet's NGI Zero funds in Europe (check the current open calls); later, once the project is established, the Sovereign Tech Agency in Germany.
- **First spending priorities**: test servers, the project domain, then the external security audit before 1.0.
- **Commercial edition later**: the AGPL core, the Apache-2.0 plugin API and a CLA (§13) keep that option open. What goes into it (for example a hosted control plane, priority support or advanced cluster features) is decided later.

---

## 12. Risks and mitigations

| Risk | Impact | Mitigation |
|---|---|---|
| Scope equals three mature products, with a team of two | Very long timeline, burnout | Milestones with exit criteria; personal-server release first to build a user base; explicit cuts (§11.4); plugin SDK and good docs to attract contributors |
| Only one human (bus factor of one) | Project stalls if the owner is unavailable | Everything documented in the repository; public roadmap; invite co-maintainers once v0.2 has users |
| Review becomes the bottleneck | Slow progress or unreviewed code | Small pull requests, high automated test coverage, CI on real servers, review checklists |
| Tenant isolation flaws | Security incidents | Spikes in P0, kernel features instead of custom kernel modules, fuzzing of the cage, external audit before 1.0 |
| Email deliverability problems on new installs | Unhappy hosts | Deliverability checks in setup, smart-host option, outbound IP pools, abuse detection |
| Billing errors | Money and trust lost | Double-entry ledger, property tests, gateway sandboxes, reconciliation reports, dry runs for imports |
| EU e-invoicing and US sales tax rules keep changing | Non-compliant invoices | EN 16931 model from day one, versioned tax tables, Stripe Tax for the USA, plugins for country platforms |
| Live migration edge cases (write-heavy sites, huge mailboxes) | Downtime | Delta convergence checks, maximum hold time, scheduled fallback with a maintenance page, rollback |
| AI misuse, cost or privacy issues | Incidents, bills | Off by default, approval for every action, budgets, redaction, evaluation set |
| Adoption against free panels and cPanel inertia | Slow growth | One-click migration from cPanel and WHMCS, savings calculator, pilot hosts in the USA and Europe |
| Trademark conflict for the name | Rebrand cost | Deferred by the owner; revisit before a public launch or the commercial edition |

---

## 13. Decisions for the project owner

### 13.1 Decided

| Decision | Answer | What it changes |
|---|---|---|
| Licence | **AGPL-3.0** for server components, **Apache-2.0** for SDKs, plugin API, API contracts and design system | `LICENSE` and `LICENSING.md` added; brand assets stay all rights reserved |
| Funding | **Donations now, a commercial edition later** | §11.5; a CLA is needed before outside contributions |
| Team | **The owner and Claude** | §11 reworked: about 2.5 years to 1.0, scope cuts in §11.4 |
| First operating systems | **Ubuntu 24.04 LTS and AlmaLinux 9** | CI on both; SELinux policy module for AlmaLinux |
| Priority markets | **USA and Europe** | Gateways (§7.17), tax and e-invoicing (§7.17), registrars (§7.18), languages and currencies (§7.25), compliance (§9) |
| Project domain | **Not registered yet** | `<project-domain>` placeholder; GitHub Releases and Pages until then |
| Trademark search | **Ignored for now** | Kept in the risk list (§12) |

### 13.2 Still open

1. **CLA**: which agreement and tool. Recommendation: Apache-style individual and corporate CLAs, collected automatically on pull requests with CLA Assistant. Needed before the first outside contribution.
2. **Domain**: register one before the v0.1 alpha, because the installer URL and package repositories depend on it.
3. **Test servers**: which cloud provider (any provider with Ubuntu 24.04 and AlmaLinux 9 images works; Hetzner is among the cheapest in Europe).
4. **Pilot hosts** for v0.3: ideally one in the USA and two in Europe.

---

## 14. Next steps

| # | Step | Who |
|---|---|---|
| 1 | Set up GitHub Sponsors and/or Open Collective | Owner |
| 2 | Rent two small test servers (Ubuntu 24.04, AlmaLinux 9) and register them as self-hosted GitHub Actions runners | Owner, with a setup script from Claude |
| 3 | Draft ADR-001 to ADR-008 (language and layout, API contract, desired-state model, agent transport, isolation, edge, data stores, frontend) | Claude drafts, owner approves |
| 4 | Scaffold the monorepo (§10.1): Go module, web workspace, CI, packaging, `CLAUDE.md`, `docs/STATUS.md`, licence headers, Apache-2.0 licence files | Claude |
| 5 | Spikes: isolation on both OSs, edge routing with request holding, `cpmove` parser | Claude writes, CI and test servers run them |
| 6 | Design tokens from the brand kit, core components, prototypes of the wizard, panel home and checkout | Claude, owner reviews |
| 7 | GitHub milestones and issues for P0 and P1 | Claude, when asked |
