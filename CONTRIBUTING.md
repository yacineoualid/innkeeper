# Contributing to Innkeeper

Thank you for your interest. Innkeeper is at an early stage (see [docs/STATUS.md](docs/STATUS.md)).

## What you can do now

- **Report bugs and suggest features** in GitHub issues. Say what you expected, what happened, and how to reproduce it.
- **Discuss the design**: comment on the [development plan](docs/02-development-plan.md) and the [architecture decisions](docs/adr/README.md).
- **Report security problems privately**: see [SECURITY.md](SECURITY.md).

Code contributions from outside the core team will be accepted once the Contributor License Agreement is ready (see [LICENSING.md](LICENSING.md)). Until then, please open an issue instead of a pull request.

## Building from source

You need Linux or macOS, Git, GNU Make, Go 1.21 or later (the pinned toolchain, Go 1.27.4, is downloaded automatically) and Node.js 22.18 or later with Corepack.

```bash
make tools web-deps
make lint test
make build-webui
```

The binaries are in `dist/linux_<arch>/`. To run the control plane and the web app with hot reload, use `make dev-core` in one terminal and `make dev-web` in another, then open http://localhost:5173.

## Conventions

The conventions for code, API contracts, design tokens, documentation and commit messages are in [CLAUDE.md](CLAUDE.md#conventions). In short: SPDX licence headers on every file, generated code committed and never edited by hand, Conventional Commits, and tests and docs as part of every change.
