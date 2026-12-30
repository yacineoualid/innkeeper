# Innkeeper: notes for Claude

Innkeeper is an open-source hosting platform that replaces WHM, cPanel and WHMCS with one product. The team is the owner and Claude. Claude does not remember earlier sessions, so this file, the ADRs, the plan and `docs/STATUS.md` are the project memory. **Read `docs/STATUS.md` first**, and update it at the end of every working session.

## Where things are

| Path | What |
|---|---|
| `docs/02-development-plan.md` | The plan: architecture, modules, roadmap (P0–P7) |
| `docs/adr/` | Architecture decision records; read the relevant ADR before changing an area |
| `docs/STATUS.md` | What is done, in progress and next |
| `api/` | Protobuf contracts (`innkeeper.<area>.v1`), Apache-2.0 |
| `gen/` | Generated Go code, and `openapi/innkeeper.json`, which describes `/api/v1` (ADR-0057). Committed, Apache-2.0. Never edit by hand |
| `catalog/` | The app catalogue: a manifest and a Compose file per app (ADR-0027), built into the control plane, Apache-2.0. Raise `revision` with every change to a `compose.yaml` |
| `examples/` | Programs for others to copy, which call `/api/v1` (ADR-0057), Apache-2.0. Our checks run each of them |
| `integrations/` | Modules that run inside other programs, such as the one for WHMCS (ADR-0065), Apache-2.0. Written only from public documentation: nobody of the project uses WHMCS |
| `cmd/` | `innkeeper-core` (control plane), `innkeeperd` (node agent), `innkeeper-edge` (the edge, ADR-0006), `ik` (CLI), `ik-cage` (the account cage's launcher), `ik-mail` (stands beside Postfix, ADR-0037), `ik-sendmail` (the sendmail of the projects' programs), `ik-update` (installs updates and goes back, ADR-0033; the only one with Sigstore's library in it); keep `main` thin |
| `internal/` | All Go packages, by domain (`core`, `corecmd`, `identity`, `auth`, `audit`, `store`, `agent`, `cli`, …) |
| `internal/store/` | PostgreSQL: `migrations/` (goose), `queries/` (SQL for sqlc), `db/` (generated, never edit), `storetest/` |
| `docs/admin/`, `docs/security/` | Admin guides, `first-server.md` first; threat notes for sensitive areas |
| `docs/alpha.md` | What people may count on now, what is missing, and what the beta will promise: update it when something arrives |
| `web/` | pnpm workspace: `app` (the one web app: `/console`, `/panel`, `/store`), `e2e` (the browser test and the exit check, Playwright), `packages/tokens`, `packages/api`, `packages/ui` (components and Storybook; see `docs/design-system.md`). `app/show` has the made-up answers of the show house: a page that changes gets them there |
| `web/assets*.go` | Embeds `web/app/dist` into `innkeeper-core` when built with `-tags webui` |
| `packaging/` | nFPM definitions, systemd units, install scripts |
| `test/server/` | Server checks: scripts that install and check Innkeeper on a real system, run by `.github/workflows/server-checks.yml` (see `docs/testing.md`) |
| `spikes/` | Spike scripts and test programs, each with a README of results; they end in an ADR |
| `brand/` | Logo kit; all rights reserved, not under the code licences |

## Commands

Run `make help` for everything. The usual ones:

```bash
make tools web-deps   # once: pinned Go tools into .bin/, web dependencies
make generate         # after changing api/*.proto, internal/store/queries or web/packages/tokens/src
make lint test        # before every commit
make build-webui      # binaries with the web app, in dist/linux_<arch>/
make package          # deb and rpm packages in dist/
make dev-core         # control plane on 127.0.0.1:8443, with the dev database
make dev-web          # web app with hot reload, proxying /rpc to dev-core
make dev-setup-url    # a new setup link for the dev web app
make storybook        # the component catalogue on 127.0.0.1:6006
make show             # the show house: all pages with made-up answers, on 127.0.0.1:5175
make show-check       # every page of it in a browser, and the clicks of ten things (docs/testing.md)
make e2e              # the browser test against an installed Innkeeper (docs/testing.md)
make exit-check       # the exit check against a new server, with its setup link (docs/testing.md)
make sale-check       # the one of P3: from an empty server to the first sale, and a month later
make host-check       # P2's exit check: a first customer, and 200 projects (docs/testing.md)
```

- Go: the toolchain is pinned in `go.mod`; the Makefile sets `GOTOOLCHAIN=go1.27.5`. Outside make, export it too.
- Database tests need `INNKEEPER_TEST_DATABASE_URL` (see CONTRIBUTING.md for the dev database); without it they are skipped locally and fail in CI.
- Web: use `corepack pnpm` (pnpm is pinned in `web/package.json`). pnpm refuses package versions published less than a day ago; exact exceptions are listed in `web/pnpm-workspace.yaml`.

## Conventions

- **Licence headers**: every source file starts with `SPDX-License-Identifier: AGPL-3.0-only`, except `api/`, `gen/`, `catalog/`, `examples/`, `integrations/` and `web/packages/`, which use `Apache-2.0`. `scripts/check-spdx.sh` enforces this.
- **API**: Connect services live under `/rpc/` (ADR-0002). Change the `.proto` first, run `make generate`, then implement. Breaking changes are checked against `main` in CI.
- **Programs of others**: a method is closed to them unless its proto sets `option (innkeeper.options.v1.program)` with an area and a path (ADR-0057). What is in `/api/v1` stays: CI compares `gen/openapi/innkeeper.json` with `main`. The comment above the method is what others read.
- **Access**: every method needs a signed-in user unless its proto sets `option (innkeeper.options.v1.access) = ACCESS_PUBLIC;` (ADR-0009). Make a method public only when it must work before sign-in. Handlers get the caller with `auth.PrincipalFrom(ctx)`. In methods that customers can call, every ID in a request says what it names (`option names`), so that the interceptor finds whose project it is; fields about servers are `staff_only` (ADR-0034). `TestStrangers` tries every method as a stranger.
- **Database**: schema changes are new files in `internal/store/migrations/` (never edit an applied one); queries go in `internal/store/queries/`, then `make generate`. Write security-relevant changes and their `audit.Append` event in one transaction.
- **Go**: standard library first; `log/slog` for logs; errors wrapped with context; table tests; no global state except in `main`. golangci-lint (gofumpt, goimports with the module prefix) must pass.
- **Web**: TypeScript strict; shared components come from `@innkeeper/ui` (ADR-0016) and follow its definition of done; components use semantic colour roles (`bg-surface`, `text-fg-muted`, `bg-primary`…), never raw hex or scale values in pages. Tailwind's default colours are disabled. Danger is not Claret. Every interactive element is reachable by keyboard and labelled.
- **Design tokens**: edit `web/packages/tokens/src/*.ts`, then `make generate`. Contrast tests must pass in both themes.
- **Security defaults**: the control plane refuses plain HTTP off loopback; responses carry CSP and other security headers; cross-origin browser requests are rejected. Keep it that way.
- **Docs**: plain English, short sentences, British spelling in prose ("licence", "colour"). Every feature updates the user docs, `docs/STATUS.md` and, for a significant decision, an ADR (Claude drafts, the owner accepts).
- **Commits**: Conventional Commits (`feat:`, `fix:`, `docs:`, `build:`, `ci:`, `refactor:`, `test:`, `chore:`), small and focused.
- **Dependencies**: pin exact versions; prefer the standard library and few, well-maintained packages; note why a new dependency is needed in the commit message.
