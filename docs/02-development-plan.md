# Innkeeper development plan

> **Innkeeper**: open-source hosting, from server to invoice.
> One product that does what WHM, cPanel and WHMCS do together, rebuilt for clusters, containers and modern payments, with one panel per customer.

| | |
|---|---|
| **Status** | Draft 1, for discussion |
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
14. [First 30 days](#14-first-30-days)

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
10. **Commercial only**: legal entity and address, logo and colours, base currency, tax regime (for example EU VAT with OSS), invoice numbering series, payment gateway (Stripe connects through OAuth in about a minute), starter plans to edit, storefront domain.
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
| **control** | innkeeper-core, PostgreSQL, metrics and logs stores | 3 replicas with PostgreSQL HA (Patroni) or an external managed PostgreSQL |
| **edge** | Innkeeper Edge (Caddy-based): TLS, HTTP/3, WAF, cache, routing, suspension pages, request holding | Add edge nodes; public IPs float between them (VRRP) or use anycast/BGP |
| **web** | Apache httpd or NGINX origin, PHP-FPM pools, app processes, rootless containers, cron, SSH and SFTP | Add web nodes; accounts are placed and balanced |
| **database** | MariaDB or MySQL, PostgreSQL, optional Valkey | Add database nodes; databases are placed per account; replicas for HA |
| **mail-mx** | Postfix inbound, Rspamd, ClamAV | Add MX nodes behind DNS MX priorities |
| **mail-store** | Dovecot mailbox storage, Sieve, CalDAV/CardDAV | Shard mailboxes across store nodes behind a Dovecot proxy |
| **mail-out** | Postfix submission and relay with outbound IP pools | Add relays; per-account and per-IP reputation |
| **dns** | PowerDNS Authoritative | Two or more nodes (ns1, ns2…), optional external secondaries |
| **backup** | Backup repository server (restic REST server) or a gateway to object storage | Add nodes or use S3-compatible storage |
| **build** | Rootless BuildKit, buildpacks, preview environment builds | Add runners; jobs are queued |
| **gateway** | Access gateway: SSH/SFTP proxy that routes by username, FTP proxy, webmail | Add gateways behind the same hostnames |

On a single server, every role runs on one node.

### 4.5 Networking

- **Private overlay**: Innkeeper sets up an encrypted **WireGuard mesh** between nodes automatically, so east-west traffic (edge to web, web to database, mail sync) stays private even across providers and data centres. Existing private networks can be used instead.
- **Stable public endpoints**: public IPs (shared and dedicated) live on **edge** nodes, not on web nodes. Edges route by SNI and Host to whichever web node currently runs the site. That is what lets an account move between nodes **without changing its IP or DNS**.
- **Real client IP** reaches the origin through the PROXY protocol and trusted forwarding headers.
- **SSH and SFTP** go through the access gateway, which authenticates the user and proxies to the right node, so hostnames and credentials survive migrations. **IMAP and POP3** go through a Dovecot proxy. **SMTP submission** goes through the mail-out role.
- **Outbound IPs**: per-node by default; dedicated outbound IPs for mail per account on mail-out nodes.
- **IPv6** everywhere, with per-account IPv6 addresses optional.

### 4.6 Data stores

| Data | Store |
|---|---|
| Business data, specs, jobs, audit log, AI retrieval index (pgvector) | PostgreSQL |
| Metrics (hosts, services, per-account resources, business KPIs) | VictoriaMetrics |
| Logs (access, error, mail, audit export) | VictoriaLogs |
| Secrets (database passwords, API keys, gateway tokens) | PostgreSQL, encrypted with envelope encryption; the key-encryption key is in a file or TPM, or in an external KMS (OpenBao or HashiCorp Vault transit) |
| Uploaded files (ticket attachments, invoices PDF, downloads) | Local storage or S3-compatible object storage |
| Account files | Local XFS or ext4 with project quotas on the web node |

### 4.7 Scale and performance targets for 1.0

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
| FTP, SFTP, WebDAV | **SFTPGo** on web nodes, behind the Innkeeper access gateway | Virtual users mapped to account UIDs, quotas, FTPS, WebDAV for "Web Disk" |
| Backups | **restic**, one repository per account; **mariabackup** and **pgBackRest** for database nodes | Encrypted, deduplicated, incremental; works with S3-compatible storage, SFTP and REST server |
| Firewall | **nftables** through its native API | Per-account egress rules, cluster-wide bans |
| Filesystem cage | **bubblewrap** plus systemd sandboxing | Mature namespace tooling (used by Flatpak) instead of a kernel module |
| Observability | **VictoriaMetrics**, **VictoriaLogs**, **OpenTelemetry** | Small footprint, PromQL-compatible |
| Frontend | **TypeScript**, **React**, **Vite**, **TanStack Router and Query**, **Tailwind CSS**, **Radix UI** primitives, generated Connect client | Fast, typed, accessible components |
| Storefront | Server-rendered React (React Router framework mode) with theme packages, a headless Storefront API and an embeddable checkout | SEO, themes, and embedding into WordPress or any site |
| Packaging | deb and rpm built with **nFPM**, signed apt and dnf repositories, **cosign** signatures, SBOMs | Native updates through the OS package manager |
| Supported OS | MVP: **Ubuntu 24.04 LTS** and **AlmaLinux 9**. By 1.0: Debian 13, Ubuntu 26.04 LTS, AlmaLinux and Rocky Linux 10. x86_64 and arm64 | One distribution per family first, so the test matrix stays small |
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
- **Rebalancer**: detects imbalance and hot spots, proposes migrations, and in automatic mode runs them within maintenance windows and limits (for example, at most 2 at a time).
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
- **Web server file access**: home directories are readable only by the owner and the web server group; PHP runs as the account user inside its cage; the origin web server is built with race-free symlink protection (as cPanel's EasyApache does). This is validated in a Phase 0 spike, with a per-account static file server as the fallback design.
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
- **WordPress manager** (replaces WP Toolkit), built on WP-CLI: inventory of all WordPress sites, core, plugin and theme updates with **smart updates** (update a staging clone, compare screenshots, then apply), staging and sync back, cloning, security hardening, maintenance mode, search and replace, debug toggles, vulnerability alerts from a public feed, magic login.

### 7.6 Git deployments and preview environments

**Parity**: cPanel Git Version Control with `.cpanel.yml` deployments (CP-2).

**Design**

- **Sources**: push to a built-in Git remote (`git push innkeeper main`), or connect **GitHub, GitLab, Bitbucket, Gitea or Forgejo** (app or OAuth integration with webhooks).
- **Build**: on build nodes in rootless, isolated containers; auto-detection (PHP with Composer, Node.js, Python, Go, static site generators) or a Dockerfile; optional `innkeeper.yaml` for build, release and post-deploy commands, health checks and workers; build cache; live build logs.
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
- **FTP/FTPS, SFTP and WebDAV** accounts with directory limits and quotas, active sessions with a disconnect action, ready-made client configurations.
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
- **Databases**: usually not moved, because they live on database nodes. When they must move: replication-based copy with catch-up, then a cutover inside the same hold window.
- **Mail**: mailboxes on mail-store nodes move with `dsync`, then the Dovecot proxy routing switches.
- **Containers and apps**: volumes synced like files, images pulled on the target before cutover.
- **Safety**: preflight checks (capacity, versions, runtimes), automatic rollback if health checks fail, and a configurable maximum hold time; if the delta does not converge (a very write-heavy site), the admin can schedule the move or accept a short maintenance page.
- **Triggers**: manual, plan upgrade ("upgrade to Business" can move the account to a premium node pool), node drain, rebalancer policy, sustained resource saturation.
- **Billing**: the service's node and plan are updated in the same saga; upgrades create prorated invoices or credit.

### 7.15 Migration suite (moving to Innkeeper)

**Transfer tool from WHM/cPanel** (replaces WHM-15, works in the other direction):

- **Connect a source server** with a WHM API token plus SSH, or **upload `cpmove` archives**.
- **Discovery**: list accounts, packages, resellers, domains, disk usage, PHP versions and mail volume; mark conflicts (existing domains, usernames).
- **Package mapping**: WHM packages to Innkeeper plans (automatic suggestions); feature lists to plan features.
- **What moves**: home directories, document roots and domains (addon, sub, parked and alias), databases with users and grants (password hashes kept), mailboxes (maildir), forwarders, filters, autoresponders, catch-all, DNS zones, SSL certificates and keys, cron jobs, FTP accounts, SSH keys, PHP version and `php.ini` overrides, password hashes for panel login where possible, and reseller ownership.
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
- **Usage-based billing**: agents emit meter events (bandwidth, storage, build minutes, CPU hours for apps, preview environments); they are aggregated, rated against price tiers and included in invoices; caps and alerts prevent bill shock.

**Storefront and checkout**

- **One-page checkout**, mobile first: plan, domain search (with AI suggestions), add-ons, account and payment on one screen, with a live price summary including tax.
- **Express payments**: Apple Pay and Google Pay buttons (Apple Pay domain verification is handled automatically for each storefront domain), Link, PayPal, and local methods (SEPA Direct Debit, iDEAL, Bancontact, BLIK, Pix, UPI and others, depending on the gateway).
- **Account creation with a passkey** during checkout: no password to invent; returning customers buy with **1-click** using a saved payment method.
- **Instant provisioning screen**: "Your site is being prepared", with live steps (account, DNS, certificate, app install) and a link straight into the panel when ready.
- VAT number validation inline, address autocomplete, coupon field, order bumps and upsells, trust badges.
- **Abandoned cart recovery** emails, A/B testing of plans and prices (simple split tests).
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
- PDF templates per brand and language; **e-invoicing formats** (Factur-X/ZUGFeRD, UBL and Peppol) through plugins.

**Payments ("embedded fintech")**

- Gateway plugin SDK. First-party gateways: **Stripe** (Payment Element with cards, wallets and local methods), **PayPal** (with vaulting), **GoCardless**, **Mollie**, bank transfer with reference matching, manual and offline payments. Then Adyen, Braintree, Authorize.net, Razorpay, Paystack, Flutterwave, Mercado Pago, Checkout.com, and BTCPay Server for crypto. Regional gateways are added as plugins.
- **Merchant-of-record option** (for example Paddle) for hosts that do not want to handle global sales tax themselves.
- **Stored payment methods as gateway tokens only**: Innkeeper never sees card numbers, which keeps PCI DSS scope at the lightest level (SAQ A). Default and backup methods per customer; card updates through the gateway's account updater where available.
- **SCA and 3-D Secure** handled by the gateway, with off-session (merchant-initiated) renewals.
- **Payment routing**: choose the gateway by currency, country or amount, with failover to a second gateway when one is down.
- **Customer wallet**: prepaid credit, auto top-up, credit applied automatically.
- **Payment platform for resellers** (after 1.0): resellers connect their own Stripe account (Stripe Connect), and the host can take a platform fee.

**Tax**

- Tax rules by country and region, inclusive or exclusive prices, B2B reverse charge with **VAT number validation** (VIES, UK HMRC and others), EU **OSS** reporting, tax exemption with certificates, rounding rules per jurisdiction.
- US sales tax and other automated tax calculations through plugins (Stripe Tax, TaxJar, Avalara).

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
- **First registrars (Phase 2)**: ResellerClub/LogicBoxes, Enom, OpenSRS (Tucows), Namecheap, CentralNic Reseller (RRPproxy), Openprovider.
- **Next (Phase 6 and after)**: Name.com, NameSilo, Internet.bs, Realtime Register, Dynadot, Gandi, OVHcloud, InterNetX, Porkbun, GoDaddy (subject to its API access rules), and a generic **EPP** client for direct registry connections.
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

- **Public API**: everything the UI does, as REST/JSON (OpenAPI 3.1) and gRPC; **OAuth 2.1** (authorisation code with PKCE for apps, client credentials for integrations), scoped API tokens, idempotency keys, cursor pagination, rate limits, a versioning and deprecation policy.
- **Webhooks**: signed, retried with backoff, with a delivery log and replay.
- **CLI `ik`**: admin and customer commands, JSON output for scripts, `ik deploy`, `ik logs -f`, `ik ssh`, `ik db shell`.
- **SDKs**: TypeScript, Go, PHP and Python, generated from the API contract; a **Terraform provider** after 1.0.
- **Plugins**:
  - *Types*: payment gateway, registrar, provisioning (VPS, licences, other panels), DNS provider, backup destination, tax, fraud, notification channel, AI provider, App Catalog source, report, UI extension, event hook.
  - *Runtimes*: **WebAssembly** plugins (run in-process with wazero, with explicit capabilities) for hooks and small modules; **out-of-process plugins** over gRPC in any language, including PHP, so the WHMCS module community can port its work; **remote apps** over webhooks and OAuth.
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

- **i18n**: ICU message format, right-to-left layouts (for example Arabic and Hebrew), locale-aware dates, numbers and currencies, translations managed in Weblate by the community; multilingual content for products, knowledge base and emails.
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
| `color.lamplight` | `#F1BE48` | Accent: highlights, badges, illustrations, the keyhole. **Never for text on white** |
| `color.ink` | `#2D2926` | Text, and the dark-mode background |
| `color.linen` | `#FAF6EF` | Light backgrounds and panels |
| Typography | **DM Sans** (Regular, Medium, Bold), monospace for code and logs | Interface and documentation |

Rules for the UI:

- Use the logo files, never retype the wordmark. Horizontal logo in headers (min 120 px wide), the symbol for the app icon, favicons and collapsed navigation (the small-size cut between 16 and 48 px). On dark backgrounds use the `on-dark` files.
- **Danger is not Claret.** Because the primary colour is a deep red, destructive actions use a separate, brighter red with an icon and explicit wording, so "Save" and "Delete" never look alike. Status colours (success, warning, danger, info) are defined as separate tokens and checked for AA contrast on white, Linen and Ink.
- Lamplight works as a fill behind Ink text (for example a "New" badge), never as text colour on light backgrounds.
- A full token set (colour scales, spacing, radius, shadows, motion) is generated from these bases and published as `@innkeeper/tokens` for CSS, Tailwind and email templates.

### 8.2 Interaction principles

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

1. Phase 0: design tokens, core components and page templates in Storybook; a clickable prototype of the setup wizard, Customer panel home and checkout.
2. Usability tests with 5–8 people per persona at each phase's beta.
3. A UI "definition of done": keyboard path, empty, loading and error states, mobile layout, dark mode, translations, accessibility check.

---

## 9. Security, privacy and compliance

- **Threat model** (documented in Phase 0 and reviewed each phase): malicious tenants (escape, lateral movement, resource abuse), compromised customer sites (malware, spam), stolen credentials, a compromised node, supply-chain attacks, insider misuse, AI prompt injection.
- **Tenant isolation**: cgroups, namespaces and cage (§7.3); no shared writable paths; per-account PHP-FPM; rootless containers; egress controls.
- **Node trust**: mTLS with per-node certificates; a compromised node can only read the desired state of objects placed on it; secrets are delivered per object, not globally.
- **Secrets**: envelope encryption, key rotation, recovery kit at installation, optional external KMS.
- **Payments**: tokens only (PCI DSS SAQ A scope); no card data in logs; webhook signature verification; idempotent payment processing.
- **Privacy (GDPR and similar laws)**: data export and deletion for customers, retention policies, a processing record, data processing agreement templates for hosts, consent tracking for marketing, configurable data residency for AI features.
- **Supply chain**: signed commits for releases, reproducible builds where possible, SBOMs, cosign signatures, dependency review and vulnerability scanning in CI, a target of SLSA build level 3.
- **Process**: `SECURITY.md` with a disclosure policy, security advisories, an external security audit before 1.0 and annually after, a bug bounty once funding allows.

---

## 10. Repository and engineering practices

### 10.1 Monorepo layout

```text
innkeeper/
├─ api/                 Protobuf contracts, generated OpenAPI
├─ cmd/
│  ├─ innkeeper-core/   control plane
│  ├─ innkeeperd/       node agent
│  ├─ innkeeper-edge/   edge (Caddy-based)
│  ├─ innkeeper-gateway/ SSH/SFTP/FTP access gateway
│  ├─ ik/               CLI
│  └─ ik-cage/          account cage launcher
├─ internal/            Go packages by domain (identity, commerce, billing, hosting, orchestrator, ai, …)
├─ roles/               reconcilers and config templates per role (web, mail, dns, db, …)
├─ plugins/             first-party plugins (gateways, registrars, DNS providers, AI providers)
├─ web/                 pnpm workspace
│  ├─ apps/console/     admin console
│  ├─ apps/panel/       customer panel
│  ├─ apps/storefront/  storefront and checkout (SSR)
│  └─ packages/         ui, tokens, api-client, icons, i18n
├─ catalog/             App Catalog manifests
├─ packaging/           deb/rpm specs, systemd units, installer, repo tooling
├─ deploy/dev/          development environments (single node and 3-node cluster in VMs)
├─ test/                integration and end-to-end suites
├─ docs/                plans, ADRs, RFCs, documentation site
└─ brand/               logo kit
```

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
- **Community**: `CONTRIBUTING.md`, code of conduct, good-first-issue labels, public roadmap board, GitHub Discussions and a chat community, monthly release notes.

---

## 11. Roadmap

Assumes a core team of 8–10 people (see 11.3). With fewer people, phases stretch roughly in proportion; the order stays the same. Month numbers count from kickoff.

### 11.1 Phases

| Phase | Months | Release | Goal |
|---|---|---|---|
| **0 · Foundations** | 0–2 | – | Skeleton of everything, risky spikes done |
| **1 · Single-server hosting** | 2–7 | v0.1 alpha (M5), v0.2 (M7) | A great panel for one server, in Personal mode |
| **2 · Commerce, support and AI support** | 5–11 | v0.4 beta (M11) | Sell hosting from one server; WHMCS replaced |
| **3 · Cluster and decoupled roles** | 8–14 | v0.6 (M14) | Many nodes, balancing, live migration, AI ops |
| **4 · Modern stacks and DevOps** | 9–15 | v0.8 (M15) | Containers hardened for multi-tenant, Git deploys, previews |
| **5 · Migration suite** | 6–14 | with v0.4 and v0.6 | cPanel/WHM transfers and WHMCS import |
| **6 · Hardening and 1.0** | 15–18 | **v1.0 GA (M18)** | Security audit, scale tests, docs, LTS |

### 11.2 Phase details and exit criteria

**Phase 0 · Foundations (M0–M2)**

- Monorepo, CI, packaging pipeline (deb and rpm), dev environments (1-node and 3-node VMs).
- API contract conventions, code generation, error model, pagination, idempotency.
- Control plane skeleton: identity with **passkeys**, organizations and RBAC, audit log, jobs, event outbox.
- Agent skeleton: enrollment, mTLS stream, desired-state sync, one reconciler end to end (Linux user and slice).
- Installer and setup wizard skeleton (all questions, profiles stored).
- Design tokens, component library, Storybook, prototypes of wizard, panel home and checkout.
- **Spikes** (each with a written ADR): cgroup and cage isolation on both OS families; race-free static file serving; edge routing table with request holding; live sync and cutover of a site between two VMs; `cpmove` parser.
- *Exit*: install on a fresh VM, finish the wizard, sign in with a passkey, create a Linux user with limits through the API, see it in the UI.

**Phase 1 · Single-server hosting (M2–M7)**

- Accounts, plans and quotas; isolation (§7.3) with resource charts.
- Web: edge with automatic TLS, Apache and NGINX profiles, PHP 7.4 and 8.1–8.5, domains, redirects, error pages, logs, analytics.
- Databases (MariaDB, PostgreSQL) with phpMyAdmin and Adminer SSO.
- Email: Postfix, Dovecot, Rspamd, Roundcube, deliverability tools, filters, autoresponders, catch-all, tracking.
- DNS: PowerDNS with editor, templates, DNSSEC.
- Files: file manager, SFTP/FTP/WebDAV, SSH keys, web terminal.
- Cron jobs, backups with self-service restore, monitoring and alerts, Guard, firewall, malware scanning.
- **Own apps**: Node.js and Python process apps, Docker Compose through rootless Podman (single server), App Catalog with WordPress, WordPress manager (basic).
- Admin console and Customer panel for these features; Personal server and Personal shared profiles.
- *Exit*: v0.2 runs 200 test accounts on one 8-core node with isolation proven by noisy-neighbour tests; WordPress, Laravel, a Node.js app and a Compose app run side by side; restore of any object works.

**Phase 2 · Commerce, support and AI support (M5–M11)**

- Catalogue, storefront, one-page checkout with wallets and passkeys, subscriptions, proration, usage metering.
- Invoicing with ledger, credit and debit notes, numbering series, tax engine with VAT validation and OSS.
- Gateways: Stripe, PayPal, GoCardless, Mollie, bank transfer, manual.
- Dunning, automatic suspension and unsuspension, termination policies.
- Domains: registrar SDK and the first six registrars, TLD pricing, domain search.
- Support desk with SLAs, knowledge base, announcements, status page; notifications and templates; reports v1.
- **AI foundation**: provider adapters, settings, budgets, redaction, audit; ticket drafts, triage, summaries, domain suggestions.
- Resellers v1 (own customers, plans and branding).
- *Exit*: v0.4 beta: a real host can sell, bill, collect, suspend and support customers on one server; a full order-to-live-site flow takes under 60 s; ledger property tests pass; three pilot hosts in beta.

**Phase 3 · Cluster and decoupled roles (M8–M14)**

- Node join and roles, WireGuard mesh, edge nodes with floating IPs, access gateway, Dovecot proxy, remote database and mail roles, DNS on dedicated nodes, backup nodes.
- Placement scheduler, rebalancer, node drain, capacity forecasts.
- **Live migration** (files, databases, mail, apps) with automatic rollback; plan upgrades that move accounts.
- Control plane HA (3 replicas, PostgreSQL HA).
- **AI ops**: troubleshooting copilot with read-only tools and approval-based actions, health advisor.
- *Exit*: v0.6: a 10-node test cluster runs 5,000 accounts; killing any single non-control node loses no data and recovers automatically; 100 live migrations in a row with zero failed requests in load tests.

**Phase 4 · Modern stacks and DevOps (M9–M15)**

- Container hardening for multi-tenant use (quotas, registry policies, image scanning), Valkey per account, more runtimes (Go, Ruby, Bun, Deno), workers and schedulers.
- Build nodes, Git integrations (GitHub, GitLab, Bitbucket, Gitea/Forgejo), zero-downtime deploys, rollbacks, **preview environments** with database cloning and pull-request comments.
- App Catalog growth (container apps), WordPress smart updates and staging.
- *Exit*: v0.8: a push to a branch produces a preview URL in under 2 minutes for a reference Next.js, Laravel and Django app, and it is torn down on merge.

**Phase 5 · Migration suite (M6–M14, in parallel)**

- M6–M9: `cpmove` import and single-server transfers from WHM.
- M10–M13: WHMCS importer with dry run; live multi-server transfers with delta sync and DNS or proxy cutover.
- *Exit*: transfer 500 real-world cPanel accounts (from volunteer hosts, anonymised) with an automated before-and-after site comparison above 99% success; a WHMCS import of a real database (with permission) reconciles to the cent.

**Phase 6 · Hardening and 1.0 (M15–M18)**

- External security audit and fixes; scale tests to the §4.7 targets; performance budget work.
- Full documentation, upgrade paths from every beta, LTS process, accessibility audit, translations for the first 10 languages.
- More registrars and gateways; Terraform provider (or right after 1.0).
- *Exit*: v1.0 GA with LTS support; at least 10 production hosts.

**After 1.0**: Plesk, DirectAdmin and CyberPanel importers; VPS and dedicated server provisioning (Proxmox and others); reseller payment platform (Stripe Connect); live chat; mailing lists; object storage product; CDN integration; multi-region clusters and anycast DNS; real-time malware protection; native mobile apps.

### 11.3 Suggested core team

| Role | People | Focus |
|---|---|---|
| Platform engineers (Go, Linux) | 3 | Agent, roles, isolation, edge, migration |
| Backend engineers (Go) | 2 | Identity, commerce, billing, support, API |
| Frontend engineers (TypeScript) | 2 | Console, panel, storefront, design system |
| Product designer | 1 | UX research, design system, prototypes |
| SRE and release engineer | 1 | Packaging, CI matrix, test clusters, updates |
| Developer relations and docs | 1 | Docs, community, plugin ecosystem |

---

## 12. Risks and mitigations

| Risk | Impact | Mitigation |
|---|---|---|
| Scope is equal to three mature products built over 20+ years | Delays, burnout | Strict phase gates; Personal mode ships first to gather users; plugin SDK lets the community add gateways and registrars; parity matrix keeps priorities explicit |
| Tenant isolation flaws | Security incidents | Spikes in Phase 0, external audit, kernel features instead of custom kernel modules, fuzzing of the cage, bug bounty |
| Email deliverability problems on new installs | Unhappy hosts | Deliverability checks in setup, smart-host option, outbound IP pools, abuse detection |
| Billing errors | Money and trust lost | Double-entry ledger, property tests, gateway sandboxes, reconciliation reports, read-only dry runs for imports |
| Live migration edge cases (write-heavy sites, huge mailboxes) | Downtime | Delta convergence checks, maximum hold time, scheduled fallback with a maintenance page, rollback |
| Distribution matrix (several OS and component versions) | Test cost | One distribution per family first; packaged components behind provider interfaces; VM-based CI matrix |
| AI misuse, cost or privacy issues | Incidents, bills | Off by default, approval for every action, budgets, redaction, evaluation set |
| Adoption against free panels and cPanel inertia | Slow growth | One-click migration from cPanel and WHMCS, clear savings calculator, great docs, pilot programme with hosts |
| Trademark conflict for the name | Rebrand cost | Run the trademark search listed in the brand kit before public launch |

---

## 13. Decisions for the project owner

1. **Licence.** Recommendation: **AGPL-3.0** for the server components (keeps hosted forks open) and **Apache-2.0** for SDKs, the plugin API and the design system (so commercial plugins and integrations are allowed).
2. **Funding and business model.** For example: fully open source with paid support and a plugin marketplace, a hosted control plane service, or an open-core split. This affects which features (if any) are commercial.
3. **Team and timeline.** The roadmap assumes 8–10 people for 18 months.
4. **MVP operating systems.** Recommendation: Ubuntu 24.04 LTS and AlmaLinux 9 first.
5. **Priority markets.** Which countries and currencies matter first decides the order of payment gateways, registrars, tax rules and translations.
6. **Project domain** for the installer, docs and update repositories.
7. **Trademark search** for the name and logo (Nice class 42), as the brand kit recommends.

---

## 14. First 30 days

1. Decide the licence and add `LICENSE`, `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, `SECURITY.md`.
2. Write ADR-001 to ADR-008: language and repository layout, API contract, desired-state model, agent transport, isolation approach, edge, data stores, frontend stack.
3. Scaffold the monorepo (§10.1) with CI, linting and a hello-world build of every binary and web app.
4. Build the dev environment: a 1-node and a 3-node VM setup with one command.
5. Spike 1: account slice, quotas and cage on Ubuntu 24.04 and AlmaLinux 9, with a noisy-neighbour benchmark.
6. Spike 2: edge routing table, on-demand TLS and request holding with a 2-node live cutover demo.
7. Spike 3: `cpmove` archive parser that produces an Innkeeper account spec.
8. Design: tokens from the brand kit, core components, and prototypes of the setup wizard, Customer panel home and checkout.
9. Publish the roadmap as GitHub milestones and issues for Phase 0 and Phase 1.
