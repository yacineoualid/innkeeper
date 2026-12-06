# Innkeeper: notes for Claude

Innkeeper is an open-source hosting platform that replaces WHM, cPanel and WHMCS with one product. The team is the owner and Claude. Claude does not remember earlier sessions, so this file, the ADRs, the plan and `docs/STATUS.md` are the project memory. **Read `docs/STATUS.md` first**, and update it at the end of every working session.

## Where things are

| Path | What |
|---|---|
| `docs/02-development-plan.md` | The plan: architecture, modules, roadmap (P0–P7) |
| `docs/adr/` | Architecture decision records; read the relevant ADR before changing an area |
| `docs/STATUS.md` | What is done, in progress and next |
| `api/` | Protobuf contracts (`innkeeper.<area>.v1`), Apache-2.0 |
| `gen/` | Generated Go code, committed, Apache-2.0. Never edit by hand |
| `cmd/` | `innkeeper-core` (control plane), `innkeeperd` (node agent), `ik` (CLI); keep `main` thin |
| `internal/` | All Go packages, by domain (`core`, `agent`, `cli`, `version`, `logging`, …) |
| `web/` | pnpm workspace: `app` (the one web app: `/console`, `/panel`, `/store`), `packages/tokens`, `packages/api` |
| `web/assets*.go` | Embeds `web/app/dist` into `innkeeper-core` when built with `-tags webui` |
| `packaging/` | nFPM definitions, systemd units, install scripts |
| `brand/` | Logo kit; all rights reserved, not under the code licences |

## Commands

Run `make help` for everything. The usual ones:

```bash
make tools web-deps   # once: pinned Go tools into .bin/, web dependencies
make generate         # after changing api/*.proto or web/packages/tokens/src
make lint test        # before every commit
make build-webui      # binaries with the web app, in dist/linux_<arch>/
make package          # deb and rpm packages in dist/
make dev-core         # control plane on 127.0.0.1:8443
make dev-web          # web app with hot reload, proxying /rpc to dev-core
```

- Go: the toolchain is pinned in `go.mod`; the Makefile sets `GOTOOLCHAIN=go1.27.4`. Outside make, export it too.
- Web: use `corepack pnpm` (pnpm is pinned in `web/package.json`). pnpm refuses package versions published less than a day ago; exact exceptions are listed in `web/pnpm-workspace.yaml`.

## Conventions

- **Licence headers**: every source file starts with `SPDX-License-Identifier: AGPL-3.0-only`, except `api/`, `gen/` and `web/packages/`, which use `Apache-2.0`. `scripts/check-spdx.sh` enforces this.
- **API**: Connect services live under `/rpc/` (ADR-0002). Change the `.proto` first, run `make generate`, then implement. Breaking changes are checked against `main` in CI.
- **Go**: standard library first; `log/slog` for logs; errors wrapped with context; table tests; no global state except in `main`. golangci-lint (gofumpt, goimports with the module prefix) must pass.
- **Web**: TypeScript strict; components use semantic colour roles (`bg-surface`, `text-fg-muted`, `bg-primary`…), never raw hex or scale values in pages. Tailwind's default colours are disabled. Danger is not Claret. Every interactive element is reachable by keyboard and labelled.
- **Design tokens**: edit `web/packages/tokens/src/*.ts`, then `make generate`. Contrast tests must pass in both themes.
- **Security defaults**: the control plane refuses plain HTTP off loopback; responses carry CSP and other security headers; cross-origin browser requests are rejected. Keep it that way.
- **Docs**: plain English, short sentences, British spelling in prose ("licence", "colour"). Every feature updates the user docs, `docs/STATUS.md` and, for a significant decision, an ADR (Claude drafts, the owner accepts).
- **Commits**: Conventional Commits (`feat:`, `fix:`, `docs:`, `build:`, `ci:`, `refactor:`, `test:`, `chore:`), small and focused.
- **Dependencies**: pin exact versions; prefer the standard library and few, well-maintained packages; note why a new dependency is needed in the commit message.
