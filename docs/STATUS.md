# Status

Last updated: 2026-12-12.

**Current milestone: P0 · Foundations** (plan §11.3). Nothing is installable for real use yet.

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
- Jobs and events (ADR-0011, *Proposed*):
  - River (MPL-2.0) runs in every control-plane process; its migrations run after ours under an advisory lock.
  - `jobs.Publish` adds one job per event subscriber in the caller's transaction: delivered after commit, at least once, each subscriber retried on its own. No event types or subscribers exist yet; they come with the agent work.
  - Hourly housekeeping deletes expired ceremonies and the sessions, invitations, recovery and setup links that ended over 30 days ago.
  - `innkeeper.jobs.v1.JobService` and a console **Jobs** page: list by state, input, output and failed attempts; retry and cancel, audited. New permissions `jobs.read` (owner, system administrator, auditor) and `jobs.manage` (owner, system administrator).
  - Checked in Chromium in both themes. Admin guide: `docs/admin/background-jobs.md`; threat note: `docs/security/threat-note-jobs.md`.

## Next (P0)

1. **Spikes** (each ends by accepting or changing an ADR). They need two test VMs, one Ubuntu 24.04 and one AlmaLinux 9, with root access. Recommended to the owner on 2026-12-09: two small KVM VPSes (2 vCPU, 4 GB RAM, 40 GB disk, public IPv4), with Claude Code on the Ubuntu one attached to the session through Remote Control, and SSH from there to the AlmaLinux one. The edge spike can use sslip.io names and the Let's Encrypt staging service, so it does not wait for the project domain. Waiting for the servers:
   - account isolation: cgroup slices, the bubblewrap cage, project quotas, SELinux (ADR-0005);
   - edge routing with request holding and on-demand TLS (ADR-0006);
   - `cpmove` archive parser against real cPanel backups;
   - race-free static file serving.
2. **Agent**: enrollment with join tokens, the mTLS stream, desired-state sync, the first reconciler (Linux user and cgroup slice). It will publish the first events and run its work as jobs.
3. **Installer and setup wizard** skeleton: all questions asked, profile stored.
4. **Design system**: core components and prototypes of the wizard, Customer panel home and checkout.

P0 exit: on fresh Ubuntu 24.04 and AlmaLinux 9 servers, install, finish the wizard, sign in with a passkey and create a resource-limited Linux user from the UI.

## Known limitations

- govulncheck v1.10.0 cannot type-check Go 1.27 source, so `make vuln` and CI scan the built binaries instead (less precise: it reports every vulnerable module, used or not). Switch back to source mode when a newer govulncheck supports Go 1.27.
- The systemd units are written but not yet tested on a real server (this needs the test VMs below).
- The PostgreSQL service image in CI is pinned by tag (`postgres:16`), not by digest: the registry lookup was rate-limited. Pin it by digest.
- Rate limits on the public methods are in memory and per process, and use the direct peer's address (threat note, known gaps).
- Invitation links are copied and sent by hand: the control plane cannot send email yet. Account recovery is only through the `recovery-url` command on the server.
- Roles are fixed in code; custom roles come later. The host organisation is always called "Host" until a settings page can rename it.
- Passkey autofill (conditional mediation) is not used yet: sign-in is a button.
- Jobs need PostgreSQL `LISTEN`/`NOTIFY`, so a pooler in front of the database must not use transaction pooling (ADR-0011). Without notifications River falls back to polling.
- The Jobs page refreshes on request, not live.
- govulncheck reports GO-2026-5932 in `golang.org/x/crypto` v0.58.0 (required through go-webauthn). Innkeeper does not call the affected code, and the fix is not in a tagged release yet. Upgrade when it is.

## Open questions for the owner

- Accept ADR-0011 (jobs and events), or ask for changes. It is implemented as written.
- How a fresh server without its own host name gets one for passkeys (ADR-0009, open question: own host name, sslip.io fallback, or TOTP for the first sign-in). The edge spike will show how well the sslip.io fallback works.
- Project domain and the contact address for security reports (see `SECURITY.md`): the owner will give them later.
- Order the two test servers (see Next, item 1).
- Make `main` the default branch in the repository settings (GitHub still lists `claude/happy-rubin-6m39iv`; Claude cannot change repository settings).
