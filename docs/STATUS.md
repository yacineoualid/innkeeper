# Status

Last updated: 2026-12-18.

**Current milestone: P0 · Foundations** (plan §11.3). Nothing is installable for real use yet.

## In review (2026-12-18)

Pull requests waiting for the owner; #9 to #14 are merged. #16 moves to `main` when #15 merges.

| Pull request | Base | What |
|---|---|---|
| #15 | `main` | P1 slice 1: `innkeeper-edge`, packaged and installed on the main server |
| #16 | #15 | P1 slice 1: the edge's settings from setup, through the desired state |

For the owner, besides the reviews:

- Register the project domain before slice 2 of P1, which uses it for preview URLs (decision D2 of the P1 plan).
- Tag `v0.1.0-rc.1` now that #9 is on `main` (item 2 below), order the two test servers, and do the design review (item 3).
- Delete the branches `claude/nice-fermat-elm6qs` and `claude/dreamy-brown-9w1wk2`: their work is merged, and Claude's sessions cannot delete branches.

## Done

- Feature inventory of WHM, cPanel and WHMCS; development plan; feature parity matrix.
- Licences: AGPL-3.0-only for server code, Apache-2.0 for `api/`, `gen/` and `web/packages/`; SPDX headers checked in CI.
- ADR-0001 to ADR-0008 written. 0005 (isolation) and 0006 (edge) stay *Proposed* until their spikes pass.
- ADR-0009 (identity, passkeys and sessions) and ADR-0010 (roles, staff invitations and account security) written, implemented and accepted. ADR-0009's open question (a host name for fresh servers) is still open. Threat note in `docs/security/threat-note-identity.md`.
- Both slices merged into `main` (PR #2).
- Code skeleton:
  - Go module, `innkeeper-core` (serves `/healthz`, the Connect API under `/rpc/` and the embedded web app; refuses plain HTTP off loopback; security headers; cross-origin protection), `innkeeperd` (`run`, and `facts` with OS, kernel, memory and cgroup v2 checks), `ik` (`version`).
  - API contract pipeline: `innkeeper.system.v1.SystemService/GetVersion`, generated Go and TypeScript code.
  - Web workspace: one app with `/console`, `/panel` and `/store` areas, light and dark themes, design tokens from the brand kit with WCAG contrast tests.
  - Packaging: `innkeeper` and `innkeeper-agent` deb and rpm packages for amd64 and arm64, hardened systemd units, a system user.
  - CI: Go vet, race tests, golangci-lint, govulncheck, buf lint, format and breaking checks, generated-code check, web lint, typecheck, tests and build, packages as artefacts. Actions are pinned to commit SHAs; Dependabot updates them weekly.
- Control plane foundations, first slice (identity):
  - PostgreSQL store: pgx pool, goose migrations embedded and applied at start, sqlc queries, a test helper that gives each test its own database. CI runs PostgreSQL 16.
  - Audit log: append-only (database triggers) and hash-chained, with a verifier.
  - First administrator: one-time setup token, logged at start and printed by `innkeeper-core setup-url`; creates the host organisation with the admin as owner.
  - Passkey sign-in (discoverable, user-verified), server-side sessions with hashed tokens, sign-out, session timeouts, clone detection, a cap on open ceremonies.
  - Access rule in the API contract (`innkeeper.options.v1.access`), enforced by one interceptor: everything needs sign-in unless marked public.
  - Web: `/setup` and `/sign-in` pages; the Admin console needs sign-in and has a sign-out button. Checked end to end in Chromium with a virtual authenticator.
  - `innkeeper-core` reads `/etc/innkeeper/core.env`; the package ships it and recommends PostgreSQL. Admin guide: `docs/admin/first-administrator.md`.
- Control plane foundations, second slice (access, ADR-0010):
  - Roles and permissions: five fixed roles (owner, system administrator, billing, support, auditor) and the permissions `staff.read`, `staff.manage` and `audit.read`. Each method names its permission in the contract (`innkeeper.options.v1.permission`). A method with no rule is refused, and the server will not start.
  - Step-up: adding or removing a passkey, inviting, changing a role and removing a member need a passkey used in the last 10 minutes. The web app asks for it in a dialog, then retries.
  - Staff: one-time invitation links (7 days) for new or existing accounts; role changes; removal, which signs the person out everywhere. Nobody can change their own role or remove themselves, and the last owner stays an owner.
  - Your account: several passkeys per person (add, rename, remove, never the last; at most 20), the list of sessions, and remote sign-out.
  - Recovery: `innkeeper-core recovery-url --email` (root only) makes a one-hour link that adds a passkey and ends every other session.
  - Audit log view: newest first, paged, with a check of the whole hash chain.
  - Web: Staff and roles, Your account and Audit log in the console; `/invite` and `/recover` pages. Checked end to end in Chromium with virtual authenticators. Admin guide: `docs/admin/staff-and-roles.md`.
- Rate limits: anonymous calls to public methods are limited per client address (IPv6 per /64), with `ResourceExhausted` and `Retry-After` over the limit.
- Jobs and events (ADR-0011, accepted):
  - River (MPL-2.0) runs in every control-plane process; its migrations run after ours under an advisory lock.
  - `jobs.Publish` adds one job per event subscriber in the caller's transaction: delivered after commit, at least once, each subscriber retried on its own. No event types or subscribers exist yet; they come with the agent work.
  - Hourly housekeeping deletes expired ceremonies and the sessions, invitations, recovery and setup links that ended over 30 days ago.
  - `innkeeper.jobs.v1.JobService` and a console **Jobs** page: list by state, input, output and failed attempts; retry and cancel, audited. New permissions `jobs.read` (owner, system administrator, auditor) and `jobs.manage` (owner, system administrator).
  - Checked in Chromium in both themes. Admin guide: `docs/admin/background-jobs.md`; threat note: `docs/security/threat-note-jobs.md`.
- Servers: enrollment and the agent stream (ADR-0012, accepted):
  - Internal CA (ECDSA P-256, 10 years), made at the first start. Its key is sealed in the database with a key-encryption key kept in `/var/lib/innkeeper/core/kek` (`internal/secrets`, `internal/pki`).
  - Join tokens: `ikjoin_…`, single use, one hour, pinning the CA's fingerprint. Made in the console (with step-up) or by `innkeeper-core join-token --roles …`; cancellable.
  - `innkeeperd join` makes the server's key, enrols through the agent listener (port 8444, TLS 1.3), writes its state with mode 0600 and starts the service. `innkeeperd run` waits to be joined, keeps the stream open (hello, welcome, heartbeats every 30 s, facts when they change), reconnects with jittered backoff and renews its 30-day certificate after 20 days.
  - The control plane checks node certificates (current or previous serial), refuses agents too new or too old, closes a removed server's stream and records status, facts and address.
  - New permissions `nodes.read` (owner, system administrator, support, auditor) and `nodes.manage` (owner, system administrator). Tokens and removals are audited.
  - Console **Servers** page: status, roles, system, failed checks; add a server, open tokens, remove with confirmation. Checked in Chromium with a real agent, in both themes and on a phone-sized screen.
  - `make dev-agent-join` and `make dev-agent` run a local agent. Admin guide: `docs/admin/servers.md`; threat note: `docs/security/threat-note-nodes.md`.
- Rate limits, jobs, servers and Go 1.27.5 merged into `main` (PR #3).
- Desired state and hosting accounts (ADR-0013, accepted):
  - Desired state on the agent stream: one row per object per server (`node_objects`), a generation per object and a revision per server raised under the server's row lock. The stream catches an agent up when it connects (by changes, or a full replacement when it is too far behind), sends changes when woken or at each heartbeat, in batches of 100, and keeps tombstones until the server reports the object deleted.
  - The agent caches its desired state in `desired.json`, acks each revision once saved, reconciles one object at a time, every 10 minutes to repair drift, and retries a failure after a minute. It reports each object's state.
  - The first reconciler, for hosting accounts: group and user with a fixed ID (100000–199999, never reused) through the shadow tools, home `/home/<name>` (0750), shell `nologin`, and limits in a systemd drop-in for `user-<uid>.slice` (CPU, memory, no swap, processes) followed by `daemon-reload`. It never takes over a user, group or ID it did not make.
  - The first event, `hosting.account_changed`, delivered to the `hosting-sync` job, which writes the account to its server's desired state.
  - `innkeeper.hosting.v1.HostingService`; new permissions `hosting.read` (every role) and `hosting.manage` (owner, system administrator); removal needs step-up. Changes are audited.
  - Console **Hosting accounts** page: list with server, limits and state; create (automatic or chosen web server, default limits), change limits, remove with a warning. Checked in Chromium against real binaries with a root agent: users, groups, homes and drop-ins were created, changed and deleted from the UI, in both themes and on a phone-sized screen. An end-to-end Go test runs the console, the job runner and a real agent together.
  - Admin guide: `docs/admin/hosting-accounts.md`; threat note: `docs/security/threat-note-accounts.md`.
- Installer, setup wizard and profiles (ADR-0014, accepted):
  - Setup answers stored on the installation (`answers` JSON, `profile`, `setup_finished_at`), secrets sealed with the key-encryption key in `settings_secrets`. Four profiles (personal server, personal shared, commercial single, commercial shared) turn on the features commerce, support, customers, multi-server and resellers.
  - `innkeeper.setup.v1.SetupService`: the profile for every signed-in user; read, save (one step at a time, audited, the purpose, hosting model and roles fixed after finish), email health checks (outbound port 25, forward-confirmed reverse DNS) and finish (applies this server's roles, keeps web while it has accounts). New permissions `settings.read` (owner, system administrator, auditor) and `settings.manage` (owner, system administrator).
  - `innkeeper-core setup-answers --file` stores answers from a strict YAML file, with secrets from their own files; `packaging/install/setup.example.yaml` documents it. `join-token --roles all` gives every role.
  - Web: the setup link now welcomes, asks for the language and whether this is the main server, then creates the administrator. `/console/setup` asks the rest, saves each step, resumes, and ends with a review and finish. **Settings** shows the profile and answers and edits the sections that stay editable. The Overview has a Get started checklist, and the console hides billing and support when the profile does not use them.
  - `packaging/install/install.sh`: preflight checks (`--check`), PostgreSQL with peer authentication, packages from `--from` or the release with `SHA256SUMS`, TLS settings, firewall ports, the local agent joined over loopback, `--config`, the setup link; `--join` for secondary servers; reruns upgrade. Go tests run its checks against fake system files; CI runs shellcheck.
  - Checked end to end in a container with a stand-in for systemd: the installer with `--config` and both secrets, a rerun, a `--join` to another control plane, then in Chromium the first administrator, the review, a changed step, the email checks, finish, Settings and the Overview.
  - Admin guides: `docs/admin/installation.md`, `docs/admin/setup-and-settings.md`; threat note: `docs/security/threat-note-setup.md`.
- Releases (ADR-0015, accepted):
  - `.github/workflows/release.yml` runs on a `v*` tag: prepare (the tag must be a semantic version on `main`; release notes and SBOM), the whole of CI with the tag's version (its package jobs build the packages), then sign and publish. Only the last job can write or get an OIDC token, and it runs no npm or project code. A manual run is a dry run that keeps the files as an artefact.
  - A release holds the packages (twelve since the edge has its own), `install.sh`, `setup.example.yaml`, an SPDX SBOM from syft, `SHA256SUMS` and, while the repository is public, `SHA256SUMS.sigstore.json` from cosign's keyless signing. The workflow checks the signature before publishing.
  - `packaging/release/notes.sh` writes the release notes from Conventional Commits; `assemble.sh` gathers the files and writes `SHA256SUMS`. `make release-files` does the same locally; `make tools-sbom` and `make tools-sign` install the pinned syft and cosign.
  - Builds are reproducible: `SOURCE_DATE_EPOCH` and the build time come from the last commit. Two builds of the same commit gave packages with identical checksums.
  - The installer checks the signature of `SHA256SUMS` when cosign 3 or later is installed (exactly the tag with `--version`), and checks `--from` folders against their `SHA256SUMS`. Checked with Go tests and with the installer in a container: a bad signature stops it before anything is installed, and an upgrade from `make release-files` output works.
  - Guide: `docs/releases.md`; threat note: `docs/security/threat-note-releases.md`; the installation guide shows how to check a download.
  - First dry run on `main` (2026-12-13): every job passed. The artefact held the eight packages, the SBOM, `SHA256SUMS`, `install.sh`, `setup.example.yaml` and the release notes; nothing was signed or published.
- Design system (ADR-0016, accepted):
  - `@innkeeper/ui` (`web/packages/ui`, Apache-2.0): buttons, form fields with hints and errors, radio cards, segmented controls, switches, notices, badges, spinners, skeletons, empty states, cards, usage meters, and dialogs and menus on Radix primitives. The app's own copies are gone; its pages use the package.
  - Storybook 11 (`make storybook`, loopback only): every component in its states, page templates, a light and dark toolbar and the accessibility panel. CI builds it. Every story is also a Vitest test that runs axe with the WCAG 2.2 A and AA rules.
  - Prototypes on sample data, marked as such:
    - `/panel`: the Customer panel home, with a service switcher, attention items, site health, usage meters, invoices with a payment dialog, tickets, next steps, and the new-customer, loading and error states;
    - `/store`: the one-page checkout, with plans, domain search, add-ons, a passkey for the account, VAT by country with the reverse charge, a coupon, an error summary and the "Your site is being prepared" screen.
  - Header: the theme toggle and the user menu are now menus, so the header fits a 360 px screen. Layout classes are logical (`ms-`, `pe-`, `text-start`) for right-to-left languages.
  - Checked in Chromium in both themes and on a phone, signed in as a real administrator for the console header. Guide: `docs/design-system.md`.
- Static-file spike, first run (ADR-0017, proposed), in `spikes/static-files/`:
  - `run.sh` tries each attack of one hosting account on another through the web server against Apache, NGINX and Go, and prints a report. The attacks are a symlink, a symlink race, a `.htaccess` symlink, a FIFO (as a file, as a `.htaccess` file and in a race) and a hard link.
  - Results on Ubuntu 24.04 (in the development container): stock Apache leaks through a race or a `.htaccess` link whatever its `Options`; with `SymLinksIfOwnerMatch` it lost the race 549 times in 4,000. Apache blocks on FIFOs in every configuration. NGINX's `disable_symlinks if_not_owner` and the new `internal/webfs` pass every test. A `nosymfollow` view of `/home` stops every link attack, but not FIFOs.
  - ADR-0017 therefore chooses: `openat2` with `RESOLVE_BENEATH` for the edge, `disable_symlinks if_not_owner` for NGINX, a `nosymfollow` view for Apache, and a seccomp filter so accounts cannot create FIFOs. There is no patched web server.
  - `internal/webfs` opens files beneath a document root without following links out of it and without blocking. Its race test swaps a file and a link about 450,000 times in two seconds, and catches a check-then-open version. Node facts now report `fs.protected_hardlinks` not being 1 and `user_allow_other` in `/etc/fuse.conf`.
  - Threat note: `docs/security/threat-note-web-files.md`.
- Edge spike, local run (ADR-0006, still proposed), in `spikes/edge/`, a separate Go module so that Caddy stays out of the product's `go.mod` for now:
  - Caddy v2.11.9 as a library, with the routing table, request holding and the on-demand TLS permission as Caddy modules, and a control API. `run.sh` measures it against Pebble (a local ACME server) and two local origins.
  - All three exit criteria passed in the development container: 1,000 new certificates in 12.8 s and flat memory over a 5-minute soak; a site moved between origins under load with no failed request and 117 ms of hold; the whole table of 1,000 routes replaced every 200 ms with no failed request and no dropped connection.
  - Found: CertMagic throttles itself to 10 orders per 10 seconds and Let's Encrypt allows 300 new orders per account every 3 hours, so ADR-0006 now issues certificates ahead of time as a paced job, with on-demand as the fallback; the ACME account needs an email; Pebble v2.10.3 can deadlock, so `run.sh` builds it with a one-function fix.
- `cpmove` archive reader, first part of the spike (ADR-0018, proposed):
  - `internal/migrate/cpmove` reads a cPanel account archive (gzip or plain tar) in one pass, without unpacking it or writing to disk, and returns a manifest: the account, domains with document roots and PHP versions, DNS zones, mailboxes, forwarders, databases, MySQL users and grants, certificates, FTP logins, cron jobs, SSH and DKIM keys, counts for the home directory, and every top-level item marked import, review, ignore or unknown.
  - It refuses archives with entries that could land outside their place (absolute paths, `..`, a second top-level directory, paths beneath a symbolic link, hard links out of the archive), and has limits on entries, size and metadata. It keeps no secret: hashes become the name of their scheme, cron lines a count. `mysql.sql` is read by a small tokenizer, never run.
  - `ik cpmove inspect [-json] FILE` prints the report, offline. Admin guide: `docs/admin/cpanel-archives.md`; threat note: `docs/security/threat-note-cpmove.md`.
  - Tested on a hand-made archive for a fictional account, an attack suite (paths, links, devices, limits, a YAML alias bomb, other compressions) and fuzz tests. The formats inside the archive come from cPanel servers as remembered, not from documentation, so the spike ends with real archives.
- Account isolation spike, prepared (ADR-0005, still proposed), in `spikes/isolation/`:
  - `internal/cage` builds the `ik-cage` command line for bubblewrap: read-only system directories, a three-user `/etc/passwd`, only the account's home, a private `/tmp`, the account's runtime directory and cgroup, a cleared environment, and a seccomp filter that refuses `mknod` and `mknodat` on every architecture. Tests run the filter in the kernel. Nothing uses the cage yet: accounts still cannot log in.
  - `run.sh` makes two accounts on a test server and checks every exit criterion: what PHP, an application, a cron job, a shell, SFTP and rootless containers can see and whether `mkfifo` fails; a noisy neighbour (CPU, memory, fork, disk) against the other account's PHP site; a live change of limits; PHP-FPM memory and cold start; project quotas on ext4 and XFS with container storage; SELinux denials. It prints a Markdown report.
  - In the development container only the cage and rootless podman could be tested. The cage held for a shell and for SFTP. Rootless podman cannot run under the `mknod` filter or no_new_privs, so containers need their own seccomp profile (ADR-0005, decision 1). An idle PHP-FPM master costs about 30 MiB, so masters will start on demand. Results and findings are in the spike's README.
  - Threat note: `docs/security/threat-note-isolation.md`.

- Server checks on GitHub's runners (ADR-0019, proposed; [testing guide](testing.md)):
  - `.github/workflows/server-checks.yml` builds the packages and installs them on Ubuntu 24.04 (a GitHub runner, with systemd) and on AlmaLinux 9 (a QEMU/KVM virtual machine on a runner, SELinux enforcing). On each it runs the installer twice, `TestRealAccount` as root, the browser test and the static-file and isolation spikes, and writes a report into the run's summary. It runs on request, on Mondays and for changes to what it checks.
  - The browser test (`web/e2e`, Playwright 1.66.0, a virtual passkey) is the P0 exit check: first administrator, every wizard step and finish, sign-out and sign-in, then a hosting account created, its limits changed while a process runs in its slice, and removed. `test/server/account.sh` checks the server at each step, down to the cgroup files. It passed in the development container without systemd (accounts **Degraded**, no system checks).
  - Fixed on the way: after signing out and in again, the console sent people back to the sign-in page; and removing an account failed for good while any of its processes ran, because `userdel` refuses such a user. The agent now stops the account's slice and kills its remaining processes first (threat note updated).
  - **First runs, on PR #9 (2026-12-18): all green.**
    - **The P0 exit check passes** on Ubuntu 24.04.5 (a runner, kernel 7.0, systemd 255) and on AlmaLinux 9.9 (a VM, kernel 5.14, systemd 252, SELinux enforcing): install, every wizard step and finish, sign-in with a passkey, and a resource-limited Linux user created, changed while a process runs in its slice, and removed from the console. The installer's rerun keeps the setup and the agent's enrollment. No SELinux denial was logged on AlmaLinux after the install and the browser test.
    - `daemon-reload` applies new limits to a slice whose processes already run (CPU, memory and processes, on both systems).
    - Project quotas on ext4 and XFS count a rootless container's storage against its account (Ubuntu; on AlmaLinux SELinux kept the test from writing).
    - A full run took 17.5 minutes of runner time (billed as 19); CI takes 11. The runners have 2 CPUs, so races and latencies there are a guide only.
    - The isolation spike's own setup failed at first on AlmaLinux: under SELinux, PID 1 may not use files root makes in `/var/tmp`, and the denial is not logged. Fixed in the spike.
    - The spike results are in the [static-file](../spikes/static-files/README.md) and [isolation](../spikes/isolation/README.md) READMEs and in ADR-0005 and ADR-0017.

- The account cage ships (ADR-0005, decision 6; PR #10):
  - `ik-cage`, the cage's launcher, is in the agent package at `/usr/lib/innkeeper/ik-cage`, with bubblewrap as a dependency. It runs only `/usr/bin/bwrap`. The spike's launcher now uses the same code (`cage.Launch`).
  - On Ubuntu, the deb installs and loads an AppArmor profile for ik-cage (`/etc/apparmor.d/innkeeper-cage`) that lets it make the cage's user namespace.
  - The cage no longer fails where MySQL or MariaDB keep `/var/lib/mysql` closed: it shows only the database sockets the account can reach.
  - The browser test of the server checks now runs commands as the account through the installed ik-cage, and passes on Ubuntu 24.04 (with the profile loaded) and AlmaLinux 9: one home, a three-line `/etc/passwd`, no `/etc/shadow`, `mkfifo` refused, only the cage's processes. In the isolation spike on Ubuntu, the cage's shell and SFTP rows now pass every check.

- P1 started early, at the owner's request (2026-12-18), on the [P1 plan](p1-plan.md). Slice 1, the edge, first pull request:
  - `innkeeper-edge` (`cmd/innkeeper-edge`, `internal/edge`): Caddy with the spike's modules. Its control API is on a Unix socket for the agent; its routing table is checked, saved and reloaded at start; without an ACME contact email it issues no certificate. `TestEdge` runs it end to end with Caddy's internal CA.
  - Its own package, `innkeeper-edge`, with a sandboxed unit that may only bind ports 80 and 443. The installer installs and starts it on the main server and opens 80 and 443. Ports 80 and 443 taken by another program now fail the preflight checks on the main server. Releases have twelve packages.
  - The server checks require it to run and its control socket to answer.
  - Admin guide: `docs/admin/edge.md`; threat note: `docs/security/threat-note-edge.md`.
  - Second pull request: the edge's settings through the desired state. Every server with the edge role gets an object of kind `edge` with the ACME email from setup, brought up to date when the answers change (a `setup.changed` event) and when its agent connects. The agent gives it to the edge, which saves it and reloads in place without dropping connections. The server checks require the edge to have setup's email.
  - The edge in the console: the agent reports, with the edge object's status, the hosts, whether the edge issues, and its certificates (soonest to expire first, at most 100). The Servers page shows each server's edge, its state and its certificates, marking those that expire within 14 days. The browser test checks that the edge is Ready after setup.
  - Pebble in the server checks: they run Let's Encrypt's test CA, built from its pinned Go module. On Ubuntu 24.04 and AlmaLinux 9 the installed edge gets a certificate for a test host through a real ACME challenge and serves it over HTTPS; a host outside its routing table gets none, and plain HTTP redirects to HTTPS.
  - Next in the slice: the routing table from the desired state through the agent, certificates ahead of time, and the panel's frame (D1).
- P1 slice 2 (static sites and domains) is designed in [ADR-0020](adr/0020-sites-and-the-edge-routing-table.md), proposed: a site per object in the desired state, the agent building the edge's routing table from them, the edge serving static files with `internal/webfs` through the `innkeeper-web` group, sslip.io previews until the project domain. The owner took its three recommendations on 2026-12-18: site files in `~/sites/<site>/public`, sslip.io previews until the project domain, and `www.` offered with each domain, redirecting to the primary.
- P1 slice 3 (PHP sites) is designed in [ADR-0021](adr/0021-php-sites.md), proposed. The owner took its four recommendations on 2026-12-18: Apache and PHP installed by the agent on first use, from its own list; the default PHP version the newest that WordPress fully supports when the slice ships, and 7.4 for old sites only, marked unsupported; a short list of PHP settings per site, with `.user.ini` files still read; and `AllowOverride All`, refined on 2026-12-19 after a lab showed one account's `.htaccess` could run code as another: every directive but `ProxyFCGISetEnvIf` and `ProxyFCGIBackendType`, which the owner confirmed on 2026-12-19. The distribution's Apache, configured only through Innkeeper's files, listens on `127.0.0.1:8008` behind the edge (8180 at first; 8008 needs no SELinux change on AlmaLinux), which alone may connect to it. Each account gets a PHP-FPM master per PHP version, started by its systemd socket on the first request and stopped after 15 idle minutes, in the account's slice and sandbox. Logs stay out of homes. On AlmaLinux, sites get their labels and the agent's policy module the rules that the server checks show are needed.
- The agent request channel is designed in [ADR-0022](adr/0022-agent-requests.md), proposed. The owner took its three recommendations on 2026-12-19: a tunnel per terminal or file-transfer session; site logs readable with `hosting.read`, with no audit event per read; and the latest lines with a button to fetch them again, a live view later. The control plane sends typed requests (no generic command or path) over the agent's existing stream, with a deadline, and the agent answers. Requests are not stored, so an offline server answers at once that it is offline. Limits keep an answer to 1 MiB and an agent to 8 requests at a time, apart from its reconcile worker. Terminals and file transfers will get a tunnel each, a stream that the agent opens (slice 5). The first use is reading a PHP site's logs in the panel, which slice 3 ships without.
- P1 slice 4 (databases) is designed in [ADR-0023](adr/0023-databases.md), proposed. The owner took its four recommendations on 2026-12-19. A database and its users belong to a project, named `<account>_<name>` as on cPanel, with presets *All*, *Read and write* and *Read only*. The control plane shows a generated password once and keeps only the verifier each engine checks, sealed; the agent makes the databases, users and grants from the desired state. A lab in Claude's container (MariaDB 10.11 and a second PostgreSQL 16 cluster) showed that both engines take a verifier computed outside them, that a MariaDB grant written without escaping `_` gives another account's database, that PostgreSQL lists every database and role name to any user, and that a database owned by a role that cannot log in lets several users share it. Decided: MariaDB 11.4 LTS from MariaDB's repository (Ubuntu's 10.11 is in `universe`) and PostgreSQL 16 from the distributions; sites' PostgreSQL in a cluster of its own on port 5433; passwords shown once; phpMyAdmin and Adminer, pinned, on a host name of their own, signed on through temporary database users that an agent request makes.
- P1 slice 5 (files, SFTP and the terminal) is designed in [ADR-0024](adr/0024-ssh-files-and-terminal.md), proposed. The owner took its six recommendations on 2026-12-19. SSH and SFTP go through the server's own OpenSSH, with one drop-in that applies only to accounts: keys from a root-owned file, no passwords, no forwarding, and a forced command into the cage. The cage becomes every account's login shell, and accounts get no systemd user manager, which would run outside the cage. Keys belong to the project, and adding one needs a fresh passkey. The terminal runs in the cage on a pseudo-terminal that the agent holds, and reaches the browser over Connect. The file manager drives OpenSSH's `sftp-server`, run as the account in its cage, so it reaches only what the account reaches over SFTP. A lab in Claude's container (OpenSSH 9.6, bubblewrap) found two ways out of the cage that the design closes: with bash as the login shell, bash ran the account's `~/.bashrc` outside the cage; without the forced command, `internal-sftp` listed every home. It also showed that a `Match` block in a drop-in leaves the administrator's logins alone. logind, AlmaLinux and SELinux wait for the server checks.

## Next (P0)

1. **Spikes** (each ends by accepting or changing an ADR). The server checks (ADR-0019) ran the isolation and static-file spikes on Ubuntu 24.04 and AlmaLinux 9 on 2026-12-18:
   - **ADR-0017** has its answers but one: `BindReadOnlyPaths=` keeps `nosymfollow` on both systems, the results match the first run with SELinux enforcing, and Apache as a service in `httpd_t`, with the site labelled and `httpd_enable_homedirs` on, refused every attack by SELinux alone (PR #12). Left: the races on a machine with at least 4 CPUs.
   - **ADR-0005**: the owner took all six of its decisions as recommended on 2026-12-18. From the spike's preparation: containers only through Innkeeper for the MVP (an opt-in for developer plans later), a PHP-FPM master per account started on demand, and nested user namespaces allowed in the cage until the external audit. From the server checks: account units get an explicit SELinux context (`unconfined_service_t` for the MVP, a policy module after the external audit); each site's files are labelled for the web server (PHP-FPM in `httpd_t` cannot read sites in homes); and the cage gets an AppArmor profile for bwrap, as **the cage fails for accounts on Ubuntu 24.04**: AppArmor stops bwrap's user namespace (`setting up uid map: Permission denied`), and with a profile that allows it, the cage fails on its mount of `/var/lib/mysql/mysql.sock`, which accounts cannot reach where MySQL is installed. On AlmaLinux, without MySQL, the cage held. Both are fixed in PR #10 (below). The SELinux context and the labels come with account units and sites in P1. **Both were tried on AlmaLinux in PR #12 and work, each with one more piece**: `ik-cage` moves to `/usr/libexec/innkeeper/` and the agent's rpm ships a two-rule policy module, as `unconfined_service_t` may start only programs of a few types (PHP-FPM's and podman's are not); and the labels need the `httpd_enable_homedirs` boolean. With them AlmaLinux matches Ubuntu, quotas included.

   Real servers are still needed for the edge spike (a public address, ports 80 and 443), for cPanel archives, and for timings on more than 2 CPUs. The test VMs: one Ubuntu 24.04 and one AlmaLinux 9, with root access. Recommended to the owner on 2026-12-09: two small KVM VPSes (2 vCPU, 4 GB RAM, 40 GB disk, public IPv4), with Claude Code on the Ubuntu one attached to the session through Remote Control, and SSH from there to the AlmaLinux one. The edge spike can use sslip.io names and the Let's Encrypt staging service, so it does not wait for the project domain. Waiting for the servers:
   - account isolation (ADR-0005): the noisy-neighbour timings with more CPUs;
   - the edge (ADR-0006): run `spikes/edge` with the two origins on the two servers, then against Let's Encrypt's staging service with sslip.io names. It passed locally; what is left is listed in its README;
   - `cpmove` archives (ADR-0018): the reader and `ik cpmove inspect` exist. What is left is reading real archives from a cPanel server, as listed in the ADR: at least two cPanel versions, gzip and plain tar, an account with every kind of item. This needs a cPanel server rather than the two test servers (see the open questions);
   - race-free static file serving: the races with at least 4 CPUs. Then ADR-0017 can be accepted.
2. **First pre-release**: the release workflow is on `main`, and its dry run passed on 2026-12-13. Next, the owner tags `v0.1.0-rc.1` ([releases guide](releases.md)). While the repository is private, the release is unsigned and is installed with `gh release download` and `--from`. It also gives the test servers their packages.
3. **Design review** by the owner: Storybook (`make storybook`) and the two prototypes (`make dev-web`, then `/panel` and `/store`). What changes goes into the components before P2 builds the real screens. Usability tests with 5–8 people per persona come at each phase's beta (plan §8.4).

P0 exit: on fresh Ubuntu 24.04 and AlmaLinux 9 servers, install, finish the wizard, sign in with a passkey and create a resource-limited Linux user from the UI. **It passes in the server checks** on an Ubuntu runner and an AlmaLinux VM; what is left is a short confirmation on fresh VPSes.

## Known limitations

- govulncheck v1.10.0 cannot type-check Go 1.27 source, so `make vuln` and CI scan the built binaries instead (less precise: it reports every vulnerable module, used or not). Switch back to source mode when a newer govulncheck supports Go 1.27.
- The systemd units run in the server checks. `systemd-analyze security` rates `innkeeper-core` 1.4 (OK) and `innkeeperd` 9.6 (UNSAFE): the agent runs as root with little sandboxing, because it manages users, groups and systemd files. Narrowing it is for later.
- The installer runs in the server checks on Ubuntu 24.04 and AlmaLinux 9.9, the `postgresql:16` module stream and `postgresql-setup` included. The server checks turn on ufw (Ubuntu) and firewalld (AlmaLinux) before installing, so the installer's firewall step runs there too, and `server.sh` checks that the agent's port is open, and 80 and 443 for the edge. Not run yet: its download path (no release exists yet).
- The release workflow has not run yet. Its first tag checks the call of `ci.yml` and `gh run download`; signing waits until the repository is public. There is no SLSA provenance yet, and reproducibility has been checked on one machine only (ADR-0015).
- Setup answers:
  - Most are stored and shown but not yet acted on: the panel domain, nameservers, backups, business details and AI wait for later milestones, as the finish page says.
  - The profile cannot change after setup; a guided migration comes later.
  - The setup pages are in English only.
- Rate limits on the public methods are in memory and per process, and use the direct peer's address (threat note, known gaps).
- Invitation links are copied and sent by hand: the control plane cannot send email yet. Account recovery is only through the `recovery-url` command on the server.
- Roles are fixed in code; custom roles come later. The host organisation is always called "Host" until a settings page can rename it.
- Passkey autofill (conditional mediation) is not used yet: sign-in is a button.
- Jobs need PostgreSQL `LISTEN`/`NOTIFY`, so a pooler in front of the database must not use transaction pooling (ADR-0011). Without notifications River falls back to polling.
- The Jobs page refreshes on request, not live.
- Only the web role is used (to place hosting accounts); the other server roles are recorded but nothing acts on them yet.
- Hosting accounts:
  - Removing an account deletes its home directory with no backup: backups come later.
  - Their limits are applied only where systemd runs; elsewhere they show as Degraded (`NoSystemd`). A reload applies new limits to processes already running (server checks, systemd 255 and 252).
  - Accounts cannot log in yet (shell `nologin`). The cage exists (`internal/cage`) but is not used yet; quotas and the SELinux contexts come with P1 (ADR-0005).
  - Removing a server leaves its accounts' users and files on it.
  - A refused creation can use up a user ID, so IDs have gaps.
  - The page refreshes on a timer (3 seconds while a change is on its way), not live.
- There is no certificate revocation list: removing a server is the way to cut it off. A stolen server key also stops working at the second renewal after the theft. The CA has no rotation procedure yet (threat note, known gaps).
- The key-encryption key is a plain file; a TPM or an external KMS comes later.
- `cpmove` archives: the formats inside an archive are assumed until real archives are read (ADR-0018). Split archives (`.partNNNNN`) are not joined, and zone files are only checked lightly. The import comes in P4.
- Account isolation (ADR-0005): FIFOs inside containers are refused only by Innkeeper's seccomp profile, so accounts get containers only through Innkeeper (decision 1). ik-cage ships with its AppArmor profile on Ubuntu, which waives Ubuntu's user namespace restriction for the cage; accounts cannot log in yet, so nothing uses it. On AlmaLinux, account units need an explicit SELinux context, a small policy module and `ik-cage` in `/usr/libexec`, and sites need labels and the `httpd_enable_homedirs` boolean (decisions 4 and 5, tried in PR #12); all come with P1. The server checks tested the limits, the systemd sandbox, quotas and SELinux on both systems; CPU timings on more than 2 CPUs are still to do.
- Web file isolation (ADR-0017): only `internal/webfs` and the host checks exist. The edge's static server, the Apache and NGINX configurations, the `nosymfollow` view and the FIFO filter come with sites in P1.
- Design system:
  - axe runs in jsdom in the tests, so it cannot check colour contrast or layout. The token tests check contrast, and Storybook's accessibility panel checks it in a browser; there are no browser tests yet (Playwright comes later, ADR-0008).
  - Layouts use logical classes but have not been tried with a right-to-left language, and there are no translations yet. A few components write English words themselves ("Close", "of", "unlimited").
  - The prototypes use sample data, are open without sign-in and call no API. Their prices and VAT rules are not the tax engine.
  - On a phone, the checkout's total and Pay button are at the bottom of the page. A total bar that stays in view is worth trying in the design review.

## Open questions for the owner

- How a fresh server without its own host name gets one for passkeys (ADR-0009, open question: own host name, sslip.io fallback, or TOTP for the first sign-in). The edge spike's run on the test servers will show how well the sslip.io fallback works.
- Project domain and the contact address for security reports (see `SECURITY.md`): the owner will give them later.
- Order the two test servers (see Next, item 1).
- Real cPanel archives for ADR-0018: a cPanel server with a throwaway account. A cPanel trial licence on a separate small VPS would do (cPanel takes over the server it is installed on, so not one of the two test servers). Claude can then make the account, its domains, mail and databases, and run `pkgacct`. Archives of real customers are not needed and should not be shared.
- When to make the repository public: until then, releases are unsigned and the installer cannot download them (ADR-0015). Before the first public release, turn on a tag ruleset for `v*`, immutable releases and read-only workflow permissions ([releases guide](releases.md#settings-to-turn-on-before-the-first-public-release)).
