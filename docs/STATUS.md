# Status

Last updated: 2026-12-06.

**Current milestone: P0 · Foundations** (plan §11.3). Nothing is installable for real use yet.

## Done

- Feature inventory of WHM, cPanel and WHMCS; development plan; feature parity matrix.
- Licences: AGPL-3.0-only for server code, Apache-2.0 for `api/`, `gen/` and `web/packages/`; SPDX headers checked in CI.
- ADR-0001 to ADR-0008 written. 0005 (isolation) and 0006 (edge) stay *Proposed* until their spikes pass.
- Code skeleton:
  - Go module, `innkeeper-core` (serves `/healthz`, the Connect API under `/rpc/` and the embedded web app; refuses plain HTTP off loopback; security headers; cross-origin protection), `innkeeperd` (`run`, and `facts` with OS, kernel, memory and cgroup v2 checks), `ik` (`version`).
  - API contract pipeline: `innkeeper.system.v1.SystemService/GetVersion`, generated Go and TypeScript code.
  - Web workspace: one app with `/console`, `/panel` and `/store` areas, light and dark themes, design tokens from the brand kit with WCAG contrast tests.
  - Packaging: `innkeeper` and `innkeeper-agent` deb and rpm packages for amd64 and arm64, hardened systemd units, a system user.
  - CI: Go vet, race tests, golangci-lint, govulncheck, buf lint, format and breaking checks, generated-code check, web lint, typecheck, tests and build, packages as artefacts. Actions are pinned to commit SHAs; Dependabot updates them weekly.

## Next (P0)

1. **Spikes** (each ends by accepting or changing an ADR). They need two test VMs, one Ubuntu 24.04 and one AlmaLinux 9, with root access:
   - account isolation: cgroup slices, the bubblewrap cage, project quotas, SELinux (ADR-0005);
   - edge routing with request holding and on-demand TLS (ADR-0006);
   - `cpmove` archive parser against real cPanel backups;
   - race-free static file serving.
2. **Control plane foundations**: PostgreSQL with migrations, passkey sign-in, organizations, roles, audit log, jobs and the event outbox.
3. **Agent**: enrollment with join tokens, the mTLS stream, desired-state sync, the first reconciler (Linux user and cgroup slice).
4. **Installer and setup wizard** skeleton: all questions asked, profile stored.
5. **Design system**: core components and prototypes of the wizard, Customer panel home and checkout.

P0 exit: on fresh Ubuntu 24.04 and AlmaLinux 9 servers, install, finish the wizard, sign in with a passkey and create a resource-limited Linux user from the UI.

## Known limitations

- govulncheck v1.10.0 cannot type-check Go 1.27 source, so `make vuln` and CI scan the built binaries instead (less precise: it reports every vulnerable module, used or not). Switch back to source mode when a newer govulncheck supports Go 1.27.
- The systemd units are written but not yet tested on a real server (this needs the test VMs below).

## Open questions for the owner

- Project domain and the contact address for security reports (see `SECURITY.md`).
- Test servers for the spikes: provider and budget.
