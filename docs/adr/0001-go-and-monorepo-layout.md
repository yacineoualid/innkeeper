# 0001. Go for all server-side code, one monorepo

- **Status**: Accepted
- **Date**: 2026-12-06

## Context

Innkeeper has several server-side programs: the control plane, a node agent that runs as root on every server, an edge proxy, an access gateway, a CLI and a cage launcher. They share types, API clients and test helpers. The team is two people (the project owner and Claude), so the number of languages, build systems and repositories must stay small.

## Decision

1. **Go** is the language for every server-side program and the CLI.
   - Builds are static binaries (`CGO_ENABLED=0`) for `linux/amd64` and `linux/arm64`.
   - The toolchain is pinned in `go.mod` (`go` and `toolchain` directives) and updated to each new Go minor release within a month.
2. **One repository and one Go module** at the root: `github.com/yacineoualid/innkeeper`. If the project moves to a GitHub organization, the module path changes once, in a single commit.
3. **Layout**:

   | Path | Contents | Licence |
   |---|---|---|
   | `cmd/<binary>/` | One `main` package per program, kept thin | AGPL-3.0 |
   | `internal/` | All Go packages, grouped by domain (`identity`, `orchestrator`, `agent`, `commerce`, …) | AGPL-3.0 |
   | `api/` | Protobuf contracts | Apache-2.0 |
   | `gen/` | Generated code (committed) | Apache-2.0 |
   | `web/` | pnpm workspace for the web app and shared packages | AGPL-3.0 (app), Apache-2.0 (packages) |
   | `packaging/` | deb and rpm definitions, systemd units, installer | AGPL-3.0 |
   | `docs/` | Plan, ADRs, status, user and developer docs | – |

4. Binaries are added only when work on them starts: the scaffold has `innkeeper-core`, `innkeeperd` and `ik`. The edge, gateway and cage launcher arrive with their spikes.
5. Every source file starts with an SPDX licence header; CI checks this.

## Consequences

- One language for agent, control plane and CLI means shared types and one test setup.
- Generated code is committed, so `go build` works without code generators installed.
- `internal/` prevents outside code from importing server internals; public Go APIs live in `gen/` and, later, an SDK folder.

## Alternatives considered

- **Rust** for the agent: excellent for a root daemon, but a second language and slower iteration for a team of two.
- **Separate repositories** per component: more release coordination, no atomic changes across API and implementation.
