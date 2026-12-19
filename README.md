<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="brand/svg/innkeeper-horizontal-on-dark.svg">
    <img src="brand/svg/innkeeper-horizontal-color.svg" alt="Innkeeper" width="360">
  </picture>
</p>

<p align="center"><strong>Open-source hosting, from server to invoice.</strong></p>

Innkeeper is an open-source web hosting platform that combines what WHM, cPanel and WHMCS do together, in one product:

- **Server and cluster management**: web, database, mail, DNS, backup and edge roles on one server or many, run from one control plane.
- **Hosting panel**: sites, apps, email, domains, DNS, databases, files and backups, with per-account isolation built in (no extra licence).
- **Billing and support**: storefront and modern checkout, invoices, taxes, dunning, automatic suspension, domain registration, a support desk.
- **Modern workloads**: PHP and WordPress next to Node.js, Python, Go and Docker Compose apps, with Git push deployments and preview environments.
- **One panel per customer** for everything they buy and run, signed in with a passkey.
- **AI assistance** for support replies, troubleshooting and server health, turned on when an admin adds a provider key.

> **Status:** foundations (milestone P0). An installer sets up the main server and adds others, and a setup wizard chooses the installation's profile. Staff sign in with passkeys and have roles, servers join with an agent, and hosting accounts become resource-limited Linux users. Nothing is ready for real use yet. See [docs/STATUS.md](docs/STATUS.md).

## Documentation

| Document | What it covers |
|---|---|
| [Feature inventory](docs/01-feature-inventory-whm-cpanel-whmcs.md) | Every feature of WHM, cPanel and WHMCS that Innkeeper must match or replace |
| [Development plan](docs/02-development-plan.md) | Vision, setup flow, architecture, technology choices, modules, UX, security, roadmap |
| [Feature parity matrix](docs/03-feature-parity-matrix.md) | Each inventory group mapped to an Innkeeper module and roadmap phase |
| [Architecture decisions](docs/adr/README.md) | The technical choices and why they were made |
| [Status](docs/STATUS.md) | What is done and what comes next |
| [Installation](docs/admin/installation.md) | The installer: getting and checking it, the main server, secondary servers, answers in a file and upgrades |
| [Setup and Settings](docs/admin/setup-and-settings.md) | The setup questions, profiles, the Settings page and the email health checks |
| [First administrator](docs/admin/first-administrator.md) | Creating the first administrator and signing in with a passkey |
| [Staff and roles](docs/admin/staff-and-roles.md) | Inviting staff, roles, passkeys and sessions, account recovery and the audit log |
| [Background jobs](docs/admin/background-jobs.md) | Housekeeping, and seeing, retrying and cancelling background jobs |
| [Servers](docs/admin/servers.md) | Adding servers with join tokens, their status, removing them, and backing up the key file |
| [Hosting accounts](docs/admin/hosting-accounts.md) | Creating Linux users with CPU, memory and process limits, changing and removing them, and what each state means; projects and their sites in the panel |
| [The edge](docs/admin/edge.md) | The web server in front of every site: certificates, the routing table, static sites, and its settings |
| [Apache and PHP](docs/admin/apache-and-php.md) | What Innkeeper installs and configures for PHP sites, and how to look at it |
| [Databases](docs/admin/databases.md) | A project's MariaDB and PostgreSQL databases and users, their passwords and how sites connect |
| [SSH, files and the terminal](docs/admin/ssh-and-files.md) | A project's SSH keys, how to connect over SSH and SFTP, and what Innkeeper changes in the server's OpenSSH |
| [Design system](docs/design-system.md) | The component library, Storybook, the rules every screen follows and the panel and checkout prototypes |
| [Releases](docs/releases.md) | Versions, how a release is made, what it contains, and how to check its signature or rebuild it |
| [Threat notes](docs/security/) | Threats and mitigations for sensitive areas, such as identity |
| [Contributing](CONTRIBUTING.md) | Building from source, reporting issues, conventions |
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
