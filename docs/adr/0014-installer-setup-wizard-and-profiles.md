# 0014. Installer, setup wizard and setup profiles

- **Status**: Accepted (2026-12-13)
- **Date**: 2026-12-13

## Context

The plan (§3) describes three parts of a first install:

- a one-line **installer** with preflight checks and an unattended mode;
- a **setup wizard** of 12 steps;
- **setup profiles** that turn features on or off.

P0 asks for their skeleton: "all questions asked, profile stored". The P0 exit test installs on fresh Ubuntu 24.04 and AlmaLinux 9 servers, finishes the wizard, signs in with a passkey and creates a resource-limited Linux user.

What exists already:

- `innkeeper-core` makes a one-time setup link while no user exists (ADR-0009), and `/setup` creates the first administrator with a passkey.
- The `innkeeper` and `innkeeper-agent` deb and rpm packages install the binaries, the systemd units and `/etc/innkeeper/core.env`.
- A server joins with `innkeeperd join <token>` (ADR-0012).

Some things are not settled yet:

- No project domain is registered, so there are no signed apt or dnf repositories and no `get.<domain>` address.
- How a fresh server gets a host name and a certificate for passkeys is ADR-0009's open question; the edge spike (ADR-0006) will answer it.

## Decision

1. **The wizard comes in two parts, and the first administrator comes early.**
   - On `/setup`, with the setup link: **Welcome and language** (English only for now), then **Main or secondary server**, then the **first administrator** with a passkey, as in ADR-0009.
     - If this is a secondary server, the page shows how to add it to the main installation instead: make a join token there and run the installer with `--join`. Nothing is stored.
   - Signed in, at `/console/setup`:
     - **Purpose**, then **Hosting model**: these two give the profile;
     - **Roles of this server**;
     - **Server identity**;
     - **Email health**;
     - **Backups**;
     - **Business** (commercial profiles only);
     - **AI**;
     - **Review and finish**.
   - This changes the plan's order, where the administrator comes at step 7. With the administrator first, every answer is written by a signed-in owner, never by whoever holds the setup link. The link's 24-hour window ends as soon as the administrator exists.
   - Each step saves when the person moves on, so the wizard can be left and resumed. Until setup is finished, people allowed to manage settings land on the wizard when they open the console. Everyone else sees a notice.

2. **Answers and the profile are stored on the installation.**
   - The `installation` row gains:
     - `answers`: the protojson of `innkeeper.setup.v1.SetupAnswers`;
     - `profile`;
     - `setup_finished_at`;
     - `updated_at`.
   - The contract checks the answers, so the API, the console and the unattended file share one schema.
   - **Profile** = purpose × hosting model:

     | | Manage only this server | Shared hosting |
     |---|---|---|
     | **My own apps and sites** | Personal server | Personal shared |
     | **A commercial hosting service** | Commercial single server | Commercial shared |

   - **Features** follow from the profile, in code (`internal/setup`), as a list of names: `commerce`, `support`, `customers`, `multi_server` and `resellers`, from the table in plan §3.3.
     - Every signed-in user can read the profile and features (`GetInstallation`).
     - The console hides sections that the profile turns off.
     - AI features are not a profile feature: they follow whether an AI key is set.
   - Purpose and hosting model can change freely until setup is finished. After that they are fixed until the guided profile migration exists (plan §3.3; from a personal server to a shared one and back since [ADR-0035](0035-plans-and-a-fair-share.md)), and so are this server's roles until the Servers page can change roles. Every other answer can still be changed in **Settings**.
   - `GetSetup` returns the **issues**: each answer that setup still needs, with its step. The review step and `FinishSetup` use the same list.

3. **Secrets in answers are write-only.**
   - The S3 secret key and the AI provider key are sealed with the key-encryption key, like the internal CA's key (ADR-0012), and kept in a `settings_secrets` table.
   - The API only says whether each one is set. Answers, the audit log and API responses never contain them.
   - An OpenAI-compatible endpoint (such as a local Ollama) may need no key; every other provider does.

4. **Some answers come with what the server can see.**
   - **Detected server**: the control plane offers its host name, its interface addresses (public or private) and the public URL's host as defaults. When it has only private IPv4 addresses, it says the server is probably behind NAT and asks for the public address.
   - **Email health**, on request:
     - whether the server can open TCP port 25 to the mail servers of a large provider (the MX hosts of `gmail.com`, reading the greeting and then quitting);
     - whether each public address has reverse DNS that points back to it.
   - Results are advice with fix instructions; nothing blocks setup. Blocklist checks come with mail (P1).

5. **Finishing applies what can be applied today, in one transaction.**
   - It checks that the answers are complete for the profile, then stores the profile.
   - It sets the roles of **this server**: the one server with the `control` role, which the installer joins (point 7). If several have it, the first to join.
     - The `control` role itself cannot be removed.
     - With no roles in the answers, the server keeps the roles it joined with.
     - A server keeps the `web` role while it has hosting accounts.
     - If no server has joined yet, setup still finishes and says so.
   - It marks setup finished and writes an audit event.
   - The page then lists what was applied and what waits for later milestones: TLS for the panel domain, nameservers, backups, billing and AI features.
   - The Overview shows an onboarding checklist: add a web server, create a hosting account, invite your team.

6. **Permissions.** `settings.read` (owner, system administrator, auditor) and `settings.manage` (owner, system administrator). Saving answers, setting a secret and finishing setup are audited, without the secret values.

7. **The installer** is `packaging/install/install.sh`, a bash script run as root. It is published as a release asset until the domain exists.
   - **Preflight checks**, each reported as pass, warning or failure. Failures stop the install; `--check` runs only the checks.
     - Failures: root; Ubuntu 24.04 or AlmaLinux 9 (others only with `--unsupported-os`, and only with apt or dnf); x86_64 or arm64; systemd running; cgroup v2; at least 2 GB of memory; at least 10 GB free on `/` and `/var`; no other control panel (cPanel, Plesk, DirectAdmin, Webmin, HestiaCP, CyberPanel, ISPConfig); on the main server, the control plane's ports (the panel's, 8443 by default, and 8444) free, or used by `innkeeper-core` itself.
     - Warnings: less than 4 GB of memory or 40 GB of disk for `/home`; `/home` not on ext4 or XFS; a host name that is not a fully qualified domain name; the clock not synchronised; ports 80 and 443 taken; no public IPv4 address (NAT); outbound port 25 blocked.
     - The memory and disk limits leave room for what the kernel and the file system keep (1.75 GiB and 3.5 GiB of memory, 35 GiB of disk), so a server sold with 2 GB passes.
   - **Main server** (the default):
     - installs PostgreSQL 16 from the operating system and creates the `innkeeper` role and database with peer authentication, which matches the default database URL, so no password is stored;
     - installs `innkeeper` and `innkeeper-agent` from `--from <dir>`, or downloads them from the latest GitHub release (or `--version`) and checks them against its `SHA256SUMS`;
     - writes `--public-url`, `--tls-cert` and `--tls-key` to `core.env` when given, then starts `innkeeper-core`. With a certificate, the panel listens on the public URL's port, which must be above 1024 until the edge owns 443. Without a public URL, the agent address defaults to this server's public IPv4 address, so join tokens do not name `localhost`;
     - opens the agent port, and the panel's port with a certificate, when firewalld or ufw is on;
     - joins this server's agent with every role (`innkeeper-core join-token --roles all | innkeeperd join -`) over 127.0.0.1, so the join does not depend on DNS. The token goes through the pipe, never an argument;
     - stores the unattended answers, then prints the setup link, with a QR code when `qrencode` is installed.
   - **Secondary server**: `--join <token>` (or `-` for standard input) installs only the agent and joins. A control plane found on the server (the installer ran without `--join` first) is stopped and disabled, and an agent that joined it is moved. An agent that joined another installation is moved only with `--force`.
   - **Unattended**: `--config setup.yaml` answers the signed-in steps through `innkeeper-core setup-answers --file`.
     - The file is YAML with the same fields as `SetupAnswers`, parsed strictly: an unknown field is an error. Enum values can be short, such as `purpose: own` or `roles: [web, mail-mx]`.
     - Secrets come from separate files (`--s3-secret-file`, `--ai-key-file`), so they never sit in the answers file. Storing them needs the key-encryption key, which only the control plane creates, at its first start.
     - Every step whose answers are complete is marked done. The administrator still makes a passkey in the browser; the wizard then opens at the first step left, or at the review.
   - Running it again upgrades the packages and keeps the data. A server whose agent joined another installation, and whose control plane is not enabled, is a secondary server: only its agent is upgraded.
   - Package managers' output goes to `/var/log/innkeeper-install.log`; a failed step shows its last lines.
   - **Without a certificate**, the panel listens on 127.0.0.1:8443. The installer explains how to reach it through an SSH tunnel, and warns that passkeys made on `localhost` will not work under a domain later. ACME certificates come with the edge (ADR-0006); ADR-0009's open question stays open.

## Consequences

- The P0 exit test has a path: run the installer on each server, open the link through a tunnel or with a certificate, then finish the wizard.
- Most answers are stored and shown but not yet acted on: nameservers, backups, business details and AI. Each later milestone reads them from one place, and the review step says plainly which ones wait.
- One more dependency, `go.yaml.in/yaml/v3`, for the unattended file. It is maintained by the YAML organisation and already in the module graph.
- The installer cannot be fully tested in CI, which has no systemd. CI runs shellcheck, and Go tests run the preflight checks and the argument checks against fake system files and commands (the fake root is honoured only with `--check`). The full install is checked on the test servers.
- Packages are checked only against checksums from the same release. That guards against corruption, not a compromised release. Signing comes with the package repositories, once the domain exists.

## Alternatives considered

- **The plan's order, with answers saved under the setup link before the administrator exists.** This needs public methods that write settings, and the link would stay valid for the whole wizard. Moving the administrator first costs nothing and removes both.
- **Keeping all answers in the browser until a single final call.** Simpler, but an interrupted wizard loses everything, and the unattended file would need its own path.
- **One table per settings area** (identity, backups, business). It is cleaner for querying, but premature while nothing reads them. One typed document per installation is enough until each area gets its feature; the areas then move to their own tables.
- **JSON for the unattended file.** It needs no dependency, but provisioning tools (cloud-init, Ansible) and admins expect YAML.
- **ACME in `innkeeper-core` now** (with `autocert`). It would need ports 80 or 443, which the edge will own, and it presumes an answer to ADR-0009's open question.
